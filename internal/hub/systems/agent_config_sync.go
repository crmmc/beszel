package systems

import (
	"context"
	"strings"
	"time"

	"github.com/henrygd/beszel/internal/common"
	shared "github.com/henrygd/beszel/internal/entities/agentconfig"
	hubconfig "github.com/henrygd/beszel/internal/hub/agentconfig"
)

const agentConfigSyncTimeout = 5 * time.Second

func (sys *System) SyncAgentConfig(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	policy, err := hubconfig.NewStore(sys.manager.hub).Resolve(sys.Id)
	if err != nil {
		return err
	}
	return sys.syncAgentConfig(ctx, policy)
}

func (sys *System) syncAgentConfigIfNeeded() error {
	if sys.manager == nil || sys.manager.hub == nil {
		return nil
	}
	policy, err := hubconfig.NewStore(sys.manager.hub).Resolve(sys.Id)
	if err != nil || policy.Version == 0 || policy.Version <= sys.lastAgentConfigVersion {
		return err
	}
	ctx, cancel := context.WithTimeout(sys.ctx, agentConfigSyncTimeout)
	defer cancel()
	return sys.syncAgentConfig(ctx, policy)
}

func (sys *System) syncAgentConfig(ctx context.Context, policy shared.Policy) error {
	var status shared.Status
	err := sys.request(ctx, common.SyncAgentConfig, policy, &status)
	store := hubconfig.NewStore(sys.manager.hub)
	if isUnsupportedAgentConfigError(err) {
		status = unsupportedAgentConfigStatus(policy, err.Error())
		sys.lastAgentConfigVersion = policy.Version
		return store.SaveStatus(sys.Id, status)
	}
	if err != nil {
		return err
	}
	sys.lastAgentConfigVersion = policy.Version
	return store.SaveStatus(sys.Id, status)
}

func isUnsupportedAgentConfigError(err error) bool {
	if err == nil {
		return false
	}
	message := strings.ToLower(err.Error())
	return strings.Contains(message, "unknown action") || strings.Contains(message, "unsupported")
}

func unsupportedAgentConfigStatus(policy shared.Policy, reason string) shared.Status {
	status := shared.Status{AppliedVersion: policy.Version}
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
