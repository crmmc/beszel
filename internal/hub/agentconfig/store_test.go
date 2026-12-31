//go:build testing

package agentconfig_test

import (
	"database/sql"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	shared "github.com/henrygd/beszel/internal/entities/agentconfig"
	hubconfig "github.com/henrygd/beszel/internal/hub/agentconfig"
	_ "github.com/henrygd/beszel/internal/migrations"
	"github.com/henrygd/beszel/internal/tests"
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

func TestConfigWritesDoNotTriggerSystemsHooks(t *testing.T) {
	hub, user := tests.GetHubWithUser(t)
	defer hub.Cleanup()
	system := createPolicyTestSystem(t, hub, user.Id)
	store := hubconfig.NewStore(hub)

	var updates, afterUpdates atomic.Int32
	hub.OnRecordUpdate("systems").BindFunc(func(e *core.RecordEvent) error {
		updates.Add(1)
		return e.Next()
	})
	hub.OnRecordAfterUpdateSuccess("systems").BindFunc(func(e *core.RecordEvent) error {
		afterUpdates.Add(1)
		return e.Next()
	})

	status := shared.Status{
		AppliedVersion: 7,
		Collectors: []shared.CollectorStatus{{
			Name:      shared.CollectorDocker,
			State:     shared.StateApplied,
			Desired:   shared.CollectorPolicy{Name: shared.CollectorDocker, Enabled: true, IntervalSeconds: 60},
			Effective: shared.CollectorPolicy{Name: shared.CollectorDocker, Enabled: true, IntervalSeconds: 60},
		}},
	}
	require.NoError(t, store.SaveStatus(system.Id, status))
	require.EqualValues(t, 0, updates.Load(), "SaveStatus must not trigger systems update hooks")
	require.EqualValues(t, 0, afterUpdates.Load(), "SaveStatus must not trigger systems after-update hooks")
	readStatus, err := store.GetStatus(system.Id)
	require.NoError(t, err)
	require.Equal(t, status, readStatus)

	cache := shared.CapabilityCache{
		ProtocolVersion:    1,
		AgentVersion:       "0.22.0",
		DiscoverySupported: true,
		RefreshedAt:        1700000000,
		Collectors:         []shared.CollectorCapability{{Name: shared.CollectorDocker, Supported: true, Available: true}},
	}
	require.NoError(t, store.SaveCapabilities(system.Id, cache))
	require.EqualValues(t, 0, updates.Load(), "SaveCapabilities must not trigger systems update hooks")
	require.EqualValues(t, 0, afterUpdates.Load(), "SaveCapabilities must not trigger systems after-update hooks")
	readCache, err := store.GetCapabilities(system.Id)
	require.NoError(t, err)
	require.Equal(t, &cache, readCache)

	policy := shared.Policy{
		Version:    9,
		Collectors: []shared.CollectorPolicy{{Name: shared.CollectorDocker, Enabled: true, IntervalSeconds: 60}},
	}
	require.NoError(t, store.SaveOverride(system.Id, &policy))
	require.EqualValues(t, 0, updates.Load(), "SaveOverride must not trigger systems update hooks")
	require.EqualValues(t, 0, afterUpdates.Load(), "SaveOverride must not trigger systems after-update hooks")
	readPolicy, err := store.GetOverride(system.Id)
	require.NoError(t, err)
	require.Equal(t, &policy, readPolicy)
}

func setSystemStatusInfoTags(t *testing.T, app core.App, id string, status string, info string, tags string) {
	t.Helper()
	_, err := app.DB().NewQuery("UPDATE systems SET status={:status}, info={:info}, tags={:tags} WHERE id={:id}").Bind(dbx.Params{
		"status": status,
		"info":   info,
		"tags":   tags,
		"id":     id,
	}).Execute()
	require.NoError(t, err)
}

func TestConfigWritesDoNotOverwriteConcurrentSystemFields(t *testing.T) {
	hub, user := tests.GetHubWithUser(t)
	defer hub.Cleanup()
	system := createPolicyTestSystem(t, hub, user.Id)
	store := hubconfig.NewStore(hub)

	status := shared.Status{
		AppliedVersion: 11,
		Collectors: []shared.CollectorStatus{{
			Name:      shared.CollectorDocker,
			State:     shared.StateApplied,
			Desired:   shared.CollectorPolicy{Name: shared.CollectorDocker, Enabled: true, IntervalSeconds: 60},
			Effective: shared.CollectorPolicy{Name: shared.CollectorDocker, Enabled: true, IntervalSeconds: 60},
		}},
	}
	cache := shared.CapabilityCache{
		ProtocolVersion:    1,
		AgentVersion:       "0.22.0",
		DiscoverySupported: true,
		RefreshedAt:        1700000000,
		Collectors:         []shared.CollectorCapability{{Name: shared.CollectorDocker, Supported: true, Available: true}},
	}
	policy := shared.Policy{
		Version:    7,
		Collectors: []shared.CollectorPolicy{{Name: shared.CollectorDocker, Enabled: true, IntervalSeconds: 60}},
	}

	cases := []struct {
		name  string
		save  func() error
		check func(*testing.T)
	}{
		{
			name: "SaveStatus",
			save: func() error { return store.SaveStatus(system.Id, status) },
			check: func(t *testing.T) {
				got, err := store.GetStatus(system.Id)
				require.NoError(t, err)
				require.Equal(t, status, got)
			},
		},
		{
			name: "SaveCapabilities",
			save: func() error { return store.SaveCapabilities(system.Id, cache) },
			check: func(t *testing.T) {
				got, err := store.GetCapabilities(system.Id)
				require.NoError(t, err)
				require.Equal(t, &cache, got)
			},
		},
		{
			name: "SaveOverride",
			save: func() error { return store.SaveOverride(system.Id, &policy) },
			check: func(t *testing.T) {
				got, err := store.GetOverride(system.Id)
				require.NoError(t, err)
				require.Equal(t, &policy, got)
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setSystemStatusInfoTags(t, hub, system.Id, "up", "{}", "[]")

			hookEntered := make(chan struct{}, 1)
			release := make(chan struct{})
			var releaseOnce sync.Once
			releaseHook := func() { releaseOnce.Do(func() { close(release) }) }
			t.Cleanup(releaseHook)
			hub.OnRecordUpdate("systems").BindFunc(func(e *core.RecordEvent) error {
				select {
				case hookEntered <- struct{}{}:
				default:
				}
				<-release
				return e.Next()
			})

			errCh := make(chan error, 1)
			go func() { errCh <- tc.save() }()

			var saveErr error
			select {
			case <-hookEntered:
				// Full-record save: the update hook runs before the database write.
				setSystemStatusInfoTags(t, hub, system.Id, "down", `{"cpu":99}`, `["x"]`)
				releaseHook()
				saveErr = <-errCh
			case saveErr = <-errCh:
				// Targeted write completed without hooks; apply the concurrent update after it.
				setSystemStatusInfoTags(t, hub, system.Id, "down", `{"cpu":99}`, `["x"]`)
			case <-time.After(time.Second):
				releaseHook()
				t.Fatal("timed out waiting for system save")
			}
			require.NoError(t, saveErr)
			tc.check(t)

			record, err := hub.FindRecordById("systems", system.Id)
			require.NoError(t, err)
			require.Equal(t, "down", record.GetString("status"), "config write must not revert concurrent status")
			var info struct {
				Cpu float64 `json:"cpu"`
			}
			require.NoError(t, record.UnmarshalJSONField("info", &info))
			require.Equal(t, 99.0, info.Cpu, "config write must not revert concurrent info")
			var tags []string
			require.NoError(t, record.UnmarshalJSONField("tags", &tags))
			require.Equal(t, []string{"x"}, tags, "config write must not revert concurrent tags")
		})
	}
}

func TestConfigWriteMissingSystemReturnsError(t *testing.T) {
	hub, user := tests.GetHubWithUser(t)
	defer hub.Cleanup()
	store := hubconfig.NewStore(hub)
	system := createPolicyTestSystem(t, hub, user.Id)
	validPolicy := shared.Policy{
		Version:    1,
		Collectors: []shared.CollectorPolicy{{Name: shared.CollectorDocker, Enabled: true, IntervalSeconds: 60}},
	}
	invalidPolicy := shared.Policy{
		Version:    1,
		Collectors: []shared.CollectorPolicy{{Name: "unknownCollector", Enabled: true}},
	}

	t.Run("SaveStatus missing system", func(t *testing.T) {
		err := store.SaveStatus("missing-system-id", shared.Status{AppliedVersion: 1})
		require.ErrorIs(t, err, sql.ErrNoRows)
	})

	t.Run("SaveCapabilities missing system", func(t *testing.T) {
		err := store.SaveCapabilities("missing-system-id", shared.CapabilityCache{DiscoverySupported: true})
		require.ErrorIs(t, err, sql.ErrNoRows)
	})

	t.Run("SaveOverride missing system with nil policy", func(t *testing.T) {
		err := store.SaveOverride("missing-system-id", nil)
		require.ErrorIs(t, err, sql.ErrNoRows)
	})

	t.Run("SaveOverride missing system with valid policy", func(t *testing.T) {
		err := store.SaveOverride("missing-system-id", &validPolicy)
		require.ErrorIs(t, err, sql.ErrNoRows)
	})

	t.Run("SaveOverride missing system with invalid policy returns not found", func(t *testing.T) {
		err := store.SaveOverride("missing-system-id", &invalidPolicy)
		require.ErrorIs(t, err, sql.ErrNoRows)
	})

	t.Run("SaveOverride existing system with invalid policy returns validation error", func(t *testing.T) {
		err := store.SaveOverride(system.Id, &invalidPolicy)
		require.Error(t, err)
		require.NotErrorIs(t, err, sql.ErrNoRows)
		require.ErrorContains(t, err, "unsupported collector")
	})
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
