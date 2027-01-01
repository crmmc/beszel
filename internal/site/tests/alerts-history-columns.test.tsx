import { describe, expect, mock, test } from "bun:test"
import { createElement, Fragment, type ReactNode } from "react"
import { renderToStaticMarkup } from "react-dom/server"
import type { AlertsHistoryRecord } from "@/types"

const t = (strings: TemplateStringsArray | string | { message?: string }, ...values: unknown[]) => {
	if (typeof strings === "string") return strings
	if (Array.isArray(strings)) {
		return strings.reduce((acc, part, i) => acc + part + (values[i] ?? ""), "")
	}
	return strings?.message ?? ""
}

// The Bun test runner doesn't transform Lingui macros.
mock.module("@lingui/core/macro", () => ({
	t,
	plural: (_count: number, forms: { other?: string }) => forms.other ?? "",
}))

mock.module("@lingui/react/macro", () => ({
	Trans: ({ children }: { children?: ReactNode }) => createElement(Fragment, null, children),
	Plural: ({ value, one, other }: { value: number; one?: string; other?: string }) =>
		createElement(Fragment, null, (value === 1 ? one : other)?.replace("#", String(value)) ?? ""),
	useLingui: () => ({ t }),
}))

// lib/api needs a browser; stores only uses pb for the auth record.
mock.module("../src/lib/api", () => ({
	pb: {
		authStore: { isValid: false, record: null },
		collection: () => ({ getFullList: async () => [], subscribe: async () => () => {} }),
	},
	queueUserSettings: () => {},
}))

const { alertsHistoryColumns, alertsHistoryLabel } = await import("../src/components/alerts-history-columns")

type Row = Pick<AlertsHistoryRecord, "name"> & { target?: string; monitor_name?: string; value?: number }

function renderValue(record: Row) {
	const column = alertsHistoryColumns.find((c) => "accessorKey" in c && c.accessorKey === "value")
	if (!column || !("cell" in column) || !column.cell) throw new Error("value column not found")
	return renderToStaticMarkup(column.cell({ row: { original: record }, getValue: () => record.value }) as never)
}

describe("alert history columns", () => {
	test("name includes the rule target so same-type rules stay distinguishable", () => {
		expect(alertsHistoryLabel({ name: "ServiceStatus", target: "nginx" })).toBe("Service State: nginx")
		expect(alertsHistoryLabel({ name: "ServiceStatus", target: "sshd" })).toBe("Service State: sshd")
		// network monitors keep their monitor label; system-wide alerts have nothing to add
		expect(alertsHistoryLabel({ name: "NetworkMonitorLoss", monitor_name: "dns (1.1.1.1)" })).toBe(
			"Network Monitor Loss: dns (1.1.1.1)"
		)
		expect(alertsHistoryLabel({ name: "CPU" })).toBe("CPU Usage")
	})

	test("value shows the expected-state label instead of a bare enum", () => {
		expect(renderValue({ name: "ServiceStatus", target: "nginx", value: 2 })).toContain("Failed")
		expect(renderValue({ name: "DockerState", value: 0 })).toContain("Running")
		expect(renderValue({ name: "ProcessStatus", value: 1 })).toContain("Exists")
		// threshold alerts keep the numeric value
		expect(renderValue({ name: "CPU", value: 90 })).toContain("90")
	})
})
