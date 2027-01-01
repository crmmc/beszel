import { describe, expect, mock, test } from "bun:test"
import { createElement, Fragment, type ReactNode } from "react"

const t = (strings: TemplateStringsArray | string | { message?: string }, ...values: unknown[]) => {
	if (typeof strings === "string") return strings
	if (Array.isArray(strings)) {
		return strings.reduce((acc, part, i) => acc + part + (values[i] ?? ""), "")
	}
	return strings?.message ?? ""
}

mock.module("@lingui/core/macro", () => ({ t }))
mock.module("@lingui/react/macro", () => ({
	Trans: ({ children }: { children?: ReactNode }) => createElement(Fragment, null, children),
	useLingui: () => ({ t }),
}))
// lib/api needs a browser; the table only reads pb inside effects, which SSR never runs.
mock.module("../src/lib/api", () => ({
	pb: {
		authStore: { isValid: false, record: null },
		collection: () => ({ getFullList: async () => [], subscribe: async () => () => {} }),
	},
	queueUserSettings: () => {},
}))

const { alertsHistoryFields } = await import("../src/components/routes/settings/alerts-history-data-table")

describe("alert history table", () => {
	test("list and subscription queries fetch the alert target", () => {
		expect(alertsHistoryFields.split(",")).toContain("target")
	})
})
