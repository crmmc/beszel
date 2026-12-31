//go:build testing

package alerts_test

import (
	"strings"
	"testing"
	"time"

	"github.com/henrygd/beszel/internal/alerts"
	"github.com/henrygd/beszel/internal/entities/container"
	beszelTests "github.com/henrygd/beszel/internal/tests"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const alertUpdateDelay = 20 * time.Millisecond

func findAlert(t *testing.T, hub *beszelTests.TestHub, id string) *core.Record {
	t.Helper()
	alert, err := hub.FindFirstRecordByFilter("alerts", "id={:id}", dbx.Params{"id": id})
	require.NoError(t, err)
	return alert
}

func setSystemUpdated(t *testing.T, hub *beszelTests.TestHub, systemRecord *core.Record, updated time.Time) {
	t.Helper()
	systemRecord.SetRaw("updated", updated.UTC().Format(types.DefaultDateLayout))
	require.NoError(t, hub.SaveNoValidate(systemRecord))
}

func TestDockerStateExpectHealthyRestartingIsMinor(t *testing.T) {
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()

	systems, err := beszelTests.CreateSystems(hub, 1, user.Id, "up")
	require.NoError(t, err)
	systemRecord := systems[0]

	alert, err := beszelTests.CreateRecord(hub, "alerts", map[string]any{
		"name": "DockerState", "system": systemRecord.Id, "user": user.Id,
		"value": 1, "min": 1, "target": "web",
	})
	require.NoError(t, err)

	containers := []container.Stats{
		{Name: "web", State: "restarting", Status: "Restarting (1) 5 seconds ago", Health: container.DockerHealthStarting},
	}
	insertContainerStats(t, hub, systemRecord.Id, containers, -30*time.Second)
	setSystemUpdated(t, hub, systemRecord, time.Now())

	am := hub.GetAlertManager()
	require.NoError(t, am.HandleDockerAlerts(systemRecord))
	time.Sleep(alertUpdateDelay)

	alert = findAlert(t, hub, alert.Id)
	assert.Equal(t, 1, alert.GetInt("triggered"), "restarting should be a minor deviation for DockerState(ExpectHealthy)")
}

func TestDockerUnhealthyRequiresHealthcheckFailure(t *testing.T) {
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()

	systems, err := beszelTests.CreateSystems(hub, 1, user.Id, "up")
	require.NoError(t, err)
	systemRecord := systems[0]

	alert, err := beszelTests.CreateRecord(hub, "alerts", map[string]any{
		"name": "DockerState", "system": systemRecord.Id, "user": user.Id,
		"value": 3, "min": 1, "target": "web",
	})
	require.NoError(t, err)

	containers := []container.Stats{
		{Name: "web", State: "running", Status: "Up 2 hours", Health: container.DockerHealthNone},
	}
	insertContainerStats(t, hub, systemRecord.Id, containers, -30*time.Second)
	setSystemUpdated(t, hub, systemRecord, time.Now())

	am := hub.GetAlertManager()
	require.NoError(t, am.HandleDockerAlerts(systemRecord))
	time.Sleep(alertUpdateDelay)

	alert = findAlert(t, hub, alert.Id)
	assert.Greater(t, alert.GetInt("triggered"), 0, "HealthNone should not satisfy DockerState(ExpectUnhealthy)")

	containers[0].Health = container.DockerHealthUnhealthy
	futureTime := time.Now().UTC().Add(90 * time.Second)
	insertContainerStats(t, hub, systemRecord.Id, containers, 80*time.Second)
	setSystemUpdated(t, hub, systemRecord, futureTime)
	require.NoError(t, am.HandleDockerAlerts(systemRecord))
	time.Sleep(alertUpdateDelay)

	alert = findAlert(t, hub, alert.Id)
	assert.Equal(t, 0, alert.GetInt("triggered"), "explicit unhealthy healthcheck should recover ExpectUnhealthy")
}

func TestDockerStateAllTargetsRequiresDurationPerContainer(t *testing.T) {
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()

	systems, err := beszelTests.CreateSystems(hub, 1, user.Id, "up")
	require.NoError(t, err)
	systemRecord := systems[0]

	alert, err := beszelTests.CreateRecord(hub, "alerts", map[string]any{
		"name": "DockerState", "system": systemRecord.Id, "user": user.Id,
		"value": 0, "min": 10, "target": "",
	})
	require.NoError(t, err)

	containers := []container.Stats{
		{Name: "api", State: "exited", Status: "Exited (0) 5 minutes ago"}, {Name: "db", State: "exited", Status: "Exited (0) 5 minutes ago"},
		{Name: "web", State: "exited", Status: "Exited (0) 5 minutes ago"}, {Name: "cache", State: "exited", Status: "Exited (0) 5 minutes ago"},
		{Name: "worker", State: "exited", Status: "Exited (0) 5 minutes ago"}, {Name: "queue", State: "exited", Status: "Exited (0) 5 minutes ago"},
		{Name: "cron", State: "exited", Status: "Exited (0) 5 minutes ago"}, {Name: "mail", State: "exited", Status: "Exited (0) 5 minutes ago"},
		{Name: "proxy", State: "exited", Status: "Exited (0) 5 minutes ago"}, {Name: "search", State: "exited", Status: "Exited (0) 5 minutes ago"},
	}
	insertContainerStats(t, hub, systemRecord.Id, containers, -30*time.Second)
	setSystemUpdated(t, hub, systemRecord, time.Now())

	am := hub.GetAlertManager()
	require.NoError(t, am.HandleDockerAlerts(systemRecord))
	time.Sleep(alertUpdateDelay)

	alert = findAlert(t, hub, alert.Id)
	assert.Equal(t, 0, alert.GetInt("triggered"), "one sample with many containers should not satisfy duration")
}

func TestDockerStateAllTargetsTriggersAfterPerContainerDuration(t *testing.T) {
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()

	systems, err := beszelTests.CreateSystems(hub, 1, user.Id, "up")
	require.NoError(t, err)
	systemRecord := systems[0]

	alert, err := beszelTests.CreateRecord(hub, "alerts", map[string]any{
		"name": "DockerState", "system": systemRecord.Id, "user": user.Id,
		"value": 0, "min": 3, "target": "",
	})
	require.NoError(t, err)

	containers := []container.Stats{{Name: "web", State: "exited", Status: "Exited (0) 5 minutes ago"}}
	insertContainerStats(t, hub, systemRecord.Id, containers, -150*time.Second)
	insertContainerStats(t, hub, systemRecord.Id, containers, -90*time.Second)
	insertContainerStats(t, hub, systemRecord.Id, containers, -30*time.Second)
	setSystemUpdated(t, hub, systemRecord, time.Now())

	am := hub.GetAlertManager()
	require.NoError(t, am.HandleDockerAlerts(systemRecord))
	time.Sleep(alertUpdateDelay)

	alert = findAlert(t, hub, alert.Id)
	assert.Greater(t, alert.GetInt("triggered"), 0, "same container deviation across samples should satisfy duration")
}

func TestDockerStateLegacyTargetRecordDoesNotRecover(t *testing.T) {
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()

	systems, err := beszelTests.CreateSystems(hub, 1, user.Id, "up")
	require.NoError(t, err)
	systemRecord := systems[0]

	alert, err := beszelTests.CreateRecord(hub, "alerts", map[string]any{
		"name": "DockerState", "system": systemRecord.Id, "user": user.Id,
		"value": 0, "min": 1, "target": "web", "triggered": 2,
	})
	require.NoError(t, err)

	containers := []container.Stats{{Name: "web"}}
	insertContainerStats(t, hub, systemRecord.Id, containers, -30*time.Second)
	setSystemUpdated(t, hub, systemRecord, time.Now())

	am := hub.GetAlertManager()
	require.NoError(t, am.HandleDockerAlerts(systemRecord))
	time.Sleep(alertUpdateDelay)

	alert = findAlert(t, hub, alert.Id)
	assert.Equal(t, 2, alert.GetInt("triggered"), "legacy records without state/status should not recover active DockerState alerts")
}

func TestDockerMetricMissingTargetRecovers(t *testing.T) {
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()

	systems, err := beszelTests.CreateSystems(hub, 1, user.Id, "up")
	require.NoError(t, err)
	systemRecord := systems[0]

	alert, err := beszelTests.CreateRecord(hub, "alerts", map[string]any{
		"name": "DockerCPU", "system": systemRecord.Id, "user": user.Id,
		"value": 50, "min": 1, "target": "web", "triggered": 1,
	})
	require.NoError(t, err)

	containers := []container.Stats{{Name: "db", Cpu: 95, State: "running", Status: "Up 2 hours"}}
	insertContainerStats(t, hub, systemRecord.Id, containers, -30*time.Second)
	setSystemUpdated(t, hub, systemRecord, time.Now())

	am := hub.GetAlertManager()
	require.NoError(t, am.HandleDockerAlerts(systemRecord))
	time.Sleep(alertUpdateDelay)

	alert = findAlert(t, hub, alert.Id)
	assert.Equal(t, 0, alert.GetInt("triggered"), "missing metric target should recover a previously triggered alert")
}

func TestDockerStateMissingTargetEmptySampleTriggers(t *testing.T) {
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()

	systems, err := beszelTests.CreateSystems(hub, 1, user.Id, "up")
	require.NoError(t, err)
	systemRecord := systems[0]

	alert, err := beszelTests.CreateRecord(hub, "alerts", map[string]any{
		"name": "DockerState", "system": systemRecord.Id, "user": user.Id,
		"value": 0, "min": 1, "target": "web",
	})
	require.NoError(t, err)

	insertContainerStats(t, hub, systemRecord.Id, []container.Stats{}, -30*time.Second)
	setSystemUpdated(t, hub, systemRecord, time.Now())

	am := hub.GetAlertManager()
	require.NoError(t, am.HandleDockerAlerts(systemRecord))
	time.Sleep(alertUpdateDelay)

	alert = findAlert(t, hub, alert.Id)
	assert.Equal(t, 2, alert.GetInt("triggered"), "empty sample should count as missing target for DockerState")
}

func TestDockerMetricMissingTargetEmptySampleRecovers(t *testing.T) {
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()

	systems, err := beszelTests.CreateSystems(hub, 1, user.Id, "up")
	require.NoError(t, err)
	systemRecord := systems[0]

	alert, err := beszelTests.CreateRecord(hub, "alerts", map[string]any{
		"name": "DockerMemory", "system": systemRecord.Id, "user": user.Id,
		"value": 512, "min": 1, "target": "web", "triggered": 1,
	})
	require.NoError(t, err)

	insertContainerStats(t, hub, systemRecord.Id, []container.Stats{}, -30*time.Second)
	setSystemUpdated(t, hub, systemRecord, time.Now())

	am := hub.GetAlertManager()
	require.NoError(t, am.HandleDockerAlerts(systemRecord))
	time.Sleep(alertUpdateDelay)

	alert = findAlert(t, hub, alert.Id)
	assert.Equal(t, 0, alert.GetInt("triggered"), "empty sample should recover metric target alerts")
}

func TestDockerMetricAllRuleNoEligibleContainersRecovers(t *testing.T) {
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()

	systems, err := beszelTests.CreateSystems(hub, 1, user.Id, "up")
	require.NoError(t, err)
	systemRecord := systems[0]

	alert, err := beszelTests.CreateRecord(hub, "alerts", map[string]any{
		"name": "DockerCPU", "system": systemRecord.Id, "user": user.Id,
		"value": 50, "min": 1, "target": "", "triggered": 1,
	})
	require.NoError(t, err)
	_, err = beszelTests.CreateRecord(hub, "alerts", map[string]any{
		"name": "DockerCPU", "system": systemRecord.Id, "user": user.Id,
		"value": 99, "min": 1, "target": "db",
	})
	require.NoError(t, err)

	containers := []container.Stats{{Name: "db", Cpu: 10, State: "running", Status: "Up 2 hours"}}
	insertContainerStats(t, hub, systemRecord.Id, containers, -30*time.Second)
	setSystemUpdated(t, hub, systemRecord, time.Now())

	am := hub.GetAlertManager()
	require.NoError(t, am.HandleDockerAlerts(systemRecord))
	time.Sleep(alertUpdateDelay)

	alert = findAlert(t, hub, alert.Id)
	assert.Equal(t, 0, alert.GetInt("triggered"), "all-container metric alert should recover when no containers are eligible")
}

func TestAlertManagerKnownContainerLedgerLifecycle(t *testing.T) {
	hub, _ := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()

	am := alerts.NewTestAlertManagerWithoutWorker(hub)
	systemID := "system-ledger"

	// Lazy init: unknown systems yield a non-nil empty snapshot and zero generation.
	snapshot, gen := am.SnapshotKnownContainersForTest(systemID)
	require.NotNil(t, snapshot)
	assert.Empty(t, snapshot)
	assert.Zero(t, gen)

	earlier := time.Now().Add(-10 * time.Minute).UTC()
	later := time.Now().Add(-5 * time.Minute).UTC()
	am.MergeKnownContainersForTest(systemID, gen, map[string]time.Time{"db": later})
	am.MergeKnownContainersForTest(systemID, gen, map[string]time.Time{"db": earlier, "web": later})

	// Snapshot copy isolation and min-merge of earlier timestamps.
	snapshot, gen = am.SnapshotKnownContainersForTest(systemID)
	require.NotNil(t, snapshot)
	assert.True(t, snapshot["db"].Equal(earlier), "merge should keep the earliest first-seen time")
	assert.True(t, snapshot["web"].Equal(later))
	snapshot["mutated"] = later
	snapshot["db"] = later
	check, _ := am.SnapshotKnownContainersForTest(systemID)
	assert.NotContains(t, check, "mutated")
	assert.True(t, check["db"].Equal(earlier), "snapshot mutation must not leak into the ledger")

	// Clear removes the entry and increments the generation.
	am.ClearKnownContainersForTest(systemID)
	snapshot, newGen := am.SnapshotKnownContainersForTest(systemID)
	require.NotNil(t, snapshot)
	assert.Empty(t, snapshot)
	assert.Equal(t, gen+1, newGen)

	// A stale-generation merge after a clear is discarded.
	am.MergeKnownContainersForTest(systemID, gen, map[string]time.Time{"ghost": earlier})
	snapshot, _ = am.SnapshotKnownContainersForTest(systemID)
	assert.Empty(t, snapshot, "stale generation merge must be discarded after clear")

	// Merging with the fresh generation works again.
	am.MergeKnownContainersForTest(systemID, newGen, map[string]time.Time{"fresh": later})
	snapshot, _ = am.SnapshotKnownContainersForTest(systemID)
	assert.Contains(t, snapshot, "fresh")
	assert.NotContains(t, snapshot, "ghost")

	// Stop clears all ledger state.
	am.Stop()
	stopped, stoppedGen := am.SnapshotKnownContainersForTest(systemID)
	require.NotNil(t, stopped)
	assert.Empty(t, stopped)
	assert.Zero(t, stoppedGen)
}

func runningContainer(name string) container.Stats {
	return container.Stats{Name: name, State: "running", Status: "Up 2 hours"}
}

func createAllTargetDockerStateAlert(t *testing.T, hub *beszelTests.TestHub, systemID, userID string, value, min, triggered int) *core.Record {
	t.Helper()
	alert, err := beszelTests.CreateRecord(hub, "alerts", map[string]any{
		"name": "DockerState", "system": systemID, "user": userID,
		"value": value, "min": min, "target": "", "triggered": triggered,
	})
	require.NoError(t, err)
	return alert
}

func createSpecificDockerStateAlert(t *testing.T, hub *beszelTests.TestHub, systemID, userID, target string, value, min, triggered int) *core.Record {
	t.Helper()
	alert, err := beszelTests.CreateRecord(hub, "alerts", map[string]any{
		"name": "DockerState", "system": systemID, "user": userID,
		"value": value, "min": min, "target": target, "triggered": triggered,
	})
	require.NoError(t, err)
	return alert
}

func countRecoveryNotifications(hub *beszelTests.TestHub) int {
	count := 0
	for _, message := range hub.TestMailer.Messages() {
		if strings.Contains(message.Subject, "recovered") {
			count++
		}
	}
	return count
}

func TestDockerStateAllTargetsTriggersWhenRunningContainerDisappears(t *testing.T) {
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()

	systems, err := beszelTests.CreateSystems(hub, 1, user.Id, "up")
	require.NoError(t, err)
	systemRecord := systems[0]
	alert := createAllTargetDockerStateAlert(t, hub, systemRecord.Id, user.Id, 0, 1, 0)

	insertContainerStats(t, hub, systemRecord.Id, []container.Stats{runningContainer("web"), runningContainer("db")}, -90*time.Second)
	insertContainerStats(t, hub, systemRecord.Id, []container.Stats{runningContainer("web")}, -30*time.Second)
	setSystemUpdated(t, hub, systemRecord, time.Now())

	require.NoError(t, hub.GetAlertManager().HandleDockerAlerts(systemRecord))
	time.Sleep(alertUpdateDelay)

	alert = findAlert(t, hub, alert.Id)
	assert.Equal(t, 2, alert.GetInt("triggered"), "missing db container should trigger level 2")
	assert.Equal(t, 1, hub.TestMailer.TotalSend(), "missing container should send one trigger notification")
}

func TestDockerStateAllTargetsRestartingThenMissingEscalates(t *testing.T) {
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()

	systems, err := beszelTests.CreateSystems(hub, 1, user.Id, "up")
	require.NoError(t, err)
	systemRecord := systems[0]
	alert := createAllTargetDockerStateAlert(t, hub, systemRecord.Id, user.Id, 0, 1, 0)

	now := time.Now()
	restartingDB := container.Stats{Name: "db", State: "restarting", Status: "Restarting (1) 5 seconds ago"}
	insertContainerStats(t, hub, systemRecord.Id, []container.Stats{runningContainer("web"), restartingDB}, -150*time.Second)
	setSystemUpdated(t, hub, systemRecord, now.Add(-120*time.Second))

	am := hub.GetAlertManager()
	require.NoError(t, am.HandleDockerAlerts(systemRecord))
	time.Sleep(alertUpdateDelay)

	alert = findAlert(t, hub, alert.Id)
	assert.Equal(t, 1, alert.GetInt("triggered"), "restarting db should be level 1")
	assert.Equal(t, 1, hub.TestMailer.TotalSend(), "restarting db should send one notification")

	insertContainerStats(t, hub, systemRecord.Id, []container.Stats{runningContainer("web")}, -30*time.Second)
	setSystemUpdated(t, hub, systemRecord, now)
	require.NoError(t, am.HandleDockerAlerts(systemRecord))
	time.Sleep(alertUpdateDelay)

	alert = findAlert(t, hub, alert.Id)
	assert.Equal(t, 2, alert.GetInt("triggered"), "missing db after restarting should escalate to level 2")
	assert.Equal(t, 2, hub.TestMailer.TotalSend(), "escalation should send one additional notification")
	assert.Zero(t, countRecoveryNotifications(hub), "missing container must not send a recovery notification")
}

func TestDockerStateAllTargetsDoesNotRecoverWhileContainerMissing(t *testing.T) {
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()

	systems, err := beszelTests.CreateSystems(hub, 1, user.Id, "up")
	require.NoError(t, err)
	systemRecord := systems[0]
	alert := createAllTargetDockerStateAlert(t, hub, systemRecord.Id, user.Id, 0, 1, 0)

	now := time.Now()
	insertContainerStats(t, hub, systemRecord.Id, []container.Stats{runningContainer("web"), runningContainer("db")}, -160*time.Second)
	setSystemUpdated(t, hub, systemRecord, now.Add(-120*time.Second))

	am := hub.GetAlertManager()
	require.NoError(t, am.HandleDockerAlerts(systemRecord))
	time.Sleep(alertUpdateDelay)
	assert.Equal(t, 0, findAlert(t, hub, alert.Id).GetInt("triggered"))
	assert.Equal(t, 0, hub.TestMailer.TotalSend())

	alertRecord := findAlert(t, hub, alert.Id)
	alertRecord.Set("triggered", 2)
	require.NoError(t, hub.Save(alertRecord))

	insertContainerStats(t, hub, systemRecord.Id, []container.Stats{runningContainer("web")}, -30*time.Second)
	setSystemUpdated(t, hub, systemRecord, now)
	require.NoError(t, am.HandleDockerAlerts(systemRecord))
	time.Sleep(alertUpdateDelay)

	assert.Equal(t, 2, findAlert(t, hub, alert.Id).GetInt("triggered"), "missing container should keep alert triggered")
	assert.Equal(t, 0, hub.TestMailer.TotalSend(), "missing container should not send escalation or recovery")
}

func TestDockerStateAllTargetsMissingExpectedUnhealthyDeviates(t *testing.T) {
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()

	systems, err := beszelTests.CreateSystems(hub, 1, user.Id, "up")
	require.NoError(t, err)
	systemRecord := systems[0]
	alert := createAllTargetDockerStateAlert(t, hub, systemRecord.Id, user.Id, 3, 1, 0)

	insertContainerStats(t, hub, systemRecord.Id, []container.Stats{runningContainer("web"), runningContainer("db")}, -90*time.Second)
	insertContainerStats(t, hub, systemRecord.Id, []container.Stats{}, -30*time.Second)
	setSystemUpdated(t, hub, systemRecord, time.Now())

	require.NoError(t, hub.GetAlertManager().HandleDockerAlerts(systemRecord))
	time.Sleep(alertUpdateDelay)

	alert = findAlert(t, hub, alert.Id)
	assert.Equal(t, 2, alert.GetInt("triggered"), "missing container should deviate for ExpectUnhealthy")
	assert.Equal(t, 1, hub.TestMailer.TotalSend())
}

func TestDockerStateAllTargetsOtherUserSpecificTargetNotExcluded(t *testing.T) {
	hub, userA := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()

	userB, err := beszelTests.CreateUser(hub, "other@example.com", "password")
	require.NoError(t, err)
	settingsRecord, err := beszelTests.CreateRecord(hub, "user_settings", map[string]any{
		"user":     userB.Id,
		"settings": `{"emails":[],"webhooks":[]}`,
	})
	require.NoError(t, err)
	settingsRecord.Set("settings", `{"emails":[],"webhooks":[]}`)
	require.NoError(t, hub.Save(settingsRecord))

	systems, err := beszelTests.CreateSystems(hub, 1, userA.Id, "up")
	require.NoError(t, err)
	systemRecord := systems[0]
	systemRecord.Set("users", []string{userA.Id, userB.Id})
	require.NoError(t, hub.SaveNoValidate(systemRecord))

	allAlert := createAllTargetDockerStateAlert(t, hub, systemRecord.Id, userA.Id, 0, 1, 0)
	specificAlert := createSpecificDockerStateAlert(t, hub, systemRecord.Id, userB.Id, "db", 2, 1, 0)

	insertContainerStats(t, hub, systemRecord.Id, []container.Stats{runningContainer("web"), runningContainer("db")}, -90*time.Second)
	insertContainerStats(t, hub, systemRecord.Id, []container.Stats{runningContainer("web")}, -30*time.Second)
	setSystemUpdated(t, hub, systemRecord, time.Now())

	require.NoError(t, hub.GetAlertManager().HandleDockerAlerts(systemRecord))
	time.Sleep(alertUpdateDelay)

	allAlert = findAlert(t, hub, allAlert.Id)
	assert.Equal(t, 2, allAlert.GetInt("triggered"), "other user's specific rule must not exclude the container")
	assert.Equal(t, 0, findAlert(t, hub, specificAlert.Id).GetInt("triggered"))
	assert.Equal(t, 1, hub.TestMailer.TotalSend())
}

func TestDockerStateAllTargetsLegacySampleMissingKnownContainerTriggers(t *testing.T) {
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()

	systems, err := beszelTests.CreateSystems(hub, 1, user.Id, "up")
	require.NoError(t, err)
	systemRecord := systems[0]
	alert := createAllTargetDockerStateAlert(t, hub, systemRecord.Id, user.Id, 0, 1, 0)

	insertContainerStats(t, hub, systemRecord.Id, []container.Stats{runningContainer("web"), runningContainer("db")}, -90*time.Second)
	insertContainerStats(t, hub, systemRecord.Id, []container.Stats{{Name: "web"}, {Name: "oldfmt"}}, -30*time.Second)
	setSystemUpdated(t, hub, systemRecord, time.Now())

	am := hub.GetAlertManager()
	require.NoError(t, am.HandleDockerAlerts(systemRecord))
	time.Sleep(alertUpdateDelay)

	alert = findAlert(t, hub, alert.Id)
	assert.Equal(t, 2, alert.GetInt("triggered"), "missing known container should trigger even in a legacy-only sample")
	assert.Equal(t, 1, hub.TestMailer.TotalSend())

	known, _ := am.SnapshotKnownContainersForTest(systemRecord.Id)
	assert.Contains(t, known, "web")
	assert.Contains(t, known, "db")
	assert.NotContains(t, known, "oldfmt", "legacy entries must not be learned as known containers")
}

func TestDockerStateAllTargetsEvaluationClearsLedgerWhenNoEmptyTargetAlert(t *testing.T) {
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()

	systems, err := beszelTests.CreateSystems(hub, 1, user.Id, "up")
	require.NoError(t, err)
	systemRecord := systems[0]

	_, err = beszelTests.CreateRecord(hub, "alerts", map[string]any{
		"name": "DockerCPU", "system": systemRecord.Id, "user": user.Id,
		"value": 50, "min": 1, "target": "",
	})
	require.NoError(t, err)

	am := hub.GetAlertManager()
	_, gen := am.SnapshotKnownContainersForTest(systemRecord.Id)
	am.MergeKnownContainersForTest(systemRecord.Id, gen, map[string]time.Time{
		"db": time.Now().Add(-10 * time.Minute),
	})
	known, _ := am.SnapshotKnownContainersForTest(systemRecord.Id)
	require.NotEmpty(t, known)

	insertContainerStats(t, hub, systemRecord.Id, []container.Stats{runningContainer("web")}, -30*time.Second)
	setSystemUpdated(t, hub, systemRecord, time.Now())
	require.NoError(t, am.HandleDockerAlerts(systemRecord))
	time.Sleep(alertUpdateDelay)

	known, _ = am.SnapshotKnownContainersForTest(systemRecord.Id)
	assert.Empty(t, known, "enabled evaluation without an empty-target DockerState alert should clear the ledger")
}

func TestDockerStateAllTargetsEvaluationClearsLedgerWithZeroDockerAlerts(t *testing.T) {
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()

	systems, err := beszelTests.CreateSystems(hub, 1, user.Id, "up")
	require.NoError(t, err)
	systemRecord := systems[0]

	am := hub.GetAlertManager()
	_, gen := am.SnapshotKnownContainersForTest(systemRecord.Id)
	am.MergeKnownContainersForTest(systemRecord.Id, gen, map[string]time.Time{
		"db": time.Now().Add(-10 * time.Minute),
	})
	known, _ := am.SnapshotKnownContainersForTest(systemRecord.Id)
	require.NotEmpty(t, known)

	setSystemUpdated(t, hub, systemRecord, time.Now())
	require.NoError(t, am.HandleDockerAlerts(systemRecord))
	time.Sleep(alertUpdateDelay)

	known, _ = am.SnapshotKnownContainersForTest(systemRecord.Id)
	assert.Empty(t, known, "enabled evaluation with zero Docker alerts should clear the ledger before returning")
}

func TestDockerStateAllTargetsRecoversWhenContainerReturns(t *testing.T) {
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()

	systems, err := beszelTests.CreateSystems(hub, 1, user.Id, "up")
	require.NoError(t, err)
	systemRecord := systems[0]
	alert := createAllTargetDockerStateAlert(t, hub, systemRecord.Id, user.Id, 0, 1, 2)

	insertContainerStats(t, hub, systemRecord.Id, []container.Stats{runningContainer("web"), runningContainer("db")}, -30*time.Second)
	setSystemUpdated(t, hub, systemRecord, time.Now())

	require.NoError(t, hub.GetAlertManager().HandleDockerAlerts(systemRecord))
	time.Sleep(alertUpdateDelay)

	alert = findAlert(t, hub, alert.Id)
	assert.Equal(t, 0, alert.GetInt("triggered"), "returning container should clear the alert")
	assert.Equal(t, 1, hub.TestMailer.TotalSend(), "recovery should send one notification")
}

func TestDockerStateAllTargetsNewContainerNotMarkedMissingBeforeCreation(t *testing.T) {
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()

	systems, err := beszelTests.CreateSystems(hub, 1, user.Id, "up")
	require.NoError(t, err)
	systemRecord := systems[0]
	alert := createAllTargetDockerStateAlert(t, hub, systemRecord.Id, user.Id, 0, 3, 0)

	insertContainerStats(t, hub, systemRecord.Id, []container.Stats{runningContainer("web")}, -150*time.Second)
	insertContainerStats(t, hub, systemRecord.Id, []container.Stats{runningContainer("web")}, -90*time.Second)
	insertContainerStats(t, hub, systemRecord.Id, []container.Stats{runningContainer("web"), runningContainer("new")}, -30*time.Second)
	setSystemUpdated(t, hub, systemRecord, time.Now())

	require.NoError(t, hub.GetAlertManager().HandleDockerAlerts(systemRecord))
	time.Sleep(alertUpdateDelay)

	alert = findAlert(t, hub, alert.Id)
	assert.Equal(t, 0, alert.GetInt("triggered"), "new container must not be treated as missing before creation")
	assert.Equal(t, 0, hub.TestMailer.TotalSend())
}

func TestDockerStateAllTargetsLegacySamplesDoNotTrigger(t *testing.T) {
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()

	systems, err := beszelTests.CreateSystems(hub, 1, user.Id, "up")
	require.NoError(t, err)
	systemRecord := systems[0]
	alert := createAllTargetDockerStateAlert(t, hub, systemRecord.Id, user.Id, 0, 1, 0)

	insertContainerStats(t, hub, systemRecord.Id, []container.Stats{runningContainer("web"), runningContainer("db")}, -90*time.Second)
	insertContainerStats(t, hub, systemRecord.Id, []container.Stats{{Name: "web"}, {Name: "db"}}, -30*time.Second)
	setSystemUpdated(t, hub, systemRecord, time.Now())

	require.NoError(t, hub.GetAlertManager().HandleDockerAlerts(systemRecord))
	time.Sleep(alertUpdateDelay)

	alert = findAlert(t, hub, alert.Id)
	assert.Equal(t, 0, alert.GetInt("triggered"), "legacy-only latest sample must not trigger for present containers")
	assert.Equal(t, 0, hub.TestMailer.TotalSend())
}

func TestDockerStateAllTargetsExcludesSameUserSpecificTarget(t *testing.T) {
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()

	systems, err := beszelTests.CreateSystems(hub, 1, user.Id, "up")
	require.NoError(t, err)
	systemRecord := systems[0]
	allAlert := createAllTargetDockerStateAlert(t, hub, systemRecord.Id, user.Id, 0, 1, 0)
	specificAlert := createSpecificDockerStateAlert(t, hub, systemRecord.Id, user.Id, "db", 2, 1, 0)

	insertContainerStats(t, hub, systemRecord.Id, []container.Stats{runningContainer("web"), runningContainer("db")}, -90*time.Second)
	insertContainerStats(t, hub, systemRecord.Id, []container.Stats{runningContainer("web")}, -30*time.Second)
	setSystemUpdated(t, hub, systemRecord, time.Now())

	am := hub.GetAlertManager()
	require.NoError(t, am.HandleDockerAlerts(systemRecord))
	time.Sleep(alertUpdateDelay)

	allAlert = findAlert(t, hub, allAlert.Id)
	assert.Equal(t, 0, allAlert.GetInt("triggered"), "same-user specific target must be excluded from the empty-target rule")
	assert.Equal(t, 0, findAlert(t, hub, specificAlert.Id).GetInt("triggered"))
	assert.Equal(t, 0, hub.TestMailer.TotalSend())

	known, _ := am.SnapshotKnownContainersForTest(systemRecord.Id)
	assert.NotContains(t, known, "db", "specific-target containers must not be learned by the empty-target rule")
}

func TestDockerStateAllTargetsMissingExpectedStoppedMatches(t *testing.T) {
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()

	systems, err := beszelTests.CreateSystems(hub, 1, user.Id, "up")
	require.NoError(t, err)
	systemRecord := systems[0]
	alert := createAllTargetDockerStateAlert(t, hub, systemRecord.Id, user.Id, 2, 1, 0)

	insertContainerStats(t, hub, systemRecord.Id, []container.Stats{runningContainer("web"), runningContainer("db")}, -90*time.Second)
	insertContainerStats(t, hub, systemRecord.Id, []container.Stats{}, -30*time.Second)
	setSystemUpdated(t, hub, systemRecord, time.Now())

	require.NoError(t, hub.GetAlertManager().HandleDockerAlerts(systemRecord))
	time.Sleep(alertUpdateDelay)

	alert = findAlert(t, hub, alert.Id)
	assert.Equal(t, 0, alert.GetInt("triggered"), "missing container should match ExpectStopped")
	assert.Equal(t, 0, hub.TestMailer.TotalSend())
}

func TestDockerStateAllTargetsNoSamplesPreservesTriggered(t *testing.T) {
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()

	systems, err := beszelTests.CreateSystems(hub, 1, user.Id, "up")
	require.NoError(t, err)
	systemRecord := systems[0]
	alert := createAllTargetDockerStateAlert(t, hub, systemRecord.Id, user.Id, 0, 1, 2)

	setSystemUpdated(t, hub, systemRecord, time.Now())
	require.NoError(t, hub.GetAlertManager().HandleDockerAlerts(systemRecord))
	time.Sleep(alertUpdateDelay)

	assert.Equal(t, 2, findAlert(t, hub, alert.Id).GetInt("triggered"), "no container data must preserve triggered state")
	assert.Equal(t, 0, hub.TestMailer.TotalSend())
}

func TestDockerStateQueryErrorPreservesTriggeredState(t *testing.T) {
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()

	systems, err := beszelTests.CreateSystems(hub, 1, user.Id, "up")
	require.NoError(t, err)
	systemRecord := systems[0]
	alert := createAllTargetDockerStateAlert(t, hub, systemRecord.Id, user.Id, 0, 1, 2)

	setSystemUpdated(t, hub, systemRecord, time.Now())
	_, err = hub.DB().NewQuery("ALTER TABLE container_stats RENAME TO container_stats_unavailable").Execute()
	require.NoError(t, err)

	err = hub.GetAlertManager().HandleDockerAlerts(systemRecord)
	require.Error(t, err, "container_stats query error should be returned")
	time.Sleep(alertUpdateDelay)

	assert.Equal(t, 2, findAlert(t, hub, alert.Id).GetInt("triggered"), "triggered state should be preserved on query error")
	assert.Equal(t, 0, hub.TestMailer.TotalSend())
}

func TestDockerStateGateDisabledPreservesLedger(t *testing.T) {
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()

	systems, err := beszelTests.CreateSystems(hub, 1, user.Id, "up")
	require.NoError(t, err)
	systemRecord := systems[0]

	_, err = beszelTests.CreateRecord(hub, "alerts", map[string]any{
		"name": "DockerCPU", "system": systemRecord.Id, "user": user.Id,
		"value": 50, "min": 1, "target": "",
	})
	require.NoError(t, err)

	manager := alerts.NewAlertManager(&gatedTestHub{TestHub: hub})
	_, gen := manager.SnapshotKnownContainersForTest(systemRecord.Id)
	manager.MergeKnownContainersForTest(systemRecord.Id, gen, map[string]time.Time{
		"db": time.Now().Add(-10 * time.Minute),
	})
	known, _ := manager.SnapshotKnownContainersForTest(systemRecord.Id)
	require.NotEmpty(t, known)

	require.NoError(t, manager.HandleDockerAlerts(systemRecord))
	time.Sleep(alertUpdateDelay)

	known, _ = manager.SnapshotKnownContainersForTest(systemRecord.Id)
	assert.NotEmpty(t, known, "disabled collector gate must not clear the ledger")
	assert.Equal(t, 0, hub.TestMailer.TotalSend())
}

func TestDockerCPUAllTargetsRecoveryUsesPerAlertSampleCount(t *testing.T) {
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()

	systems, err := beszelTests.CreateSystems(hub, 1, user.Id, "up")
	require.NoError(t, err)
	systemRecord := systems[0]

	alert, err := beszelTests.CreateRecord(hub, "alerts", map[string]any{
		"name": "DockerCPU", "system": systemRecord.Id, "user": user.Id,
		"value": 50, "min": 3, "target": "", "triggered": 1,
	})
	require.NoError(t, err)

	// One valid sample outside the alert window (lookback only) and two inside it.
	insertContainerStats(t, hub, systemRecord.Id, []container.Stats{}, -200*time.Second)
	insertContainerStats(t, hub, systemRecord.Id, []container.Stats{}, -120*time.Second)
	insertContainerStats(t, hub, systemRecord.Id, []container.Stats{}, -60*time.Second)
	setSystemUpdated(t, hub, systemRecord, time.Now())

	am := hub.GetAlertManager()
	require.NoError(t, am.HandleDockerAlerts(systemRecord))
	time.Sleep(alertUpdateDelay)

	alert = findAlert(t, hub, alert.Id)
	assert.Equal(t, 1, alert.GetInt("triggered"), "two in-window samples should not satisfy min=3")
	assert.Equal(t, 0, hub.TestMailer.TotalSend())

	insertContainerStats(t, hub, systemRecord.Id, []container.Stats{}, -30*time.Second)
	setSystemUpdated(t, hub, systemRecord, time.Now())
	require.NoError(t, am.HandleDockerAlerts(systemRecord))
	time.Sleep(alertUpdateDelay)

	alert = findAlert(t, hub, alert.Id)
	assert.Equal(t, 0, alert.GetInt("triggered"), "three in-window samples should recover the alert")
	assert.Equal(t, 1, hub.TestMailer.TotalSend(), "recovery should send one notification")
}
