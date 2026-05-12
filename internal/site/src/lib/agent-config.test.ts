import { describe, expect, test } from "bun:test"
import type { AgentPolicy } from "@/types"
import { makeSystemAgentConfigRequest, normalizeAgentPolicy } from "./agent-config-utils"

const policy: AgentPolicy = {
	version: 1,
	collectors: [
		{ name: "docker", enabled: true, intervalSeconds: 60.8 },
		{ name: "systemd", enabled: false, intervalSeconds: 0 },
	],
}

describe("agent config helpers", () => {
	test("normalizes interval seconds before requests", () => {
		expect(normalizeAgentPolicy(policy).collectors).toEqual([
			{ name: "docker", enabled: true, intervalSeconds: 60 },
			{ name: "systemd", enabled: false, intervalSeconds: 1 },
		])
	})

	test("inherit request omits policy body", () => {
		expect(makeSystemAgentConfigRequest({ inherit: true, policy })).toEqual({ inherit: true })
	})

	test("override request includes normalized policy", () => {
		expect(makeSystemAgentConfigRequest({ inherit: false, policy })).toEqual({
			inherit: false,
			policy: normalizeAgentPolicy(policy),
		})
	})
})
