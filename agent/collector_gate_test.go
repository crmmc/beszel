//go:build testing

package agent

import (
	"context"
	"errors"
	"testing"
	"time"

	shared "github.com/henrygd/beszel/internal/entities/agentconfig"
	"github.com/henrygd/beszel/internal/entities/container"
	"github.com/henrygd/beszel/internal/entities/monitor"
	"github.com/henrygd/beszel/internal/entities/system"
	"github.com/stretchr/testify/require"
)

func TestCollectorRuntimeGateDisablesBackgroundWork(t *testing.T) {
	state := newCollectorPolicyState(t.TempDir())
	policy := shared.BuiltInDefault()
	policy.Version = 1
	for i := range policy.Collectors {
		policy.Collectors[i].Enabled = false
	}
	state.Apply(policy)
	agent := &Agent{collectorPolicy: state}
	for _, definition := range shared.CollectorDefinitions() {
		require.False(t, agent.collectorEnabled(definition.Name), definition.Name)
	}

	policy.Version = 2
	for i := range policy.Collectors {
		policy.Collectors[i].Enabled = true
	}
	state.Apply(policy)
	for _, definition := range shared.CollectorDefinitions() {
		require.True(t, agent.collectorEnabled(definition.Name), definition.Name)
	}
}

func TestCollectorPolicyDisablesChildWithParent(t *testing.T) {
	state := newCollectorPolicyState(t.TempDir())
	policy := shared.BuiltInDefault()
	policy.Version = 1
	for i := range policy.Collectors {
		if policy.Collectors[i].Name == shared.CollectorDocker {
			policy.Collectors[i].Enabled = false
		}
	}
	status := state.Apply(policy)
	require.Equal(t, shared.StateDisabled, requireCollectorStatus(t, status, shared.CollectorDockerImageUpdates).State)
	require.False(t, state.effectivePolicy(shared.CollectorDockerImageUpdates).Enabled)
}

func TestCollectorPolicyUpdatesDetailIntervals(t *testing.T) {
	state := newCollectorPolicyState(t.TempDir())
	policy := shared.BuiltInDefault()
	policy.Version = 1
	for i := range policy.Collectors {
		switch policy.Collectors[i].Name {
		case shared.CollectorSmart:
			policy.Collectors[i].IntervalSeconds = 120
		case shared.CollectorStoragePools:
			policy.Collectors[i].IntervalSeconds = 180
		case shared.CollectorPackageUpdates:
			policy.Collectors[i].IntervalSeconds = 240
		}
	}
	state.Apply(policy)
	agent := &Agent{collectorPolicy: state, packageUpdates: &packageUpdatesManager{interval: time.Hour}}
	agent.applyCollectorPolicy()
	require.Equal(t, 120*time.Second, agent.systemDetails.SmartInterval)
	require.Equal(t, 180*time.Second, agent.systemDetails.ZfsInterval)
	require.Equal(t, 240*time.Second, agent.packageUpdates.interval)
	require.True(t, agent.detailsDirty)
}

func TestPackageUpdatesDisableCancelsInFlightCheck(t *testing.T) {
	started := make(chan struct{})
	canceled := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	pm := &packageUpdatesManager{
		name:     "test",
		interval: time.Hour,
		ctx:      ctx,
		cancel:   cancel,
		check: func(ctx context.Context) (packageUpdatesResult, error) {
			close(started)
			<-ctx.Done()
			close(canceled)
			return packageUpdatesResult{}, ctx.Err()
		},
	}
	pm.disabled.Store(false)
	pm.get(time.Now())
	<-started
	pm.SetEnabled(false)
	select {
	case <-canceled:
	case <-time.After(time.Second):
		t.Fatal("package update check was not canceled")
	}
	require.Empty(t, pm.list().Packages)
}

func TestMonitorManagerSetEnabledRetainsConfigs(t *testing.T) {
	pm := newMonitorManagerWithProbe(func(context.Context, monitor.Config) (int64, error) { return 1, nil })
	cfg := monitor.Config{ID: "test", Interval: 60}
	pm.SyncMonitors([]monitor.Config{cfg})
	require.Contains(t, pm.monitors, cfg.ID)

	pm.SetEnabled(false)
	require.Empty(t, pm.monitors)
	require.Contains(t, pm.configs, cfg.ID)
	require.Nil(t, pm.GetResults(60000))

	pm.SetEnabled(true)
	require.Contains(t, pm.monitors, cfg.ID)
	pm.Stop()
}

func TestGPUManagerApplyPolicyClearsOutput(t *testing.T) {
	gm := &GPUManager{
		GpuDataMap:                map[string]*system.GPUData{"0": {Name: "gpu"}},
		lastAvgData:               map[string]system.GPUData{"0": {Name: "gpu"}},
		lastSnapshots:             map[uint16]map[string]*gpuSnapshot{60000: {"0": {count: 1}}},
		intelSysfsEnergySnapshots: map[string]intelSysfsEnergySnapshot{"0": {}},
	}
	gm.disabled.Store(false)
	gm.ApplyPolicy(false)
	require.Nil(t, gm.GetCurrentData(60000))
	require.Empty(t, gm.GpuDataMap)
	require.Empty(t, gm.lastSnapshots)
	require.Empty(t, gm.intelSysfsEnergySnapshots)
}

func TestGPUManagerCapabilityReportsStartFailure(t *testing.T) {
	gm := &GPUManager{}
	gm.setGPUAvailable(true, "")
	gm.setStartError(errors.New("no configured GPU collectors are available"))

	supported, available, reason := gm.capability()
	require.True(t, supported)
	require.False(t, available)
	require.Contains(t, reason, "no configured GPU collectors")
}

func TestGPUManagerCapabilityReportsUnavailableWhenDisabled(t *testing.T) {
	gm := &GPUManager{}
	gm.setGPUAvailable(false, noGPUFoundMsg)
	gm.disabled.Store(true)

	supported, available, reason := gm.capability()
	require.True(t, supported)
	require.False(t, available)
	require.Equal(t, noGPUFoundMsg, reason)
}

func TestDockerManagerResetRuntimeStats(t *testing.T) {
	dm := &dockerManager{
		lastStats:         []*container.Stats{{}},
		containerStatsMap: map[string]*container.Stats{"ctr": {}},
		validIds:          map[string]struct{}{"ctr": {}},
		lastCpuContainer:  map[uint16]map[string]uint64{60000: {"ctr": 1}},
		lastBlockIO:       map[uint16]map[string]blockIOSample{60000: {"ctr": {}}},
		hasBlockIO:        true,
	}

	dm.resetRuntimeStats()

	require.Nil(t, dm.lastStats)
	require.Empty(t, dm.containerStatsMap)
	require.Nil(t, dm.validIds)
	require.Empty(t, dm.lastCpuContainer)
	require.Empty(t, dm.lastBlockIO)
	require.False(t, dm.hasBlockIO)
}
