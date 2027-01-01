import { describe, expect, mock, test } from "bun:test"
import { createElement, Fragment, type ReactNode } from "react"
import { renderToStaticMarkup } from "react-dom/server"
import type {
	AgentCapabilitiesCache,
	AgentCollectorPolicy,
	AgentCollectorState,
	AgentConfigStatus,
	AgentPolicy,
	SystemAgentConfigResponse,
} from "@/types"

const t = (strings: TemplateStringsArray, ...values: unknown[]) =>
	strings.reduce((acc, part, i) => acc + part + (values[i] ?? ""), "")

// The Bun test runner doesn't transform Lingui macros.
mock.module("@lingui/core/macro", () => ({ t }))
mock.module("@lingui/react/macro", () => ({
	Trans: ({ children }: { children?: ReactNode }) => createElement(Fragment, null, children),
}))
// The sheet's API client needs a browser.
const unused = () => Promise.reject(new Error("not used in this test"))
mock.module("../src/lib/agent-config", () => ({
	getSystemAgentConfig: unused,
	refreshSystemAgentCapabilities: unused,
	saveSystemAgentConfig: unused,
}))

const { CollectorPolicyForm } = await import("../src/components/agent-config/collector-policy-form")
const { CapabilityStatus } = await import("../src/components/agent-config/system-collector-policy")

const docker: AgentCollectorPolicy = { name: "docker", enabled: true, intervalSeconds: 60 }
const gpu: AgentCollectorPolicy = { name: "gpu", enabled: true, intervalSeconds: 0 }
const policy: AgentPolicy = { version: 1, collectors: [docker, gpu] }

function collectorStatus(
	name: string,
	state: AgentCollectorState,
	reason?: string
): AgentConfigStatus["collectors"][number] {
	const desired = name === "docker" ? docker : gpu
	return { name: name as AgentCollectorPolicy["name"], state, desired, effective: desired, reason }
}

function renderForm(status: AgentConfigStatus) {
	return renderToStaticMarkup(createElement(CollectorPolicyForm, { policy, status, onChange: () => {} }))
}

describe("collector policy status reasons", () => {
	test("maps an unsupported policy protocol to a translated reason and keeps the raw one as a title", () => {
		const html = renderForm({
			appliedVersion: 1,
			collectors: [collectorStatus("docker", "unsupported", "unknown action: 11")],
		})
		expect(html).toContain("This agent does not support collector policies")
		expect(html).toContain('title="unknown action: 11"')
		expect(html).not.toContain(">unknown action: 11<")
	})

	test("maps unavailable, overridden and invalid states to translated reasons", () => {
		const unavailable = renderForm({
			appliedVersion: 1,
			collectors: [collectorStatus("docker", "unavailable", "docker endpoint unavailable")],
		})
		expect(unavailable).toContain("Not available on this agent")
		expect(unavailable).toContain('title="docker endpoint unavailable"')
		expect(unavailable).not.toContain(">docker endpoint unavailable<")

		const overridden = renderForm({
			appliedVersion: 1,
			collectors: [collectorStatus("docker", "overridden_by_env", "SKIP_GPU")],
		})
		// renderToStaticMarkup escapes the apostrophe, so match around it.
		expect(overridden).toContain("Overridden by the agent")
		expect(overridden).toContain('title="SKIP_GPU"')

		const invalid = renderForm({
			appliedVersion: 1,
			collectors: [collectorStatus("docker", "invalid", "bad interval")],
		})
		expect(invalid).toContain("Rejected by the agent")
		expect(invalid).toContain('title="bad interval"')
	})

	test("maps the capability reason of a disabled collector", () => {
		const disabledPolicy: AgentPolicy = { ...policy, collectors: [{ ...docker, enabled: false }, gpu] }
		const html = renderToStaticMarkup(
			createElement(CollectorPolicyForm, {
				policy: disabledPolicy,
				capabilities: {
					protocolVersion: 1,
					discoverySupported: true,
					refreshedAt: 1,
					collectors: [{ name: "docker", supported: true, available: false, reason: "docker endpoint unavailable" }],
				},
				onChange: () => {},
			})
		)
		expect(html).toContain("Not available on this agent")
		expect(html).toContain('title="docker endpoint unavailable"')
	})

	test("keeps an unrecognized reason readable", () => {
		const html = renderForm({ appliedVersion: 1, collectors: [collectorStatus("docker", "applied", "something new")] })
		expect(html).toContain("something new")
	})

	test("does not render a reason line for states without one", () => {
		const html = renderForm({ appliedVersion: 1, collectors: [collectorStatus("docker", "pending")] })
		expect(html).toContain("Pending")
		expect(html).not.toContain("title=")
	})
})

describe("agent capability status", () => {
	const capabilities = (overrides: Partial<AgentCapabilitiesCache>): SystemAgentConfigResponse => ({
		inherit: true,
		resolved: policy,
		status: { appliedVersion: 1, collectors: [] },
		capabilities: {
			protocolVersion: 0,
			agentVersion: "0.22.0",
			discoverySupported: false,
			reason: "unknown action: 12",
			refreshedAt: 1_700_000_000,
			...overrides,
		},
	})

	test("explains an agent that rejects the policy protocol without the raw error", () => {
		const html = renderToStaticMarkup(
			createElement(CapabilityStatus, {
				config: capabilities({}),
				refreshing: false,
				disabled: false,
				onRefresh: () => {},
			})
		)
		expect(html).toContain("This agent does not support collector policies")
		expect(html).toContain('title="unknown action: 12"')
		expect(html).not.toContain(">unknown action: 12<")
	})

	test("keeps the version-gated explanation and the raw reason as a title", () => {
		const reason = "agent version 0.18.7 does not support capability discovery (requires 0.22.0+)"
		const html = renderToStaticMarkup(
			createElement(CapabilityStatus, {
				config: capabilities({ agentVersion: "0.18.7", reason }),
				refreshing: false,
				disabled: false,
				onRefresh: () => {},
			})
		)
		expect(html).toContain("Agent does not report capabilities")
		expect(html).toContain(`title="${reason}"`)
		expect(html).not.toContain(`>${reason}<`)
	})
})
