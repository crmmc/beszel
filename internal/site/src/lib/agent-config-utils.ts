import type { AgentCollectorName, AgentPolicy } from "@/types"

export type CollectorGroup = "containers" | "services" | "host" | "storage" | "monitoring"

export const collectorGroupOrder: CollectorGroup[] = ["containers", "services", "host", "storage", "monitoring"]

export interface CollectorMetadata {
	group: CollectorGroup
	label: string
	supportsInterval: boolean
}

export const collectorMetadata: Record<AgentCollectorName, CollectorMetadata> = {
	docker: { group: "containers", label: "Docker", supportsInterval: true },
	dockerImageUpdates: { group: "containers", label: "Docker image updates", supportsInterval: false },
	systemd: { group: "services", label: "systemd", supportsInterval: true },
	systemdLogs: { group: "services", label: "systemd logs", supportsInterval: false },
	gpu: { group: "host", label: "GPU", supportsInterval: false },
	sensors: { group: "host", label: "Temperature sensors", supportsInterval: false },
	fans: { group: "host", label: "Fans", supportsInterval: false },
	battery: { group: "host", label: "Battery", supportsInterval: false },
	wifi: { group: "host", label: "Wi-Fi", supportsInterval: false },
	smart: { group: "storage", label: "SMART", supportsInterval: true },
	storagePools: { group: "storage", label: "Storage pools", supportsInterval: true },
	packageUpdates: { group: "storage", label: "Package updates", supportsInterval: true },
	proxmox: { group: "storage", label: "Proxmox", supportsInterval: false },
	processMonitor: { group: "monitoring", label: "Process monitor", supportsInterval: false },
	networkMonitors: { group: "monitoring", label: "Network monitors", supportsInterval: false },
}

export function collectorMetadataFor(name: string) {
	return (
		collectorMetadata[name as AgentCollectorName] ?? {
			group: "monitoring" as const,
			label: name,
			supportsInterval: false,
		}
	)
}

export function collectorLabel(name: string) {
	return collectorMetadataFor(name).label
}

export function showLegacyEnvOverrideCount(count?: number) {
	return (count ?? 0) > 0
}

export interface SystemAgentConfigSaveRequest {
	inherit: boolean
	policy?: AgentPolicy
}

export function normalizeAgentPolicy(policy: AgentPolicy): AgentPolicy {
	return {
		...policy,
		collectors: policy.collectors.map((collector) => {
			const metadata = collectorMetadata[collector.name as AgentCollectorName]
			if (!metadata) {
				return { ...collector, intervalSeconds: Math.max(0, normalizedInterval(collector.intervalSeconds)) }
			}
			return {
				...collector,
				intervalSeconds: metadata.supportsInterval ? Math.max(1, normalizedInterval(collector.intervalSeconds)) : 0,
			}
		}),
	}
}

function normalizedInterval(value: number) {
	const seconds = Math.trunc(Number(value))
	return Number.isFinite(seconds) ? seconds : 0
}

export function makeSystemAgentConfigRequest(request: SystemAgentConfigSaveRequest): SystemAgentConfigSaveRequest {
	if (request.inherit) {
		return { inherit: true }
	}
	return {
		inherit: false,
		policy: request.policy ? normalizeAgentPolicy(request.policy) : undefined,
	}
}

export function buildCapabilityRefreshRequest(systemId: string) {
	return {
		path: `/api/beszel/agent-config/system/${systemId}/refresh-capabilities`,
		method: "POST" as const,
	}
}
