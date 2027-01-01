import { expect, mock, test } from "bun:test"
import type { AlertRecord } from "@/types"

// lib/api needs a browser; stores only uses pb for the auth record.
mock.module("./api", () => ({
	pb: {
		authStore: { isValid: false, record: null },
		collection: () => ({ getFullList: async () => [], subscribe: async () => () => {} }),
	},
	queueUserSettings: () => {},
}))
mock.module("@lingui/core/macro", () => ({ t: (strings: TemplateStringsArray) => strings[0] }))

const { alertManager } = await import("./alerts")
const { $alerts } = await import("./stores")

const alert = (id: string, system: string, value: number): AlertRecord =>
	({ id, system, name: "CPU", value, min: 10, triggered: 0 }) as AlertRecord

test("TestPostMergeAlertManagerAdd", () => {
	$alerts.set({
		A: new Map([
			["moved", alert("moved", "A", 80)],
			["kept", alert("kept", "A", 80)],
		]),
	})

	// The record now belongs to system B, so it must no longer show up under A.
	alertManager.add([alert("moved", "B", 90)])
	expect([...($alerts.get().A?.keys() ?? [])]).toEqual(["kept"])
	expect($alerts.get().B?.get("moved")?.value).toBe(90)

	// An update within the same system replaces the entry and leaves the others alone.
	alertManager.add([alert("kept", "A", 70)])
	expect([...($alerts.get().A?.keys() ?? [])]).toEqual(["kept"])
	expect($alerts.get().A?.get("kept")?.value).toBe(70)
	expect($alerts.get().B?.has("moved")).toBe(true)
})
