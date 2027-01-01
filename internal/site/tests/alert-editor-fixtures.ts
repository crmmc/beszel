// Interactive rendering for the multi-alert editor. No DOM library is available, so this is a
// node tree just complete enough for react-dom/client to commit into; handlers are invoked from
// the props React keeps on each host node. The DOM globals exist only while an editor is mounted,
// which also keeps Radix's layout effects (and so its closed Select portal) inert.
import { afterEach } from "bun:test"
import { act, createElement, useEffect, useState } from "react"
import { createRoot } from "react-dom/client"
import type { AlertDraftHandlers } from "@/components/alerts/alert-content"
import type { AlertInfo, AlertMap, AlertRecord, SystemRecord } from "@/types"
import { alertInfo } from "./alert-content-fixtures"

const { default: MultiAlertContent } = await import("../src/components/alerts/multi-alert-content")
const { deleteDraftTarget, renameDraftTarget, updateDraftAlert } = await import(
	"../src/components/alerts/alert-draft-actions"
)
const { getAlertsByName } = await import("../src/lib/alert-map")

const SYSTEM_ID = "system-1"
const mounted: MountedEditor[] = []

class TextNode {
	readonly nodeType: number = 3
	parentNode: ElementNode | null = null
	readonly nodeValue: string
	constructor(nodeValue: string) {
		this.nodeValue = nodeValue
	}
	get textContent() {
		return this.nodeValue
	}
}

type Node = ElementNode | TextNode

export class ElementNode {
	readonly nodeType: number = 1
	childNodes: Node[] = []
	parentNode: ElementNode | null = null
	readonly attributes = new Map<string, string>()
	readonly listeners = new Map<string, Set<() => void>>()
	readonly style: Record<string, string> = {}
	// React reads a select's options while committing it
	readonly options: never[] = []
	private value_ = ""
	readonly tagName: string
	readonly ownerDocument: ElementNode | null
	constructor(tagName: string, ownerDocument: ElementNode | null) {
		this.tagName = tagName
		this.ownerDocument = ownerDocument
	}
	get className() {
		return this.attributes.get("class") ?? ""
	}
	set className(value: string) {
		this.setAttribute("class", value)
	}
	get value() {
		return this.value_
	}
	set value(value: string) {
		this.value_ = String(value)
	}
	get type() {
		return this.attributes.get("type") ?? ""
	}
	set type(value: string) {
		this.setAttribute("type", value)
	}
	get firstChild(): Node | null {
		return this.childNodes[0] ?? null
	}
	get textContent() {
		return this.childNodes.map((child) => child.textContent).join("")
	}
	set textContent(value: string) {
		this.childNodes = value ? [new TextNode(value)] : []
	}
	setAttribute(name: string, value: unknown) {
		this.attributes.set(name, String(value))
	}
	removeAttribute(name: string) {
		this.attributes.delete(name)
	}
	getAttribute(name: string) {
		return this.attributes.get(name) ?? null
	}
	appendChild(child: Node) {
		child.parentNode = this
		this.childNodes.push(child)
		return child
	}
	insertBefore(child: Node, before: Node | null) {
		child.parentNode = this
		const index = before ? this.childNodes.indexOf(before) : -1
		if (index === -1) this.childNodes.push(child)
		else this.childNodes.splice(index, 0, child)
		return child
	}
	removeChild(child: Node) {
		const index = this.childNodes.indexOf(child)
		if (index === -1) throw new Error("removeChild: not a child")
		this.childNodes.splice(index, 1)
		child.parentNode = null
		return child
	}
	addEventListener(type: string, listener: () => void) {
		if (!this.listeners.has(type)) this.listeners.set(type, new Set())
		this.listeners.get(type)?.add(listener)
	}
	removeEventListener(type: string, listener: () => void) {
		this.listeners.get(type)?.delete(listener)
	}
	focus() {}
	closest() {
		return null
	}
	dispatchEvent() {
		return true
	}
}

class DocumentNode extends ElementNode {
	override readonly nodeType = 9
	readonly body = new ElementNode("body", this)
	readonly activeElement = null
	constructor() {
		super("#document", null)
	}
	createElement(tag: string) {
		return new ElementNode(tag, this)
	}
	createElementNS(_namespace: string, tag: string) {
		return new ElementNode(tag, this)
	}
	createTextNode(text: string) {
		return new TextNode(text)
	}
}

const DOM_GLOBALS = ["document", "window", "IS_REACT_ACT_ENVIRONMENT"] as const

/** React reads these globals while committing; put them in place for one mounted editor only */
function installDom(): () => void {
	const previous = DOM_GLOBALS.map((key) => [key, Object.getOwnPropertyDescriptor(globalThis, key)] as const)
	const document = new DocumentNode()
	const globals: Record<(typeof DOM_GLOBALS)[number], unknown> = {
		document,
		window: {
			document,
			HTMLIFrameElement: class {},
			HTMLSelectElement: class {
				get value() {
					return ""
				}
				set value(_value: string) {}
			},
			setTimeout,
			clearTimeout,
		},
		IS_REACT_ACT_ENVIRONMENT: true,
	}
	for (const key of DOM_GLOBALS) {
		Object.defineProperty(globalThis, key, { value: globals[key], configurable: true, writable: true })
	}
	return () => {
		for (const [key, descriptor] of previous) {
			if (descriptor) Object.defineProperty(globalThis, key, descriptor)
			else Reflect.deleteProperty(globalThis, key)
		}
	}
}

type Props = Record<string, (...args: unknown[]) => unknown>

function propsOf(node: ElementNode): Props {
	const key = Object.keys(node).find((name) => name.startsWith("__reactProps$"))
	if (!key) throw new Error("expected a node React rendered")
	return (node as unknown as Record<string, Props>)[key]
}

function find(node: ElementNode, predicate: (node: ElementNode) => boolean): ElementNode | null {
	for (const child of node.childNodes) {
		if (!(child instanceof ElementNode)) continue
		if (predicate(child)) return child
		const hit = find(child, predicate)
		if (hit) return hit
	}
	return null
}

export interface MountedEditor {
	/** Draft alerts by system id, as the alerts dialog holds them */
	draft: AlertMap
	/** Replaces the draft the way the realtime subscription reset does when nothing is unsaved */
	refresh(draft: AlertMap): void
	/** Mounted rule rows in display order */
	rows(): ElementNode[]
	/** The first button whose text is exactly `text` */
	button(text: string): ElementNode
	unmount(): void
}

/** Mounts the real MultiAlertContent with the same draft plumbing as the alerts dialog */
export function mountEditor(alertKey: string, draft: AlertMap): MountedEditor {
	const restore = installDom()
	const document = globalThis.document as unknown as DocumentNode
	const system = { id: SYSTEM_ID, name: SYSTEM_ID } as SystemRecord
	const editor: MountedEditor = {
		draft,
		refresh: () => {},
		rows: () => [],
		button: () => {
			throw new Error("not mounted")
		},
		unmount: () => {},
	}

	function Harness() {
		const [draftAlerts, setDraftAlerts] = useState(draft)
		useEffect(() => {
			editor.draft = draftAlerts
			editor.refresh = (next) =>
				act(() => {
					setDraftAlerts(next)
				})
		}, [draftAlerts])
		const getSystemIds = () => [SYSTEM_ID]
		const handlers: AlertDraftHandlers = {
			getSystemIds,
			onUpsert: (alert) => updateDraftAlert(getSystemIds, setDraftAlerts, alert),
			onDelete: (name, target) => deleteDraftTarget(getSystemIds, setDraftAlerts, name, target),
			onRenameTarget: (alert) => renameDraftTarget(getSystemIds, setDraftAlerts, alert),
		}
		return createElement(MultiAlertContent, {
			alertKey,
			data: alertInfo[alertKey] as AlertInfo,
			system,
			alerts: getAlertsByName(draftAlerts[SYSTEM_ID] ?? new Map(), alertKey),
			initialAlertsState: {},
			draft: handlers,
		})
	}

	const root = createRoot(document as unknown as HTMLElement, {
		onUncaughtError: (error) => {
			console.error("UNCAUGHT", error)
		},
	})
	try {
		act(() => {
			root.render(createElement(Harness))
		})
	} catch (error) {
		restore()
		throw error
	}
	editor.rows = () => {
		const rules = (document.body.firstChild as ElementNode).childNodes[1] as ElementNode
		return rules.childNodes.filter((node): node is ElementNode => node instanceof ElementNode).slice(1)
	}
	editor.button = (text) => {
		const hit = find(document.body, (node) => node.tagName === "button" && node.textContent === text)
		if (!hit) throw new Error(`expected a button labelled ${text}`)
		return hit
	}
	let closed = false
	editor.unmount = () => {
		if (closed) return
		closed = true
		act(() => {
			root.unmount()
		})
		restore()
	}
	mounted.push(editor)
	return editor
}

// A failing assertion must not leave the DOM globals in place for the next test file
afterEach(() => {
	for (const editor of mounted.splice(0).reverse()) editor.unmount()
})

export function rule(id: string, name: string, target: string, value: number, min = 10): AlertRecord {
	return { id, system: SYSTEM_ID, name, target, value, min, triggered: 0 } as AlertRecord
}

export function draftOf(...alerts: AlertRecord[]): AlertMap {
	return { [SYSTEM_ID]: new Map(alerts.map((alert) => [alert.id, alert])) }
}

export function draftRules(editor: MountedEditor): AlertRecord[] {
	return Array.from(editor.draft[SYSTEM_ID]?.values() ?? [])
}

/** Inputs the user can see in a rule row: target, threshold and minutes (the level picker is a button) */
export function inputs(row: ElementNode): ElementNode[] {
	return row.childNodes.filter(
		(node): node is ElementNode =>
			node instanceof ElementNode && node.tagName === "input" && node.getAttribute("aria-hidden") !== "true"
	)
}

export function enter(input: ElementNode, value: string) {
	act(() => {
		propsOf(input).onChange({ target: { value } })
	})
}

export function blur(input: ElementNode) {
	act(() => {
		propsOf(input).onBlur()
	})
}

export function click(element: ElementNode) {
	act(() => {
		propsOf(element).onClick()
	})
}
