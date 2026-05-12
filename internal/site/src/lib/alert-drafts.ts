import type { AlertMap, AlertRecord } from "@/types"

const KEY_SEPARATOR = "\x1f"

export interface AlertDraftInput {
	name: string
	value: number
	min: number
	target?: string
}

export interface AlertDraftUpsert extends AlertDraftInput {
	target: string
	systems: string[]
	overwrite: boolean
}

export interface AlertDraftDelete {
	name: string
	target: string
	systems: string[]
}

export interface AlertDraftBatch {
	upserts: AlertDraftUpsert[]
	deletes: AlertDraftDelete[]
}

export interface AlertTargetRename extends AlertDraftInput {
	oldTarget: string
	newTarget: string
}

export function cloneAlertMap(alerts: AlertMap): AlertMap {
	const nextAlerts: AlertMap = {}
	for (const [systemId, systemAlerts] of Object.entries(alerts)) {
		nextAlerts[systemId] = new Map(systemAlerts)
	}
	return nextAlerts
}

export function upsertDraftAlert(alerts: AlertMap, systems: string[], input: AlertDraftInput): AlertMap {
	const nextAlerts = cloneAlertMap(alerts)
	for (const systemId of systems) {
		const systemAlerts = new Map(nextAlerts[systemId] ?? new Map())
		const target = normalizeTarget(input.target)
		const existing = findAlert(systemAlerts, input.name, target)
		const draftAlert = createDraftAlert(systemId, { ...input, target }, existing)
		if (existing) {
			systemAlerts.delete(existing.id)
		}
		systemAlerts.set(draftAlert.id, draftAlert)
		nextAlerts[systemId] = systemAlerts
	}
	return nextAlerts
}

export function deleteDraftAlert(alerts: AlertMap, systems: string[], name: string, target = ""): AlertMap {
	const nextAlerts = cloneAlertMap(alerts)
	const normalizedTarget = normalizeTarget(target)
	for (const systemId of systems) {
		const systemAlerts = new Map(nextAlerts[systemId] ?? new Map())
		for (const [id, alert] of systemAlerts) {
			if (alert.name === name && normalizeTarget(alert.target) === normalizedTarget) {
				systemAlerts.delete(id)
			}
		}
		nextAlerts[systemId] = systemAlerts
	}
	return nextAlerts
}

export function replaceSystemDraftAlerts(alerts: AlertMap, systemId: string, sourceAlerts: AlertRecord[]): AlertMap {
	const nextAlerts = cloneAlertMap(alerts)
	const systemAlerts = new Map<string, AlertRecord>()
	for (const alert of sourceAlerts) {
		const draftAlert = createDraftAlert(systemId, alert)
		systemAlerts.set(draftAlert.id, draftAlert)
	}
	nextAlerts[systemId] = systemAlerts
	return nextAlerts
}

export function buildAlertBatch(baseAlerts: AlertMap, draftAlerts: AlertMap): AlertDraftBatch {
	const baseIndex = indexAlerts(baseAlerts)
	const draftIndex = indexAlerts(draftAlerts)
	const upserts = groupUpserts(baseIndex, draftIndex)
	const deletes = groupDeletes(baseIndex, draftIndex)
	return { upserts, deletes }
}

export function hasAlertBatchChanges(batch: AlertDraftBatch): boolean {
	return batch.upserts.length > 0 || batch.deletes.length > 0
}

function normalizeTarget(target?: string): string {
	return target?.trim() ?? ""
}

function findAlert(systemAlerts: Map<string, AlertRecord>, name: string, target: string): AlertRecord | undefined {
	for (const alert of systemAlerts.values()) {
		if (alert.name === name && normalizeTarget(alert.target) === target) {
			return alert
		}
	}
}

function createDraftAlert(systemId: string, input: AlertDraftInput, existing?: AlertRecord): AlertRecord {
	const target = normalizeTarget(input.target)
	return {
		...existing,
		id: existing?.id ?? getDraftId(systemId, input.name, target),
		system: systemId,
		name: input.name,
		target,
		value: input.value,
		min: input.min,
		triggered: existing?.triggered ?? 0,
	} as AlertRecord
}

function getDraftId(systemId: string, name: string, target: string): string {
	return `draft-${systemId}-${name}-${target}`
}

function indexAlerts(alerts: AlertMap): Map<string, AlertRecord> {
	const indexedAlerts = new Map<string, AlertRecord>()
	for (const systemAlerts of Object.values(alerts)) {
		for (const alert of systemAlerts.values()) {
			indexedAlerts.set(getAlertKey(alert), alert)
		}
	}
	return indexedAlerts
}

function getAlertKey(alert: AlertRecord): string {
	return [alert.system, alert.name, normalizeTarget(alert.target)].join(KEY_SEPARATOR)
}

function groupUpserts(baseIndex: Map<string, AlertRecord>, draftIndex: Map<string, AlertRecord>): AlertDraftUpsert[] {
	const groups = new Map<string, AlertDraftUpsert>()
	for (const [key, draftAlert] of draftIndex) {
		const baseAlert = baseIndex.get(key)
		if (baseAlert && baseAlert.value === draftAlert.value && baseAlert.min === draftAlert.min) {
			continue
		}
		const target = normalizeTarget(draftAlert.target)
		const groupKey = [draftAlert.name, target, draftAlert.value, draftAlert.min].join(KEY_SEPARATOR)
		const group = groups.get(groupKey)
		if (group) {
			group.systems.push(draftAlert.system)
		} else {
			groups.set(groupKey, {
				name: draftAlert.name,
				target,
				value: draftAlert.value,
				min: draftAlert.min,
				systems: [draftAlert.system],
				overwrite: true,
			})
		}
	}
	return Array.from(groups.values())
}

function groupDeletes(baseIndex: Map<string, AlertRecord>, draftIndex: Map<string, AlertRecord>): AlertDraftDelete[] {
	const groups = new Map<string, AlertDraftDelete>()
	for (const [key, baseAlert] of baseIndex) {
		if (draftIndex.has(key)) {
			continue
		}
		const target = normalizeTarget(baseAlert.target)
		const groupKey = [baseAlert.name, target].join(KEY_SEPARATOR)
		const group = groups.get(groupKey)
		if (group) {
			group.systems.push(baseAlert.system)
		} else {
			groups.set(groupKey, { name: baseAlert.name, target, systems: [baseAlert.system] })
		}
	}
	return Array.from(groups.values())
}
