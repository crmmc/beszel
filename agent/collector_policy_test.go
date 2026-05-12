//go:build testing

package agent

import (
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

func TestCollectorPolicyPersistsAcceptedPolicy(t *testing.T) {
	state := newCollectorPolicyState(t.TempDir())
	policy := shared.Policy{
		Version: 42,
		Collectors: []shared.CollectorPolicy{
			{Name: shared.CollectorDocker, Enabled: false, IntervalSeconds: 90},
			{Name: shared.CollectorSystemd, Enabled: true, IntervalSeconds: 120},
		},
	}

	status := state.Apply(policy)
	reloaded := newCollectorPolicyState(state.dataDir)

	require.Equal(t, uint64(42), status.AppliedVersion)
	require.Equal(t, shared.CollectorPolicy{Name: shared.CollectorDocker, Enabled: false, IntervalSeconds: 90}, reloaded.DockerPolicy())
	require.Equal(t, shared.CollectorPolicy{Name: shared.CollectorSystemd, Enabled: true, IntervalSeconds: 120}, reloaded.SystemdPolicy())
}

func TestCollectorPolicyReportsSystemdEnvOverride(t *testing.T) {
	t.Setenv("BESZEL_AGENT_SKIP_SYSTEMD", "true")
	state := newCollectorPolicyState(t.TempDir())

	status := state.Apply(shared.BuiltInDefault())
	systemd := requireCollectorStatus(t, status, shared.CollectorSystemd)

	require.Equal(t, shared.StateOverriddenByEnv, systemd.State)
	require.False(t, systemd.Effective.Enabled)
}

func TestCollectorPolicyReportsDockerIntervalEnvOverride(t *testing.T) {
	t.Setenv("BESZEL_AGENT_DOCKER_HOST", "unix:///var/run/docker.sock")
	t.Setenv("BESZEL_AGENT_DOCKER_INTERVAL", "5m")
	state := newCollectorPolicyState(t.TempDir())

	status := state.Apply(shared.BuiltInDefault())
	docker := requireCollectorStatus(t, status, shared.CollectorDocker)

	require.Equal(t, shared.StateOverriddenByEnv, docker.State)
	require.Equal(t, uint32(300), docker.Effective.IntervalSeconds)
}

func TestCollectorPolicyReportsInvalidEnvOverride(t *testing.T) {
	t.Setenv("BESZEL_AGENT_DOCKER_HOST", "unix:///var/run/docker.sock")
	t.Setenv("BESZEL_AGENT_DOCKER_INTERVAL", "nope")
	state := newCollectorPolicyState(t.TempDir())

	status := state.Apply(shared.BuiltInDefault())
	docker := requireCollectorStatus(t, status, shared.CollectorDocker)

	require.Equal(t, shared.StateInvalid, docker.State)
	require.NotEmpty(t, status.Errors)
	require.Equal(t, shared.BuiltInDefault().Collectors[0], docker.Effective)
}

func TestSyncAgentConfigHandlerAppliesPolicy(t *testing.T) {
	policy := shared.Policy{
		Version: 77,
		Collectors: []shared.CollectorPolicy{
			{Name: shared.CollectorDocker, Enabled: false, IntervalSeconds: 80},
			{Name: shared.CollectorSystemd, Enabled: true, IntervalSeconds: 180},
		},
	}
	data, err := cbor.Marshal(policy)
	require.NoError(t, err)

	agent := &Agent{collectorPolicy: newCollectorPolicyState(t.TempDir())}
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
	require.Equal(t, uint32(80), agent.collectorPolicy.DockerPolicy().IntervalSeconds)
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
