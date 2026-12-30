//go:build testing

package systems_test

import (
	"context"
	"errors"
	"testing"

	"github.com/henrygd/beszel/internal/common"
	shared "github.com/henrygd/beszel/internal/entities/agentconfig"
	hubconfig "github.com/henrygd/beszel/internal/hub/agentconfig"
	_ "github.com/henrygd/beszel/internal/migrations"
	"github.com/henrygd/beszel/internal/tests"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"github.com/stretchr/testify/require"
)

func TestSyncAgentConfigSendsResolvedPolicyAndSavesStatus(t *testing.T) {
	hub, user := tests.GetHubWithUser(t)
	defer hub.Cleanup()
	record := createAgentConfigSyncSystem(t, hub, user.Id)
	store := hubconfig.NewStore(hub)
	require.NoError(t, store.SaveOverride(record.Id, &shared.Policy{
		Version: 33,
		Collectors: []shared.CollectorPolicy{
			{Name: shared.CollectorDocker, Enabled: false, IntervalSeconds: 45},
		},
	}))
	system, err := hub.GetSystemManager().GetSystemFromStore(record.Id)
	require.NoError(t, err)
	sent := 0
	system.SetRequestFuncForTest(func(_ context.Context, action common.WebSocketAction, req any, dest any) error {
		sent++
		require.Equal(t, common.SyncAgentConfig, action)
		require.Equal(t, uint64(33), req.(shared.Policy).Version)
		*(dest.(*shared.Status)) = shared.Status{AppliedVersion: 33}
		return nil
	})

	require.NoError(t, system.SyncAgentConfig(context.Background()))
	status, err := store.GetStatus(record.Id)

	require.NoError(t, err)
	require.Equal(t, 1, sent)
	require.Equal(t, uint64(33), status.AppliedVersion)
}

func TestSyncAgentConfigSavesUnsupportedStatusForOldAgents(t *testing.T) {
	hub, user := tests.GetHubWithUser(t)
	defer hub.Cleanup()
	record := createAgentConfigSyncSystem(t, hub, user.Id)
	store := hubconfig.NewStore(hub)
	require.NoError(t, store.SaveOverride(record.Id, &shared.Policy{
		Version: 12,
		Collectors: []shared.CollectorPolicy{
			{Name: shared.CollectorSystemd, Enabled: true, IntervalSeconds: 60},
		},
	}))
	system, err := hub.GetSystemManager().GetSystemFromStore(record.Id)
	require.NoError(t, err)
	system.SetRequestFuncForTest(func(context.Context, common.WebSocketAction, any, any) error {
		return errors.New("unknown action: 6")
	})

	require.NoError(t, system.SyncAgentConfig(context.Background()))
	status, err := store.GetStatus(record.Id)

	require.NoError(t, err)
	require.Equal(t, uint64(12), status.AppliedVersion)
	require.Equal(t, shared.StateUnsupported, status.Collectors[0].State)
}

func TestSyncAgentConfigKeepsPreviousStatusOnTransportError(t *testing.T) {
	hub, user := tests.GetHubWithUser(t)
	defer hub.Cleanup()
	record := createAgentConfigSyncSystem(t, hub, user.Id)
	store := hubconfig.NewStore(hub)
	previous := shared.Status{AppliedVersion: 9, Collectors: []shared.CollectorStatus{}}
	require.NoError(t, store.SaveStatus(record.Id, previous))
	require.NoError(t, store.SaveOverride(record.Id, &shared.Policy{
		Version: 10,
		Collectors: []shared.CollectorPolicy{
			{Name: shared.CollectorDocker, Enabled: true, IntervalSeconds: 60},
		},
	}))
	system, err := hub.GetSystemManager().GetSystemFromStore(record.Id)
	require.NoError(t, err)
	system.SetRequestFuncForTest(func(context.Context, common.WebSocketAction, any, any) error {
		return context.DeadlineExceeded
	})

	require.ErrorIs(t, system.SyncAgentConfig(context.Background()), context.DeadlineExceeded)
	status, err := store.GetStatus(record.Id)

	require.NoError(t, err)
	require.Equal(t, previous, status)
}

func createAgentConfigSyncSystem(t *testing.T, app core.App, userID string) *core.Record {
	t.Helper()
	record, err := tests.CreateRecord(app, "systems", map[string]any{
		"name":  "sync-test",
		"host":  "127.0.0.1",
		"port":  "45876",
		"users": []string{userID},
	})
	require.NoError(t, err)
	return record
}
