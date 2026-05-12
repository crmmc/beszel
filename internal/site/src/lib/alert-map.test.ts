import { describe, expect, test } from "bun:test"
import type { AlertMap, AlertRecord, SystemRecord } from "@/types"
import { getSystemIdsWithAlertByNameAndTarget, hasAlertByNameAndTarget, removeAlertsByName } from "./alert-map"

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

	test("finds systems with a matching target alert in the draft map", () => {
		const alerts: AlertMap = {
			"system-1": new Map([["system-1-web", alertRecord("system-1-web", "DockerCPU", "web")]]),
			"system-2": new Map([["system-2-db", alertRecord("system-2-db", "DockerCPU", "db")]]),
			"system-3": new Map([["system-3-web", alertRecord("system-3-web", "DockerCPU", "web")]]),
		}
		const systems = [
			systemRecord("system-1"),
			systemRecord("system-2"),
			systemRecord("system-4"),
			systemRecord("system-3"),
		]

		expect(getSystemIdsWithAlertByNameAndTarget(alerts, systems, "DockerCPU", "web")).toEqual(["system-1", "system-3"])
	})
})
