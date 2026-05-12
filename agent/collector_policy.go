package agent

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/henrygd/beszel/agent/utils"
	shared "github.com/henrygd/beszel/internal/entities/agentconfig"
)

const agentPolicyFile = "collector-policy.json"

type collectorPolicyState struct {
	sync.RWMutex
	dataDir string
	policy  shared.Policy
	status  shared.Status
}

func newCollectorPolicyState(dataDir string) *collectorPolicyState {
	state := &collectorPolicyState{
		dataDir: dataDir,
		policy:  shared.BuiltInDefault(),
	}
	state.load()
	state.status = state.buildStatus(state.policy)
	return state
}

func (s *collectorPolicyState) Apply(policy shared.Policy) shared.Status {
	s.Lock()
	defer s.Unlock()

	s.policy = normalizePolicy(policy)
	s.status = s.buildStatus(s.policy)
	if err := s.save(); err != nil {
		s.status.Errors = append(s.status.Errors, shared.ConfigError{Message: err.Error()})
	}
	return s.status
}

func (s *collectorPolicyState) Status() shared.Status {
	s.RLock()
	defer s.RUnlock()
	return s.status
}

func (s *collectorPolicyState) DockerPolicy() shared.CollectorPolicy {
	return s.effectivePolicy(shared.CollectorDocker)
}

func (s *collectorPolicyState) SystemdPolicy() shared.CollectorPolicy {
	return s.effectivePolicy(shared.CollectorSystemd)
}

func (s *collectorPolicyState) effectivePolicy(name string) shared.CollectorPolicy {
	s.RLock()
	defer s.RUnlock()
	for _, collector := range s.status.Collectors {
		if collector.Name == name {
			return collector.Effective
		}
	}
	return defaultCollector(name)
}

func (s *collectorPolicyState) load() {
	if s.dataDir == "" {
		return
	}
	data, err := os.ReadFile(filepath.Join(s.dataDir, agentPolicyFile))
	if err != nil {
		return
	}
	var policy shared.Policy
	if err := json.Unmarshal(data, &policy); err != nil {
		return
	}
	s.policy = normalizePolicy(policy)
}

func (s *collectorPolicyState) save() error {
	if s.dataDir == "" {
		return nil
	}
	if err := os.MkdirAll(s.dataDir, 0755); err != nil {
		return fmt.Errorf("save collector policy: %w", err)
	}
	data, err := json.MarshalIndent(s.policy, "", "  ")
	if err != nil {
		return fmt.Errorf("encode collector policy: %w", err)
	}
	return os.WriteFile(filepath.Join(s.dataDir, agentPolicyFile), data, 0600)
}

func (s *collectorPolicyState) buildStatus(policy shared.Policy) shared.Status {
	status := shared.Status{AppliedVersion: policy.Version}
	previous := statusByName(s.status)
	for _, desired := range policy.Collectors {
		collectorStatus := applyCollectorEnv(desired, previous[desired.Name])
		status.Collectors = append(status.Collectors, collectorStatus)
		if collectorStatus.State == shared.StateInvalid {
			status.Errors = append(status.Errors, shared.ConfigError{
				Collector: desired.Name,
				Message:   collectorStatus.Reason,
			})
		}
	}
	return status
}

func applyCollectorEnv(
	desired shared.CollectorPolicy,
	previous shared.CollectorStatus,
) shared.CollectorStatus {
	status := shared.CollectorStatus{
		Name:      desired.Name,
		State:     shared.StateApplied,
		Desired:   desired,
		Effective: desired,
	}
	switch desired.Name {
	case shared.CollectorDocker:
		applyDockerEnv(&status)
	case shared.CollectorSystemd:
		applySystemdEnv(&status)
	}
	if status.State == shared.StateInvalid && previous.Name == desired.Name {
		status.Effective = previous.Effective
	}
	return status
}

func applyDockerEnv(status *shared.CollectorStatus) {
	if dockerHost, exists := utils.GetEnv("DOCKER_HOST"); exists && dockerHost == "" {
		status.State = shared.StateOverriddenByEnv
		status.Effective.Enabled = false
		status.Reason = "DOCKER_HOST disables Docker collection"
	}
	applyIntervalEnv(status, "DOCKER_INTERVAL")
}

func applySystemdEnv(status *shared.CollectorStatus) {
	if skipSystemd, _ := utils.GetEnv("SKIP_SYSTEMD"); skipSystemd == "true" {
		status.State = shared.StateOverriddenByEnv
		status.Effective.Enabled = false
		status.Reason = "SKIP_SYSTEMD disables systemd collection"
	}
	applyIntervalEnv(status, "SYSTEMD_INTERVAL")
}

func applyIntervalEnv(status *shared.CollectorStatus, key string) {
	raw, exists := utils.GetEnv(key)
	if !exists {
		return
	}
	seconds, err := parseIntervalSeconds(raw)
	if err != nil {
		status.State = shared.StateInvalid
		status.Reason = fmt.Sprintf("%s: %s", key, err)
		return
	}
	status.State = shared.StateOverriddenByEnv
	status.Effective.IntervalSeconds = seconds
	if status.Reason == "" {
		status.Reason = key + " overrides interval"
	}
}

func parseIntervalSeconds(raw string) (uint32, error) {
	if seconds, err := strconv.ParseUint(raw, 10, 32); err == nil && seconds > 0 {
		return uint32(seconds), nil
	}
	duration, err := time.ParseDuration(raw)
	if err != nil || duration <= 0 {
		return 0, fmt.Errorf("invalid interval %q", raw)
	}
	return uint32(duration.Seconds()), nil
}

func normalizePolicy(policy shared.Policy) shared.Policy {
	normalized := shared.Policy{Version: policy.Version}
	for _, base := range shared.BuiltInDefault().Collectors {
		collector := mergeCollector(base, findCollector(policy, base.Name))
		normalized.Collectors = append(normalized.Collectors, collector)
	}
	return normalized
}

func mergeCollector(base shared.CollectorPolicy, override *shared.CollectorPolicy) shared.CollectorPolicy {
	if override == nil {
		return base
	}
	base.Enabled = override.Enabled
	if override.IntervalSeconds > 0 {
		base.IntervalSeconds = override.IntervalSeconds
	}
	return base
}

func findCollector(policy shared.Policy, name string) *shared.CollectorPolicy {
	for _, collector := range policy.Collectors {
		if collector.Name == name {
			return &collector
		}
	}
	return nil
}

func defaultCollector(name string) shared.CollectorPolicy {
	if collector := findCollector(shared.BuiltInDefault(), name); collector != nil {
		return *collector
	}
	return shared.CollectorPolicy{Name: name, Enabled: false}
}

func statusByName(status shared.Status) map[string]shared.CollectorStatus {
	collectors := make(map[string]shared.CollectorStatus, len(status.Collectors))
	for _, collector := range status.Collectors {
		collectors[collector.Name] = collector
	}
	return collectors
}
