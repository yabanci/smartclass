package homeassistant_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"smartclass/internal/devicectl"
	"smartclass/internal/devicectl/drivers/homeassistant"
)

func fakeHA(t *testing.T) (*httptest.Server, *struct {
	method, path, auth string
	body               map[string]any
}) {
	t.Helper()
	rec := &struct {
		method, path, auth string
		body               map[string]any
	}{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.method = r.Method
		rec.path = r.URL.Path
		rec.auth = r.Header.Get("Authorization")
		if b, _ := io.ReadAll(r.Body); len(b) > 0 {
			_ = json.Unmarshal(b, &rec.body)
		}
		switch {
		case strings.HasPrefix(r.URL.Path, "/api/services/"):
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("[]"))
		case strings.HasPrefix(r.URL.Path, "/api/states/"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"state":      "on",
				"attributes": map[string]any{"friendly_name": "Lamp"},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, rec
}

func TestExecute_Switch_On(t *testing.T) {
	srv, rec := fakeHA(t)
	d := homeassistant.New(srv.Client(), nil)
	target := devicectl.Target{Config: map[string]any{
		"baseUrl":  srv.URL,
		"token":    "xyz",
		"entityId": "switch.classroom_lamp",
	}}
	res, err := d.Execute(context.Background(), target, devicectl.Command{Type: devicectl.CmdOn})
	require.NoError(t, err)
	assert.Equal(t, devicectl.StatusOn, res.Status)
	assert.True(t, res.Online)
	assert.Equal(t, http.MethodPost, rec.method)
	assert.Equal(t, "/api/services/switch/turn_on", rec.path)
	assert.Equal(t, "Bearer xyz", rec.auth)
	assert.Equal(t, "switch.classroom_lamp", rec.body["entity_id"])
}

func TestExecute_Cover_Open(t *testing.T) {
	srv, rec := fakeHA(t)
	d := homeassistant.New(srv.Client(), nil)
	_, err := d.Execute(context.Background(), devicectl.Target{Config: map[string]any{
		"baseUrl":  srv.URL,
		"token":    "xyz",
		"entityId": "cover.curtain",
	}}, devicectl.Command{Type: devicectl.CmdOpen})
	require.NoError(t, err)
	assert.Equal(t, "/api/services/cover/open_cover", rec.path)
}

func TestExecute_Light_SetBrightness(t *testing.T) {
	srv, rec := fakeHA(t)
	d := homeassistant.New(srv.Client(), nil)
	res, err := d.Execute(context.Background(), devicectl.Target{Config: map[string]any{
		"baseUrl":  srv.URL,
		"token":    "xyz",
		"entityId": "light.main",
	}}, devicectl.Command{Type: devicectl.CmdSetValue, Value: 75})
	require.NoError(t, err)
	assert.Equal(t, "/api/services/light/turn_on", rec.path)
	assert.EqualValues(t, 75, rec.body["brightness_pct"])
	// Regression: SET_VALUE used to fall through inferStatus' switch and
	// return StatusUnknown, which the device.Service then persisted to the
	// DB row. The mobile reads `status="unknown"` as isOn=false and flips the
	// just-tapped toggle back OFF visually. SET_VALUE on a non-cover entity
	// must keep the device in the ON state.
	assert.Equal(t, devicectl.StatusOn, res.Status)
}

func TestExecute_Fan_SetValue_StaysOn(t *testing.T) {
	srv, _ := fakeHA(t)
	d := homeassistant.New(srv.Client(), nil)
	res, err := d.Execute(context.Background(), devicectl.Target{Config: map[string]any{
		"baseUrl":  srv.URL,
		"token":    "xyz",
		"entityId": "fan.dreame",
	}}, devicectl.Command{Type: devicectl.CmdSetValue, Value: 33})
	require.NoError(t, err)
	assert.Equal(t, devicectl.StatusOn, res.Status)
}

func TestExecute_Cover_SetValue_StaysOpen(t *testing.T) {
	srv, _ := fakeHA(t)
	d := homeassistant.New(srv.Client(), nil)
	res, err := d.Execute(context.Background(), devicectl.Target{Config: map[string]any{
		"baseUrl":  srv.URL,
		"token":    "xyz",
		"entityId": "cover.blinds",
	}}, devicectl.Command{Type: devicectl.CmdSetValue, Value: 50})
	require.NoError(t, err)
	assert.Equal(t, devicectl.StatusOpen, res.Status)
}

// SET_VALUE 0 against a light / fan / cover means the user effectively
// turned the device off (brightness=0 / fan=0 / cover position=0).
// Returning StatusOn would visually keep the toggle green for a few ticks
// until the poller corrects it. Climate is exempt — 0°C isn't power-off.
func TestExecute_SetValue_Zero_MapsToOffOrClosed(t *testing.T) {
	cases := []struct {
		entityId string
		want     devicectl.Status
	}{
		{"light.lamp", devicectl.StatusOff},
		{"fan.dreame", devicectl.StatusOff},
		{"cover.blinds", devicectl.StatusClosed},
	}
	for _, c := range cases {
		t.Run(c.entityId, func(t *testing.T) {
			srv, _ := fakeHA(t)
			d := homeassistant.New(srv.Client(), nil)
			res, err := d.Execute(context.Background(), devicectl.Target{Config: map[string]any{
				"baseUrl":  srv.URL,
				"token":    "xyz",
				"entityId": c.entityId,
			}}, devicectl.Command{Type: devicectl.CmdSetValue, Value: 0})
			require.NoError(t, err)
			assert.Equal(t, c.want, res.Status)
		})
	}
}

// Climate SET_VALUE 0 is still StatusOn — 0°C is just a very cold setting,
// not a power-off signal.
func TestExecute_Climate_SetValue_Zero_StaysOn(t *testing.T) {
	srv, _ := fakeHA(t)
	d := homeassistant.New(srv.Client(), nil)
	res, err := d.Execute(context.Background(), devicectl.Target{Config: map[string]any{
		"baseUrl":  srv.URL,
		"token":    "xyz",
		"entityId": "climate.ac",
	}}, devicectl.Command{Type: devicectl.CmdSetValue, Value: 0})
	require.NoError(t, err)
	assert.Equal(t, devicectl.StatusOn, res.Status)
}

func TestExecute_Climate_On_SetsHvacModeCool(t *testing.T) {
	srv, rec := fakeHA(t)
	d := homeassistant.New(srv.Client(), nil)
	// Regression: Mi Home AC entities reject set_temperature while
	// hvac_mode is "off". Plain `climate.turn_on` doesn't lift the mode
	// out of off on the xiaomi_home integration, so we send
	// climate.set_hvac_mode with mode=cool to flip the AC into a state
	// that accepts subsequent target-temperature commands.
	_, err := d.Execute(context.Background(), devicectl.Target{Config: map[string]any{
		"baseUrl":  srv.URL,
		"token":    "xyz",
		"entityId": "climate.xiaomi_ac",
	}}, devicectl.Command{Type: devicectl.CmdOn})
	require.NoError(t, err)
	assert.Equal(t, "/api/services/climate/set_hvac_mode", rec.path)
	assert.Equal(t, "cool", rec.body["hvac_mode"])
	assert.Equal(t, "climate.xiaomi_ac", rec.body["entity_id"])
}

func TestExecute_Climate_SetValue_IncludesHvacMode(t *testing.T) {
	srv, rec := fakeHA(t)
	d := homeassistant.New(srv.Client(), nil)
	// Regression: bare set_temperature on Mi Home AC fails when the AC
	// is in "off" mode ("Device cannot perform this operation in the
	// current state"). Always pass hvac_mode along with the temperature
	// so the call also flips the AC into cool mode.
	_, err := d.Execute(context.Background(), devicectl.Target{Config: map[string]any{
		"baseUrl":  srv.URL,
		"token":    "xyz",
		"entityId": "climate.xiaomi_ac",
	}}, devicectl.Command{Type: devicectl.CmdSetValue, Value: 23})
	require.NoError(t, err)
	assert.Equal(t, "/api/services/climate/set_temperature", rec.path)
	assert.EqualValues(t, 23, rec.body["temperature"])
	assert.Equal(t, "cool", rec.body["hvac_mode"])
}

func TestExecute_InvalidConfig(t *testing.T) {
	d := homeassistant.New(nil, nil)
	_, err := d.Execute(context.Background(), devicectl.Target{Config: map[string]any{
		"baseUrl": "http://x", "token": "", "entityId": "switch.x",
	}}, devicectl.Command{Type: devicectl.CmdOn})
	require.ErrorIs(t, err, devicectl.ErrInvalidConfig)
}

func TestExecute_EntityIdMustHaveDomain(t *testing.T) {
	d := homeassistant.New(nil, nil)
	_, err := d.Execute(context.Background(), devicectl.Target{Config: map[string]any{
		"baseUrl": "http://x", "token": "t", "entityId": "no_domain",
	}}, devicectl.Command{Type: devicectl.CmdOn})
	require.ErrorIs(t, err, devicectl.ErrInvalidConfig)
}

func TestExecute_Unsupported_SetValue_ForSwitch(t *testing.T) {
	srv, _ := fakeHA(t)
	d := homeassistant.New(srv.Client(), nil)
	_, err := d.Execute(context.Background(), devicectl.Target{Config: map[string]any{
		"baseUrl": srv.URL, "token": "t", "entityId": "switch.x",
	}}, devicectl.Command{Type: devicectl.CmdSetValue, Value: 50})
	require.ErrorIs(t, err, devicectl.ErrUnsupportedCommand)
}

func TestExecute_5xxPropagatesUnavailable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer srv.Close()

	d := homeassistant.New(srv.Client(), nil)
	_, err := d.Execute(context.Background(), devicectl.Target{Config: map[string]any{
		"baseUrl": srv.URL, "token": "t", "entityId": "switch.x",
	}}, devicectl.Command{Type: devicectl.CmdOn})
	require.ErrorIs(t, err, devicectl.ErrUnavailable)
}

func TestProbe(t *testing.T) {
	srv, _ := fakeHA(t)
	d := homeassistant.New(srv.Client(), nil)
	res, err := d.Probe(context.Background(), devicectl.Target{Config: map[string]any{
		"baseUrl": srv.URL, "token": "t", "entityId": "switch.x",
	}})
	require.NoError(t, err)
	assert.Equal(t, devicectl.StatusOn, res.Status)
	assert.True(t, res.Online)
}

// fakeHAWithState is a thinner stub than fakeHA that lets each test
// pick what the /api/states/* endpoint returns as the `state` string.
func fakeHAWithState(t *testing.T, state string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"state":      state,
			"attributes": map[string]any{},
		})
	}))
	t.Cleanup(srv.Close)
	return srv
}

// Regression: xiaomi_home's climate entity (and any other HA climate
// integration) surfaces "cool"/"heat"/"dry"/"fan_only"/"auto" as the
// state string when the AC is on. The HA state poller calls Probe on
// every device every minute and persists status into DB; if Probe
// returned StatusUnknown for those values the mobile would visually
// flip the AC toggle OFF a minute after the user turned it on.
func TestProbe_ClimateActiveStatesMapToStatusOn(t *testing.T) {
	for _, s := range []string{"cool", "heat", "dry", "fan_only", "auto", "heat_cool"} {
		t.Run(s, func(t *testing.T) {
			srv := fakeHAWithState(t, s)
			d := homeassistant.New(srv.Client(), nil)
			res, err := d.Probe(context.Background(), devicectl.Target{Config: map[string]any{
				"baseUrl": srv.URL, "token": "t", "entityId": "climate.ac",
			}})
			require.NoError(t, err)
			assert.Equal(t, devicectl.StatusOn, res.Status,
				"state %q must map to StatusOn so the mobile toggle stays green", s)
			assert.True(t, res.Online)
		})
	}
}

func TestProbe_OffStateMapsToStatusOff(t *testing.T) {
	srv := fakeHAWithState(t, "off")
	d := homeassistant.New(srv.Client(), nil)
	res, err := d.Probe(context.Background(), devicectl.Target{Config: map[string]any{
		"baseUrl": srv.URL, "token": "t", "entityId": "climate.ac",
	}})
	require.NoError(t, err)
	assert.Equal(t, devicectl.StatusOff, res.Status)
}
