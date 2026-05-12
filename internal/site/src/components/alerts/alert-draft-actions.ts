import type { Dispatch, SetStateAction } from "react"
import {
	deleteDraftAlert,
	upsertDraftAlert,
	type AlertDraftBatch,
	type AlertDraftInput,
	type AlertTargetRename,
} from "@/lib/alert-drafts"
import { pb } from "@/lib/api"
import type { AlertMap } from "@/types"
import type { AlertDraftHandlers } from "./alert-content"

const batchEndpoint = "/api/beszel/user-alerts/batch"

export async function saveAlertBatch(changes: AlertDraftBatch) {
	await pb.send<{ success: boolean }>(batchEndpoint, {
		method: "POST",
		body: changes,
	})
}

export function updateDraftAlert(
	getSystemIds: AlertDraftHandlers["getSystemIds"],
	setDraftAlerts: Dispatch<SetStateAction<AlertMap>>,
	alert: AlertDraftInput
) {
	const systemIds = getSystemIds(alert.name, alert.target)
	if (!systemIds.length) return
	setDraftAlerts((currentAlerts) => upsertDraftAlert(currentAlerts, systemIds, alert))
}

export function deleteDraftTarget(
	getSystemIds: AlertDraftHandlers["getSystemIds"],
	setDraftAlerts: Dispatch<SetStateAction<AlertMap>>,
	name: string,
	target = ""
) {
	const systemIds = getSystemIds(name, target)
	if (!systemIds.length) return
	setDraftAlerts((currentAlerts) => deleteDraftAlert(currentAlerts, systemIds, name, target))
}

export function renameDraftTarget(
	getSystemIds: AlertDraftHandlers["getSystemIds"],
	setDraftAlerts: Dispatch<SetStateAction<AlertMap>>,
	alert: AlertTargetRename
) {
	const systemIds = getSystemIds(alert.name, alert.newTarget)
	if (!systemIds.length) return
	setDraftAlerts((currentAlerts) => {
		const withoutOldTarget = deleteDraftAlert(currentAlerts, systemIds, alert.name, alert.oldTarget)
		return upsertDraftAlert(withoutOldTarget, systemIds, { ...alert, target: alert.newTarget })
	})
}
