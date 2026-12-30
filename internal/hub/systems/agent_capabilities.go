package systems

import (
	"context"
	"errors"
	"time"

	"github.com/henrygd/beszel/internal/common"
	shared "github.com/henrygd/beszel/internal/entities/agentconfig"
	hubconfig "github.com/henrygd/beszel/internal/hub/agentconfig"
)

func (sys *System) MarkAgentCapabilitiesForRefresh() {
	sys.capabilitiesNeedRefresh.Store(true)
}

func (sys *System) setAgentCapabilities(cache *shared.CapabilityCache) {
	sys.capabilitiesMu.Lock()
	defer sys.capabilitiesMu.Unlock()
	if cache == nil {
		sys.agentCapabilities = nil
		return
	}
	copy := *cache
	copy.Collectors = append([]shared.CollectorCapability(nil), cache.Collectors...)
	sys.agentCapabilities = &copy
}

func (sys *System) agentCapabilitiesSnapshot() *shared.CapabilityCache {
	sys.capabilitiesMu.RLock()
	defer sys.capabilitiesMu.RUnlock()
	if sys.agentCapabilities == nil {
		return nil
	}
	copy := *sys.agentCapabilities
	copy.Collectors = append([]shared.CollectorCapability(nil), sys.agentCapabilities.Collectors...)
	return &copy
}

func (sys *System) collectorAvailable(name string) bool {
	if !sys.agentConfigEnabled(name) {
		return false
	}
	cache := sys.agentCapabilitiesSnapshot()
	if cache == nil || !cache.DiscoverySupported {
		return true
	}
	for _, capability := range cache.Collectors {
		if capability.Name == name {
			return capability.Supported && capability.Available
		}
	}
	return true
}

func (sys *System) CollectorAvailable(name string) bool {
	return sys.collectorAvailable(name)
}

func (sys *System) RefreshAgentCapabilities(ctx context.Context) (err error) {
	if sys.manager == nil || sys.manager.hub == nil {
		return errors.New("system manager unavailable")
	}
	sys.capabilitiesRefreshMu.Lock()
	if done := sys.capabilitiesRefreshDone; done != nil {
		sys.capabilitiesRefreshMu.Unlock()
		select {
		case <-done:
			sys.capabilitiesRefreshMu.Lock()
			err = sys.capabilitiesRefreshErr
			sys.capabilitiesRefreshMu.Unlock()
			return err
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	done := make(chan struct{})
	sys.capabilitiesRefreshDone = done
	sys.capabilitiesRefreshMu.Unlock()
	defer func() {
		sys.capabilitiesRefreshMu.Lock()
		sys.capabilitiesRefreshErr = err
		sys.capabilitiesRefreshDone = nil
		close(done)
		sys.capabilitiesRefreshMu.Unlock()
	}()
	return sys.refreshAgentCapabilities(ctx)
}

func (sys *System) refreshAgentCapabilities(ctx context.Context) error {
	sys.capabilitiesNeedRefresh.Store(false)

	var report shared.CapabilityReport
	err := sys.request(ctx, common.GetAgentCapabilities, nil, &report)
	now := time.Now().Unix()
	if isUnsupportedAgentConfigError(err) {
		cache := shared.CapabilityCache{
			DiscoverySupported: false,
			Reason:             err.Error(),
			AgentVersion:       sys.getAgentVersion().String(),
			RefreshedAt:        now,
		}
		if saveErr := hubconfig.NewStore(sys.manager.hub).SaveCapabilities(sys.Id, cache); saveErr != nil {
			return saveErr
		}
		sys.setAgentCapabilities(&cache)
		return nil
	}
	if err != nil {
		return err
	}
	cache, err := buildCapabilityCache(report, sys.getAgentVersion().String(), now)
	if err != nil {
		return err
	}
	if err := hubconfig.NewStore(sys.manager.hub).SaveCapabilities(sys.Id, cache); err != nil {
		return err
	}
	sys.setAgentCapabilities(&cache)
	return nil
}

func buildCapabilityCache(report shared.CapabilityReport, agentVersion string, refreshedAt int64) (shared.CapabilityCache, error) {
	cache := shared.CapabilityCache{
		ProtocolVersion:    report.ProtocolVersion,
		AgentVersion:       agentVersion,
		DiscoverySupported: true,
		RefreshedAt:        refreshedAt,
	}
	seen := make(map[string]struct{}, len(report.Collectors))
	for _, capability := range report.Collectors {
		if !shared.IsSupportedCollector(capability.Name) {
			continue
		}
		if _, duplicate := seen[capability.Name]; duplicate {
			return shared.CapabilityCache{}, errors.New("duplicate capability " + capability.Name)
		}
		seen[capability.Name] = struct{}{}
		cache.Collectors = append(cache.Collectors, capability)
	}
	return cache, nil
}
