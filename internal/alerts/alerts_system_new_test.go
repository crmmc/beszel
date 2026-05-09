//go:build testing

package alerts_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/henrygd/beszel/internal/entities/system"
	beszelTests "github.com/henrygd/beszel/internal/tests"

	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/tools/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSwapAlert(t *testing.T) {
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()

	systems, err := beszelTests.CreateSystems(hub, 1, user.Id, "up")
	require.NoError(t, err)
	systemRecord := systems[0]

	// Swap alert: threshold 70%, min=1
	swapAlert, err := beszelTests.CreateRecord(hub, "alerts", map[string]any{
		"name":   "Swap",
		"system": systemRecord.Id,
		"user":   user.Id,
		"value":  70,
		"min":    1,
	})
	require.NoError(t, err)

	// Swap at 75% (above threshold) — should trigger
	combinedData := &system.CombinedData{
		Stats: system.Stats{Swap: 8192, SwapUsed: 6144},
		Info:  system.Info{AgentVersion: "0.12.0"},
	}

	systemRecord.Set("updated", time.Now().UTC())
	require.NoError(t, hub.SaveNoValidate(systemRecord))

	am := hub.GetAlertManager()
	require.NoError(t, am.HandleSystemAlerts(systemRecord, combinedData))
	time.Sleep(20 * time.Millisecond)

	swapAlert, _ = hub.FindFirstRecordByFilter("alerts", "id={:id}", dbx.Params{"id": swapAlert.Id})
	assert.True(t, swapAlert.GetBool("triggered"), "Swap 75% should trigger at threshold 70%")

	// Swap at 50% (below threshold) — should recover
	combinedData.Stats.SwapUsed = 4096
	require.NoError(t, am.HandleSystemAlerts(systemRecord, combinedData))
	time.Sleep(20 * time.Millisecond)

	swapAlert, _ = hub.FindFirstRecordByFilter("alerts", "id={:id}", dbx.Params{"id": swapAlert.Id})
	assert.False(t, swapAlert.GetBool("triggered"), "Swap 50% should recover at threshold 70%")
}

// PLACEHOLDER_SWAP_AGGREGATION

func TestSwapAlertAggregation(t *testing.T) {
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()

	systems, err := beszelTests.CreateSystems(hub, 1, user.Id, "up")
	require.NoError(t, err)
	systemRecord := systems[0]

	// Swap alert: threshold 60%, min=2
	swapAlert, err := beszelTests.CreateRecord(hub, "alerts", map[string]any{
		"name":   "Swap",
		"system": systemRecord.Id,
		"user":   user.Id,
		"value":  60,
		"min":    2,
	})
	require.NoError(t, err)

	now := time.Now().UTC()
	// Insert historical system_stats with swap at 75%
	recordTimes := []time.Duration{-180 * time.Second, -90 * time.Second, -60 * time.Second, -30 * time.Second}
	for _, offset := range recordTimes {
		stats := system.Stats{Swap: 8192, SwapUsed: 6144} // 75%
		statsJSON, _ := json.Marshal(stats)
		record, err := beszelTests.CreateRecord(hub, "system_stats", map[string]any{
			"system": systemRecord.Id,
			"type":   "1m",
			"stats":  string(statsJSON),
		})
		require.NoError(t, err)
		record.SetRaw("created", now.Add(offset).Format(types.DefaultDateLayout))
		require.NoError(t, hub.SaveNoValidate(record))
	}

	// Current value also above threshold
	combinedData := &system.CombinedData{
		Stats: system.Stats{Swap: 8192, SwapUsed: 6144},
		Info:  system.Info{AgentVersion: "0.12.0"},
	}
	systemRecord.Set("updated", now)
	require.NoError(t, hub.SaveNoValidate(systemRecord))

	am := hub.GetAlertManager()
	require.NoError(t, am.HandleSystemAlerts(systemRecord, combinedData))
	time.Sleep(20 * time.Millisecond)

	swapAlert, _ = hub.FindFirstRecordByFilter("alerts", "id={:id}", dbx.Params{"id": swapAlert.Id})
	assert.True(t, swapAlert.GetBool("triggered"), "Swap should trigger with min=2 aggregation")
}

func TestSwapAlertSkipsWhenNoSwap(t *testing.T) {
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()

	systems, err := beszelTests.CreateSystems(hub, 1, user.Id, "up")
	require.NoError(t, err)
	systemRecord := systems[0]

	swapAlert, err := beszelTests.CreateRecord(hub, "alerts", map[string]any{
		"name": "Swap", "system": systemRecord.Id, "user": user.Id, "value": 50, "min": 1,
	})
	require.NoError(t, err)

	// Swap=0 means no swap configured
	combinedData := &system.CombinedData{
		Stats: system.Stats{Swap: 0, SwapUsed: 0},
		Info:  system.Info{AgentVersion: "0.12.0"},
	}
	systemRecord.Set("updated", time.Now().UTC())
	require.NoError(t, hub.SaveNoValidate(systemRecord))

	am := hub.GetAlertManager()
	require.NoError(t, am.HandleSystemAlerts(systemRecord, combinedData))
	time.Sleep(20 * time.Millisecond)

	swapAlert, _ = hub.FindFirstRecordByFilter("alerts", "id={:id}", dbx.Params{"id": swapAlert.Id})
	assert.False(t, swapAlert.GetBool("triggered"), "Should not trigger when Swap=0")
}

func TestServicesAlert(t *testing.T) {
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()

	systems, err := beszelTests.CreateSystems(hub, 1, user.Id, "up")
	require.NoError(t, err)
	systemRecord := systems[0]

	servicesAlert, err := beszelTests.CreateRecord(hub, "alerts", map[string]any{
		"name": "Services", "system": systemRecord.Id, "user": user.Id, "value": 2, "min": 1,
	})
	require.NoError(t, err)

	// 3 failed services (above threshold of 2)
	combinedData := &system.CombinedData{
		Stats: system.Stats{},
		Info:  system.Info{AgentVersion: "0.12.0", Services: []uint16{10, 3}},
	}
	systemRecord.Set("updated", time.Now().UTC())
	require.NoError(t, hub.SaveNoValidate(systemRecord))

	am := hub.GetAlertManager()
	require.NoError(t, am.HandleSystemAlerts(systemRecord, combinedData))
	time.Sleep(20 * time.Millisecond)

	servicesAlert, _ = hub.FindFirstRecordByFilter("alerts", "id={:id}", dbx.Params{"id": servicesAlert.Id})
	assert.True(t, servicesAlert.GetBool("triggered"), "3 failed services should trigger at threshold 2")

	// 1 failed service (below threshold) — recover
	combinedData.Info.Services = []uint16{10, 1}
	require.NoError(t, am.HandleSystemAlerts(systemRecord, combinedData))
	time.Sleep(20 * time.Millisecond)

	servicesAlert, _ = hub.FindFirstRecordByFilter("alerts", "id={:id}", dbx.Params{"id": servicesAlert.Id})
	assert.False(t, servicesAlert.GetBool("triggered"), "1 failed service should recover at threshold 2")
}

func TestDiskIOAlert(t *testing.T) {
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()

	systems, err := beszelTests.CreateSystems(hub, 1, user.Id, "up")
	require.NoError(t, err)
	systemRecord := systems[0]

	diskIOAlert, err := beszelTests.CreateRecord(hub, "alerts", map[string]any{
		"name": "DiskIO", "system": systemRecord.Id, "user": user.Id, "value": 80, "min": 1,
	})
	require.NoError(t, err)

	// DiskIoStats[2] = 85% (above threshold)
	combinedData := &system.CombinedData{
		Stats: system.Stats{DiskIoStats: [6]float64{10, 20, 85, 5, 8, 30}},
		Info:  system.Info{AgentVersion: "0.12.0"},
	}
	systemRecord.Set("updated", time.Now().UTC())
	require.NoError(t, hub.SaveNoValidate(systemRecord))

	am := hub.GetAlertManager()
	require.NoError(t, am.HandleSystemAlerts(systemRecord, combinedData))
	time.Sleep(20 * time.Millisecond)

	diskIOAlert, _ = hub.FindFirstRecordByFilter("alerts", "id={:id}", dbx.Params{"id": diskIOAlert.Id})
	assert.True(t, diskIOAlert.GetBool("triggered"), "DiskIO 85% should trigger at threshold 80%")
}

func TestCPUIOwaitAlert(t *testing.T) {
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()

	systems, err := beszelTests.CreateSystems(hub, 1, user.Id, "up")
	require.NoError(t, err)
	systemRecord := systems[0]

	iowaitAlert, err := beszelTests.CreateRecord(hub, "alerts", map[string]any{
		"name": "CPUIOwait", "system": systemRecord.Id, "user": user.Id, "value": 20, "min": 1,
	})
	require.NoError(t, err)

	// CpuBreakdown[2] = 25% iowait (above threshold)
	combinedData := &system.CombinedData{
		Stats: system.Stats{CpuBreakdown: []float64{50, 20, 25, 5, 0}},
		Info:  system.Info{AgentVersion: "0.12.0"},
	}
	systemRecord.Set("updated", time.Now().UTC())
	require.NoError(t, hub.SaveNoValidate(systemRecord))

	am := hub.GetAlertManager()
	require.NoError(t, am.HandleSystemAlerts(systemRecord, combinedData))
	time.Sleep(20 * time.Millisecond)

	iowaitAlert, _ = hub.FindFirstRecordByFilter("alerts", "id={:id}", dbx.Params{"id": iowaitAlert.Id})
	assert.True(t, iowaitAlert.GetBool("triggered"), "CPUIOwait 25% should trigger at threshold 20%")
}

func TestGPUMemoryAlert(t *testing.T) {
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()

	systems, err := beszelTests.CreateSystems(hub, 1, user.Id, "up")
	require.NoError(t, err)
	systemRecord := systems[0]

	gpuMemAlert, err := beszelTests.CreateRecord(hub, "alerts", map[string]any{
		"name": "GPUMemory", "system": systemRecord.Id, "user": user.Id, "value": 80, "min": 1,
	})
	require.NoError(t, err)

	// GPU memory: 7000/8000 = 87.5% (above threshold)
	combinedData := &system.CombinedData{
		Stats: system.Stats{
			GPUData: map[string]system.GPUData{
				"gpu0": {MemoryUsed: 7000, MemoryTotal: 8000, Usage: 50},
			},
		},
		Info: system.Info{AgentVersion: "0.12.0"},
	}
	systemRecord.Set("updated", time.Now().UTC())
	require.NoError(t, hub.SaveNoValidate(systemRecord))

	am := hub.GetAlertManager()
	require.NoError(t, am.HandleSystemAlerts(systemRecord, combinedData))
	time.Sleep(20 * time.Millisecond)

	gpuMemAlert, _ = hub.FindFirstRecordByFilter("alerts", "id={:id}", dbx.Params{"id": gpuMemAlert.Id})
	assert.True(t, gpuMemAlert.GetBool("triggered"), "GPU memory 87.5% should trigger at threshold 80%")
}
