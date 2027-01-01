package agentconfig

import shared "github.com/henrygd/beszel/internal/entities/agentconfig"

func DeriveStatus(policy shared.Policy, cache *shared.CapabilityCache, ack shared.Status) shared.Status {
	status := shared.Status{
		AppliedVersion:      ack.AppliedVersion,
		ProcessPatternsHash: ack.ProcessPatternsHash,
		Errors:              append([]shared.ConfigError(nil), ack.Errors...),
	}
	ackByName := make(map[string]shared.CollectorStatus, len(ack.Collectors))
	for _, collector := range ack.Collectors {
		ackByName[collector.Name] = collector
	}
	capByName := make(map[string]shared.CollectorCapability)
	if cache != nil && cache.DiscoverySupported {
		for _, capability := range cache.Collectors {
			capByName[capability.Name] = capability
		}
	}
	byName := make(map[string]shared.CollectorStatus, len(policy.Collectors))
	for _, desired := range policy.Collectors {
		collectorStatus := deriveCollectorStatus(policy.Version, ack.AppliedVersion, desired, capByName, ackByName)
		if definition, ok := shared.FindDefinition(desired.Name); ok && definition.Parent != "" {
			if parent, ok := byName[definition.Parent]; ok && parent.State != shared.StateApplied && parent.State != shared.StatePending && collectorStatus.State != shared.StateInvalid {
				collectorStatus.State = parent.State
				collectorStatus.Effective.Enabled = false
				collectorStatus.Reason = definition.Parent + " is " + parent.State
			}
		}
		byName[desired.Name] = collectorStatus
		status.Collectors = append(status.Collectors, collectorStatus)
	}
	return status
}

func deriveCollectorStatus(version, appliedVersion uint64, desired shared.CollectorPolicy, capabilities map[string]shared.CollectorCapability, acknowledgements map[string]shared.CollectorStatus) shared.CollectorStatus {
	status := shared.CollectorStatus{Name: desired.Name, Desired: desired, Effective: desired}
	if !desired.Enabled {
		status.State = shared.StateDisabled
		status.Effective.Enabled = false
		return status
	}
	ack, hasAck := acknowledgements[desired.Name]
	if hasAck && ack.State == shared.StateInvalid {
		status.State = shared.StateInvalid
		status.Effective = ack.Effective
		status.Reason = ack.Reason
		return status
	}
	if capability, ok := capabilities[desired.Name]; ok {
		if !capability.Supported {
			status.State = shared.StateUnsupported
			status.Effective.Enabled = false
			status.Reason = capability.Reason
			return status
		}
		if !capability.Available {
			status.State = shared.StateUnavailable
			status.Effective.Enabled = false
			status.Reason = capability.Reason
			return status
		}
		if version > appliedVersion {
			status.State = shared.StatePending
			status.Effective.Enabled = false
			return status
		}
		status.State = shared.StateApplied
		return status
	}
	if hasAck {
		status.State = ack.State
		status.Effective = ack.Effective
		status.Reason = ack.Reason
		return status
	}
	if version > appliedVersion {
		status.State = shared.StatePending
		status.Effective.Enabled = false
		return status
	}
	if len(acknowledgements) > 0 {
		// The agent acknowledged this version without the collector, so it doesn't
		// know it: an old fork agent reports only docker and systemd.
		status.State = shared.StateUnsupported
		status.Effective.Enabled = false
		status.Reason = "not reported by agent"
		return status
	}
	status.State = shared.StateApplied
	return status
}
