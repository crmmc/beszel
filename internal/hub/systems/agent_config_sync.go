package systems

import (
	"context"
	"strings"
	"time"

	"github.com/blang/semver"
	"github.com/henrygd/beszel"
	"github.com/henrygd/beszel/internal/common"
	shared "github.com/henrygd/beszel/internal/entities/agentconfig"
	hubconfig "github.com/henrygd/beszel/internal/hub/agentconfig"
)

var agentConfigSyncTimeout = 5 * time.Second

func (sys *System) markAgentConfigPending(advance bool) {
	if advance {
		sys.agentConfigGeneration.Add(1)
	}
	sys.agentConfigPending.Store(true)
}

func (sys *System) MarkAgentConfigPending() {
	sys.markAgentConfigPending(false)
}

func (sys *System) SyncAgentConfig(ctx context.Context) error {
	sys.markAgentConfigPending(true)
	return sys.syncAgentConfigLoop(ctx)
}

func (sys *System) syncAgentConfigIfNeeded() error {
	if sys.manager == nil || sys.manager.hub == nil || !sys.agentConfigPending.Load() {
		return nil
	}
	return sys.syncAgentConfigLoop(sys.ctx)
}

func (sys *System) SyncAgentConfigIfNeeded() error {
	return sys.syncAgentConfigIfNeeded()
}

func (sys *System) syncAgentConfigLoop(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, agentConfigSyncTimeout)
	defer cancel()
	sys.agentConfigSyncMu.Lock()
	defer sys.agentConfigSyncMu.Unlock()
	if sys.manager == nil || sys.manager.hub == nil {
		return nil
	}
	store := hubconfig.NewStore(sys.manager.hub)
	for sys.agentConfigPending.Load() {
		if err := ctx.Err(); err != nil {
			return err
		}
		generation := sys.agentConfigGeneration.Load()
		policy, err := store.Resolve(sys.Id)
		if err != nil {
			return err
		}
		sys.setAgentConfigPolicy(policy)
		status, err := store.GetStatus(sys.Id)
		if err != nil {
			return err
		}
		patternHash := shared.HashProcessPatterns(policy.ProcessPatterns)
		hashMatches := status.ProcessPatternsHash == patternHash
		if status.ProcessPatternsHash == "" && len(policy.ProcessPatterns) == 0 {
			hashMatches = true
		}
		needsSend := policy.Version > 0 || len(policy.ProcessPatterns) > 0 || !hashMatches || generation != sys.lastAgentConfigGen.Load()
		if !needsSend {
			if generation == sys.agentConfigGeneration.Load() {
				sys.agentConfigPending.Store(false)
			}
			return nil
		}
		terminal, err := sys.sendAgentConfig(ctx, store, policy)
		if err != nil {
			return err
		}
		if terminal {
			if generation == sys.agentConfigGeneration.Load() {
				sys.agentConfigPending.Store(false)
			}
			return nil
		}
		sys.lastAgentConfigGen.Store(generation)
		if generation == sys.agentConfigGeneration.Load() {
			sys.agentConfigPending.Store(false)
			return nil
		}
	}
	return nil
}

func (sys *System) sendAgentConfig(ctx context.Context, store hubconfig.Store, policy shared.Policy) (bool, error) {
	sentVersion := sys.getAgentVersion()
	action := common.SyncAgentConfig
	// Pre-merge fork agents only know action 6 (SyncAgentConfigLegacy), which
	// upstream agents from 0.18.9 use for GetZfsData.
	if !sentVersion.EQ(semver.Version{}) && sentVersion.LT(beszel.MinVersionZfsData) {
		action = common.SyncAgentConfigLegacy
	}

	var status shared.Status
	err := sys.request(ctx, action, policy, &status)
	if isUnsupportedAgentConfigError(err) {
		// A zero-version SSH system may learn its old fork version only during the
		// handshake triggered by this request; retry once with the legacy action.
		if action == common.SyncAgentConfig && sentVersion.EQ(semver.Version{}) {
			nowVersion := sys.getAgentVersion()
			if !nowVersion.EQ(semver.Version{}) && nowVersion.LT(beszel.MinVersionZfsData) {
				status = shared.Status{}
				retryErr := sys.request(ctx, common.SyncAgentConfigLegacy, policy, &status)
				if retryErr == nil {
					return false, store.SaveStatus(sys.Id, status)
				}
				if !isUnsupportedAgentConfigError(retryErr) {
					return false, retryErr
				}
				err = retryErr
			}
		}
		status = unsupportedAgentConfigStatus(policy, err.Error())
		return true, store.SaveStatus(sys.Id, status)
	}
	if err != nil {
		return false, err
	}
	return false, store.SaveStatus(sys.Id, status)
}

func (sys *System) setAgentConfigPolicy(policy shared.Policy) {
	sys.agentConfigPolicyMu.Lock()
	defer sys.agentConfigPolicyMu.Unlock()
	sys.agentConfigPolicy = cloneHubPolicy(policy)
}

func (sys *System) agentConfigPolicySnapshot() shared.Policy {
	sys.agentConfigPolicyMu.Lock()
	defer sys.agentConfigPolicyMu.Unlock()
	return cloneHubPolicy(sys.agentConfigPolicy)
}

func (sys *System) agentConfigEnabled(name string) bool {
	policy := sys.agentConfigPolicySnapshot()
	if len(policy.Collectors) == 0 {
		return true
	}
	for _, collector := range policy.Collectors {
		if collector.Name == name {
			return collector.Enabled
		}
	}
	return true
}

func (sys *System) AgentConfigEnabled(name string) bool {
	return sys.agentConfigEnabled(name)
}

func cloneHubPolicy(policy shared.Policy) shared.Policy {
	result := policy
	result.Collectors = append([]shared.CollectorPolicy(nil), policy.Collectors...)
	result.ProcessPatterns = append([]string(nil), policy.ProcessPatterns...)
	return result
}

func isUnsupportedAgentConfigError(err error) bool {
	if err == nil {
		return false
	}
	message := strings.ToLower(err.Error())
	return strings.Contains(message, "unknown action") || strings.Contains(message, "unsupported")
}

func unsupportedAgentConfigStatus(policy shared.Policy, reason string) shared.Status {
	status := shared.Status{AppliedVersion: policy.Version, ProcessPatternsHash: shared.HashProcessPatterns(policy.ProcessPatterns)}
	for _, collector := range policy.Collectors {
		status.Collectors = append(status.Collectors, shared.CollectorStatus{
			Name:      collector.Name,
			State:     shared.StateUnsupported,
			Desired:   collector,
			Effective: collector,
			Reason:    reason,
		})
	}
	return status
}
