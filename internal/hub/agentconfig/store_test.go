//go:build testing

package agentconfig_test

import (
	"testing"

	shared "github.com/henrygd/beszel/internal/entities/agentconfig"
	hubconfig "github.com/henrygd/beszel/internal/hub/agentconfig"
	_ "github.com/henrygd/beszel/internal/migrations"
	"github.com/henrygd/beszel/internal/tests"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"github.com/stretchr/testify/require"
)

func TestStoreReturnsBuiltInDefaultWhenGlobalDefaultMissing(t *testing.T) {
	hub, _ := tests.GetHubWithUser(t)
	defer hub.Cleanup()

	policy, err := hubconfig.NewStore(hub).GetDefaultPolicy()

	require.NoError(t, err)
	require.Equal(t, shared.BuiltInDefault(), policy)
}

func TestStoreSavesAndReadsGlobalDefault(t *testing.T) {
	hub, _ := tests.GetHubWithUser(t)
	defer hub.Cleanup()
	store := hubconfig.NewStore(hub)
	policy := shared.Policy{
		Version: 101,
		Collectors: []shared.CollectorPolicy{
			{Name: shared.CollectorDocker, Enabled: true, IntervalSeconds: 120},
			{Name: shared.CollectorSystemd, Enabled: false, IntervalSeconds: 900},
		},
	}

	saved, err := store.SaveDefaultPolicy(policy)
	require.NoError(t, err)
	read, err := store.GetDefaultPolicy()

	require.NoError(t, err)
	require.Equal(t, saved, read)
	require.Equal(t, uint64(101), read.Version)
}

func TestStoreResolvesPerSystemOverrideOverGlobalDefault(t *testing.T) {
	hub, user := tests.GetHubWithUser(t)
	defer hub.Cleanup()
	system := createPolicyTestSystem(t, hub, user.Id)
	store := hubconfig.NewStore(hub)

	_, err := store.SaveDefaultPolicy(shared.Policy{
		Version: 10,
		Collectors: []shared.CollectorPolicy{
			{Name: shared.CollectorDocker, Enabled: true, IntervalSeconds: 120},
			{Name: shared.CollectorSystemd, Enabled: true, IntervalSeconds: 900},
		},
	})
	require.NoError(t, err)
	err = store.SaveOverride(system.Id, &shared.Policy{
		Version: 20,
		Collectors: []shared.CollectorPolicy{
			{Name: shared.CollectorDocker, Enabled: false, IntervalSeconds: 30},
		},
	})
	require.NoError(t, err)

	resolved, err := store.Resolve(system.Id)

	require.NoError(t, err)
	require.Equal(t, uint64(20), resolved.Version)
	require.Equal(t, shared.CollectorPolicy{Name: shared.CollectorDocker, Enabled: false, IntervalSeconds: 30}, collector(t, resolved, shared.CollectorDocker))
	require.Equal(t, shared.CollectorPolicy{Name: shared.CollectorSystemd, Enabled: true, IntervalSeconds: 900}, collector(t, resolved, shared.CollectorSystemd))
}

func TestStoreClearsPerSystemOverride(t *testing.T) {
	hub, user := tests.GetHubWithUser(t)
	defer hub.Cleanup()
	system := createPolicyTestSystem(t, hub, user.Id)
	store := hubconfig.NewStore(hub)

	require.NoError(t, store.SaveOverride(system.Id, &shared.Policy{
		Version: 1,
		Collectors: []shared.CollectorPolicy{
			{Name: shared.CollectorDocker, Enabled: false, IntervalSeconds: 30},
		},
	}))
	require.NoError(t, store.SaveOverride(system.Id, nil))
	resolved, err := store.Resolve(system.Id)

	require.NoError(t, err)
	expected := shared.BuiltInDefault()
	expected.ProcessPatternsSet = true
	require.Equal(t, expected, resolved)
}

func TestStoreSavesStatus(t *testing.T) {
	hub, user := tests.GetHubWithUser(t)
	defer hub.Cleanup()
	system := createPolicyTestSystem(t, hub, user.Id)
	store := hubconfig.NewStore(hub)
	status := shared.Status{
		AppliedVersion: 99,
		Collectors: []shared.CollectorStatus{
			{
				Name:      shared.CollectorDocker,
				State:     shared.StateApplied,
				Desired:   shared.CollectorPolicy{Name: shared.CollectorDocker, Enabled: true, IntervalSeconds: 60},
				Effective: shared.CollectorPolicy{Name: shared.CollectorDocker, Enabled: true, IntervalSeconds: 60},
			},
		},
	}

	require.NoError(t, store.SaveStatus(system.Id, status))
	read, err := store.GetStatus(system.Id)

	require.NoError(t, err)
	require.Equal(t, status, read)
}

func createPolicyTestSystem(t *testing.T, app core.App, userID string) *core.Record {
	t.Helper()
	system, err := tests.CreateRecord(app, "systems", map[string]any{
		"name":  "policy-test",
		"host":  "127.0.0.1",
		"port":  "45876",
		"users": []string{userID},
	})
	require.NoError(t, err)
	return system
}

func collector(t *testing.T, policy shared.Policy, name string) shared.CollectorPolicy {
	t.Helper()
	for _, item := range policy.Collectors {
		if item.Name == name {
			return item
		}
	}
	t.Fatalf("collector %q not found", name)
	return shared.CollectorPolicy{}
}
