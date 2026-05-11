import { describe, expect, test } from "bun:test"
import type { AlertRecord } from "@/types"
import { hasAlertByNameAndTarget, removeAlertsByName } from "./alert-map"

function alertRecord(id: string, name: string, target = ""): AlertRecord {
	return {
		id,
		system: "system-1",
		name,
		target,
		value: 1,
		min: 1,
		triggered: 0,
	} as AlertRecord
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
})
