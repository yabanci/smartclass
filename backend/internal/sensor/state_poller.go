package sensor

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"smartclass/internal/classroom"
	"smartclass/internal/device"
	"smartclass/internal/user"
)

// HADeviceStatePoller is a single background goroutine that, on every
// tick, fans out across every Home Assistant device row in DB and:
//
//	1. Calls device.Service.ProbeAndSync, which asks the driver for the
//	   live HA state and persists status/online changes — closes the gap
//	   where toggling a device from Mi Home leaves our UI stale, and the
//	   gap where freshly-adopted devices show StatusUnknown until the
//	   user pokes them.
//
//	2. For climate / sensor devices, lifts current_temperature and
//	   current_humidity off the Probe result's Raw attributes and feeds
//	   them through sensor.Service.Ingest so the Home page's temperature
//	   and humidity tiles render real values (without this they show "—"
//	   for HA-only setups that don't ship a standalone Mi temperature
//	   sensor device).
//
// One Probe per device per tick is fine at small device counts (≤ ~50
// per HA instance — that's how heavy the typical Smartclass classroom
// gets) and gives us cross-tenant freshness without a full HA WebSocket
// subscription. When device counts grow, replace this with an HA
// `/api/websocket` subscriber that pushes state changes inline.
type HADeviceStatePoller struct {
	devices    device.Repository
	deviceSvc  *device.Service
	sensors    *Service
	interval   time.Duration
	log        *zap.Logger
	systemUser uuid.UUID
	// driverName lets tests point the poller at a stub-registered driver
	// instead of the real "homeassistant" one. Production always uses
	// the default constructor which keeps "homeassistant".
	driverName string
}

// NewHADeviceStatePoller wires the dependencies. interval ≤ 0 falls back
// to 60s. Construction is cheap; nothing runs until Run.
func NewHADeviceStatePoller(
	devices device.Repository,
	deviceSvc *device.Service,
	sensors *Service,
	interval time.Duration,
	log *zap.Logger,
) *HADeviceStatePoller {
	if interval <= 0 {
		interval = time.Minute
	}
	if log == nil {
		log = zap.NewNop()
	}
	return &HADeviceStatePoller{
		devices:   devices,
		deviceSvc: deviceSvc,
		sensors:   sensors,
		interval:  interval,
		log:       log.With(zap.String("subsystem", "sensor.ha_poller")),
		// systemUser is a zero UUID. The Principal only needs an admin
		// Role to bypass classroom membership checks in
		// classroom.Authorize; Ingest does not read the user ID.
		systemUser: uuid.Nil,
		driverName: "homeassistant",
	}
}

// WithDriverName overrides which `device.driver` column value the poller
// scans for. Only tests need this — production deploys the HA driver
// registered under "homeassistant" which is the default.
func (p *HADeviceStatePoller) WithDriverName(name string) *HADeviceStatePoller {
	if name != "" {
		p.driverName = name
	}
	return p
}

// Run blocks until ctx is cancelled. Designed to be launched once as a
// goroutine from main. The first tick fires immediately so a fresh deploy
// has live state inside a few seconds rather than waiting a full interval.
func (p *HADeviceStatePoller) Run(ctx context.Context) {
	t := time.NewTicker(p.interval)
	defer t.Stop()
	principal := classroom.Principal{
		UserID: p.systemUser,
		Role:   user.RoleAdmin,
	}
	p.Tick(ctx, principal)
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			p.Tick(ctx, principal)
		}
	}
}

// Tick runs one round of poll → ingest. Exposed for unit tests; production
// flow only calls it indirectly through Run. Safe to call concurrently
// only when each call gets a different ctx (one goroutine handles a single
// poll cycle).
func (p *HADeviceStatePoller) Tick(ctx context.Context, principal classroom.Principal) {
	devs, err := p.devices.ListByDriver(ctx, p.driverName)
	if err != nil {
		p.log.Warn("ha-poll: list devices failed", zap.Error(err))
		return
	}
	if len(devs) == 0 {
		return
	}
	var readings []IngestItem
	for _, d := range devs {
		// ProbeAndSync persists status/online changes and publishes a
		// device.state_changed event when anything moved — the mobile
		// listener already calls deviceListProvider.load() on those
		// events, so reactive UI updates flow without extra plumbing.
		_, res, perr := p.deviceSvc.ProbeAndSync(ctx, d.ID)
		if perr != nil || res.Raw == nil {
			continue
		}
		if !envBearingType(d.Type) {
			continue
		}
		if v, ok := numericAttr(res.Raw["current_temperature"]); ok {
			readings = append(readings, IngestItem{
				DeviceID: d.ID,
				Metric:   MetricTemperature,
				Value:    v,
				Unit:     "°C",
			})
		}
		if v, ok := numericAttr(res.Raw["current_humidity"]); ok {
			readings = append(readings, IngestItem{
				DeviceID: d.ID,
				Metric:   MetricHumidity,
				Value:    v,
				Unit:     "%",
			})
		}
	}
	if len(readings) == 0 {
		return
	}
	if _, err := p.sensors.Ingest(ctx, principal, readings); err != nil {
		p.log.Warn("ha-poll: ingest failed",
			zap.Int("items", len(readings)), zap.Error(err))
	}
}

// envBearingType picks the device types that may carry current_temperature
// or current_humidity. Climate covers AC and heaters; sensor covers
// standalone temp/humidity probes. Skipping the rest keeps each tick
// cheap and avoids ingesting noise from light/switch/fan rows whose
// `Raw` rarely carries env attributes.
func envBearingType(t string) bool {
	t = strings.ToLower(t)
	switch {
	case strings.Contains(t, "climat"),
		strings.Contains(t, "thermo"),
		strings.Contains(t, "ac"),
		strings.Contains(t, "sensor"):
		return true
	}
	return false
}

// numericAttr coerces the variety of JSON shapes HA emits for numeric
// attributes — float64 (Go default), int, string ("22.5") — into a
// float64. Returns false on nil / non-numeric / parse failure so the
// caller skips that metric for that tick rather than ingesting garbage.
func numericAttr(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case string:
		if f, err := strconv.ParseFloat(strings.TrimSpace(n), 64); err == nil {
			return f, true
		}
	}
	return 0, false
}
