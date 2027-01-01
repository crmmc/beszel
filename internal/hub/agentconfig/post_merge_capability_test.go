package agentconfig

import (
	"testing"

	shared "github.com/henrygd/beszel/internal/entities/agentconfig"
	"github.com/stretchr/testify/require"
)

// TestPostMergeCapability covers agents that acknowledge only the collectors they
// know: an old fork agent (0.18.7) reports docker and systemd and nothing else.
func TestPostMergeCapability(t *testing.T) {
	policy := shared.BuiltInDefault()
	policy.Version = 7
	oldAck := shared.Status{AppliedVersion: policy.Version, Collectors: []shared.CollectorStatus{
		{Name: shared.CollectorDocker, State: shared.StateApplied},
		{Name: shared.CollectorSystemd, State: shared.StateApplied},
	}}
	caches := map[string]*shared.CapabilityCache{
		"unknown capabilities": nil,
		"version-gated capabilities": {
			DiscoverySupported: false, AgentVersion: "0.18.7",
			Reason: "agent version 0.18.7 does not support capability discovery (requires 0.22.0+)",
		},
	}
	for name, cache := range caches {
		t.Run(name, func(t *testing.T) {
			byName := statusByName(DeriveStatus(policy, cache, oldAck))
			require.Equal(t, shared.StateApplied, byName[shared.CollectorDocker].State)
			require.Equal(t, shared.StateApplied, byName[shared.CollectorSystemd].State)
			for _, collector := range policy.Collectors {
				if collector.Name == shared.CollectorDocker || collector.Name == shared.CollectorSystemd {
					continue
				}
				require.Equal(t, shared.StateUnsupported, byName[collector.Name].State, collector.Name)
			}
		})
	}

	t.Run("full ack stays applied", func(t *testing.T) {
		ack := shared.Status{AppliedVersion: policy.Version}
		for _, collector := range policy.Collectors {
			ack.Collectors = append(ack.Collectors, shared.CollectorStatus{Name: collector.Name, State: shared.StateApplied})
		}
		for _, collector := range DeriveStatus(policy, nil, ack).Collectors {
			require.Equal(t, shared.StateApplied, collector.State, collector.Name)
		}
	})

	t.Run("ack of an older version stays pending", func(t *testing.T) {
		stale := oldAck
		stale.AppliedVersion = policy.Version - 1
		require.Equal(t, shared.StatePending, statusByName(DeriveStatus(policy, nil, stale))[shared.CollectorGPU].State)
	})

	t.Run("never synced stays applied", func(t *testing.T) {
		for _, collector := range DeriveStatus(shared.BuiltInDefault(), nil, shared.Status{}).Collectors {
			require.Equal(t, shared.StateApplied, collector.State, collector.Name)
		}
	})
}

func statusByName(status shared.Status) map[string]shared.CollectorStatus {
	byName := make(map[string]shared.CollectorStatus, len(status.Collectors))
	for _, collector := range status.Collectors {
		byName[collector.Name] = collector
	}
	return byName
}
