import { describe, expect, test } from "bun:test"
import type { AlertMap, AlertRecord, SystemRecord } from "@/types"
import { buildAlertBatch, cloneAlertMap, deleteDraftAlert, upsertDraftAlert } from "./alert-drafts"
import {
	getAlertTargetSystemIds,
	getGlobalAlertSystemIds,
	hasAlertByNameAndTarget,
	removeAlertsByName,
} from "./alert-map"

function alertRecord(id: string, name: string, target = "", system = "system-1"): AlertRecord {
	return {
		id,
		system,
		name,
		target,
		value: 1,
		min: 1,
		triggered: 0,
	} as AlertRecord
}

function systemRecord(id: string): SystemRecord {
	return { id, name: id } as SystemRecord
}

describe("alert map helpers", () => {
	test("matches target-capable alerts by name and target", () => {
		const alerts = new Map<string, AlertRecord>([["cpu-web", alertRecord("cpu-web", "DockerCPU", "web")]])

		expect(hasAlertByNameAndTarget(alerts, "DockerCPU", "web")).toBe(true)
		expect(hasAlertByNameAndTarget(alerts, "DockerCPU", "db")).toBe(false)
	})

	test("removes alert snapshots by record id", () => {
		const alerts = new Map<string, AlertRecord>([
			["alert-1", alertRecord("alert-1", "CPU")],
			["alert-2", alertRecord("alert-2", "Memory")],
		])

		const remaining = removeAlertsByName(alerts, "CPU")

		expect(remaining.has("alert-1")).toBe(false)
		expect(remaining.has("alert-2")).toBe(true)
		expect(alerts.has("alert-1")).toBe(true)
	})

	// PRD AC-10 / design §2.3: stored targets with surrounding whitespace match trimmed lookups
	// (also drives the multi-alert sheet's skipped-rule count)
	test("matches stored targets with surrounding whitespace", () => {
		const systems = [systemRecord("system-1"), systemRecord("system-2")]
		const legacyAlerts = new Map([["system-1-web", alertRecord("system-1-web", "DockerCPU", " web", "system-1")]])
		expect(hasAlertByNameAndTarget(legacyAlerts, "DockerCPU", "web")).toBe(true)

		// System A has a legacy " web" rule and stays out of scope; system B has no rule and is included.
		const baseline: AlertMap = { "system-1": legacyAlerts }
		expect(getGlobalAlertSystemIds(baseline, systems, "DockerCPU", "web", false)).toEqual(["system-2"])
	})

	// PRD AC-1 / design §2.1: with Overwrite off the global scope only targets systems without a matching baseline alert
	test("global scope excludes systems with a matching baseline alert when overwrite is off", () => {
		const systems = [systemRecord("system-1"), systemRecord("system-2")]
		const baseline: AlertMap = {
			"system-1": new Map([["system-1-cpu", alertRecord("system-1-cpu", "CPU", "", "system-1")]]),
		}

		expect(getGlobalAlertSystemIds(baseline, systems, "CPU")).toEqual(["system-2"])
	})

	// PRD AC-3 / design §2.1: with Overwrite on the global scope includes every system
	test("global scope includes every system when overwrite is on", () => {
		const systems = [systemRecord("system-1"), systemRecord("system-2")]
		const baseline: AlertMap = {
			"system-1": new Map([["system-1-cpu", alertRecord("system-1-cpu", "CPU", "", "system-1")]]),
			"system-2": new Map([["system-2-cpu", alertRecord("system-2-cpu", "CPU", "", "system-2")]]),
		}

		expect(getGlobalAlertSystemIds(baseline, systems, "CPU", "", true)).toEqual(["system-1", "system-2"])
	})

	// PRD AC-2 / design §2.1, §2.3: targeted alerts match by name and target in the baseline
	test("global scope matches targeted alerts by name and target", () => {
		const systems = [systemRecord("system-1"), systemRecord("system-2"), systemRecord("system-3")]
		const baseline: AlertMap = {
			"system-1": new Map([["system-1-web", alertRecord("system-1-web", "DockerCPU", "web", "system-1")]]),
			"system-2": new Map([["system-2-db", alertRecord("system-2-db", "DockerCPU", "db", "system-2")]]),
		}

		expect(getGlobalAlertSystemIds(baseline, systems, "DockerCPU", "web")).toEqual(["system-2", "system-3"])
	})

	// PRD AC-1, AC-2 / design §2.1: system tab targets only the current system; global tab uses the baseline scope
	test("target scope uses the current system in the system tab and the global scope in the global tab", () => {
		const systems = [systemRecord("system-1"), systemRecord("system-2")]
		const baseline: AlertMap = {
			"system-1": new Map([["system-1-cpu", alertRecord("system-1-cpu", "CPU", "", "system-1")]]),
		}

		expect(getAlertTargetSystemIds("system", "system-1", baseline, systems, "CPU")).toEqual(["system-1"])
		expect(getAlertTargetSystemIds("global", "system-1", baseline, systems, "CPU")).toEqual(["system-2"])
	})

	// PRD AC-1 / design §2.1, §2.2: global toggle on then off with Overwrite off must preserve baseline alerts
	test("global toggle on then off with overwrite off preserves baseline alerts", () => {
		const systems = [systemRecord("system-1"), systemRecord("system-2")]
		const base: AlertMap = {
			"system-1": new Map([["alert-a-cpu", alertRecord("alert-a-cpu", "CPU", "", "system-1")]]),
		}
		let draft = cloneAlertMap(base)

		const upsertScope = getGlobalAlertSystemIds(base, systems, "CPU")
		expect(upsertScope).toEqual(["system-2"])
		draft = upsertDraftAlert(draft, upsertScope, { name: "CPU", value: 80, min: 10 })

		// The pre-fix delete scope read the draft and therefore included the baseline system.
		const preFixScope = systems
			.filter((s) => hasAlertByNameAndTarget(draft[s.id] ?? new Map(), "CPU", ""))
			.map((s) => s.id)
		expect(preFixScope).toContain("system-1")

		// The shared scope only deletes the copies added for systems lacking the baseline alert.
		const deleteScope = getAlertTargetSystemIds("global", "system-1", base, systems, "CPU")
		expect(deleteScope).toEqual(["system-2"])
		draft = deleteDraftAlert(draft, deleteScope, "CPU")

		expect(hasAlertByNameAndTarget(draft["system-1"] ?? new Map(), "CPU", "")).toBe(true)
		expect(buildAlertBatch(base, draft)).toEqual({ upserts: [], deletes: [] })
	})

	// PRD AC-3 / design §2.2: Overwrite on deletes the alert from every system that has it
	test("global delete with overwrite on removes the alert from all systems", () => {
		const systems = [systemRecord("system-1"), systemRecord("system-2")]
		const base: AlertMap = {
			"system-1": new Map([["alert-a-cpu", alertRecord("alert-a-cpu", "CPU", "", "system-1")]]),
			"system-2": new Map([["alert-b-cpu", alertRecord("alert-b-cpu", "CPU", "", "system-2")]]),
		}

		const deleteScope = getAlertTargetSystemIds("global", "system-1", base, systems, "CPU", "", true)
		expect(deleteScope).toEqual(["system-1", "system-2"])

		const draft = deleteDraftAlert(base, deleteScope, "CPU")
		expect(hasAlertByNameAndTarget(draft["system-1"] ?? new Map(), "CPU", "")).toBe(false)
		expect(hasAlertByNameAndTarget(draft["system-2"] ?? new Map(), "CPU", "")).toBe(false)
		expect(buildAlertBatch(base, draft)).toEqual({
			upserts: [],
			deletes: [{ name: "CPU", target: "", systems: ["system-1", "system-2"] }],
		})
	})
})
