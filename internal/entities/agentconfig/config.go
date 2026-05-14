package agentconfig

import "fmt"

const (
	CollectorDocker  = "docker"
	CollectorSystemd = "systemd"

	StateApplied         = "applied"
	StateOverriddenByEnv = "overridden_by_env"
	StateUnsupported     = "unsupported"
	StateInvalid         = "invalid"

	DefaultVersion uint64 = 0
)

type Policy struct {
	Version         uint64            `json:"version" cbor:"0,keyasint"`
	Collectors      []CollectorPolicy `json:"collectors" cbor:"1,keyasint"`
	ProcessPatterns []string          `json:"processPatterns,omitempty" cbor:"2,keyasint,omitempty"`
}

type CollectorPolicy struct {
	Name            string `json:"name" cbor:"0,keyasint"`
	Enabled         bool   `json:"enabled" cbor:"1,keyasint"`
	IntervalSeconds uint32 `json:"intervalSeconds" cbor:"2,keyasint"`
}

type Status struct {
	AppliedVersion uint64            `json:"appliedVersion" cbor:"0,keyasint"`
	Collectors     []CollectorStatus `json:"collectors" cbor:"1,keyasint"`
	Errors         []ConfigError     `json:"errors,omitempty" cbor:"2,keyasint,omitempty"`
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

func BuiltInDefault() Policy {
	return Policy{
		Version: DefaultVersion,
		Collectors: []CollectorPolicy{
			{Name: CollectorDocker, Enabled: true, IntervalSeconds: 60},
			{Name: CollectorSystemd, Enabled: true, IntervalSeconds: 600},
		},
	}
}

func NormalizeFullPolicy(policy Policy) Policy {
	return OverlayPolicy(BuiltInDefault(), policy)
}

func OverlayPolicy(base Policy, override Policy) Policy {
	version := base.Version
	if override.Version > 0 {
		version = override.Version
	}
	result := Policy{Version: version}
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
	ordered := make([]CollectorPolicy, 0, len(BuiltInDefault().Collectors))
	for _, base := range BuiltInDefault().Collectors {
		if collector := findCollectorInList(collectors, base.Name); collector != nil {
			ordered = append(ordered, *collector)
		}
	}
	return ordered
}

func ValidatePolicy(policy Policy, allowPartial bool) error {
	seen := make(map[string]struct{}, len(policy.Collectors))
	for _, collector := range policy.Collectors {
		if !IsSupportedCollector(collector.Name) {
			return fmt.Errorf("unsupported collector %q", collector.Name)
		}
		if collector.IntervalSeconds == 0 {
			return fmt.Errorf("%s interval must be greater than zero", collector.Name)
		}
		if _, ok := seen[collector.Name]; ok {
			return fmt.Errorf("duplicate collector %q", collector.Name)
		}
		seen[collector.Name] = struct{}{}
	}
	if !allowPartial && len(seen) != len(BuiltInDefault().Collectors) {
		return fmt.Errorf("policy must include all collectors")
	}
	return nil
}

func FindCollector(policy Policy, name string) *CollectorPolicy {
	return findCollectorInList(policy.Collectors, name)
}

func IsSupportedCollector(name string) bool {
	return name == CollectorDocker || name == CollectorSystemd
}

func findCollectorInList(collectors []CollectorPolicy, name string) *CollectorPolicy {
	for _, collector := range collectors {
		if collector.Name == name {
			return &collector
		}
	}
	return nil
}
