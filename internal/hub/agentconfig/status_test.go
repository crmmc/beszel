package agentconfig

import (
	"testing"

	shared "github.com/henrygd/beszel/internal/entities/agentconfig"
	"github.com/stretchr/testify/require"
)

func TestDeriveCollectorStatus(t *testing.T) {
	policy := shared.BuiltInDefault()
	policy.Version = 2
	policy.Collectors[0].Enabled = false
	capabilities := &shared.CapabilityCache{DiscoverySupported: true, Collectors: []shared.CollectorCapability{
		{Name: shared.CollectorDocker, Supported: true, Available: true},
		{Name: shared.CollectorDockerImageUpdates, Supported: true, Available: true},
		{Name: shared.CollectorSystemd, Supported: false, Reason: "no systemd"},
		{Name: shared.CollectorGPU, Supported: true, Available: false, Reason: "no GPU"},
		{Name: shared.CollectorSmart, Supported: true, Available: true},
	}}
	ack := shared.Status{AppliedVersion: 2, Collectors: []shared.CollectorStatus{
		{Name: shared.CollectorSystemdLogs, State: shared.StateInvalid, Reason: "bad"},
	}}
	status := DeriveStatus(policy, capabilities, ack)
	byName := map[string]shared.CollectorStatus{}
	for _, collector := range status.Collectors {
		byName[collector.Name] = collector
	}
	require.Equal(t, shared.StateDisabled, byName[shared.CollectorDocker].State)
	require.Equal(t, shared.StateDisabled, byName[shared.CollectorDockerImageUpdates].State)
	require.Equal(t, shared.StateUnsupported, byName[shared.CollectorSystemd].State)
	require.Equal(t, shared.StateInvalid, byName[shared.CollectorSystemdLogs].State)
	require.Equal(t, shared.StateUnavailable, byName[shared.CollectorGPU].State)
	require.Equal(t, shared.StateApplied, byName[shared.CollectorSmart].State)
	require.Equal(t, shared.StateUnsupported, byName[shared.CollectorSensors].State)
}

func TestDeriveCollectorStatusPendingAndLegacyFallback(t *testing.T) {
	policy := shared.BuiltInDefault()
	policy.Version = 5
	status := DeriveStatus(policy, nil, shared.Status{AppliedVersion: 4, Collectors: []shared.CollectorStatus{
		{Name: shared.CollectorDocker, State: shared.StateOverriddenByEnv, Desired: policy.Collectors[0], Effective: policy.Collectors[0]},
	}})
	byName := map[string]shared.CollectorStatus{}
	for _, collector := range status.Collectors {
		byName[collector.Name] = collector
	}
	require.Equal(t, shared.StateOverriddenByEnv, byName[shared.CollectorDocker].State)
	require.Equal(t, shared.StatePending, byName[shared.CollectorGPU].State)
}

func TestDeriveCollectorStatusParentBlock(t *testing.T) {
	policy := shared.BuiltInDefault()
	capabilities := &shared.CapabilityCache{DiscoverySupported: true, Collectors: []shared.CollectorCapability{
		{Name: shared.CollectorDocker, Supported: false, Reason: "no docker"},
		{Name: shared.CollectorDockerImageUpdates, Supported: true, Available: true},
	}}
	status := DeriveStatus(policy, capabilities, shared.Status{AppliedVersion: policy.Version})
	for _, collector := range status.Collectors {
		if collector.Name == shared.CollectorDockerImageUpdates {
			require.Equal(t, shared.StateUnsupported, collector.State)
			require.Contains(t, collector.Reason, shared.CollectorDocker)
			return
		}
	}
	t.Fatal("docker image update status not found")
}
