package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"syscall"
	"time"

	"go.uber.org/zap"

	"smartclass/internal/analytics"
	"smartclass/internal/auditlog"
	"smartclass/internal/auth"
	"smartclass/internal/classroom"
	"smartclass/internal/config"
	"smartclass/internal/device"
	"smartclass/internal/devicectl"
	"smartclass/internal/devicectl/drivers/generic"
	"smartclass/internal/devicectl/drivers/homeassistant"
	"smartclass/internal/devicectl/drivers/smartthings"
	"smartclass/internal/devicetoken"
	"smartclass/internal/hass"
	"smartclass/internal/notification"
	"smartclass/internal/platform/hasher"
	"smartclass/internal/platform/i18n"
	"smartclass/internal/platform/metrics"
	"smartclass/internal/platform/postgres"
	"smartclass/internal/platform/tokens"
	"smartclass/internal/platform/validation"
	"smartclass/internal/pushnotif"
	"smartclass/internal/realtime"
	"smartclass/internal/realtime/ws"
	"smartclass/internal/scene"
	"smartclass/internal/schedule"
	"smartclass/internal/sensor"
	"smartclass/internal/server"
	"smartclass/internal/user"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("config: %v", err)
	}

	trustedProxies, err := parseTrustedProxies(cfg.RateLimit.TrustedProxies)
	if err != nil {
		log.Fatalf("RATE_LIMIT_TRUSTED_PROXIES: %v", err)
	}

	logger, err := newLogger(cfg.Env)
	if err != nil {
		log.Fatalf("logger: %v", err)
	}
	defer func() { _ = logger.Sync() }()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Pass the metrics tracer into the pool so every SQL query gets counted.
	// Repos progressively annotate their queries via metrics.WithDBOp(ctx,
	// "<op>"); unannotated queries fall back to op="unknown".
	db, err := postgres.Connect(ctx, cfg.DB.DSN(), metrics.NewDBTracer())
	if err != nil {
		logger.Fatal("postgres connect", zap.Error(err))
	}
	defer db.Close()

	if err := db.Migrate(cfg.Paths.Migrations); err != nil {
		logger.Fatal("migrate", zap.Error(err))
	}
	logger.Info("migrations applied", zap.String("dir", cfg.Paths.Migrations))

	bundle := i18n.MustLoadDir(cfg.Paths.I18n)

	userRepo := user.NewPostgresRepository(db.Pool)
	classroomRepo := classroom.NewPostgresRepository(db.Pool)
	deviceRepo := device.NewPostgresRepository(db.Pool)
	scheduleRepo := schedule.NewPostgresRepository(db.Pool)
	sceneRepo := scene.NewPostgresRepository(db.Pool)
	sensorRepo := sensor.NewPostgresRepository(db.Pool)
	notificationRepo := notification.NewPostgresRepository(db.Pool)
	deviceTokenRepo := devicetoken.NewPostgresRepository(db.Pool)
	auditRepo := auditlog.NewPostgresRepository(db.Pool)
	analyticsRepo := analytics.NewPostgresRepository(db.Pool)
	hassRepo := hass.NewPostgresRepository(db.Pool)

	deviceTokenSvc := devicetoken.NewService(deviceTokenRepo)

	pushCfg := pushnotif.ConfigFromEnv(logger)
	pushClient := pushnotif.NewClient(pushCfg, logger)
	notifPusher := pushnotif.NewNotifPusher(
		pushnotif.NewNotificationPusher(pushClient, deviceTokenSvc, logger))

	hash := hasher.NewBcrypt(cfg.Bcrypt.Cost)
	issuer := tokens.NewJWT(cfg.JWT.Secret, cfg.JWT.AccessTTL, cfg.JWT.RefreshTTL, cfg.JWT.Issuer)
	valid := validation.New()

	factory := devicectl.NewFactory()
	factory.Register(generic.New(nil))
	factory.Register(smartthings.New(nil))

	hub := ws.NewHub(logger)
	var broker realtime.Broker = hub

	auditSvc := auditlog.NewService(auditRepo, logger)

	classroomSvc := classroom.NewService(classroomRepo)
	notificationSvc := notification.NewService(notificationRepo, classroomRepo, broker).
		WithLogger(logger).
		WithPusher(notifPusher)
	triggerEngine := notification.NewEngine(notificationSvc, notification.DefaultRules()).WithLogger(logger)

	refreshStore := auth.NewPostgresRefreshStore(db.Pool)
	authSvc := auth.NewService(userRepo, hash, issuer, refreshStore, logger)
	userSvc := user.NewService(userRepo, hash)
	deviceSvc := device.NewService(deviceRepo, classroomSvc, factory, broker).
		WithLogger(logger).
		WithTrigger(triggerEngine).
		WithRecorder(auditSvc)
	scheduleSvc := schedule.NewService(scheduleRepo, classroomSvc)
	sceneSvc := scene.NewService(sceneRepo, classroomSvc, deviceSvc, broker).WithLogger(logger)
	sensorSvc := sensor.NewService(sensorRepo, classroomSvc, deviceSvc, broker).
		WithLogger(logger).
		WithTrigger(triggerEngine)
	analyticsSvc := analytics.NewService(analyticsRepo, classroomSvc)

	hassClient := hass.NewClient(cfg.Hass.URL, nil).WithLogger(logger)
	hassSvc := hass.NewService(hass.Config{
		BaseURL:       cfg.Hass.URL,
		OwnerName:     cfg.Hass.OwnerName,
		OwnerUsername: cfg.Hass.OwnerUsername,
		OwnerPassword: cfg.Hass.OwnerPassword,
		Language:      cfg.Hass.Language,
	}, hassRepo, hassClient, deviceSvc, logger)
	factory.Register(homeassistant.New(nil, hassSvc))
	logger.Info("device drivers registered", zap.Strings("drivers", factory.Names()))
	go hassSvc.BootstrapWithRetry(ctx)
	go purgeExpiredRefreshTokens(ctx, db, logger)

	// HA device state poller — on every tick (1 min) it Probes every
	// homeassistant-driver device row and (a) syncs status/online from
	// HA into our DB, publishing device.state_changed when anything
	// moved (so the mobile UI reflects out-of-band changes made via the
	// vendor app, and freshly-adopted devices stop showing as offline
	// until the user pokes them), and (b) for climate/sensor types,
	// lifts current_temperature/current_humidity off Raw attributes and
	// feeds them into the sensor pipeline so the Home page's environment
	// tiles render real values without a standalone Mi temperature
	// sensor adopted.
	go sensor.NewHADeviceStatePoller(
		deviceRepo, deviceSvc, sensorSvc, 30 * time.Second, logger,
	).Run(ctx)

	authH := auth.NewHandler(authSvc, valid, bundle)
	userH := user.NewHandler(userSvc, valid, bundle)
	classroomH := classroom.NewHandler(classroomSvc, valid, bundle)
	deviceH := device.NewHandler(deviceSvc, valid, bundle)
	scheduleH := schedule.NewHandler(scheduleSvc, valid, bundle)
	sceneH := scene.NewHandler(sceneSvc, valid, bundle)
	sensorH := sensor.NewHandler(sensorSvc, valid, bundle)
	notificationH := notification.NewHandler(notificationSvc, bundle)
	deviceTokenH := devicetoken.NewHandler(deviceTokenSvc, valid, bundle)
	auditH := auditlog.NewHandler(auditSvc, bundle)
	analyticsH := analytics.NewHandler(analyticsSvc, bundle)
	hassH := hass.NewHandler(hassSvc, valid, bundle)

	// Ticket store for WS upgrades. 60s TTL, single-use, in-memory.
	// Cleanup goroutine started immediately; stop function deferred so it
	// shuts down cleanly on signal.
	wsTickets := ws.NewMemTicketStore(60 * time.Second)
	stopTicketCleanup := wsTickets.Run(time.Minute)
	defer stopTicketCleanup()

	wsH := ws.NewHandler(hub, logger, bundle, classroomSvc, wsTickets, cfg.CORS.Origins, ctx)
	wsTicketH := ws.NewTicketHandler(wsTickets, bundle)

	srv := server.New(server.Deps{
		Cfg:                 cfg,
		Logger:              logger,
		Bundle:              bundle,
		Issuer:              issuer,
		ReadinessChecks:     buildReadinessChecks(cfg, db),
		TrustedProxies:      trustedProxies,
		AuthHandler:         authH,
		UserHandler:         userH,
		ClassroomHandler:    classroomH,
		DeviceHandler:       deviceH,
		ScheduleHandler:     scheduleH,
		SceneHandler:        sceneH,
		SensorHandler:       sensorH,
		NotificationHandler: notificationH,
		AuditHandler:        auditH,
		DeviceTokenHandler:  deviceTokenH,
		AnalyticsHandler:    analyticsH,
		HassHandler:         hassH,
		WSHandler:           wsH,
		WSTicketHandler:     wsTicketH,
	})

	go func() {
		logger.Info("server listening", zap.String("addr", cfg.HTTP.Addr))
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Fatal("server", zap.Error(err))
		}
	}()

	<-ctx.Done()
	logger.Info("shutting down")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Error("shutdown", zap.Error(err))
	}
	if err := auditSvc.FlushSync(shutdownCtx); err != nil {
		logger.Warn("audit flush", zap.Error(err))
	}
}

// purgeExpiredRefreshTokens runs every hour and deletes refresh_tokens rows
// that expired more than 24 h ago. The 1-day grace window preserves tokens
// that are expired but not yet replayed so replay detection still fires. The
// goroutine exits cleanly when ctx is cancelled (server shutdown).
func purgeExpiredRefreshTokens(ctx context.Context, db *postgres.DB, logger *zap.Logger) {
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			tag, err := db.Pool.Exec(ctx,
				"DELETE FROM refresh_tokens WHERE expires_at < now() - interval '1 day'")
			if err != nil {
				if !errors.Is(err, context.Canceled) {
					logger.Warn("purge refresh_tokens: delete failed", zap.Error(err))
				}
				continue
			}
			if tag.RowsAffected() > 0 {
				logger.Info("purge refresh_tokens: deleted expired rows",
					zap.Int64("rows", tag.RowsAffected()))
			}
		}
	}
}

func newLogger(env string) (*zap.Logger, error) {
	if env == "production" {
		return zap.NewProduction()
	}
	return zap.NewDevelopment()
}

// buildReadinessChecks composes the list of checks exposed at /readyz.
// Postgres is always present; HA is added when an HA URL is configured.
// Including HA without a URL would surface a permanent "fail" entry that
// confuses operators reading the report.
func buildReadinessChecks(cfg config.Config, db *postgres.DB) []server.ReadinessCheck {
	checks := []server.ReadinessCheck{server.PostgresCheck{DB: db}}
	if cfg.Hass.URL != "" {
		checks = append(checks, server.HassCheck{BaseURL: cfg.Hass.URL})
	}
	return checks
}

// parseTrustedProxies parses a slice of CIDR strings (from RATE_LIMIT_TRUSTED_PROXIES)
// into netip.Prefix values. Returns an error on any invalid entry so the
// process exits clearly at startup rather than silently misrouting traffic.
func parseTrustedProxies(cidrs []string) ([]netip.Prefix, error) {
	if len(cidrs) == 0 {
		return nil, nil
	}
	out := make([]netip.Prefix, 0, len(cidrs))
	for _, s := range cidrs {
		p, err := netip.ParsePrefix(s)
		if err != nil {
			return nil, fmt.Errorf("invalid CIDR %q: %w", s, err)
		}
		out = append(out, p)
	}
	return out, nil
}
