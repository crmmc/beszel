import type { AlertMap, AlertRecord, SystemRecord } from "@/types"

/** Get all alerts of a given type for a system */
export function getAlertsByName(systemAlerts: Map<string, AlertRecord>, name: string): AlertRecord[] {
	const results: AlertRecord[] = []
	for (const alert of systemAlerts.values()) {
		if (alert.name === name) {
			results.push(alert)
		}
	}
	return results
}

/** Get the first alert of a given type (for non-target alert types) */
export function getFirstAlert(systemAlerts: Map<string, AlertRecord>, name: string): AlertRecord | undefined {
	for (const alert of systemAlerts.values()) {
		if (alert.name === name) {
			return alert
		}
	}
	return undefined
}

export function hasAlertByNameAndTarget(systemAlerts: Map<string, AlertRecord>, name: string, target: string): boolean {
	const normalizedTarget = target.trim()
	for (const alert of systemAlerts.values()) {
		if (alert.name === name && (alert.target || "").trim() === normalizedTarget) {
			return true
		}
	}
	return false
}

export function getGlobalAlertSystemIds(
	baseline: AlertMap,
	systems: readonly SystemRecord[],
	name: string,
	target = "",
	overwrite = false
): string[] {
	return systems
		.filter((s) => overwrite || !hasAlertByNameAndTarget(baseline[s.id] ?? new Map(), name, target))
		.map((s) => s.id)
}

export function getAlertTargetSystemIds(
	currentTab: string,
	systemId: string,
	baseline: AlertMap,
	systems: readonly SystemRecord[],
	name: string,
	target = "",
	overwrite = false
): string[] {
	if (currentTab !== "global") return [systemId]
	return getGlobalAlertSystemIds(baseline, systems, name, target, overwrite)
}

export function removeAlertsByName(systemAlerts: Map<string, AlertRecord>, name: string): Map<string, AlertRecord> {
	const nextAlerts = new Map(systemAlerts)
	for (const [id, alert] of nextAlerts) {
		if (alert.name === name) {
			nextAlerts.delete(id)
		}
	}
	return nextAlerts
}
