import { describe, expect, test } from "bun:test"
import type { AlertMap, AlertRecord, SystemRecord } from "@/types"
import {
	buildAlertBatch,
	cloneAlertMap,
	deleteDraftAlert,
	hasAlertBatchChanges,
	upsertDraftAlert,
	type AlertDraftBatch,
} from "./alert-drafts"
import { getGlobalAlertSystemIds, hasAlertByNameAndTarget } from "./alert-map"

function cpuAlert(systemId: string, value = 80, min = 10): AlertRecord {
	return { id: `${systemId}-cpu`, system: systemId, name: "CPU", target: "", value, min, triggered: 0 } as AlertRecord
}

function dockerWebAlert(systemId: string, value: number, min = 10): AlertRecord {
	return {
		id: `${systemId}-docker-web`,
		system: systemId,
		name: "DockerCPU",
		target: "web",
		value,
		min,
		triggered: 0,
	} as AlertRecord
}

/** Simulate applying a batch to the saved snapshot the way the server persists it */
function applyBatch(saved: AlertMap, batch: AlertDraftBatch): AlertMap {
	let next = cloneAlertMap(saved)
	for (const upsert of batch.upserts) {
		next = upsertDraftAlert(next, upsert.systems, upsert)
	}
	for (const del of batch.deletes) {
		next = deleteDraftAlert(next, del.systems, del.name, del.target)
	}
	return next
}

describe("alert draft batches", () => {
	// PRD AC-9 / FR-10: an unedited sheet saves nothing
	test("returns an empty batch for identical maps", () => {
		const base: AlertMap = { "system-1": new Map([["system-1-cpu", cpuAlert("system-1")]]) }
		const draft = cloneAlertMap(base)

		const batch = buildAlertBatch(base, draft)
		expect(batch).toEqual({ upserts: [], deletes: [] })
		expect(hasAlertBatchChanges(batch)).toBe(false)
	})

	// PRD AC-9 / FR-10: toggling an alert on then off in the system tab returns to the saved configuration
	test("system tab toggle on then off produces an empty batch", () => {
		const base: AlertMap = { "system-1": new Map() }
		let draft = upsertDraftAlert(base, ["system-1"], { name: "CPU", value: 80, min: 10 })
		draft = deleteDraftAlert(draft, ["system-1"], "CPU")

		const batch = buildAlertBatch(base, draft)
		expect(batch).toEqual({ upserts: [], deletes: [] })
		expect(hasAlertBatchChanges(batch)).toBe(false)
	})

	// PRD AC-9 / design §2.4: changing an existing targeted rule stages an exact upsert batch
	test("targeted rule value change produces an exact upsert batch", () => {
		const base: AlertMap = {
			"system-1": new Map([["system-1-docker-web", dockerWebAlert("system-1", 20, 10)]]),
		}
		const draft = upsertDraftAlert(base, ["system-1"], {
			name: "DockerCPU",
			value: 50,
			min: 10,
			target: "web",
		})

		expect(buildAlertBatch(base, draft)).toEqual({
			upserts: [{ name: "DockerCPU", target: "web", value: 50, min: 10, systems: ["system-1"], overwrite: true }],
			deletes: [],
		})
	})

	// PRD AC-9 / design §2.4: deleting a targeted rule stages an exact delete batch
	test("targeted rule delete produces an exact delete batch", () => {
		const base: AlertMap = {
			"system-1": new Map([["system-1-docker-web", dockerWebAlert("system-1", 20, 10)]]),
		}
		const draft = deleteDraftAlert(base, ["system-1"], "DockerCPU", "web")

		expect(buildAlertBatch(base, draft)).toEqual({
			upserts: [],
			deletes: [{ name: "DockerCPU", target: "web", systems: ["system-1"] }],
		})
	})

	// PRD AC-9 / FR-9: adding a new targeted rule produces an exact upsert and persists on apply
	test("adding a new targeted rule produces an exact upsert and round-trips through apply", () => {
		const base: AlertMap = { "system-1": new Map() }
		const draft = upsertDraftAlert(base, ["system-1"], {
			name: "DockerCPU",
			value: 50,
			min: 10,
			target: "web",
		})
		const batch = buildAlertBatch(base, draft)
		expect(batch).toEqual({
			upserts: [{ name: "DockerCPU", target: "web", value: 50, min: 10, systems: ["system-1"], overwrite: true }],
			deletes: [],
		})

		const saved = applyBatch(base, batch)
		const reopened = cloneAlertMap(saved)
		expect(reopened).toEqual(saved)
		expect(saved["system-1"]?.size).toBe(1)
		expect(Array.from(saved["system-1"]?.values() ?? [])[0]).toMatchObject({
			name: "DockerCPU",
			target: "web",
			value: 50,
			min: 10,
		})
	})

	// PRD AC-9 / FR-10: adding and then deleting the same targeted rule returns to the saved configuration
	test("adding then deleting a targeted rule returns an empty batch", () => {
		const base: AlertMap = { "system-1": new Map() }
		const added = upsertDraftAlert(base, ["system-1"], {
			name: "DockerCPU",
			value: 50,
			min: 10,
			target: "web",
		})
		const draft = deleteDraftAlert(added, ["system-1"], "DockerCPU", "web")

		expect(draft).toEqual(base)
		const batch = buildAlertBatch(base, draft)
		expect(batch).toEqual({ upserts: [], deletes: [] })
		expect(hasAlertBatchChanges(batch)).toBe(false)
	})

	// PRD AC-9 / FR-10: applying the delete batch to the saved snapshot removes the targeted rule
	test("applying a delete batch removes the targeted rule from the saved snapshot", () => {
		const base: AlertMap = { "system-1": new Map() }
		const addedDraft = upsertDraftAlert(base, ["system-1"], {
			name: "DockerCPU",
			value: 50,
			min: 10,
			target: "web",
		})
		const savedAfterAdd = applyBatch(base, buildAlertBatch(base, addedDraft))
		expect(savedAfterAdd["system-1"]?.size).toBe(1)

		const deletedDraft = deleteDraftAlert(savedAfterAdd, ["system-1"], "DockerCPU", "web")
		const deleteBatch = buildAlertBatch(savedAfterAdd, deletedDraft)
		expect(deleteBatch).toEqual({
			upserts: [],
			deletes: [{ name: "DockerCPU", target: "web", systems: ["system-1"] }],
		})
		const savedAfterDelete = applyBatch(savedAfterAdd, deleteBatch)
		expect(savedAfterDelete["system-1"]?.size ?? 0).toBe(0)
	})

	// PRD AC-2, AC-10 / design §2.1, §2.4: Overwrite off global targeted delete preserves baseline rules
	test("overwrite-off global targeted delete preserves baseline rules", () => {
		const systems = [
			{ id: "A", name: "A" },
			{ id: "B", name: "B" },
		] as SystemRecord[]
		const baseline: AlertMap = { A: new Map([["A-docker-web", dockerWebAlert("A", 20, 10)]]) }
		// Session snapshot where the rule exists on both systems
		const baseForBatch: AlertMap = {
			A: new Map([["A-docker-web", dockerWebAlert("A", 20, 10)]]),
			B: new Map([["B-docker-web", dockerWebAlert("B", 20, 10)]]),
		}

		const scope = getGlobalAlertSystemIds(baseline, systems, "DockerCPU", "web", false)
		expect(scope).toEqual(["B"])
		const draft = deleteDraftAlert(baseForBatch, scope, "DockerCPU", "web")

		expect(hasAlertByNameAndTarget(draft.A ?? new Map(), "DockerCPU", "web")).toBe(true)
		expect(hasAlertByNameAndTarget(draft.B ?? new Map(), "DockerCPU", "web")).toBe(false)
		expect(buildAlertBatch(baseForBatch, draft)).toEqual({
			upserts: [],
			deletes: [{ name: "DockerCPU", target: "web", systems: ["B"] }],
		})
		// Against the real baseline, B had no rule and A was preserved, so saving changes nothing
		expect(buildAlertBatch(baseline, draft)).toEqual({ upserts: [], deletes: [] })
	})
})
