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
		if (alert.name === name && (alert.target || "") === normalizedTarget) {
			return true
		}
	}
	return false
}

export function getSystemIdsWithAlertByNameAndTarget(
	alerts: AlertMap,
	systems: readonly SystemRecord[],
	name: string,
	target = ""
): string[] {
	return systems
		.filter((system) => hasAlertByNameAndTarget(alerts[system.id] ?? new Map(), name, target))
		.map((system) => system.id)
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
