import { mock } from "bun:test"
import { createElement, Fragment, type ReactNode } from "react"
import { renderToReadableStream } from "react-dom/server"
import { Unit } from "../src/lib/enums"
import type { AlertDraftHandlers } from "../src/components/alerts/alert-content"
import type { AlertInfo, AlertRecord, SystemRecord, UserSettings } from "@/types"

/** Messages passed through the mocked t, so tests can check that a string is translated */
export const translatedMessages: string[] = []

const t = (strings: TemplateStringsArray | string | { message?: string }, ...values: unknown[]) => {
	const message =
		typeof strings === "string"
			? strings
			: "raw" in strings
				? strings.reduce((acc, part, i) => acc + part + (values[i] ?? ""), "")
				: (strings.message ?? "")
	translatedMessages.push(message)
	return message
}

// The Bun test runner doesn't transform Lingui macros; keep exports compatible with other test files.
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

// lib/api needs a browser and the Lingui macro transform; stores only uses pb for the auth record.
mock.module("../src/lib/api", () => ({
	pb: {
		authStore: { isValid: false, record: null },
		collection: () => ({ getFullList: async () => [], subscribe: async () => () => {} }),
	},
	queueUserSettings: () => {},
}))

const { AlertContent } = await import("../src/components/alerts/alert-content")
const { alertInfo } = await import("../src/lib/alerts")
const { $userSettings } = await import("../src/lib/stores")

export { alertInfo }

export interface RenderEditorOptions {
	alertKey: string
	value?: number
	min?: number
	target?: string
	enabled?: boolean
	global?: boolean
	overwriteExisting?: boolean
	unitTemp?: number | string
	systemId?: string
}

export interface RenderedEditor {
	html: string
	text: string
}

const noopDraft = (systemId: string): AlertDraftHandlers => ({
	getSystemIds: () => [systemId],
	onUpsert: () => {},
	onDelete: () => {},
	onRenameTarget: () => {},
})

export async function renderEditor({
	alertKey,
	value = 0,
	min = 0,
	target = "",
	enabled = true,
	global = false,
	overwriteExisting = false,
	unitTemp = Unit.Celsius,
	systemId = "system-1",
}: RenderEditorOptions): Promise<RenderedEditor> {
	$userSettings.setKey("unitTemp", unitTemp as UserSettings["unitTemp"])
	const alert = enabled
		? ({ id: `alert-${alertKey}`, system: systemId, name: alertKey, value, min, target, triggered: 0 } as AlertRecord)
		: undefined
	const element = createElement(AlertContent, {
		alertKey,
		data: alertInfo[alertKey] as AlertInfo,
		system: { id: systemId, name: systemId } as SystemRecord,
		alert,
		alerts: alert ? [alert] : [],
		global,
		overwriteExisting,
		initialAlertsState: {},
		draft: noopDraft(systemId),
	})
	const stream = await renderToReadableStream(element)
	await stream.allReady
	const html = await new Response(stream).text()
	return { html, text: normalizeText(html) }
}

/** Strip HTML comments, scripts, and tags and decode basic entities for visible text assertions */
export function normalizeText(html: string): string {
	return html
		.replace(/<script[\s\S]*?<\/script>/gi, " ")
		.replace(/<!--[\s\S]*?-->/g, "")
		.replace(/<[^>]+>/g, " ")
		.replace(/&quot;/g, '"')
		.replace(/&#x27;|&#39;/g, "'")
		.replace(/&amp;/g, "&")
		.replace(/&lt;/g, "<")
		.replace(/&gt;/g, ">")
		.replace(/&nbsp;/g, " ")
		.replace(/\s+/g, " ")
		.trim()
}

/** All tags matching a global regex */
export function findTags(html: string, pattern: RegExp): string[] {
	return Array.from(html.matchAll(pattern), (match) => match[0])
}

/** First tag matching a pattern, failing loudly when absent */
export function findTag(html: string, pattern: RegExp): string {
	const match = html.match(pattern)
	if (!match) {
		throw new Error(`Expected tag matching ${pattern} in HTML`)
	}
	return match[0]
}

/** First input tag matching a predicate */
export function findInput(html: string, predicate: (tag: string) => boolean): string {
	const tag = findTags(html, /<input[^>]*>/g).find(predicate)
	if (!tag) {
		throw new Error("Expected matching input tag in HTML")
	}
	return tag
}

/** Wrapper div attributes immediately preceding a paragraph with the given id */
export function wrapperAttrsBeforeId(html: string, id: string): string {
	return findTag(html, new RegExp(`<div([^>]*)><p[^>]*id="${id}"`))
}
