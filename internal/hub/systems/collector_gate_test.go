//go:build testing

package systems

import (
	"testing"

	shared "github.com/henrygd/beszel/internal/entities/agentconfig"
	"github.com/stretchr/testify/require"
)

func TestSmartAndStorageSchedulersRespectPolicy(t *testing.T) {
	system := &System{manager: &SystemManager{}}
	policy := shared.BuiltInDefault()
	for i := range policy.Collectors {
		switch policy.Collectors[i].Name {
		case shared.CollectorSmart, shared.CollectorStoragePools:
			policy.Collectors[i].Enabled = false
		}
	}
	system.setAgentConfigPolicy(policy)

	require.ErrorIs(t, system.FetchAndSaveSmartDevices(), errCollectorDisabled)
	require.ErrorIs(t, system.FetchAndSaveZfsPools(false), errCollectorDisabled)
}

func TestSmartSchedulerRespectsUnavailableCapability(t *testing.T) {
	system := &System{manager: &SystemManager{}}
	system.setAgentConfigPolicy(shared.BuiltInDefault())
	system.setAgentCapabilities(&shared.CapabilityCache{
		DiscoverySupported: true,
		Collectors: []shared.CollectorCapability{{
			Name: shared.CollectorSmart, Supported: true, Available: false, Reason: "no device",
		}},
	})
	require.False(t, system.collectorAvailable(shared.CollectorSmart))
	require.ErrorIs(t, system.FetchAndSaveSmartDevices(), errCollectorDisabled)
}
