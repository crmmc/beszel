import { describe, expect, test } from "bun:test"
import type { AgentPolicy } from "@/types"
import {
	buildCapabilityRefreshRequest,
	collectorLabel,
	collectorMetadata,
	collectorMetadataFor,
	makeSystemAgentConfigRequest,
	normalizeAgentPolicy,
	showLegacyEnvOverrideCount,
} from "./agent-config-utils"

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

	test("keeps toggle-only collectors without an interval", () => {
		const normalized = normalizeAgentPolicy({
			version: 1,
			collectors: [{ name: "gpu", enabled: true, intervalSeconds: 0 }],
		})
		expect(normalized.collectors[0].intervalSeconds).toBe(0)
	})

	test("preserves intervals for collectors unknown to this UI", () => {
		const normalized = normalizeAgentPolicy({
			version: 1,
			collectors: [
				{ name: "futureCollector" as AgentPolicy["collectors"][number]["name"], enabled: true, intervalSeconds: 42.9 },
			],
		})
		expect(normalized.collectors[0].intervalSeconds).toBe(42)
	})

	test("covers every collector metadata entry", () => {
		const names = Object.keys(collectorMetadata)
		expect(new Set(names).size).toBe(15)
		for (const name of names) {
			const metadata = collectorMetadataFor(name)
			expect(metadata.group).toBeTruthy()
			expect(metadata.label).toBeTruthy()
		}
		expect(collectorMetadataFor("futureCollector")).toMatchObject({
			group: "monitoring",
			supportsInterval: false,
		})
		expect(collectorLabel("futureCollector")).toBe("futureCollector")
	})

	test("shows the legacy environment count only when nonzero", () => {
		expect(showLegacyEnvOverrideCount(0)).toBe(false)
		expect(showLegacyEnvOverrideCount(undefined)).toBe(false)
		expect(showLegacyEnvOverrideCount(2)).toBe(true)
	})

	test("builds one capability refresh request", () => {
		expect(buildCapabilityRefreshRequest("sys-1")).toEqual({
			path: "/api/beszel/agent-config/system/sys-1/refresh-capabilities",
			method: "POST",
		})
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
