//go:build testing

package systems

import (
	"errors"
	"testing"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	pbtests "ganigeorgiev.com/pocketbase/pocketbase/tests"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// CancelPendingServiceProcessAlerts completes hubLike for the shared stub. The
// pause and down branches of onRecordAfterUpdateSuccess call it through the
// real hub, which embeds the alert manager.
func (stubHub) CancelPendingServiceProcessAlerts(systemID string) {}

// pendingCancelRecorder records which pending cleanup entry points a system
// lifecycle transition invoked.
type pendingCancelRecorder struct {
	stubHub
	calls []string
}

func (h *pendingCancelRecorder) CancelPendingStatusAlerts(systemID string) {
	h.calls = append(h.calls, "status:"+systemID)
}

func (h *pendingCancelRecorder) CancelPendingContainerAlerts(systemID string) {
	h.calls = append(h.calls, "container:"+systemID)
}

func (h *pendingCancelRecorder) CancelPendingServiceProcessAlerts(systemID string) {
	h.calls = append(h.calls, "serviceProcess:"+systemID)
}

func newPendingLifecycleManager(t *testing.T) (*SystemManager, *pendingCancelRecorder, *core.Record, core.App) {
	t.Helper()
	testApp, err := pbtests.NewTestApp(t.TempDir())
	require.NoError(t, err)
	t.Cleanup(testApp.Cleanup)

	col, err := testApp.FindCachedCollectionByNameOrId("systems")
	require.NoError(t, err)
	record := core.NewRecord(col)
	record.Set("name", "lifecycle")
	record.Set("host", "127.0.0.1")
	record.Set("port", "45876")
	require.NoError(t, testApp.SaveNoValidate(record))

	recorder := &pendingCancelRecorder{stubHub: stubHub{testApp}}
	sm := NewSystemManager(recorder)
	t.Cleanup(sm.cancel)
	// Keep the system in the store so the lifecycle branches take the managed path
	// instead of starting a new updater.
	sm.systems.Set(record.Id, &System{Id: record.Id, manager: sm})
	return sm, recorder, record, testApp
}

func TestPostMergePendingLifecycleCancelsServiceProcess(t *testing.T) {
	sm, recorder, record, testApp := newPendingLifecycleManager(t)

	record.Set("status", paused)
	require.NoError(t, sm.onRecordAfterUpdateSuccess(&core.RecordEvent{App: testApp, Record: record}))
	assert.ElementsMatch(t, []string{
		"status:" + record.Id,
		"container:" + record.Id,
		"serviceProcess:" + record.Id,
	}, recorder.calls, "pausing must cancel every in-memory pending duration")

	recorder.calls = nil
	record.Set("status", down)
	require.NoError(t, sm.onRecordAfterUpdateSuccess(&core.RecordEvent{App: testApp, Record: record}))
	assert.ElementsMatch(t, []string{
		"container:" + record.Id,
		"serviceProcess:" + record.Id,
	}, recorder.calls, "going down must cancel service/process pending but keep the status countdown")
}

func TestPostMergeDeactivateAlertsSkipsInvalidRecord(t *testing.T) {
	_, _, record, testApp := newPendingLifecycleManager(t)

	alertsCol, err := testApp.FindCachedCollectionByNameOrId("alerts")
	require.NoError(t, err)
	newAlert := func(target string, value float64) *core.Record {
		alert := core.NewRecord(alertsCol)
		alert.Set("name", "ServiceStatus")
		alert.Set("system", record.Id)
		alert.Set("target", target)
		alert.Set("value", value)
		alert.Set("triggered", 1)
		require.NoError(t, testApp.SaveNoValidate(alert))
		return alert
	}
	invalid := newAlert("nginx", 256)
	valid := newAlert("sshd", 2)

	// The alerts package rejects invalid enum values on every save; stand in for
	// that hook since this package cannot import it.
	testApp.OnRecordUpdate("alerts").BindFunc(func(e *core.RecordEvent) error {
		if e.Record.Id == invalid.Id {
			return errors.New("invalid ServiceStatus alert value: 256")
		}
		return e.Next()
	})

	assert.NoError(t, deactivateAlerts(testApp, record.Id, false))
	reloaded, err := testApp.FindRecordById("alerts", valid.Id)
	require.NoError(t, err)
	assert.Zero(t, reloaded.GetInt("triggered"), "one rejected record must not stop the other alerts from being deactivated")
}
