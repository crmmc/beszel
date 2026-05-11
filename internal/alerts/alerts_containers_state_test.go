//go:build testing

package alerts_test

import (
	"testing"
	"time"

	"github.com/henrygd/beszel/internal/entities/container"
	beszelTests "github.com/henrygd/beszel/internal/tests"

	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tools/types"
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
	require.NoError(t, am.HandleContainerAlerts(systemRecord))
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
	require.NoError(t, am.HandleContainerAlerts(systemRecord))
	time.Sleep(alertUpdateDelay)

	alert = findAlert(t, hub, alert.Id)
	assert.Greater(t, alert.GetInt("triggered"), 0, "HealthNone should not satisfy DockerState(ExpectUnhealthy)")

	containers[0].Health = container.DockerHealthUnhealthy
	futureTime := time.Now().UTC().Add(90 * time.Second)
	insertContainerStats(t, hub, systemRecord.Id, containers, 80*time.Second)
	setSystemUpdated(t, hub, systemRecord, futureTime)
	require.NoError(t, am.HandleContainerAlerts(systemRecord))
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
	require.NoError(t, am.HandleContainerAlerts(systemRecord))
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
	require.NoError(t, am.HandleContainerAlerts(systemRecord))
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
	require.NoError(t, am.HandleContainerAlerts(systemRecord))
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
	require.NoError(t, am.HandleContainerAlerts(systemRecord))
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
	require.NoError(t, am.HandleContainerAlerts(systemRecord))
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
	require.NoError(t, am.HandleContainerAlerts(systemRecord))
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
	require.NoError(t, am.HandleContainerAlerts(systemRecord))
	time.Sleep(alertUpdateDelay)

	alert = findAlert(t, hub, alert.Id)
	assert.Equal(t, 0, alert.GetInt("triggered"), "all-container metric alert should recover when no containers are eligible")
}
