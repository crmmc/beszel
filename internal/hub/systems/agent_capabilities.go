package systems

import (
	"context"
	"errors"
	"time"

	"github.com/blang/semver"
	"github.com/henrygd/beszel"
	"github.com/henrygd/beszel/internal/common"
	shared "github.com/henrygd/beszel/internal/entities/agentconfig"
	hubconfig "github.com/henrygd/beszel/internal/hub/agentconfig"
)

var capabilityRefreshInterval = 5 * time.Minute

const capabilityRefreshTimeout = 5 * time.Second

func (sys *System) MarkAgentCapabilitiesForRefresh() {
	sys.capabilitiesNeedRefresh.Store(true)
}

func hasUnavailableCollector(cache *shared.CapabilityCache) bool {
	if cache == nil || !cache.DiscoverySupported {
		return false
	}
	for _, capability := range cache.Collectors {
		if capability.Supported && !capability.Available {
			return true
		}
	}
	return false
}

func (sys *System) agentCapabilitiesRefreshDue() bool {
	cache := sys.agentCapabilitiesSnapshot()
	if !hasUnavailableCollector(cache) {
		return false
	}
	lastCheck := cache.RefreshedAt * int64(time.Second)
	if lastAttempt := sys.capabilitiesLastAttempt.Load(); lastAttempt > lastCheck {
		lastCheck = lastAttempt
	}
	return time.Now().UnixNano()-lastCheck >= int64(capabilityRefreshInterval)
}

// maybeRefreshAgentCapabilities refreshes the capability cache in the background
// when the connect-time flag is set or the periodic backstop is due. Collectors
// whose prerequisite is fixed at agent startup (for example SMART when smartctl
// was missing when the agent started) may still require an agent restart before
// a refresh reports them as available.
func (sys *System) maybeRefreshAgentCapabilities() {
	if sys.capabilitiesNeedRefresh.Swap(false) || sys.agentCapabilitiesRefreshDue() {
		go func() {
			ctx, cancel := context.WithTimeout(sys.ctx, capabilityRefreshTimeout)
			defer cancel()
			if err := sys.RefreshAgentCapabilities(ctx); err != nil {
				sys.manager.hub.Logger().Debug("Agent capability refresh failed", "system", sys.Id, "err", err)
			}
		}()
	}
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
	sys.capabilitiesLastAttempt.Store(time.Now().UnixNano())

	if version := sys.getAgentVersion(); !version.EQ(semver.Version{}) && version.LT(beszel.MinVersionAgentCapabilities) {
		reason := "agent version " + version.String() + " does not support capability discovery (requires " + beszel.MinVersionAgentCapabilities.String() + "+)"
		return sys.saveUnsupportedCapabilities(reason, time.Now().Unix())
	}

	var report shared.CapabilityReport
	err := sys.request(ctx, common.GetAgentCapabilities, nil, &report)
	now := time.Now().Unix()
	if isUnsupportedAgentConfigError(err) {
		return sys.saveUnsupportedCapabilities(err.Error(), now)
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

func (sys *System) saveUnsupportedCapabilities(reason string, refreshedAt int64) error {
	cache := shared.CapabilityCache{
		DiscoverySupported: false,
		Reason:             reason,
		AgentVersion:       sys.getAgentVersion().String(),
		RefreshedAt:        refreshedAt,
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
