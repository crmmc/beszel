import type { AgentConfigResponse, AgentPolicy, SystemAgentConfigResponse } from "@/types"
import { pb } from "./api"
import {
	buildCapabilityRefreshRequest,
	makeSystemAgentConfigRequest,
	normalizeAgentPolicy,
	type SystemAgentConfigSaveRequest,
} from "./agent-config-utils"

export interface ApplyAllAgentConfigRequest {
	policy: AgentPolicy
	clearOverrides: boolean
}

export { buildCapabilityRefreshRequest, makeSystemAgentConfigRequest, normalizeAgentPolicy }
export type { SystemAgentConfigSaveRequest }

export function getAgentConfig(): Promise<AgentConfigResponse> {
	return pb.send("/api/beszel/agent-config", {})
}

export function saveDefaultAgentConfig(policy: AgentPolicy): Promise<AgentPolicy> {
	return pb.send("/api/beszel/agent-config/default", {
		method: "PUT",
		body: normalizeAgentPolicy(policy),
	})
}

export function getSystemAgentConfig(systemId: string): Promise<SystemAgentConfigResponse> {
	return pb.send(`/api/beszel/agent-config/system/${systemId}`, {})
}

export function saveSystemAgentConfig(
	systemId: string,
	request: SystemAgentConfigSaveRequest
): Promise<SystemAgentConfigResponse> {
	return pb.send(`/api/beszel/agent-config/system/${systemId}`, {
		method: "PUT",
		body: makeSystemAgentConfigRequest(request),
	})
}

export function refreshSystemAgentCapabilities(systemId: string): Promise<SystemAgentConfigResponse> {
	const request = buildCapabilityRefreshRequest(systemId)
	return pb.send(request.path, { method: request.method })
}

export function applyAgentConfigToAll(request: ApplyAllAgentConfigRequest): Promise<{ updated: number }> {
	return pb.send("/api/beszel/agent-config/apply-all", {
		method: "POST",
		body: {
			...request,
			policy: normalizeAgentPolicy(request.policy),
		},
	})
}
