//go:build testing

package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/fxamacker/cbor/v2"
	"github.com/henrygd/beszel/internal/common"
	shared "github.com/henrygd/beszel/internal/entities/agentconfig"
	"github.com/stretchr/testify/require"
)

func TestAgentConfigResponseUsesGenericData(t *testing.T) {
	requestID := uint32(12)
	response := newAgentResponse(shared.Status{}, &requestID)

	require.Equal(t, requestID, *response.Id)
	require.NotEmpty(t, response.Data)
	require.Nil(t, response.SystemData)
	require.Nil(t, response.Fingerprint)
}

func TestCollectorPolicyPersistsInitialSeed(t *testing.T) {
	t.Setenv("SKIP_GPU", "true")
	dir := t.TempDir()
	state := newCollectorPolicyState(dir)

	require.False(t, state.effectivePolicy(shared.CollectorGPU).Enabled)
	require.FileExists(t, filepath.Join(dir, agentPolicyFile))

	require.NoError(t, os.Unsetenv("SKIP_GPU"))
	reloaded := newCollectorPolicyState(dir)
	require.False(t, reloaded.effectivePolicy(shared.CollectorGPU).Enabled)
}

func TestCollectorPolicySeedsPackageUpdatesZeroDuration(t *testing.T) {
	t.Setenv("PACKAGE_UPDATES_INTERVAL", "0s")
	state := newCollectorPolicyState(t.TempDir())

	require.False(t, state.effectivePolicy(shared.CollectorPackageUpdates).Enabled)
}

func TestCollectorPolicyHubOverridesEnvSeed(t *testing.T) {
	t.Setenv("SKIP_GPU", "true")
	dir := t.TempDir()
	state := newCollectorPolicyState(dir)
	policy := shared.BuiltInDefault()
	policy.Version = 42

	status, persisted := state.ApplyWithResult(policy)
	require.True(t, persisted)
	require.Equal(t, uint64(42), status.AppliedVersion)
	require.True(t, state.effectivePolicy(shared.CollectorGPU).Enabled)

	reloaded := newCollectorPolicyState(dir)
	require.True(t, reloaded.effectivePolicy(shared.CollectorGPU).Enabled)
}

func TestCollectorPolicyOffThenOnReapplies(t *testing.T) {
	dir := t.TempDir()
	state := newCollectorPolicyState(dir)

	off := shared.BuiltInDefault()
	off.Version = 10
	for i := range off.Collectors {
		if off.Collectors[i].Name == shared.CollectorGPU {
			off.Collectors[i].Enabled = false
		}
	}
	status := state.Apply(off)
	require.False(t, requireCollectorStatus(t, status, shared.CollectorGPU).Effective.Enabled)
	require.False(t, state.effectivePolicy(shared.CollectorGPU).Enabled)

	on := shared.BuiltInDefault()
	on.Version = 11
	state.Apply(on)
	require.True(t, state.effectivePolicy(shared.CollectorGPU).Enabled)
	require.True(t, newCollectorPolicyState(dir).effectivePolicy(shared.CollectorGPU).Enabled)
}

func TestCollectorPolicyExpandsOldFileWithSeedOnce(t *testing.T) {
	dir := t.TempDir()
	old := shared.Policy{Version: 5, Collectors: []shared.CollectorPolicy{
		{Name: shared.CollectorDocker, Enabled: false, IntervalSeconds: 90},
		{Name: shared.CollectorSystemd, Enabled: true, IntervalSeconds: 120},
	}}
	data, err := json.MarshalIndent(old, "", "  ")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, agentPolicyFile), data, 0600))
	t.Setenv("SKIP_GPU", "true")

	state := newCollectorPolicyState(dir)
	require.False(t, state.effectivePolicy(shared.CollectorGPU).Enabled)
	require.False(t, state.effectivePolicy(shared.CollectorDocker).Enabled)

	require.NoError(t, os.Unsetenv("SKIP_GPU"))
	reloaded := newCollectorPolicyState(dir)
	require.False(t, reloaded.effectivePolicy(shared.CollectorGPU).Enabled)
}

func TestCollectorPolicyCorruptFileStays(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, agentPolicyFile)
	require.NoError(t, os.WriteFile(path, []byte("not json"), 0600))
	state := newCollectorPolicyState(dir)
	require.NotEmpty(t, state.Status().Errors)
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "not json", string(data))
}

func TestCollectorPolicyPersistsProcessPatterns(t *testing.T) {
	dir := t.TempDir()
	state := newCollectorPolicyState(dir)
	policy := shared.BuiltInDefault()
	policy.Version = 7
	policy.ProcessPatterns = []string{"nginx", "redis"}
	policy.ProcessPatternsSet = true
	status, persisted := state.ApplyWithResult(policy)
	require.True(t, persisted)
	require.Equal(t, shared.HashProcessPatterns(policy.ProcessPatterns), status.ProcessPatternsHash)

	reloaded := newCollectorPolicyState(dir)
	require.Equal(t, []string{"nginx", "redis"}, reloaded.Policy().ProcessPatterns)
}

func TestCollectorPolicyAtomicWritePreservesState(t *testing.T) {
	dir := t.TempDir()
	state := newCollectorPolicyState(dir)
	before := state.Policy()
	require.NoError(t, os.RemoveAll(dir))
	require.NoError(t, os.WriteFile(dir, []byte("block"), 0600))

	policy := before
	policy.Version = 99
	status, persisted := state.ApplyWithResult(policy)
	require.False(t, persisted)
	require.Equal(t, before.Version, status.AppliedVersion)
	require.Equal(t, before, state.Policy())
}

func TestCollectorPolicyWriteFailurePreservesPatterns(t *testing.T) {
	dir := t.TempDir()
	state := newCollectorPolicyState(dir)
	policy := shared.BuiltInDefault()
	policy.Version = 1
	policy.ProcessPatterns = []string{"old"}
	policy.ProcessPatternsSet = true
	state.Apply(policy)
	require.NoError(t, os.RemoveAll(dir))
	require.NoError(t, os.WriteFile(dir, []byte("block"), 0600))

	next := shared.BuiltInDefault()
	next.Version = 2
	next.ProcessPatterns = []string{"new"}
	next.ProcessPatternsSet = true
	_, persisted := state.ApplyWithResult(next)
	require.False(t, persisted)
	require.Equal(t, []string{"old"}, state.Policy().ProcessPatterns)
}

func TestSyncAgentConfigHandlerAppliesPolicy(t *testing.T) {
	policy := shared.BuiltInDefault()
	policy.Version = 77
	policy.ProcessPatterns = []string{"nginx"}
	policy.ProcessPatternsSet = true
	data, err := cbor.Marshal(policy)
	require.NoError(t, err)

	agent := &Agent{
		collectorPolicy: newCollectorPolicyState(t.TempDir()),
		processMonitor:  newProcessMonitor(),
	}
	handler := &SyncAgentConfigHandler{}
	var response shared.Status
	hctx := &HandlerContext{
		Agent:     agent,
		Request:   &common.HubRequest[cbor.RawMessage]{Action: common.SyncAgentConfig, Data: data},
		RequestID: new(uint32),
		SendResponse: func(data any, _ *uint32) error {
			response = data.(shared.Status)
			return nil
		},
	}

	require.NoError(t, handler.Handle(hctx))
	require.Equal(t, uint64(77), response.AppliedVersion)
	require.Equal(t, []string{"nginx"}, agent.processMonitor.raw)
}

func TestSyncAgentConfigIgnoresUnknownCollector(t *testing.T) {
	state := newCollectorPolicyState(t.TempDir())
	policy := shared.BuiltInDefault()
	policy.Version = 3
	policy.Collectors = append(policy.Collectors, shared.CollectorPolicy{Name: "futureCollector", Enabled: true})
	status, persisted := state.ApplyWithResult(policy)
	require.True(t, persisted)
	require.Len(t, status.Collectors, 15)
	require.NotContains(t, status.Collectors, shared.CollectorStatus{Name: "futureCollector"})
}

func TestSyncAgentConfigAcceptsLegacyPolicy(t *testing.T) {
	t.Setenv("SKIP_GPU", "true")
	state := newCollectorPolicyState(t.TempDir())
	policy := shared.Policy{Version: 4, Collectors: []shared.CollectorPolicy{
		{Name: shared.CollectorDocker, Enabled: false, IntervalSeconds: 90},
		{Name: shared.CollectorSystemd, Enabled: true, IntervalSeconds: 180},
	}}
	status, persisted := state.ApplyWithResult(policy)
	require.True(t, persisted)
	require.False(t, state.effectivePolicy(shared.CollectorDocker).Enabled)
	require.True(t, state.effectivePolicy(shared.CollectorSystemd).Enabled)
	require.False(t, state.effectivePolicy(shared.CollectorGPU).Enabled)
	require.Len(t, status.Collectors, 15)
}

func TestSyncAgentConfigClearsAndPreservesProcessPatterns(t *testing.T) {
	dir := t.TempDir()
	state := newCollectorPolicyState(dir)
	policy := shared.BuiltInDefault()
	policy.Version = 5
	policy.ProcessPatterns = []string{"nginx"}
	policy.ProcessPatternsSet = true
	state.Apply(policy)

	clear := shared.BuiltInDefault()
	clear.Version = 6
	clear.ProcessPatterns = []string{}
	clear.ProcessPatternsSet = true
	state.Apply(clear)
	require.Empty(t, newCollectorPolicyState(dir).Policy().ProcessPatterns)

	restore := shared.BuiltInDefault()
	restore.Version = 7
	restore.ProcessPatterns = []string{"redis"}
	restore.ProcessPatternsSet = true
	state.Apply(restore)

	preserve := shared.BuiltInDefault()
	preserve.Version = 8
	state.Apply(preserve)
	require.Equal(t, []string{"redis"}, newCollectorPolicyState(dir).Policy().ProcessPatterns)
}

func TestHandlerRegistryRegistersSyncAgentConfig(t *testing.T) {
	handler, exists := NewHandlerRegistry().GetHandler(common.SyncAgentConfig)

	require.True(t, exists)
	require.IsType(t, &SyncAgentConfigHandler{}, handler)
}

func requireCollectorStatus(t *testing.T, status shared.Status, name string) shared.CollectorStatus {
	t.Helper()
	for _, collector := range status.Collectors {
		if collector.Name == name {
			return collector
		}
	}
	t.Fatalf("collector status %q not found", name)
	return shared.CollectorStatus{}
}
