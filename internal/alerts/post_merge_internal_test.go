//go:build testing

package alerts

import (
	"encoding/json"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/henrygd/beszel/internal/entities/container"
	"github.com/henrygd/beszel/internal/entities/system"
	"github.com/henrygd/beszel/internal/entities/systemd"

	_ "github.com/henrygd/beszel/internal/migrations"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	pbtests "ganigeorgiev.com/pocketbase/pocketbase/tests"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// postMergeHub is a bare test app with a collector gate toggle. In-package tests
// cannot use internal/tests because it imports the hub, which imports alerts.
type postMergeHub struct {
	core.App
	collectorEnabled atomic.Bool
}

func (h *postMergeHub) MakeLink(parts ...string) string {
	return "/" + strings.Join(parts, "/")
}

func (h *postMergeHub) AgentConfigEnabled(string, string) bool {
	return h.collectorEnabled.Load()
}

func newPostMergeManager(t *testing.T) (*AlertManager, *postMergeHub, *core.Record, string) {
	t.Helper()
	app, err := pbtests.NewTestApp(t.TempDir())
	require.NoError(t, err)
	t.Cleanup(app.Cleanup)
	hub := &postMergeHub{App: app}
	hub.collectorEnabled.Store(true)
	am := NewAlertManager(hub)
	t.Cleanup(am.Stop)

	users, err := app.FindCachedCollectionByNameOrId("users")
	require.NoError(t, err)
	user := core.NewRecord(users)
	user.Set("email", "post-merge@example.com")
	user.Set("password", "post-merge-password")
	require.NoError(t, app.Save(user))

	systems, err := app.FindCachedCollectionByNameOrId("systems")
	require.NoError(t, err)
	sys := core.NewRecord(systems)
	sys.Set("name", "post-merge")
	sys.Set("host", "127.0.0.1")
	sys.Set("users", []string{user.Id})
	require.NoError(t, app.SaveNoValidate(sys))
	return am, hub, sys, user.Id
}

func (h *postMergeHub) createAlert(t *testing.T, systemID, userID string, fields map[string]any) *core.Record {
	t.Helper()
	collection, err := h.FindCachedCollectionByNameOrId("alerts")
	require.NoError(t, err)
	record := core.NewRecord(collection)
	record.Load(fields)
	record.Set("system", systemID)
	record.Set("user", userID)
	require.NoError(t, h.SaveNoValidate(record))
	return record
}

func pendingCount(pending *sync.Map) int {
	count := 0
	pending.Range(func(_, _ any) bool {
		count++
		return true
	})
	return count
}

func (h *postMergeHub) insertLegacyAlert(t *testing.T, id, systemID, userID string, fields map[string]any) {
	t.Helper()
	// A record saved before the validation existed, written past every hook.
	row := dbx.Params{"id": id, "system": systemID, "user": userID}
	for name, value := range fields {
		row[name] = value
	}
	_, err := h.DB().Insert("alerts", row).Execute()
	require.NoError(t, err)
}

func (h *postMergeHub) insertContainerSample(t *testing.T, systemID string, stats container.Stats) {
	t.Helper()
	encoded, err := json.Marshal([]container.Stats{stats})
	require.NoError(t, err)
	collection, err := h.FindCachedCollectionByNameOrId("container_stats")
	require.NoError(t, err)
	record := core.NewRecord(collection)
	record.Set("system", systemID)
	record.Set("type", "1m")
	record.Set("stats", string(encoded))
	require.NoError(t, h.SaveNoValidate(record))
}

func (h *postMergeHub) insertServiceStates(t *testing.T, systemID string, state systemd.ServiceState, names ...string) {
	t.Helper()
	// The latest-state query only reads rows sharing the newest updated timestamp.
	updated := time.Now().UTC().UnixMilli()
	for _, name := range names {
		_, err := h.DB().NewQuery(
			"INSERT INTO systemd_services (id, system, name, state, sub, cpu, cpuPeak, memory, memPeak, updated) " +
				"VALUES ({:id}, {:system}, {:name}, {:state}, 0, 0, 0, 0, 0, {:updated})",
		).Bind(dbx.Params{
			"id": systemID + "-" + name, "system": systemID, "name": name, "state": state, "updated": updated,
		}).Execute()
		require.NoError(t, err)
	}
}

func TestPostMergeAlertEnumValue(t *testing.T) {
	for name, max := range alertEnumMax {
		for value := 0; value <= int(max); value++ {
			got, err := alertEnumValue(name, float64(value))
			require.NoError(t, err, "%s=%d", name, value)
			assert.Equal(t, uint8(value), got, "%s=%d", name, value)
		}
		for _, value := range []float64{-1, float64(max) + 1, 256, 1.5, math.NaN(), math.Inf(1), math.Inf(-1)} {
			_, err := alertEnumValue(name, value)
			require.Error(t, err, "%s=%v", name, value)
			assert.Contains(t, err.Error(), "invalid "+name+" alert value")
		}
	}
	got, err := alertEnumValue("CPU", 80)
	require.NoError(t, err, "threshold alerts are not enums")
	assert.Zero(t, got)

	for value, expected := range map[float64]systemd.ServiceState{0: systemd.StatusActive, 1: systemd.StatusInactive, 2: systemd.StatusFailed} {
		state, err := expectedServiceState(value)
		require.NoError(t, err)
		assert.Equal(t, expected, state)
	}
	for _, value := range []float64{256, 1.5, 3} {
		_, err := expectedServiceState(value)
		assert.Error(t, err, "value %v", value)
	}
}

func TestPostMergeInvalidEnumAlertsAreSkipped(t *testing.T) {
	am, hub, sys, userID := newPostMergeManager(t)
	// 258 used to truncate to 2 (expected stopped) and alert on a running container.
	const dockerID = "legacydocker001"
	hub.insertLegacyAlert(t, dockerID, sys.Id, userID, map[string]any{"name": "DockerState", "value": 258, "min": 1, "target": "web"})
	hub.insertContainerSample(t, sys.Id, container.Stats{Name: "web", Status: "Up 2 hours"})
	// 1.5 used to read as 0 (expected missing) and start a countdown while nginx runs.
	hub.insertLegacyAlert(t, "legacyprocess1", sys.Id, userID, map[string]any{"name": "ProcessStatus", "value": 1.5, "min": 10, "target": "nginx"})
	// 256 used to truncate to 0 (expected active); the valid sibling must still count down.
	hub.insertLegacyAlert(t, "legacyservice1", sys.Id, userID, map[string]any{"name": "ServiceStatus", "value": 256, "min": 2, "target": "nginx"})
	valid := hub.createAlert(t, sys.Id, userID, map[string]any{"name": "ServiceStatus", "value": 0, "min": 2, "target": "sshd"})
	hub.insertServiceStates(t, sys.Id, systemd.StatusInactive, "nginx", "sshd")
	// Raw inserts bypass the create hook, so reload the cache to evaluate them.
	require.NoError(t, am.alertsCache.PopulateFromDB(true))
	require.Len(t, am.alertsCache.GetAlertsByName(sys.Id, "DockerState"), 1, "legacy docker alert must be evaluated")
	require.Len(t, am.alertsCache.GetAlertsByName(sys.Id, "ProcessStatus"), 1, "legacy process alert must be evaluated")
	require.Len(t, am.alertsCache.GetAlertsByName(sys.Id, "ServiceStatus"), 2, "legacy service alert must be evaluated")

	require.NoError(t, am.HandleDockerAlerts(sys))
	// A truncated DockerState used to fire through a goroutine; wait for it to land.
	time.Sleep(100 * time.Millisecond)
	require.NoError(t, am.HandleProcessAlerts(sys, &system.CombinedData{Processes: map[string]bool{"nginx": true}}))
	require.NoError(t, am.HandleServiceAlerts(sys, &system.CombinedData{}))

	record, err := hub.FindRecordById("alerts", dockerID)
	require.NoError(t, err)
	assert.Zero(t, record.GetInt("triggered"), "a truncated docker value must not alert")
	assert.Zero(t, pendingCount(&am.processPendingAlerts), "a truncated process value must not start a countdown")
	_, loaded := am.servicePendingAlerts.Load(valid.Id)
	assert.True(t, loaded, "the valid service alert must still count down")
	assert.Equal(t, 1, pendingCount(&am.servicePendingAlerts), "only the valid service alert counts down")
}

func TestPostMergeProcessNil(t *testing.T) {
	t.Run("missing snapshot keeps the countdown", func(t *testing.T) {
		am, hub, sys, userID := newPostMergeManager(t)
		alert := hub.createAlert(t, sys.Id, userID, map[string]any{
			"name": "ProcessStatus", "value": 1, "min": 10, "target": "nginx",
		})
		firstObserved := func() time.Time {
			value, loaded := am.processPendingAlerts.Load(alert.Id)
			require.True(t, loaded, "alert should be pending")
			return value.(*processAlertInfo).firstObserved
		}

		require.NoError(t, am.HandleProcessAlerts(sys, &system.CombinedData{Processes: map[string]bool{}}))
		started := firstObserved()

		require.NoError(t, am.HandleProcessAlerts(sys, &system.CombinedData{}))
		assert.Equal(t, started, firstObserved(), "a round without a process snapshot must not reset the countdown")
	})

	t.Run("empty snapshot clears the countdown", func(t *testing.T) {
		am, hub, sys, userID := newPostMergeManager(t)
		hub.createAlert(t, sys.Id, userID, map[string]any{
			"name": "ProcessStatus", "value": 0, "min": 10, "target": "nginx",
		})

		require.NoError(t, am.HandleProcessAlerts(sys, &system.CombinedData{Processes: map[string]bool{"nginx": true}}))
		require.Equal(t, 1, pendingCount(&am.processPendingAlerts), "a running process starts the countdown")

		require.NoError(t, am.HandleProcessAlerts(sys, &system.CombinedData{Processes: map[string]bool{}}))
		assert.Zero(t, pendingCount(&am.processPendingAlerts), "a snapshot confirming the process is gone clears the countdown")
	})
}

func TestPostMergePaused(t *testing.T) {
	// Older agents only send the status text. Docker reports a paused container
	// as "Up <duration> (Paused)", and it has no running stats.
	legacy := container.Stats{Status: "Up 2 hours (Paused)"}
	assert.Equal(t, "paused", canonicalContainerState(&legacy))
	assert.True(t, container.IsStoppedStatus(legacy.Status), "paused must agree with container.IsStoppedStatus")
	assert.Equal(t, uint8(2), containerDeviation(&legacy, ExpectRunning), "a paused container is not running")
	assert.Equal(t, uint8(0), containerDeviation(&legacy, ExpectStopped), "a paused container satisfies expected stopped")

	assert.Equal(t, "running", canonicalContainerState(&container.Stats{Status: "Up 2 hours"}))
	assert.Equal(t, "running", canonicalContainerState(&container.Stats{State: "running", Status: "Up 2 hours (Paused)"}),
		"State from a newer agent wins over the status text")
}

func TestPostMergePending(t *testing.T) {
	t.Run("Stop clears process pending", func(t *testing.T) {
		am, hub, sys, userID := newPostMergeManager(t)
		hub.createAlert(t, sys.Id, userID, map[string]any{
			"name": "ProcessStatus", "value": 1, "min": 10, "target": "nginx",
		})
		require.NoError(t, am.HandleProcessAlerts(sys, &system.CombinedData{Processes: map[string]bool{}}))
		require.Equal(t, 1, pendingCount(&am.processPendingAlerts))

		am.Stop()

		assert.Zero(t, pendingCount(&am.processPendingAlerts))
	})

	t.Run("deleting an alert clears its pending entries", func(t *testing.T) {
		am, hub, sys, userID := newPostMergeManager(t)
		alert := hub.createAlert(t, sys.Id, userID, map[string]any{
			"name": "ServiceStatus", "value": 2, "min": 5, "target": "nginx",
		})
		am.pendingAlerts.Store(alert.Id, &alertInfo{})
		am.servicePendingAlerts.Store(alert.Id, &serviceAlertInfo{})
		am.processPendingAlerts.Store(alert.Id, &processAlertInfo{})

		require.NoError(t, hub.Delete(alert))

		assert.Zero(t, pendingCount(&am.pendingAlerts))
		assert.Zero(t, pendingCount(&am.servicePendingAlerts))
		assert.Zero(t, pendingCount(&am.processPendingAlerts), "deleting the record must free its pending entries")
	})

	t.Run("disabled collector clears pending without resolving", func(t *testing.T) {
		am, hub, sys, userID := newPostMergeManager(t)
		process := hub.createAlert(t, sys.Id, userID, map[string]any{
			"name": "ProcessStatus", "value": 1, "min": 10, "target": "nginx", "triggered": 1,
		})
		health := hub.createAlert(t, sys.Id, userID, map[string]any{
			"name": "ContainerHealth", "min": 5, "triggered": 1, "pending_since": time.Now().Add(-time.Minute),
		})
		require.NoError(t, am.HandleProcessAlerts(sys, &system.CombinedData{Processes: map[string]bool{}}))
		require.Equal(t, 1, pendingCount(&am.processPendingAlerts))

		hub.collectorEnabled.Store(false)
		require.NoError(t, am.HandleProcessAlerts(sys, &system.CombinedData{Processes: map[string]bool{}}))
		require.NoError(t, am.HandleContainerAlerts(sys, &system.CombinedData{
			Containers: []*container.Stats{{Name: "db", Health: container.DockerHealthUnhealthy}},
		}, nil))

		assert.Zero(t, pendingCount(&am.processPendingAlerts), "a disabled or unavailable collector must cancel pending durations")
		for _, id := range []string{process.Id, health.Id} {
			record, err := hub.FindRecordById("alerts", id)
			require.NoError(t, err)
			assert.Equal(t, 1, record.GetInt("triggered"), "clearing pending is not a recovery")
		}
		record, err := hub.FindRecordById("alerts", health.Id)
		require.NoError(t, err)
		assert.True(t, record.GetDateTime("pending_since").Time().IsZero(), "container health pending duration must be dropped")
	})
}
