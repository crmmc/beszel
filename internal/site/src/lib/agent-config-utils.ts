import type { AgentPolicy } from "@/types"

export interface SystemAgentConfigSaveRequest {
	inherit: boolean
	policy?: AgentPolicy
}

export function normalizeAgentPolicy(policy: AgentPolicy): AgentPolicy {
	return {
		...policy,
		collectors: policy.collectors.map((collector) => ({
			...collector,
			intervalSeconds: Math.max(1, Math.trunc(Number(collector.intervalSeconds))),
		})),
	}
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
