//go:build testing

package alerts_test

import (
	"encoding/json"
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

func insertContainerStats(t *testing.T, hub *beszelTests.TestHub, systemID string, containers []container.Stats, createdOffset time.Duration) {
	t.Helper()
	now := time.Now().UTC()
	statsJSON, _ := json.Marshal(containers)
	collection, err := hub.FindCachedCollectionByNameOrId("container_stats")
	require.NoError(t, err)
	record := core.NewRecord(collection)
	record.Set("system", systemID)
	record.Set("type", "1m")
	record.Set("stats", string(statsJSON))
	require.NoError(t, hub.SaveNoValidate(record))
	record.SetRaw("created", now.Add(createdOffset).Format(types.DefaultDateLayout))
	require.NoError(t, hub.SaveNoValidate(record))
}

func TestDockerStatusAlert(t *testing.T) {
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()

	systems, err := beszelTests.CreateSystems(hub, 1, user.Id, "up")
	require.NoError(t, err)
	systemRecord := systems[0]

	// DockerState alert targeting "db" container, value=0 (ExpectRunning), min=1
	statusAlert, err := beszelTests.CreateRecord(hub, "alerts", map[string]any{
		"name": "DockerState", "system": systemRecord.Id, "user": user.Id,
		"value": 0, "min": 1, "target": "db",
	})
	require.NoError(t, err)

	// Insert container_stats with db container exited
	containers := []container.Stats{
		{Name: "web", Cpu: 10, Mem: 256, State: "running", Status: "Up 2 hours", Health: container.DockerHealthHealthy},
		{Name: "db", Cpu: 5, Mem: 512, State: "exited", Status: "Exited (0) 5 minutes ago", Health: container.DockerHealthNone},
	}
	insertContainerStats(t, hub, systemRecord.Id, containers, -30*time.Second)

	systemRecord.SetRaw("updated", time.Now().UTC().Format(types.DefaultDateLayout))
	require.NoError(t, hub.SaveNoValidate(systemRecord))

	am := hub.GetAlertManager()
	require.NoError(t, am.HandleContainerAlerts(systemRecord))
	time.Sleep(20 * time.Millisecond)

	statusAlert, _ = hub.FindFirstRecordByFilter("alerts", "id={:id}", dbx.Params{"id": statusAlert.Id})
	assert.Greater(t, statusAlert.GetInt("triggered"), 0, "db container exited should trigger DockerState alert")

	// Recover: db container running again — advance system time so old stat falls outside window
	containers[1].State = "running"
	containers[1].Status = "Up 2 hours"
	futureTime := time.Now().UTC().Add(90 * time.Second)
	insertContainerStats(t, hub, systemRecord.Id, containers, 80*time.Second)

	systemRecord.SetRaw("updated", futureTime.Format(types.DefaultDateLayout))
	require.NoError(t, hub.SaveNoValidate(systemRecord))
	require.NoError(t, am.HandleContainerAlerts(systemRecord))
	time.Sleep(20 * time.Millisecond)

	statusAlert, _ = hub.FindFirstRecordByFilter("alerts", "id={:id}", dbx.Params{"id": statusAlert.Id})
	assert.Equal(t, 0, statusAlert.GetInt("triggered"), "db container running should recover DockerState alert")
}

func TestDockerHealthAlert(t *testing.T) {
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()

	systems, err := beszelTests.CreateSystems(hub, 1, user.Id, "up")
	require.NoError(t, err)
	systemRecord := systems[0]

	healthAlert, err := beszelTests.CreateRecord(hub, "alerts", map[string]any{
		"name": "DockerState", "system": systemRecord.Id, "user": user.Id,
		"value": 1, "min": 1, "target": "web",
	})
	require.NoError(t, err)

	containers := []container.Stats{
		{Name: "web", Cpu: 10, Mem: 256, State: "running", Status: "Up 2 hours", Health: container.DockerHealthUnhealthy},
		{Name: "db", Cpu: 5, Mem: 512, State: "running", Status: "Up 2 hours", Health: container.DockerHealthHealthy},
	}
	insertContainerStats(t, hub, systemRecord.Id, containers, -30*time.Second)

	systemRecord.Set("updated", time.Now().UTC())
	require.NoError(t, hub.SaveNoValidate(systemRecord))

	am := hub.GetAlertManager()
	require.NoError(t, am.HandleContainerAlerts(systemRecord))
	time.Sleep(20 * time.Millisecond)

	healthAlert, _ = hub.FindFirstRecordByFilter("alerts", "id={:id}", dbx.Params{"id": healthAlert.Id})
	assert.Greater(t, healthAlert.GetInt("triggered"), 0, "web unhealthy should trigger DockerState(ExpectHealthy) alert")
}

func TestDockerCPUAlert(t *testing.T) {
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()

	systems, err := beszelTests.CreateSystems(hub, 1, user.Id, "up")
	require.NoError(t, err)
	systemRecord := systems[0]

	cpuAlert, err := beszelTests.CreateRecord(hub, "alerts", map[string]any{
		"name": "DockerCPU", "system": systemRecord.Id, "user": user.Id,
		"value": 80, "min": 1, "target": "web",
	})
	require.NoError(t, err)

	containers := []container.Stats{
		{Name: "web", Cpu: 95, Mem: 256, State: "running", Status: "Up 2 hours"},
		{Name: "db", Cpu: 20, Mem: 512, State: "running", Status: "Up 2 hours"},
	}
	insertContainerStats(t, hub, systemRecord.Id, containers, -30*time.Second)

	systemRecord.Set("updated", time.Now().UTC())
	require.NoError(t, hub.SaveNoValidate(systemRecord))

	am := hub.GetAlertManager()
	require.NoError(t, am.HandleContainerAlerts(systemRecord))
	time.Sleep(20 * time.Millisecond)

	cpuAlert, _ = hub.FindFirstRecordByFilter("alerts", "id={:id}", dbx.Params{"id": cpuAlert.Id})
	assert.Greater(t, cpuAlert.GetInt("triggered"), 0, "web CPU 95% should trigger at threshold 80%")
}

func TestDockerAllRuleIgnoresSpecificTargetsFromOtherUsers(t *testing.T) {
	hub, userA := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()

	userB, err := beszelTests.CreateUser(hub, "other@example.com", "password")
	require.NoError(t, err)
	_, err = beszelTests.CreateRecord(hub, "user_settings", map[string]any{
		"user":     userB.Id,
		"settings": `{"emails":[],"webhooks":[]}`,
	})
	require.NoError(t, err)

	systems, err := beszelTests.CreateSystems(hub, 1, userA.Id, "up")
	require.NoError(t, err)
	systemRecord := systems[0]
	systemRecord.Set("users", []string{userA.Id, userB.Id})
	require.NoError(t, hub.SaveNoValidate(systemRecord))

	_, err = beszelTests.CreateRecord(hub, "alerts", map[string]any{
		"name": "DockerCPU", "system": systemRecord.Id, "user": userA.Id,
		"value": 99, "min": 1, "target": "db",
	})
	require.NoError(t, err)
	allAlert, err := beszelTests.CreateRecord(hub, "alerts", map[string]any{
		"name": "DockerCPU", "system": systemRecord.Id, "user": userB.Id,
		"value": 80, "min": 1, "target": "",
	})
	require.NoError(t, err)

	containers := []container.Stats{
		{Name: "web", Cpu: 10, State: "running", Status: "Up 2 hours"},
		{Name: "db", Cpu: 95, State: "running", Status: "Up 2 hours"},
	}
	insertContainerStats(t, hub, systemRecord.Id, containers, -30*time.Second)
	systemRecord.Set("updated", time.Now().UTC())
	require.NoError(t, hub.SaveNoValidate(systemRecord))

	am := hub.GetAlertManager()
	require.NoError(t, am.HandleContainerAlerts(systemRecord))
	time.Sleep(20 * time.Millisecond)

	allAlert = findAlert(t, hub, allAlert.Id)
	assert.Greater(t, allAlert.GetInt("triggered"), 0, "other users' specific target rules must not exclude all-rule containers")
}

func TestDockerMemoryAlert(t *testing.T) {
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()

	systems, err := beszelTests.CreateSystems(hub, 1, user.Id, "up")
	require.NoError(t, err)
	systemRecord := systems[0]

	memAlert, err := beszelTests.CreateRecord(hub, "alerts", map[string]any{
		"name": "DockerMemory", "system": systemRecord.Id, "user": user.Id,
		"value": 1024, "min": 1, "target": "db",
	})
	require.NoError(t, err)

	containers := []container.Stats{
		{Name: "web", Cpu: 10, Mem: 256, State: "running", Status: "Up 2 hours"},
		{Name: "db", Cpu: 5, Mem: 2048, State: "running", Status: "Up 2 hours"},
	}
	insertContainerStats(t, hub, systemRecord.Id, containers, -30*time.Second)

	systemRecord.Set("updated", time.Now().UTC())
	require.NoError(t, hub.SaveNoValidate(systemRecord))

	am := hub.GetAlertManager()
	require.NoError(t, am.HandleContainerAlerts(systemRecord))
	time.Sleep(20 * time.Millisecond)

	memAlert, _ = hub.FindFirstRecordByFilter("alerts", "id={:id}", dbx.Params{"id": memAlert.Id})
	assert.Greater(t, memAlert.GetInt("triggered"), 0, "db memory 2048MB should trigger at threshold 1024MB")
}

func TestDockerStateSeverityDowngrade(t *testing.T) {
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

	// First: container is stopped (severity 2)
	containers := []container.Stats{
		{Name: "web", State: "exited", Status: "Exited (0) 5 minutes ago", Health: container.DockerHealthNone},
	}
	insertContainerStats(t, hub, systemRecord.Id, containers, -30*time.Second)
	setSystemUpdated(t, hub, systemRecord, time.Now())

	am := hub.GetAlertManager()
	require.NoError(t, am.HandleContainerAlerts(systemRecord))
	time.Sleep(alertUpdateDelay)

	alert = findAlert(t, hub, alert.Id)
	assert.Equal(t, 2, alert.GetInt("triggered"), "stopped container should trigger severity 2")

	// Second: container changes to restarting (severity 1 = downgrade from 2)
	containers[0].State = "restarting"
	containers[0].Status = "Restarting (1) 5 minutes ago"
	futureTime := time.Now().UTC().Add(90 * time.Second)
	insertContainerStats(t, hub, systemRecord.Id, containers, 80*time.Second)
	setSystemUpdated(t, hub, systemRecord, futureTime)
	require.NoError(t, am.HandleContainerAlerts(systemRecord))
	time.Sleep(alertUpdateDelay)

	alert = findAlert(t, hub, alert.Id)
	assert.Equal(t, 1, alert.GetInt("triggered"), "restarting container should downgrade to severity 1")
}

func TestDockerAlertNoMatchingContainer(t *testing.T) {
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()

	systems, err := beszelTests.CreateSystems(hub, 1, user.Id, "up")
	require.NoError(t, err)
	systemRecord := systems[0]

	alert, err := beszelTests.CreateRecord(hub, "alerts", map[string]any{
		"name": "DockerCPU", "system": systemRecord.Id, "user": user.Id,
		"value": 50, "min": 1, "target": "nonexistent",
	})
	require.NoError(t, err)

	containers := []container.Stats{
		{Name: "web", Cpu: 95, Mem: 256, State: "running", Status: "Up 2 hours"},
	}
	insertContainerStats(t, hub, systemRecord.Id, containers, -30*time.Second)

	systemRecord.Set("updated", time.Now().UTC())
	require.NoError(t, hub.SaveNoValidate(systemRecord))

	am := hub.GetAlertManager()
	require.NoError(t, am.HandleContainerAlerts(systemRecord))
	time.Sleep(20 * time.Millisecond)

	alert, _ = hub.FindFirstRecordByFilter("alerts", "id={:id}", dbx.Params{"id": alert.Id})
	assert.Equal(t, 0, alert.GetInt("triggered"), "Should not trigger when target container doesn't exist")
}

func TestDockerStateAbsentTargetTriggers(t *testing.T) {
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()

	systems, err := beszelTests.CreateSystems(hub, 1, user.Id, "up")
	require.NoError(t, err)
	systemRecord := systems[0]

	alert, err := beszelTests.CreateRecord(hub, "alerts", map[string]any{
		"name": "DockerState", "system": systemRecord.Id, "user": user.Id,
		"value": 0, "min": 1, "target": "missing",
	})
	require.NoError(t, err)

	containers := []container.Stats{
		{Name: "web", State: "running", Status: "Up 2 hours"},
	}
	insertContainerStats(t, hub, systemRecord.Id, containers, -30*time.Second)

	systemRecord.Set("updated", time.Now().UTC())
	require.NoError(t, hub.SaveNoValidate(systemRecord))

	am := hub.GetAlertManager()
	require.NoError(t, am.HandleContainerAlerts(systemRecord))
	time.Sleep(20 * time.Millisecond)

	alert, _ = hub.FindFirstRecordByFilter("alerts", "id={:id}", dbx.Params{"id": alert.Id})
	assert.Equal(t, 2, alert.GetInt("triggered"), "absent target for ExpectRunning should be stopped/severity 2")
}
