package sensor_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"smartclass/internal/classroom"
	"smartclass/internal/classroom/classroomtest"
	"smartclass/internal/device"
	"smartclass/internal/device/devicetest"
	"smartclass/internal/devicectl"
	"smartclass/internal/devicectl/drivers/stub"
	"smartclass/internal/realtime"
	"smartclass/internal/sensor"
	"smartclass/internal/sensor/sensortest"
	"smartclass/internal/user"
)

// Builds a full sensor pipeline + stub device driver and returns the
// pieces a poller test needs. Stub is registered under both its own name
// and a separate name so the poller (which looks up by configurable
// `driverName`) can find a driver matching the device row's Driver field.
type pollerFixture struct {
	ctx       context.Context
	classID   uuid.UUID
	owner     classroom.Principal
	devRepo   *devicetest.MemRepo
	devSvc    *device.Service
	sensorSvc *sensor.Service
	sensorRpo *sensortest.MemRepo
	stub      *stub.Driver
}

func newPollerFixture(t *testing.T) *pollerFixture {
	t.Helper()
	ctx := context.Background()

	clsRepo := classroomtest.NewMemRepo()
	clsSvc := classroom.NewService(clsRepo)
	ownerID := uuid.New()
	owner := classroom.Principal{UserID: ownerID, Role: user.RoleTeacher}
	cls, err := clsSvc.Create(ctx, classroom.CreateInput{Name: "C", CreatedBy: ownerID})
	require.NoError(t, err)

	devRepo := devicetest.NewMemRepo()
	factory := devicectl.NewFactory()
	stubDrv := stub.New()
	factory.Register(stubDrv)
	devSvc := device.NewService(devRepo, clsSvc, factory, realtime.Noop{})

	sensorRpo := sensortest.NewMemRepo()
	sensorSvc := sensor.NewService(sensorRpo, clsSvc, devSvc, realtime.Noop{})

	return &pollerFixture{
		ctx: ctx, classID: cls.ID, owner: owner,
		devRepo: devRepo, devSvc: devSvc,
		sensorSvc: sensorSvc, sensorRpo: sensorRpo, stub: stubDrv,
	}
}

// createDev is a small helper so each test reads more like prose.
func (f *pollerFixture) createDev(t *testing.T, name, typ string) *device.Device {
	t.Helper()
	d, err := f.devSvc.Create(f.ctx, f.owner, device.CreateInput{
		ClassroomID: f.classID, Name: name, Type: typ,
		Brand: "test", Driver: stub.Name,
	})
	require.NoError(t, err)
	// Stitch the device into the sensor repo's per-device classroom map so
	// Ingest's authorization (devices.Get → classroom.Authorize) passes when
	// the poller hits a system principal. Mirrors what the real Postgres
	// repo does implicitly through a JOIN.
	f.sensorRpo.SetDeviceClassroom(d.ID, f.classID)
	return d
}

// One full poller tick: stub driver returns a Probe with `current_temperature`
// and `current_humidity` in Raw; for a climate device the poller should
// (a) update device.Status from the Probe result and (b) ingest two sensor
// readings (temperature + humidity).
func TestHADeviceStatePoller_Tick_IngestsClimateAttributes(t *testing.T) {
	f := newPollerFixture(t)
	climateDev := f.createDev(t, "AC", "climate")

	f.stub.SetResult(devicectl.Result{
		Status: devicectl.StatusOn,
		Online: true,
		Raw: map[string]any{
			"current_temperature": 22.5,
			"current_humidity":    44.0,
		},
		LastSeen: time.Now().UTC(),
	})

	poller := sensor.NewHADeviceStatePoller(
		f.devRepo, f.devSvc, f.sensorSvc, time.Second, nil,
	).WithDriverName(stub.Name)
	poller.Tick(f.ctx, classroom.Principal{
		UserID: uuid.Nil,
		Role:   user.RoleAdmin,
	})

	// Status synced from Probe.
	got, err := f.devRepo.GetByID(f.ctx, climateDev.ID)
	require.NoError(t, err)
	assert.Equal(t, string(devicectl.StatusOn), got.Status)
	assert.True(t, got.Online)

	// Temperature + humidity readings landed in the sensor pipeline.
	readings, err := f.sensorSvc.LatestForClassroom(f.ctx, f.owner, f.classID)
	require.NoError(t, err)
	metrics := map[sensor.Metric]float64{}
	for _, r := range readings {
		metrics[r.Metric] = r.Value
	}
	assert.InDelta(t, 22.5, metrics[sensor.MetricTemperature], 0.01)
	assert.InDelta(t, 44.0, metrics[sensor.MetricHumidity], 0.01)
}

// A non-env-bearing device (light/switch/fan) still gets its status synced
// via ProbeAndSync, but no temperature/humidity readings are ingested even
// if the Raw payload happens to include those keys. Keeps the sensor table
// from filling up with bogus readings against the wrong device.
func TestHADeviceStatePoller_Tick_SkipsEnvIngestForNonEnvDevices(t *testing.T) {
	f := newPollerFixture(t)
	lightDev := f.createDev(t, "Lamp", "light")

	f.stub.SetResult(devicectl.Result{
		Status: devicectl.StatusOn,
		Online: true,
		Raw: map[string]any{
			// Even if the bulb advertises temp/humidity (some Xiaomi
			// gimmicks do), the poller must ignore those for non-env types.
			"current_temperature": 99,
			"current_humidity":    99,
		},
		LastSeen: time.Now().UTC(),
	})

	poller := sensor.NewHADeviceStatePoller(
		f.devRepo, f.devSvc, f.sensorSvc, time.Second, nil,
	).WithDriverName(stub.Name)
	poller.Tick(f.ctx, classroom.Principal{
		UserID: uuid.Nil,
		Role:   user.RoleAdmin,
	})

	got, err := f.devRepo.GetByID(f.ctx, lightDev.ID)
	require.NoError(t, err)
	// Status was synced from Probe — that path runs for every device.
	assert.Equal(t, string(devicectl.StatusOn), got.Status)

	// But no sensor readings landed.
	readings, err := f.sensorSvc.LatestForClassroom(f.ctx, f.owner, f.classID)
	require.NoError(t, err)
	assert.Empty(t, readings)
}

// When Probe errors (HA unreachable, device offline in Mi Cloud, etc.),
// the poller swallows the error per-device and moves on — a single
// offline device must not abort the rest of the tick.
func TestHADeviceStatePoller_Tick_ProbeErrorSwallowedPerDevice(t *testing.T) {
	f := newPollerFixture(t)
	f.createDev(t, "AC", "climate")

	f.stub.SetError(devicectl.ErrUnavailable)
	defer f.stub.SetError(nil)

	poller := sensor.NewHADeviceStatePoller(
		f.devRepo, f.devSvc, f.sensorSvc, time.Second, nil,
	).WithDriverName(stub.Name)
	// Should not panic and should not leak the error upward.
	poller.Tick(f.ctx, classroom.Principal{
		UserID: uuid.Nil,
		Role:   user.RoleAdmin,
	})

	// No readings ingested when probe failed.
	readings, err := f.sensorSvc.LatestForClassroom(f.ctx, f.owner, f.classID)
	require.NoError(t, err)
	assert.Empty(t, readings)
}
