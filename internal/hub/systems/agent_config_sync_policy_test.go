//go:build testing

package systems_test

import (
	"context"
	"sync"
	"testing"

	"github.com/henrygd/beszel/internal/common"
	shared "github.com/henrygd/beszel/internal/entities/agentconfig"
	hubconfig "github.com/henrygd/beszel/internal/hub/agentconfig"
	"github.com/henrygd/beszel/internal/hub/systems"
	"github.com/henrygd/beszel/internal/tests"
	"github.com/stretchr/testify/require"
)

func createPolicySyncTestSystem(t *testing.T) (*systems.System, hubconfig.Store) {
	t.Helper()
	hub, user := tests.GetHubWithUser(t)
	t.Cleanup(hub.Cleanup)
	record, err := tests.CreateRecord(hub, "systems", map[string]any{
		"name": "sync-policy-test", "host": "127.0.0.1", "port": "45876", "users": []string{user.Id},
	})
	require.NoError(t, err)
	system, err := hub.GetSystemManager().GetSystemFromStore(record.Id)
	require.NoError(t, err)
	return system, hubconfig.NewStore(hub)
}

func TestSyncAgentConfigSkipsVersionZeroWithoutPatterns(t *testing.T) {
	system, _ := createPolicySyncTestSystem(t)
	called := false
	system.SetRequestFuncForTest(func(context.Context, common.WebSocketAction, any, any) error {
		called = true
		return nil
	})
	require.NoError(t, system.SyncAgentConfigIfNeeded())
	require.False(t, called)
}

func TestSyncAgentConfigClearsStalePatternsAfterRestart(t *testing.T) {
	system, store := createPolicySyncTestSystem(t)
	require.NoError(t, store.SaveStatus(system.Id, shared.Status{
		AppliedVersion:      0,
		ProcessPatternsHash: shared.HashProcessPatterns([]string{"old-pattern"}),
	}))
	var sent shared.Policy
	system.SetRequestFuncForTest(func(_ context.Context, action common.WebSocketAction, req any, dest any) error {
		require.Equal(t, common.SyncAgentConfig, action)
		sent = req.(shared.Policy)
		*(dest.(*shared.Status)) = shared.Status{ProcessPatternsHash: shared.HashProcessPatterns(sent.ProcessPatterns)}
		return nil
	})
	require.NoError(t, system.SyncAgentConfig(context.Background()))
	require.True(t, sent.ProcessPatternsSet)
	require.Empty(t, sent.ProcessPatterns)
}

func TestSyncAgentConfigSerializesRapidSaves(t *testing.T) {
	system, store := createPolicySyncTestSystem(t)
	firstStarted := make(chan struct{})
	release := make(chan struct{})
	var startedOnce sync.Once
	var mu sync.Mutex
	var versions []uint64
	system.SetRequestFuncForTest(func(_ context.Context, _ common.WebSocketAction, req any, dest any) error {
		policy := req.(shared.Policy)
		mu.Lock()
		versions = append(versions, policy.Version)
		mu.Unlock()
		if policy.Version == 1 {
			startedOnce.Do(func() { close(firstStarted) })
			<-release
		}
		*(dest.(*shared.Status)) = shared.Status{AppliedVersion: policy.Version, ProcessPatternsHash: shared.HashProcessPatterns(policy.ProcessPatterns)}
		return nil
	})
	require.NoError(t, store.SaveOverride(system.Id, &shared.Policy{Version: 1, Collectors: []shared.CollectorPolicy{{Name: shared.CollectorDocker, Enabled: true, IntervalSeconds: 60}}}))
	errCh := make(chan error, 2)
	go func() { errCh <- system.SyncAgentConfig(context.Background()) }()
	<-firstStarted
	require.NoError(t, store.SaveOverride(system.Id, &shared.Policy{Version: 2, Collectors: []shared.CollectorPolicy{{Name: shared.CollectorDocker, Enabled: false, IntervalSeconds: 60}}}))
	go func() { errCh <- system.SyncAgentConfig(context.Background()) }()
	close(release)
	require.NoError(t, <-errCh)
	require.NoError(t, <-errCh)
	mu.Lock()
	defer mu.Unlock()
	require.Equal(t, []uint64{1, 2}, versions)
}

func TestSyncAgentConfigSendsOffThenOn(t *testing.T) {
	system, store := createPolicySyncTestSystem(t)
	var enabled []bool
	system.SetRequestFuncForTest(func(_ context.Context, _ common.WebSocketAction, req any, dest any) error {
		policy := req.(shared.Policy)
		for _, collector := range policy.Collectors {
			if collector.Name == shared.CollectorGPU {
				enabled = append(enabled, collector.Enabled)
			}
		}
		*(dest.(*shared.Status)) = shared.Status{AppliedVersion: policy.Version, ProcessPatternsHash: shared.HashProcessPatterns(policy.ProcessPatterns)}
		return nil
	})

	off := shared.BuiltInDefault()
	off.Version = 1
	for i := range off.Collectors {
		if off.Collectors[i].Name == shared.CollectorGPU {
			off.Collectors[i].Enabled = false
		}
	}
	require.NoError(t, store.SaveOverride(system.Id, &off))
	require.NoError(t, system.SyncAgentConfig(context.Background()))

	on := shared.BuiltInDefault()
	on.Version = 2
	require.NoError(t, store.SaveOverride(system.Id, &on))
	require.NoError(t, system.SyncAgentConfig(context.Background()))

	require.Equal(t, []bool{false, true}, enabled)
}

func TestSyncAgentConfigRetriesAfterFailure(t *testing.T) {
	system, store := createPolicySyncTestSystem(t)
	require.NoError(t, store.SaveOverride(system.Id, &shared.Policy{Version: 1, Collectors: []shared.CollectorPolicy{{Name: shared.CollectorDocker, Enabled: true, IntervalSeconds: 60}}}))
	system.SetRequestFuncForTest(func(context.Context, common.WebSocketAction, any, any) error {
		return context.DeadlineExceeded
	})
	require.ErrorIs(t, system.SyncAgentConfig(context.Background()), context.DeadlineExceeded)
	called := false
	system.SetRequestFuncForTest(func(_ context.Context, _ common.WebSocketAction, req any, dest any) error {
		called = true
		policy := req.(shared.Policy)
		*(dest.(*shared.Status)) = shared.Status{AppliedVersion: policy.Version, ProcessPatternsHash: shared.HashProcessPatterns(policy.ProcessPatterns)}
		return nil
	})
	require.NoError(t, system.SyncAgentConfig(context.Background()))
	require.True(t, called)
}

func TestAgentConfigPolicySnapshotGatesCollectors(t *testing.T) {
	system, store := createPolicySyncTestSystem(t)
	policy := shared.BuiltInDefault()
	for i := range policy.Collectors {
		if policy.Collectors[i].Name == shared.CollectorSmart {
			policy.Collectors[i].Enabled = false
		}
	}
	system.SetRequestFuncForTest(func(_ context.Context, _ common.WebSocketAction, req any, dest any) error {
		sent := req.(shared.Policy)
		*(dest.(*shared.Status)) = shared.Status{AppliedVersion: sent.Version, ProcessPatternsHash: shared.HashProcessPatterns(sent.ProcessPatterns)}
		return nil
	})
	require.NoError(t, store.SaveOverride(system.Id, &policy))
	require.NoError(t, system.SyncAgentConfig(context.Background()))
	require.False(t, system.AgentConfigEnabled(shared.CollectorSmart))
	require.True(t, system.AgentConfigEnabled(shared.CollectorDocker))
}
