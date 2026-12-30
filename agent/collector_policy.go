package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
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
	state := &collectorPolicyState{dataDir: dataDir}
	filePolicy, found, err := state.loadFile()
	if err == nil && found {
		policy, normalized, loadErrors := state.normalizeLoadedPolicy(filePolicy)
		state.policy = policy
		state.status = state.buildStatus(policy, nil, nil)
		state.status.Errors = append(state.status.Errors, loadErrors...)
		if normalized {
			if saveErr := state.savePolicy(policy); saveErr != nil {
				state.status.Errors = append(state.status.Errors, shared.ConfigError{Message: saveErr.Error()})
			}
		}
		return state
	}

	state.policy = seedPolicy()
	state.status = state.buildStatus(state.policy, nil, nil)
	if err != nil {
		state.status.Errors = append(state.status.Errors, shared.ConfigError{Message: err.Error()})
		return state
	}
	if saveErr := state.savePolicy(state.policy); saveErr != nil {
		state.status.Errors = append(state.status.Errors, shared.ConfigError{Message: saveErr.Error()})
	}
	return state
}

func (s *collectorPolicyState) Apply(policy shared.Policy) shared.Status {
	status, _ := s.ApplyWithResult(policy)
	return status
}

func (s *collectorPolicyState) ApplyWithResult(policy shared.Policy) (shared.Status, bool) {
	s.Lock()
	defer s.Unlock()

	previous := s.status
	next, invalid, changed := s.overlayIncomingPolicy(policy)
	nextStatus := s.buildStatus(next, &previous, invalid)
	if !changed {
		s.status = nextStatus
		return nextStatus, true
	}
	if err := s.savePolicy(next); err != nil {
		previous.Errors = append(previous.Errors, shared.ConfigError{Message: err.Error()})
		return previous, false
	}
	s.policy = next
	s.status = nextStatus
	return nextStatus, true
}

func (s *collectorPolicyState) Status() shared.Status {
	s.RLock()
	defer s.RUnlock()
	return s.status
}

func (s *collectorPolicyState) Policy() shared.Policy {
	s.RLock()
	defer s.RUnlock()
	return clonePolicy(s.policy)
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
	return shared.CollectorPolicy{Name: name}
}

func (s *collectorPolicyState) loadFile() (shared.Policy, bool, error) {
	if s.dataDir == "" {
		return shared.Policy{}, false, nil
	}
	data, err := os.ReadFile(filepath.Join(s.dataDir, agentPolicyFile))
	if errors.Is(err, os.ErrNotExist) {
		return shared.Policy{}, false, nil
	}
	if err != nil {
		return shared.Policy{}, true, fmt.Errorf("load collector policy: %w", err)
	}
	var policy shared.Policy
	if err := json.Unmarshal(data, &policy); err != nil {
		return shared.Policy{}, true, fmt.Errorf("decode collector policy: %w", err)
	}
	return policy, true, nil
}

func (s *collectorPolicyState) normalizeLoadedPolicy(filePolicy shared.Policy) (shared.Policy, bool, []shared.ConfigError) {
	seeds := seedPolicy()
	result := shared.Policy{Version: filePolicy.Version, ProcessPatterns: append([]string(nil), filePolicy.ProcessPatterns...)}
	normalized := false
	var loadErrors []shared.ConfigError
	for _, definition := range shared.CollectorDefinitions() {
		fileCollector := findCollector(filePolicy, definition.Name)
		seed := defaultCollectorFor(seeds, definition.Name)
		if fileCollector == nil {
			result.Collectors = append(result.Collectors, seed)
			normalized = true
			continue
		}
		if !validCollector(definition, *fileCollector) {
			loadErrors = append(loadErrors, shared.ConfigError{Collector: definition.Name, Message: "invalid collector policy in file"})
			result.Collectors = append(result.Collectors, seed)
			normalized = true
			continue
		}
		result.Collectors = append(result.Collectors, *fileCollector)
	}
	return result, normalized, loadErrors
}

func (s *collectorPolicyState) overlayIncomingPolicy(policy shared.Policy) (shared.Policy, map[string]string, bool) {
	next := clonePolicy(s.policy)
	invalid := make(map[string]string)
	changed := false
	validApplied := 0
	for _, incoming := range policy.Collectors {
		definition, known := shared.FindDefinition(incoming.Name)
		if !known {
			continue
		}
		if !validCollector(definition, incoming) {
			invalid[incoming.Name] = "invalid collector policy"
			continue
		}
		if collector := findCollector(next, incoming.Name); collector != nil {
			*collector = incoming
		} else {
			next.Collectors = append(next.Collectors, incoming)
		}
		validApplied++
		changed = true
	}
	if policy.ProcessPatternsSet || policy.ProcessPatterns != nil {
		next.ProcessPatterns = append([]string(nil), policy.ProcessPatterns...)
		changed = true
	}
	if policy.Version > 0 && (validApplied > 0 || len(policy.Collectors) == 0) {
		if next.Version != policy.Version {
			changed = true
		}
		next.Version = policy.Version
	}
	return normalizeFullPolicy(next), invalid, changed
}

func (s *collectorPolicyState) buildStatus(policy shared.Policy, previous *shared.Status, invalid map[string]string) shared.Status {
	status := shared.Status{
		AppliedVersion:      policy.Version,
		ProcessPatternsHash: shared.HashProcessPatterns(policy.ProcessPatterns),
	}
	previousByName := map[string]shared.CollectorStatus{}
	if previous != nil {
		previousByName = statusByName(*previous)
	}
	effectiveByParent := make(map[string]shared.CollectorPolicy, len(policy.Collectors))
	for _, definition := range shared.CollectorDefinitions() {
		desired := defaultCollectorFor(policy, definition.Name)
		collectorStatus := shared.CollectorStatus{Name: definition.Name, Desired: desired, Effective: desired, State: shared.StateApplied}
		if reason, isInvalid := invalid[definition.Name]; isInvalid {
			collectorStatus.State = shared.StateInvalid
			collectorStatus.Reason = reason
			if previousStatus, ok := previousByName[definition.Name]; ok {
				collectorStatus.Effective = previousStatus.Effective
			}
			status.Errors = append(status.Errors, shared.ConfigError{Collector: definition.Name, Message: reason})
		} else if !desired.Enabled {
			collectorStatus.State = shared.StateDisabled
		}
		if definition.Parent != "" {
			if parent, ok := effectiveByParent[definition.Parent]; ok && !parent.Enabled && collectorStatus.State != shared.StateInvalid {
				collectorStatus.State = shared.StateDisabled
				collectorStatus.Effective.Enabled = false
				collectorStatus.Reason = definition.Parent + " is disabled"
			}
		}
		effectiveByParent[definition.Name] = collectorStatus.Effective
		status.Collectors = append(status.Collectors, collectorStatus)
	}
	return status
}

func (s *collectorPolicyState) savePolicy(policy shared.Policy) error {
	if s.dataDir == "" {
		return nil
	}
	if err := os.MkdirAll(s.dataDir, 0755); err != nil {
		return fmt.Errorf("save collector policy: %w", err)
	}
	data, err := json.MarshalIndent(clonePolicy(policy), "", "  ")
	if err != nil {
		return fmt.Errorf("encode collector policy: %w", err)
	}
	tmp, err := os.CreateTemp(s.dataDir, ".collector-policy-*.tmp")
	if err != nil {
		return fmt.Errorf("save collector policy: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("save collector policy: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("save collector policy: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("save collector policy: %w", err)
	}
	if err := os.Rename(tmpName, filepath.Join(s.dataDir, agentPolicyFile)); err != nil {
		return fmt.Errorf("save collector policy: %w", err)
	}
	return nil
}

func seedPolicy() shared.Policy {
	policy := shared.BuiltInDefault()
	setCollectorSeed(&policy, shared.CollectorDocker, func(c *shared.CollectorPolicy) {
		if host, exists := utils.GetEnv("DOCKER_HOST"); exists && host == "" {
			c.Enabled = false
		}
		applyIntervalSeed(c, "DOCKER_INTERVAL")
	})
	setCollectorSeed(&policy, shared.CollectorDockerImageUpdates, func(c *shared.CollectorPolicy) {
		if value, _ := utils.GetEnv("DOCKER_IMAGE_CHECK"); strings.EqualFold(strings.TrimSpace(value), "false") {
			c.Enabled = false
		}
	})
	setCollectorSeed(&policy, shared.CollectorSystemd, func(c *shared.CollectorPolicy) {
		if value, _ := utils.GetEnv("SKIP_SYSTEMD"); strings.EqualFold(strings.TrimSpace(value), "true") {
			c.Enabled = false
		}
		applyIntervalSeed(c, "SYSTEMD_INTERVAL")
	})
	setCollectorSeed(&policy, shared.CollectorSystemdLogs, func(c *shared.CollectorPolicy) {
		if value, _ := utils.GetEnv("SKIP_SYSTEMD_LOGS"); strings.EqualFold(strings.TrimSpace(value), "true") {
			c.Enabled = false
		}
	})
	setCollectorSeed(&policy, shared.CollectorGPU, func(c *shared.CollectorPolicy) {
		if value, _ := utils.GetEnv("SKIP_GPU"); strings.EqualFold(strings.TrimSpace(value), "true") {
			c.Enabled = false
		}
	})
	setCollectorSeed(&policy, shared.CollectorWifi, func(c *shared.CollectorPolicy) {
		if value, _ := utils.GetEnv("SKIP_WIFI"); strings.EqualFold(strings.TrimSpace(value), "true") {
			c.Enabled = false
		}
	})
	setCollectorSeed(&policy, shared.CollectorSmart, func(c *shared.CollectorPolicy) {
		applyDurationIntervalSeed(c, "SMART_INTERVAL")
	})
	setCollectorSeed(&policy, shared.CollectorStoragePools, func(c *shared.CollectorPolicy) {
		applyDurationIntervalSeed(c, "ZFS_INTERVAL")
	})
	setCollectorSeed(&policy, shared.CollectorPackageUpdates, func(c *shared.CollectorPolicy) {
		value, exists := utils.GetEnv("PACKAGE_UPDATES_INTERVAL")
		if !exists {
			return
		}
		duration, err := time.ParseDuration(strings.TrimSpace(value))
		if err == nil && duration == 0 {
			c.Enabled = false
			return
		}
		if err == nil && duration > 0 {
			c.IntervalSeconds = uint32(duration.Seconds())
		}
	})
	return policy
}

func setCollectorSeed(policy *shared.Policy, name string, seed func(*shared.CollectorPolicy)) {
	if collector := findCollector(*policy, name); collector != nil {
		seed(collector)
	}
}

func applyIntervalSeed(collector *shared.CollectorPolicy, key string) {
	raw, exists := utils.GetEnv(key)
	if !exists {
		return
	}
	if seconds, err := parseIntervalSeconds(raw); err == nil {
		collector.IntervalSeconds = seconds
	}
}

func applyDurationIntervalSeed(collector *shared.CollectorPolicy, key string) {
	raw, exists := utils.GetEnv(key)
	if !exists {
		return
	}
	duration, err := time.ParseDuration(raw)
	if err == nil && duration > 0 {
		collector.IntervalSeconds = uint32(duration.Seconds())
	}
}

func parseIntervalSeconds(raw string) (uint32, error) {
	if seconds, err := strconv.ParseUint(strings.TrimSpace(raw), 10, 32); err == nil && seconds > 0 {
		return uint32(seconds), nil
	}
	duration, err := time.ParseDuration(strings.TrimSpace(raw))
	if err != nil || duration <= 0 {
		return 0, fmt.Errorf("invalid interval %q", raw)
	}
	return uint32(duration.Seconds()), nil
}

func normalizeFullPolicy(policy shared.Policy) shared.Policy {
	result := shared.Policy{Version: policy.Version, ProcessPatterns: append([]string(nil), policy.ProcessPatterns...)}
	for _, definition := range shared.CollectorDefinitions() {
		result.Collectors = append(result.Collectors, defaultCollectorFor(policy, definition.Name))
	}
	return result
}

func clonePolicy(policy shared.Policy) shared.Policy {
	result := policy
	result.Collectors = append([]shared.CollectorPolicy(nil), policy.Collectors...)
	result.ProcessPatterns = append([]string(nil), policy.ProcessPatterns...)
	return result
}

func defaultCollectorFor(policy shared.Policy, name string) shared.CollectorPolicy {
	if collector := findCollector(policy, name); collector != nil {
		return *collector
	}
	for _, definition := range shared.CollectorDefinitions() {
		if definition.Name == name {
			return shared.CollectorPolicy{Name: name, Enabled: definition.DefaultEnabled, IntervalSeconds: definition.DefaultIntervalSeconds}
		}
	}
	return shared.CollectorPolicy{Name: name}
}

func validCollector(definition shared.CollectorDefinition, collector shared.CollectorPolicy) bool {
	if definition.SupportsInterval {
		return collector.IntervalSeconds > 0
	}
	return collector.IntervalSeconds == 0
}

func findCollector(policy shared.Policy, name string) *shared.CollectorPolicy {
	for i := range policy.Collectors {
		if policy.Collectors[i].Name == name {
			return &policy.Collectors[i]
		}
	}
	return nil
}

func statusByName(status shared.Status) map[string]shared.CollectorStatus {
	collectors := make(map[string]shared.CollectorStatus, len(status.Collectors))
	for _, collector := range status.Collectors {
		collectors[collector.Name] = collector
	}
	return collectors
}
