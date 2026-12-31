//go:build testing

package systems

import (
	"testing"

	shared "github.com/henrygd/beszel/internal/entities/agentconfig"
	"github.com/stretchr/testify/require"
)

func TestBuildCapabilityCacheValidation(t *testing.T) {
	cache, err := buildCapabilityCache(shared.CapabilityReport{
		ProtocolVersion: 1,
		Collectors: []shared.CollectorCapability{
			{Name: shared.CollectorSmart, Supported: true, Available: true},
			{Name: "futureCollector", Supported: true, Available: true},
		},
	}, "1.0.0", 100)
	require.NoError(t, err)
	require.Len(t, cache.Collectors, 1)
	require.Equal(t, shared.CollectorSmart, cache.Collectors[0].Name)

	_, err = buildCapabilityCache(shared.CapabilityReport{Collectors: []shared.CollectorCapability{
		{Name: shared.CollectorSmart}, {Name: shared.CollectorSmart},
	}}, "1.0.0", 100)
	require.Error(t, err)
}
