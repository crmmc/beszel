//go:build testing

package agent

import (
	"testing"

	"github.com/fxamacker/cbor/v2"
	"github.com/henrygd/beszel/internal/common"
	shared "github.com/henrygd/beszel/internal/entities/agentconfig"
	"github.com/stretchr/testify/require"
)

func TestGetAgentCapabilitiesReportsAllCollectors(t *testing.T) {
	agent := &Agent{collectorPolicy: newCollectorPolicyState(t.TempDir()), sensorConfig: &SensorConfig{}}
	report := agent.capabilityReport()
	require.Equal(t, uint32(1), report.ProtocolVersion)
	require.Len(t, report.Collectors, 15)
	for _, definition := range shared.CollectorDefinitions() {
		var found *shared.CollectorCapability
		for i := range report.Collectors {
			if report.Collectors[i].Name == definition.Name {
				found = &report.Collectors[i]
				break
			}
		}
		require.NotNil(t, found, definition.Name)
		if !found.Supported || !found.Available {
			require.NotEmpty(t, found.Reason, definition.Name)
		}
	}
}

func TestGetAgentCapabilitiesDoesNotStartDisabledCollectors(t *testing.T) {
	gm := &GPUManager{}
	gm.disabled.Store(true)
	agent := &Agent{gpuManager: gm, sensorConfig: &SensorConfig{}}
	report := agent.capabilityReport()
	var gpu shared.CollectorCapability
	for _, capability := range report.Collectors {
		if capability.Name == shared.CollectorGPU {
			gpu = capability
		}
	}
	require.True(t, gpu.Supported)
	require.True(t, gpu.Available)
	require.Nil(t, gm.GpuDataMap)
}

func TestAgentCapabilityReasonsRedactSecrets(t *testing.T) {
	const secret = "proxmox-secret-token"
	t.Setenv("PROXMOX_TOKEN", secret)
	agent := &Agent{sensorConfig: &SensorConfig{}}
	for _, capability := range agent.capabilityReport().Collectors {
		require.NotContains(t, capability.Reason, secret)
	}
}

func TestGetAgentCapabilitiesHandler(t *testing.T) {
	agent := &Agent{sensorConfig: &SensorConfig{}}
	handler := &GetAgentCapabilitiesHandler{}
	var response shared.CapabilityReport
	hctx := &HandlerContext{
		Agent:     agent,
		Request:   &common.HubRequest[cbor.RawMessage]{Action: common.GetAgentCapabilities},
		RequestID: new(uint32),
		SendResponse: func(data any, _ *uint32) error {
			response = data.(shared.CapabilityReport)
			return nil
		},
	}
	require.NoError(t, handler.Handle(hctx))
	require.Len(t, response.Collectors, 15)
}
