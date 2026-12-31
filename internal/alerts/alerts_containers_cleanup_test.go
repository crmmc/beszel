//go:build testing

package alerts_test

import (
	"testing"
	"time"

	"github.com/henrygd/beszel/internal/alerts"
	"github.com/henrygd/beszel/internal/entities/container"
	beszelTests "github.com/henrygd/beszel/internal/tests"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func seedKnownContainer(t *testing.T, am *alerts.AlertManager, systemID string, firstSeen time.Time) {
	t.Helper()
	_, gen := am.SnapshotKnownContainersForTest(systemID)
	am.MergeKnownContainersForTest(systemID, gen, map[string]time.Time{"db": firstSeen})
	known, _ := am.SnapshotKnownContainersForTest(systemID)
	require.NotEmpty(t, known)
}

func TestLedgerCleanupOnDeletedLastAlert(t *testing.T) {
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()

	systems, err := beszelTests.CreateSystems(hub, 1, user.Id, "paused")
	require.NoError(t, err)
	systemRecord := systems[0]

	alert, err := beszelTests.CreateRecord(hub, "alerts", map[string]any{
		"name": "DockerState", "system": systemRecord.Id, "user": user.Id,
		"value": 0, "min": 1, "target": "",
	})
	require.NoError(t, err)

	am := hub.GetAlertManager()
	seedKnownContainer(t, am, systemRecord.Id, time.Now().Add(-10*time.Minute))

	require.NoError(t, hub.Delete(alert))

	known, _ := am.SnapshotKnownContainersForTest(systemRecord.Id)
	assert.Empty(t, known, "deleting the last empty-target DockerState alert should clear the known-container ledger")
}

func TestLedgerCleanupOnDeletedSystem(t *testing.T) {
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()

	systems, err := beszelTests.CreateSystems(hub, 1, user.Id, "paused")
	require.NoError(t, err)
	systemRecord := systems[0]

	am := hub.GetAlertManager()
	seedKnownContainer(t, am, systemRecord.Id, time.Now().Add(-10*time.Minute))

	require.NoError(t, hub.Delete(systemRecord))

	known, _ := am.SnapshotKnownContainersForTest(systemRecord.Id)
	assert.Empty(t, known, "deleting a system should clear its known-container ledger")
}

func TestLedgerCleanupKeepsStateWhileAnotherEmptyTargetAlertRemains(t *testing.T) {
	hub, userA := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()

	userB, err := beszelTests.CreateUser(hub, "other@example.com", "password")
	require.NoError(t, err)

	systems, err := beszelTests.CreateSystems(hub, 1, userA.Id, "paused")
	require.NoError(t, err)
	systemRecord := systems[0]
	systemRecord.Set("users", []string{userA.Id, userB.Id})
	require.NoError(t, hub.SaveNoValidate(systemRecord))

	alertA, err := beszelTests.CreateRecord(hub, "alerts", map[string]any{
		"name": "DockerState", "system": systemRecord.Id, "user": userA.Id,
		"value": 0, "min": 1, "target": "",
	})
	require.NoError(t, err)
	alertB, err := beszelTests.CreateRecord(hub, "alerts", map[string]any{
		"name": "DockerState", "system": systemRecord.Id, "user": userB.Id,
		"value": 0, "min": 1, "target": "",
	})
	require.NoError(t, err)

	am := hub.GetAlertManager()
	seedKnownContainer(t, am, systemRecord.Id, time.Now().Add(-10*time.Minute))

	require.NoError(t, hub.Delete(alertA))
	known, _ := am.SnapshotKnownContainersForTest(systemRecord.Id)
	assert.NotEmpty(t, known, "deleting one of two empty-target DockerState alerts must keep the ledger")

	require.NoError(t, hub.Delete(alertB))
	known, _ = am.SnapshotKnownContainersForTest(systemRecord.Id)
	assert.Empty(t, known, "deleting the last empty-target DockerState alert should clear the ledger")
}

func TestLedgerCleanupNewAlertIgnoresOldNames(t *testing.T) {
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()

	systems, err := beszelTests.CreateSystems(hub, 1, user.Id, "up")
	require.NoError(t, err)
	systemRecord := systems[0]

	oldAlert, err := beszelTests.CreateRecord(hub, "alerts", map[string]any{
		"name": "DockerState", "system": systemRecord.Id, "user": user.Id,
		"value": 0, "min": 1, "target": "",
	})
	require.NoError(t, err)

	am := hub.GetAlertManager()
	seedKnownContainer(t, am, systemRecord.Id, time.Now().Add(-10*time.Minute))

	require.NoError(t, hub.Delete(oldAlert))

	newAlert, err := beszelTests.CreateRecord(hub, "alerts", map[string]any{
		"name": "DockerState", "system": systemRecord.Id, "user": user.Id,
		"value": 0, "min": 1, "target": "",
	})
	require.NoError(t, err)

	insertContainerStats(t, hub, systemRecord.Id, []container.Stats{runningContainer("web")}, -30*time.Second)
	setSystemUpdated(t, hub, systemRecord, time.Now())

	require.NoError(t, am.HandleDockerAlerts(systemRecord))
	time.Sleep(alertUpdateDelay)

	assert.Equal(t, 0, hub.TestMailer.TotalSend(), "stale known containers from before alert deletion must be ignored")
	assert.Equal(t, 0, findAlert(t, hub, newAlert.Id).GetInt("triggered"))
}
