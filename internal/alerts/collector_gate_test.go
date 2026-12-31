//go:build testing

package alerts_test

import (
	"context"
	"testing"

	"github.com/henrygd/beszel/internal/alerts"
	shared "github.com/henrygd/beszel/internal/entities/agentconfig"
	beszelTests "github.com/henrygd/beszel/internal/tests"
	"github.com/stretchr/testify/require"
)

type gatedTestHub struct {
	*beszelTests.TestHub
}

func TestCapabilityUnavailablePreservesTriggeredDockerAlert(t *testing.T) {
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()
	systems, err := beszelTests.CreateSystems(hub, 1, user.Id, "up")
	require.NoError(t, err)
	system := systems[0]
	alert, err := beszelTests.CreateRecord(hub, "alerts", map[string]any{
		"name": "DockerState", "system": system.Id, "user": user.Id,
		"value": 0, "min": 1, "target": "web", "triggered": 1,
	})
	require.NoError(t, err)
	managerSystem, err := hub.GetSystemManager().GetSystemFromStore(system.Id)
	require.NoError(t, err)
	managerSystem.SetRequestFuncForTest(func(_ context.Context, _ uint8, _ any, dest any) error {
		*(dest.(*shared.CapabilityReport)) = shared.CapabilityReport{
			ProtocolVersion: 1,
			Collectors: []shared.CollectorCapability{{
				Name: shared.CollectorDocker, Supported: true, Available: false, Reason: "docker down",
			}},
		}
		return nil
	})
	require.NoError(t, managerSystem.RefreshAgentCapabilities(context.Background()))
	require.NoError(t, hub.GetAlertManager().HandleDockerAlerts(system))
	updated, err := hub.FindRecordById("alerts", alert.Id)
	require.NoError(t, err)
	require.Equal(t, 1, updated.GetInt("triggered"))
}

func (h *gatedTestHub) AgentConfigEnabled(string, string) bool {
	return false
}

func TestCollectorGatePreservesTriggeredDockerAlert(t *testing.T) {
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()
	systems, err := beszelTests.CreateSystems(hub, 1, user.Id, "up")
	require.NoError(t, err)
	system := systems[0]
	alert, err := beszelTests.CreateRecord(hub, "alerts", map[string]any{
		"name": "DockerState", "system": system.Id, "user": user.Id,
		"value": 0, "min": 1, "target": "web", "triggered": 1,
	})
	require.NoError(t, err)

	manager := alerts.NewAlertManager(&gatedTestHub{TestHub: hub})
	require.NoError(t, manager.HandleDockerAlerts(system))
	updated, err := hub.FindRecordById("alerts", alert.Id)
	require.NoError(t, err)
	require.Equal(t, 1, updated.GetInt("triggered"))
}
