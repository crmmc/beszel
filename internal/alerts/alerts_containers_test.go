//go:build testing

package alerts_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/henrygd/beszel/internal/entities/container"
	beszelTests "github.com/henrygd/beszel/internal/tests"

	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/tools/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func insertContainerStats(t *testing.T, hub *beszelTests.TestHub, systemID string, containers []container.Stats, createdOffset time.Duration) {
	t.Helper()
	now := time.Now().UTC()
	statsJSON, _ := json.Marshal(containers)
	record, err := beszelTests.CreateRecord(hub, "container_stats", map[string]any{
		"system": systemID,
		"type":   "1m",
		"stats":  string(statsJSON),
	})
	require.NoError(t, err)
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
		{Name: "web", Cpu: 10, Mem: 256, Status: "running", Health: container.DockerHealthHealthy},
		{Name: "db", Cpu: 5, Mem: 512, Status: "exited", Health: container.DockerHealthNone},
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
	containers[1].Status = "running"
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
		{Name: "web", Cpu: 10, Mem: 256, Status: "running", Health: container.DockerHealthUnhealthy},
		{Name: "db", Cpu: 5, Mem: 512, Status: "running", Health: container.DockerHealthHealthy},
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
		{Name: "web", Cpu: 95, Mem: 256, Status: "running"},
		{Name: "db", Cpu: 20, Mem: 512, Status: "running"},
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
		{Name: "web", Cpu: 10, Mem: 256, Status: "running"},
		{Name: "db", Cpu: 5, Mem: 2048, Status: "running"},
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
		{Name: "web", Cpu: 95, Mem: 256, Status: "running"},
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
