package agentconfig

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCollectorRegistry(t *testing.T) {
	definitions := CollectorDefinitions()
	require.Len(t, definitions, 15)
	require.Equal(t, CollectorDocker, definitions[0].Name)
	require.Equal(t, CollectorNetworkMonitors, definitions[len(definitions)-1].Name)
	for _, definition := range definitions {
		require.True(t, IsSupportedCollector(definition.Name))
		if definition.Parent != "" {
			_, ok := FindDefinition(definition.Parent)
			require.True(t, ok, "parent %s must exist", definition.Parent)
		}
	}
}

func TestValidatePolicy(t *testing.T) {
	require.NoError(t, ValidatePolicy(BuiltInDefault(), false))
	partial := Policy{Collectors: []CollectorPolicy{{Name: CollectorDocker, Enabled: true, IntervalSeconds: 60}}}
	require.NoError(t, ValidatePolicy(partial, true))
	require.Error(t, ValidatePolicy(partial, false))

	duplicate := BuiltInDefault()
	duplicate.Collectors = append(duplicate.Collectors, duplicate.Collectors[0])
	require.Error(t, ValidatePolicy(duplicate, false))

	unknown := BuiltInDefault()
	unknown.Collectors[0].Name = "future"
	require.Error(t, ValidatePolicy(unknown, false))

	zero := BuiltInDefault()
	zero.Collectors[0].IntervalSeconds = 0
	require.Error(t, ValidatePolicy(zero, false))

	toggleWithInterval := BuiltInDefault()
	for i := range toggleWithInterval.Collectors {
		if toggleWithInterval.Collectors[i].Name == CollectorGPU {
			toggleWithInterval.Collectors[i].IntervalSeconds = 10
		}
	}
	require.Error(t, ValidatePolicy(toggleWithInterval, false))
}

func TestOverlayPolicyPreservesMissingCollectors(t *testing.T) {
	base := BuiltInDefault()
	for i := range base.Collectors {
		if base.Collectors[i].Name == CollectorGPU {
			base.Collectors[i].Enabled = false
		}
	}
	result := OverlayPolicy(base, Policy{Version: 2, Collectors: []CollectorPolicy{{Name: CollectorDocker, Enabled: false, IntervalSeconds: 90}}})
	require.Equal(t, uint64(2), result.Version)
	require.False(t, FindCollector(result, CollectorDocker).Enabled)
	require.False(t, FindCollector(result, CollectorGPU).Enabled)
	require.True(t, FindCollector(result, CollectorSystemd).Enabled)
}

func TestHashProcessPatternsIsDeterministic(t *testing.T) {
	first := HashProcessPatterns([]string{"nginx", "redis"})
	second := HashProcessPatterns([]string{"redis", "nginx"})
	require.Equal(t, first, second)
	require.NotEqual(t, first, HashProcessPatterns([]string{"nginx"}))
	require.NotEmpty(t, first)
}
