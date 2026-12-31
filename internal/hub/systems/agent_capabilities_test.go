//go:build testing

package systems_test

import (
	"context"
	"errors"
	"testing"

	"github.com/henrygd/beszel/internal/common"
	shared "github.com/henrygd/beszel/internal/entities/agentconfig"
	hubconfig "github.com/henrygd/beszel/internal/hub/agentconfig"
	"github.com/henrygd/beszel/internal/hub/systems"
	"github.com/henrygd/beszel/internal/tests"
	"github.com/stretchr/testify/require"
)

func createCapabilityTestSystem(t *testing.T) (*systems.System, hubconfig.Store) {
	t.Helper()
	hub, user := tests.GetHubWithUser(t)
	t.Cleanup(hub.Cleanup)
	record, err := tests.CreateRecord(hub, "systems", map[string]any{
		"name": "capability-test", "host": "127.0.0.1", "port": "45876", "users": []string{user.Id},
	})
	require.NoError(t, err)
	system, err := hub.GetSystemManager().GetSystemFromStore(record.Id)
	require.NoError(t, err)
	return system, hubconfig.NewStore(hub)
}

func TestRefreshAgentCapabilitiesCachesReport(t *testing.T) {
	system, store := createCapabilityTestSystem(t)
	system.SetRequestFuncForTest(func(_ context.Context, action common.WebSocketAction, _ any, dest any) error {
		require.Equal(t, common.GetAgentCapabilities, action)
		*(dest.(*shared.CapabilityReport)) = shared.CapabilityReport{
			ProtocolVersion: 1,
			Collectors: []shared.CollectorCapability{{
				Name: shared.CollectorSmart, Supported: true, Available: true,
			}},
		}
		return nil
	})
	require.NoError(t, system.RefreshAgentCapabilities(context.Background()))
	cache, err := store.GetCapabilities(system.Id)
	require.NoError(t, err)
	require.NotNil(t, cache)
	require.True(t, cache.DiscoverySupported)
	require.Equal(t, uint32(1), cache.ProtocolVersion)
	require.Len(t, cache.Collectors, 1)
	require.NotZero(t, cache.RefreshedAt)
	require.True(t, system.CollectorAvailable(shared.CollectorSmart))
}

func TestRefreshAgentCapabilitiesLegacyUnknownAction(t *testing.T) {
	system, store := createCapabilityTestSystem(t)
	system.SetRequestFuncForTest(func(context.Context, common.WebSocketAction, any, any) error {
		return errors.New("unknown action: 12")
	})
	require.NoError(t, system.RefreshAgentCapabilities(context.Background()))
	cache, err := store.GetCapabilities(system.Id)
	require.NoError(t, err)
	require.NotNil(t, cache)
	require.False(t, cache.DiscoverySupported)
	require.Contains(t, cache.Reason, "unknown action")
	require.True(t, system.CollectorAvailable(shared.CollectorSmart))
}

func TestRefreshAgentCapabilitiesTransportFailureKeepsCache(t *testing.T) {
	system, store := createCapabilityTestSystem(t)
	previous := shared.CapabilityCache{DiscoverySupported: true, RefreshedAt: 10, Collectors: []shared.CollectorCapability{{
		Name: shared.CollectorSmart, Supported: false, Reason: "old",
	}}}
	require.NoError(t, store.SaveCapabilities(system.Id, previous))
	system.SetRequestFuncForTest(func(context.Context, common.WebSocketAction, any, any) error {
		return context.DeadlineExceeded
	})
	require.ErrorIs(t, system.RefreshAgentCapabilities(context.Background()), context.DeadlineExceeded)
	cache, err := store.GetCapabilities(system.Id)
	require.NoError(t, err)
	require.Equal(t, previous, *cache)
}

func TestCapabilityUnavailableGatesScheduler(t *testing.T) {
	system, store := createCapabilityTestSystem(t)
	policy := shared.BuiltInDefault()
	require.NoError(t, store.SaveOverride(system.Id, &policy))
	system.SetRequestFuncForTest(func(_ context.Context, _ common.WebSocketAction, _ any, dest any) error {
		*(dest.(*shared.CapabilityReport)) = shared.CapabilityReport{
			ProtocolVersion: 1,
			Collectors: []shared.CollectorCapability{{
				Name: shared.CollectorSmart, Supported: true, Available: false, Reason: "unavailable",
			}},
		}
		return nil
	})
	require.NoError(t, system.RefreshAgentCapabilities(context.Background()))
	require.False(t, system.CollectorAvailable(shared.CollectorSmart))
}
