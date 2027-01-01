import { expect, test } from "bun:test"
import { createElement } from "react"
import { renderToStaticMarkup } from "react-dom/server"
import type { AlertInfo } from "@/types"
import { alertInfo, translatedMessages } from "./alert-content-fixtures"
import { blur, click, draftOf, draftRules, enter, inputs, mountEditor, rule } from "./alert-editor-fixtures"

const { MultiAlertRule } = await import("../src/components/alerts/multi-alert-rule")

test("TestPostMergeMultiAlertRuleSync", () => {
	// Renaming a target onto another rule merges the draft into the surviving id (alert-drafts reuses
	// it), so the row mounted for that id must follow the new value instead of keeping the old one.
	const collision = mountEditor(
		"DockerMemory",
		draftOf(rule("a1", "DockerMemory", "foo", 512), rule("b2", "DockerMemory", "bar", 256))
	)
	const [a1Row, b2Row] = collision.rows()
	const [b2Target] = inputs(b2Row)
	enter(b2Target, "foo")
	blur(b2Target)
	expect(draftRules(collision)).toMatchObject([{ id: "a1", target: "foo", value: 256 }])
	const [mergedRow] = collision.rows()
	expect(mergedRow).toBe(a1Row)
	expect(inputs(mergedRow)[1].value).toBe("256")
	// The next edit builds on the merged value rather than writing the stale one back.
	enter(inputs(mergedRow)[2], "20")
	expect(draftRules(collision)).toMatchObject([{ value: 256, min: 20 }])
	collision.unmount()

	// A realtime refresh replaces the draft while the editor is open; the rule keeps its id.
	const refreshed = mountEditor("DockerMemory", draftOf(rule("c3", "DockerMemory", "db", 80)))
	const [c3Row] = refreshed.rows()
	refreshed.refresh(draftOf(rule("c3", "DockerMemory", "db2", 90, 15)))
	const [c3Again] = refreshed.rows()
	expect(c3Again).toBe(c3Row)
	expect(inputs(c3Again).map((input) => input.value)).toEqual(["db2", "90", "15"])
	enter(inputs(c3Again)[1], "95")
	expect(draftRules(refreshed)).toMatchObject([{ target: "db2", value: 95, min: 15 }])
	refreshed.unmount()

	// Plain editing: the target is committed on blur, and a re-render that carries the same rule
	// values (here only the trigger state changed) must not reset what is being typed.
	const editing = mountEditor("DockerMemory", draftOf(rule("d4", "DockerMemory", "web", 70)))
	const [d4Target] = inputs(editing.rows()[0])
	enter(d4Target, "nginx")
	blur(d4Target)
	expect(draftRules(editing)).toMatchObject([{ target: "nginx", value: 70, min: 10 }])
	expect(inputs(editing.rows()[0])[0].value).toBe("nginx")
	const [d4TargetAgain] = inputs(editing.rows()[0])
	enter(d4TargetAgain, "ngi")
	editing.refresh(draftOf({ ...draftRules(editing)[0], triggered: 1 }))
	expect(inputs(editing.rows()[0])[0].value).toBe("ngi")
	// A new rule has no record yet; its typed target must survive until blur creates it.
	click(editing.button("Add Rule"))
	const withNewRow = editing.rows()
	const [newTarget] = inputs(withNewRow[withNewRow.length - 1])
	enter(newTarget, "api")
	expect(newTarget.value).toBe("api")
	blur(newTarget)
	expect(
		draftRules(editing)
			.map((alert) => alert.target)
			.sort()
	).toEqual(["api", "nginx"])
	editing.unmount()
})

test("TestPostMergeProcessRegexUI", () => {
	// (?i) is valid Go RE2 and accepted by the hub; the editor must not reject it with a JS RegExp.
	const editor = mountEditor("ProcessStatus", draftOf(rule("p1", "ProcessStatus", "nginx", 1)))
	const [target] = inputs(editor.rows()[0])
	enter(target, "(?i)nginx")
	blur(target)
	expect(draftRules(editor)).toMatchObject([{ target: "(?i)nginx", value: 1, min: 10 }])
	// JS-only syntax is no longer pre-validated either; the server decides when the batch is saved.
	const [renamed] = inputs(editor.rows()[0])
	enter(renamed, "(?<=nginx)worker")
	blur(renamed)
	expect(draftRules(editor)[0].target).toBe("(?<=nginx)worker")
	// Creating a rule and editing its minutes go through the same path.
	click(editor.button("Add Rule"))
	const rows = editor.rows()
	const [created] = inputs(rows[rows.length - 1])
	enter(created, "(?i)nginx")
	blur(created)
	const afterCreate = editor.rows()
	enter(inputs(afterCreate[afterCreate.length - 1])[1], "20")
	expect(draftRules(editor).at(-1)).toMatchObject({ target: "(?i)nginx", min: 20 })
	editor.unmount()
})

test("TestPostMergeMultiAlertRuleLabels", () => {
	const placeholders = [
		["ServiceStatus", "e.g. nginx"],
		["ProcessStatus", "e.g. nginx|python3.*server\\.py"],
	] as const
	for (const [alertKey, placeholder] of placeholders) {
		const { html, messages } = renderRule(alertInfo[alertKey])
		expect(html).toContain(`placeholder="${placeholder}"`)
		expect(messages).toContain(placeholder)
	}
	// The fallback for a required target without its own placeholder is translated as well.
	const fallback = renderRule({ ...alertInfo.ServiceStatus, targetPlaceholder: undefined })
	expect(fallback.html).toContain('placeholder="e.g. nginx"')
	expect(fallback.messages).toContain("e.g. nginx")
	// The icon-only delete button gets an accessible name that goes through translation.
	const { html, messages } = renderRule(alertInfo.DockerState)
	expect(html).toMatch(/<button[^>]*aria-label="Delete rule"[^>]*>/)
	expect(messages).toContain("Delete rule")
})

function renderRule(alertData: AlertInfo) {
	translatedMessages.length = 0
	const html = renderToStaticMarkup(
		createElement(MultiAlertRule, {
			alertKey: "Synthetic",
			alertData,
			rule: null,
			getSystemIds: () => [],
			onDelete: () => {},
			draft: { getSystemIds: () => [], onUpsert: () => {}, onDelete: () => {}, onRenameTarget: () => {} },
		})
	)
	return { html, messages: [...translatedMessages] }
}
