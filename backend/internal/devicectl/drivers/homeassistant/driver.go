// Package homeassistant implements devicectl.Driver on top of the Home
// Assistant REST API. Home Assistant integrates 2000+ device ecosystems
// (Xiaomi Mi Home, Samsung SmartThings, Tuya, Aqara, Sonoff, Shelly, Matter,
// Zigbee, HomeKit, …), so a single driver lets our backend control almost
// any smart device the user has paired with their HA instance.
//
// Config:
//
//	{
//	  "baseUrl": "http://homeassistant.local:8123",
//	  "token":   "<long-lived access token>",
//	  "entityId": "switch.classroom_lamp"
//	}
//
// The domain portion of entityId (switch, light, cover, climate, ...) is used
// to pick the right service call (switch.turn_on, cover.open_cover, etc.).
package homeassistant

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"smartclass/internal/devicectl"
	"smartclass/internal/platform/metrics"
)

const Name = "homeassistant"

// TokenProvider supplies a fresh HA access token at call time so the driver
// never uses a stale snapshot stored in the device config row.
type TokenProvider interface {
	CurrentToken(ctx context.Context) (string, error)
}

type Driver struct {
	client   *http.Client
	provider TokenProvider
}

func New(client *http.Client, provider TokenProvider) *Driver {
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	return &Driver{client: client, provider: provider}
}

func (d *Driver) Name() string { return Name }

type config struct {
	BaseURL  string `json:"baseUrl"`
	Token    string `json:"token"`
	EntityID string `json:"entityId"`
}

func parseConfig(raw map[string]any) (*config, error) {
	b, err := json.Marshal(raw)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", devicectl.ErrInvalidConfig, err)
	}
	c := &config{}
	if err := json.Unmarshal(b, c); err != nil {
		return nil, fmt.Errorf("%w: %v", devicectl.ErrInvalidConfig, err)
	}
	if c.BaseURL == "" || c.EntityID == "" {
		return nil, fmt.Errorf("%w: baseUrl and entityId required", devicectl.ErrInvalidConfig)
	}
	if !strings.Contains(c.EntityID, ".") {
		return nil, fmt.Errorf("%w: entityId must be of the form <domain>.<object>", devicectl.ErrInvalidConfig)
	}
	return c, nil
}

// resolveToken returns a fresh token from the provider when available, falling
// back to the token baked into the device config row. Returns ErrInvalidConfig
// when neither source has a token (catches drivers registered without a
// provider AND old config rows that predate the provider migration).
func (d *Driver) resolveToken(ctx context.Context, cfg *config) (string, error) {
	if d.provider != nil {
		tok, err := d.provider.CurrentToken(ctx)
		if err != nil {
			return "", err
		}
		return tok, nil
	}
	if cfg.Token == "" {
		return "", fmt.Errorf("%w: no token and no provider configured", devicectl.ErrInvalidConfig)
	}
	return cfg.Token, nil
}

type serviceCall struct {
	domain  string
	service string
	extra   map[string]any
}

func mapCommand(cmd devicectl.Command, entityDomain string) (serviceCall, error) {
	sc := serviceCall{domain: entityDomain}
	switch cmd.Type {
	case devicectl.CmdOn:
		sc.service = "turn_on"
		if entityDomain == "climate" {
			// Mi Home AC entities reject set_temperature while hvac_mode
			// is "off"; their integration's plain power-on toggle does
			// NOT change the mode. Switch to set_hvac_mode=cool on
			// power-on so subsequent SET_VALUE temperature commands
			// don't blow up with a "device cannot perform this operation
			// in the current state" error.
			sc.service = "set_hvac_mode"
			sc.extra = map[string]any{"hvac_mode": "cool"}
		}
	case devicectl.CmdOff:
		sc.service = "turn_off"
	case devicectl.CmdOpen:
		switch entityDomain {
		case "cover":
			sc.service = "open_cover"
		case "lock":
			sc.service = "unlock"
		default:
			sc.service = "turn_on"
		}
	case devicectl.CmdClose:
		switch entityDomain {
		case "cover":
			sc.service = "close_cover"
		case "lock":
			sc.service = "lock"
		default:
			sc.service = "turn_off"
		}
	case devicectl.CmdSetValue:
		switch entityDomain {
		case "light":
			sc.service = "turn_on"
			sc.extra = map[string]any{"brightness_pct": cmd.Value}
		case "cover":
			sc.service = "set_cover_position"
			sc.extra = map[string]any{"position": cmd.Value}
		case "climate":
			// Pass hvac_mode together with temperature. If the AC is in
			// "off" mode (Mi Home leaves it there even after our turn_on
			// service call on some integrations) set_temperature would
			// otherwise be rejected with "device cannot perform this
			// operation in the current state".
			sc.service = "set_temperature"
			sc.extra = map[string]any{
				"temperature": cmd.Value,
				"hvac_mode":   "cool",
			}
		case "fan":
			sc.service = "set_percentage"
			sc.extra = map[string]any{"percentage": cmd.Value}
		default:
			return serviceCall{}, fmt.Errorf("%w: SET_VALUE not supported for domain %q", devicectl.ErrUnsupportedCommand, entityDomain)
		}
	default:
		return serviceCall{}, fmt.Errorf("%w: %s", devicectl.ErrUnsupportedCommand, cmd.Type)
	}
	return sc, nil
}

func (d *Driver) Execute(ctx context.Context, t devicectl.Target, cmd devicectl.Command) (devicectl.Result, error) {
	var out devicectl.Result
	err := metrics.TrackDriver(ctx, Name, string(cmd.Type), func(ctx context.Context) error {
		cfg, err := parseConfig(t.Config)
		if err != nil {
			return err
		}
		token, err := d.resolveToken(ctx, cfg)
		if err != nil {
			return err
		}
		domain := entityDomain(cfg.EntityID)
		sc, err := mapCommand(cmd, domain)
		if err != nil {
			return err
		}
		// Climate SET_VALUE preflight: xiaomi_home's async_set_temperature
		// silently ignores the hvac_mode kwarg (climate.py:160-170 reads
		// only ATTR_TEMPERATURE). If the AC is currently in mode=off,
		// Mi Cloud rejects target-temperature with "device cannot perform
		// this operation in the current state". Issue a separate
		// set_hvac_mode=cool call first and wait for it; the subsequent
		// set_temperature then lands on an AC that's in a mode that
		// accepts target-temp changes. Best-effort — if this call fails
		// (e.g. AC is genuinely offline) we still try the temperature
		// call and let it report the failure to the user.
		if domain == "climate" && cmd.Type == devicectl.CmdSetValue {
			_ = d.callService(ctx, cfg.BaseURL, token, "climate", "set_hvac_mode",
				map[string]any{"entity_id": cfg.EntityID, "hvac_mode": "cool"})
		}
		body := map[string]any{"entity_id": cfg.EntityID}
		for k, v := range sc.extra {
			body[k] = v
		}
		if err := d.callService(ctx, cfg.BaseURL, token, sc.domain, sc.service, body); err != nil {
			out = devicectl.Result{Online: false}
			return err
		}
		out = devicectl.Result{
			Status:   inferStatus(cmd.Type, domain, cmd.Value),
			Online:   true,
			LastSeen: time.Now().UTC(),
		}
		return nil
	})
	return out, err
}

func (d *Driver) Probe(ctx context.Context, t devicectl.Target) (devicectl.Result, error) {
	cfg, err := parseConfig(t.Config)
	if err != nil {
		return devicectl.Result{}, err
	}
	token, err := d.resolveToken(ctx, cfg)
	if err != nil {
		return devicectl.Result{Online: false}, err
	}
	url := strings.TrimRight(cfg.BaseURL, "/") + "/api/states/" + cfg.EntityID
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return devicectl.Result{Online: false}, fmt.Errorf("%w: %v", devicectl.ErrUnavailable, err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := d.client.Do(req)
	if err != nil {
		return devicectl.Result{Online: false}, fmt.Errorf("%w: %v", devicectl.ErrUnavailable, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 400 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
		return devicectl.Result{Online: false}, fmt.Errorf("%w: HA %d: %s", devicectl.ErrUnavailable, resp.StatusCode, string(raw))
	}
	var out struct {
		State      string         `json:"state"`
		Attributes map[string]any `json:"attributes"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return devicectl.Result{Online: true, Status: devicectl.StatusUnknown, LastSeen: time.Now().UTC()}, nil
	}
	return devicectl.Result{
		Status:   stateToStatus(out.State),
		Online:   out.State != "unavailable" && out.State != "unknown" && out.State != "",
		LastSeen: time.Now().UTC(),
		Raw:      out.Attributes,
	}, nil
}

func (d *Driver) callService(ctx context.Context, baseURL, token, domain, service string, body map[string]any) error {
	bodyJSON, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("%w: %v", devicectl.ErrInvalidConfig, err)
	}
	url := strings.TrimRight(baseURL, "/") + "/api/services/" + domain + "/" + service
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(bodyJSON))
	if err != nil {
		return fmt.Errorf("%w: %v", devicectl.ErrUnavailable, err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := d.client.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %v", devicectl.ErrUnavailable, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode >= 400 {
		return fmt.Errorf("%w: HA %d: %s", devicectl.ErrUnavailable, resp.StatusCode, string(raw))
	}
	return nil
}

func entityDomain(entityID string) string {
	if i := strings.Index(entityID, "."); i > 0 {
		return entityID[:i]
	}
	return "switch"
}

func stateToStatus(s string) devicectl.Status {
	switch strings.ToLower(s) {
	case "on":
		return devicectl.StatusOn
	case "off":
		return devicectl.StatusOff
	case "open", "opening":
		return devicectl.StatusOpen
	case "closed", "closing":
		return devicectl.StatusClosed
	// Climate `hvac_mode` values reported as the entity's state string.
	// xiaomi_home's climate entity (and any other HA climate integration)
	// surfaces "cool" / "heat" / "dry" / "fan_only" / "auto" / "heat_cool"
	// as the bare state when the AC is on. Without these the poller
	// rewrote the row to status=unknown every minute, and the mobile
	// (isOn = status == "on" || "open") would visually flip the toggle
	// OFF even though the AC was actively cooling.
	case "cool", "heat", "dry", "fan_only", "auto", "heat_cool", "fan":
		return devicectl.StatusOn
	// Media-player / lock / vacuum-style states that all mean the device
	// is doing something. Kept conservative — anything unfamiliar still
	// maps to Unknown so the UI doesn't lie.
	case "playing", "paused", "buffering", "idle", "unlocked", "cleaning", "returning":
		return devicectl.StatusOn
	case "locked", "docked":
		return devicectl.StatusOff
	}
	return devicectl.StatusUnknown
}

func inferStatus(cmd devicectl.CommandType, domain string, value any) devicectl.Status {
	switch cmd {
	case devicectl.CmdOn:
		return devicectl.StatusOn
	case devicectl.CmdOff:
		return devicectl.StatusOff
	case devicectl.CmdOpen:
		if domain == "cover" {
			return devicectl.StatusOpen
		}
		return devicectl.StatusOn
	case devicectl.CmdClose:
		if domain == "cover" {
			return devicectl.StatusClosed
		}
		return devicectl.StatusOff
	case devicectl.CmdSetValue:
		// Setting brightness / fan speed / temperature implies the device is
		// (or should be) ON. Returning StatusUnknown here used to overwrite
		// the DB row to "unknown" right after a fan-speed tap, which the
		// mobile reads as isOn=false and visually flips the toggle back OFF.
		//
		// Edge case: when the slider sits at 0 (brightness 0%, fan
		// percentage 0, cover position 0) the physical device is in fact
		// off / closed. Mapping those to StatusOn would visually keep the
		// toggle green for a few ticks until the poller's Probe corrects
		// it. The climate domain is exempt — 0°C is just very cold, not
		// power-off.
		if isZeroish(value) && domain != "climate" {
			if domain == "cover" {
				return devicectl.StatusClosed
			}
			return devicectl.StatusOff
		}
		if domain == "cover" {
			return devicectl.StatusOpen
		}
		return devicectl.StatusOn
	}
	return devicectl.StatusUnknown
}

// isZeroish reports whether a SET_VALUE payload is numerically zero. Used
// by inferStatus to decide that a brightness/fan-percentage/cover-position
// command of 0 means the device was set OFF (or CLOSED for covers).
// Returns false for any non-numeric input so the existing StatusOn /
// StatusOpen fallback still applies — climate handles temperatures via a
// different branch entirely.
func isZeroish(v any) bool {
	switch n := v.(type) {
	case nil:
		return false
	case int:
		return n == 0
	case int32:
		return n == 0
	case int64:
		return n == 0
	case float32:
		return n == 0
	case float64:
		return n == 0
	}
	return false
}
