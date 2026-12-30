package agentconfig

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
)

const (
	CollectorDocker             = "docker"
	CollectorDockerImageUpdates = "dockerImageUpdates"
	CollectorSystemd            = "systemd"
	CollectorSystemdLogs        = "systemdLogs"
	CollectorGPU                = "gpu"
	CollectorSensors            = "sensors"
	CollectorFans               = "fans"
	CollectorBattery            = "battery"
	CollectorWifi               = "wifi"
	CollectorSmart              = "smart"
	CollectorStoragePools       = "storagePools"
	CollectorPackageUpdates     = "packageUpdates"
	CollectorProxmox            = "proxmox"
	CollectorProcessMonitor     = "processMonitor"
	CollectorNetworkMonitors    = "networkMonitors"

	StateApplied         = "applied"
	StateOverriddenByEnv = "overridden_by_env"
	StateUnsupported     = "unsupported"
	StateInvalid         = "invalid"
	StateDisabled        = "disabled"
	StatePending         = "pending"
	StateUnavailable     = "unavailable"

	DefaultVersion uint64 = 0
)

type Policy struct {
	Version            uint64            `json:"version" cbor:"0,keyasint"`
	Collectors         []CollectorPolicy `json:"collectors" cbor:"1,keyasint"`
	ProcessPatterns    []string          `json:"processPatterns,omitempty" cbor:"2,keyasint,omitempty"`
	ProcessPatternsSet bool              `json:"-" cbor:"3,keyasint,omitempty"`
}

type CollectorPolicy struct {
	Name            string `json:"name" cbor:"0,keyasint"`
	Enabled         bool   `json:"enabled" cbor:"1,keyasint"`
	IntervalSeconds uint32 `json:"intervalSeconds" cbor:"2,keyasint"`
}

type Status struct {
	AppliedVersion      uint64            `json:"appliedVersion" cbor:"0,keyasint"`
	Collectors          []CollectorStatus `json:"collectors" cbor:"1,keyasint"`
	Errors              []ConfigError     `json:"errors,omitempty" cbor:"2,keyasint,omitempty"`
	ProcessPatternsHash string            `json:"processPatternsHash,omitempty" cbor:"3,keyasint,omitempty"`
}

type CollectorStatus struct {
	Name      string          `json:"name" cbor:"0,keyasint"`
	State     string          `json:"state" cbor:"1,keyasint"`
	Desired   CollectorPolicy `json:"desired" cbor:"2,keyasint"`
	Effective CollectorPolicy `json:"effective" cbor:"3,keyasint"`
	Reason    string          `json:"reason,omitempty" cbor:"4,keyasint,omitempty"`
}

type ConfigError struct {
	Collector string `json:"collector,omitempty" cbor:"0,keyasint,omitempty"`
	Message   string `json:"message" cbor:"1,keyasint"`
}

type CollectorDefinition struct {
	Name                   string
	DefaultEnabled         bool
	DefaultIntervalSeconds uint32
	SupportsInterval       bool
	Parent                 string
}

var collectorDefinitions = []CollectorDefinition{
	{Name: CollectorDocker, DefaultEnabled: true, DefaultIntervalSeconds: 60, SupportsInterval: true},
	{Name: CollectorDockerImageUpdates, DefaultEnabled: true, Parent: CollectorDocker},
	{Name: CollectorSystemd, DefaultEnabled: true, DefaultIntervalSeconds: 600, SupportsInterval: true},
	{Name: CollectorSystemdLogs, DefaultEnabled: true, Parent: CollectorSystemd},
	{Name: CollectorGPU, DefaultEnabled: true},
	{Name: CollectorSensors, DefaultEnabled: true},
	{Name: CollectorFans, DefaultEnabled: true},
	{Name: CollectorBattery, DefaultEnabled: true},
	{Name: CollectorWifi, DefaultEnabled: true},
	{Name: CollectorSmart, DefaultEnabled: true, DefaultIntervalSeconds: 3600, SupportsInterval: true},
	{Name: CollectorStoragePools, DefaultEnabled: true, DefaultIntervalSeconds: 3600, SupportsInterval: true},
	{Name: CollectorPackageUpdates, DefaultEnabled: true, DefaultIntervalSeconds: 3600, SupportsInterval: true},
	{Name: CollectorProxmox, DefaultEnabled: true},
	{Name: CollectorProcessMonitor, DefaultEnabled: true},
	{Name: CollectorNetworkMonitors, DefaultEnabled: true},
}

func CollectorDefinitions() []CollectorDefinition {
	return append([]CollectorDefinition(nil), collectorDefinitions...)
}

func FindDefinition(name string) (CollectorDefinition, bool) {
	for _, definition := range collectorDefinitions {
		if definition.Name == name {
			return definition, true
		}
	}
	return CollectorDefinition{}, false
}

func BuiltInDefault() Policy {
	policy := Policy{Version: DefaultVersion, Collectors: make([]CollectorPolicy, 0, len(collectorDefinitions))}
	for _, definition := range collectorDefinitions {
		policy.Collectors = append(policy.Collectors, CollectorPolicy{
			Name: definition.Name, Enabled: definition.DefaultEnabled, IntervalSeconds: definition.DefaultIntervalSeconds,
		})
	}
	return policy
}

func NormalizeFullPolicy(policy Policy) Policy {
	return OverlayPolicy(BuiltInDefault(), policy)
}

func OverlayPolicy(base Policy, override Policy) Policy {
	version := base.Version
	if override.Version > 0 {
		version = override.Version
	}
	result := Policy{Version: version, ProcessPatterns: base.ProcessPatterns, ProcessPatternsSet: base.ProcessPatternsSet}
	if override.ProcessPatternsSet || override.ProcessPatterns != nil {
		result.ProcessPatterns = append([]string(nil), override.ProcessPatterns...)
		result.ProcessPatternsSet = override.ProcessPatternsSet
	}
	for _, baseCollector := range NormalizeCollectorOrder(base.Collectors) {
		collector := baseCollector
		if overrideCollector := FindCollector(override, baseCollector.Name); overrideCollector != nil {
			collector = *overrideCollector
		}
		result.Collectors = append(result.Collectors, collector)
	}
	return result
}

func NormalizeCollectorOrder(collectors []CollectorPolicy) []CollectorPolicy {
	ordered := make([]CollectorPolicy, 0, len(collectorDefinitions))
	for _, definition := range collectorDefinitions {
		if collector := findCollectorInList(collectors, definition.Name); collector != nil {
			ordered = append(ordered, *collector)
		}
	}
	return ordered
}

func ValidatePolicy(policy Policy, allowPartial bool) error {
	seen := make(map[string]struct{}, len(policy.Collectors))
	for _, collector := range policy.Collectors {
		definition, supported := FindDefinition(collector.Name)
		if !supported {
			return fmt.Errorf("unsupported collector %q", collector.Name)
		}
		if definition.SupportsInterval && collector.IntervalSeconds == 0 {
			return fmt.Errorf("%s interval must be greater than zero", collector.Name)
		}
		if !definition.SupportsInterval && collector.IntervalSeconds != 0 {
			return fmt.Errorf("%s does not support an interval", collector.Name)
		}
		if _, ok := seen[collector.Name]; ok {
			return fmt.Errorf("duplicate collector %q", collector.Name)
		}
		seen[collector.Name] = struct{}{}
	}
	if !allowPartial && len(seen) != len(collectorDefinitions) {
		return fmt.Errorf("policy must include all collectors")
	}
	return nil
}

func FindCollector(policy Policy, name string) *CollectorPolicy {
	return findCollectorInList(policy.Collectors, name)
}

func IsSupportedCollector(name string) bool {
	_, supported := FindDefinition(name)
	return supported
}

func HashProcessPatterns(patterns []string) string {
	ordered := append([]string(nil), patterns...)
	sort.Strings(ordered)
	sum := sha256.Sum256([]byte(strings.Join(ordered, "\x00")))
	return hex.EncodeToString(sum[:])
}

func findCollectorInList(collectors []CollectorPolicy, name string) *CollectorPolicy {
	for _, collector := range collectors {
		if collector.Name == name {
			return &collector
		}
	}
	return nil
}
