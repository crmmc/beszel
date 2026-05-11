import { t } from "@lingui/core/macro"
import { XIcon } from "lucide-react"
import { Suspense, useState } from "react"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { pb } from "@/lib/api"
import { debounce } from "@/lib/utils"
import type { AlertInfo, AlertRecord } from "@/types"

const endpoint = "/api/beszel/user-alerts"
const alertDebounce = 400

const failedUpdateToast = async (error: unknown) => {
	console.error(error)
	const { toast } = await import("@/components/ui/use-toast")
	toast({
		title: t`Failed to update alert`,
		description: t`Please check logs for more details.`,
		variant: "destructive",
	})
}

async function upsertAlertNow(params: { name: string; value: number; min: number; systems: string[]; target: string }) {
	try {
		await pb.send(endpoint, { method: "POST", body: { ...params, overwrite: true } })
	} catch (error) {
		await failedUpdateToast(error)
		throw error
	}
}

async function deleteAlertNow(params: { name: string; systems: string[]; target: string }) {
	try {
		await pb.send(endpoint, { method: "DELETE", body: params })
	} catch (error) {
		await failedUpdateToast(error)
		throw error
	}
}

const upsertAlert = debounce(
	async (params: { name: string; value: number; min: number; systems: string[]; target: string }) => {
		try {
			await upsertAlertNow(params)
		} catch {
			// failedUpdateToast already surfaced the error.
		}
	},
	alertDebounce
)

const deleteAlert = debounce(async (params: { name: string; systems: string[]; target: string }) => {
	try {
		await deleteAlertNow(params)
	} catch {
		// failedUpdateToast already surfaced the error.
	}
}, alertDebounce)

async function renameAlertTarget(params: {
	name: string
	value: number
	min: number
	systems: string[]
	oldTarget: string
	newTarget: string
}) {
	// POST first (with overwrite) so the new-target rule exists before we drop
	// the old one. If POST throws, the old rule is still intact and the user
	// can retry; this avoids losing the alert configuration on transient errors.
	await upsertAlertNow({
		name: params.name,
		value: params.value,
		min: params.min,
		systems: params.systems,
		target: params.newTarget,
	})
	// Only delete the old target after the new one was safely created.
	await deleteAlertNow({ name: params.name, systems: params.systems, target: params.oldTarget })
}

export type RuleUpdate = Pick<AlertRecord, "target" | "value" | "min">

export function MultiAlertRule({
	alertKey,
	alertData,
	rule,
	getSystemIds,
	onDelete,
	onCreated,
	onUpdate,
}: {
	alertKey: string
	alertData: AlertInfo
	rule: AlertRecord | null
	getSystemIds: (target?: string) => string[]
	onDelete: (id?: string) => void
	onCreated?: (rule: AlertRecord) => void
	onUpdate?: (id: string, update: RuleUpdate) => void
}) {
	const [target, setTarget] = useState(rule?.target || "")
	const initialValue = rule?.value ?? alertData.start ?? alertData.levelOptions?.[0]?.value ?? 80
	const [value, setValue] = useState(initialValue)
	const [min, setMin] = useState(rule?.min || (alertData.fixedMin ?? 10))

	const isBooleanType = !!alertData.singleDesc
	const hasFixedMin = alertData.fixedMin != null
	const hasLevelOptions = !!alertData.levelOptions

	function sendUpsert(newTarget: string, newValue: number, newMin: number) {
		const trimmedTarget = newTarget.trim()
		if (alertData.targetRequired && !trimmedTarget) return
		const systems = getSystemIds(trimmedTarget)
		if (!systems.length) return
		upsertAlert({ name: alertKey, value: newValue, min: newMin, systems, target: trimmedTarget })
	}

	function syncRule(newTarget: string, newValue: number, newMin: number) {
		if (rule) {
			onUpdate?.(rule.id, { target: newTarget.trim(), value: newValue, min: newMin })
		}
	}

	function getPersistedTarget() {
		return rule ? rule.target || "" : target
	}

	function handleDelete() {
		if (rule) {
			const systems = getSystemIds(rule.target || "")
			if (systems.length) {
				deleteAlert({ name: alertKey, systems, target: rule.target || "" })
			}
			onDelete(rule.id)
		} else {
			onDelete()
		}
	}

	async function handleTargetBlur() {
		const oldTarget = rule?.target || ""
		const trimmed = target.trim()
		if (alertData.targetRequired && !trimmed) return
		if (!rule && onCreated) {
			const systems = getSystemIds(trimmed)
			if (!systems.length) return
			await upsertAlertNow({ name: alertKey, value, min, systems, target: trimmed })
			onCreated({
				id: `temp-${Date.now()}`,
				name: alertKey,
				system: "",
				target: trimmed,
				value,
				min,
				triggered: 0,
			} as AlertRecord)
			return
		}
		if (oldTarget === trimmed) {
			sendUpsert(trimmed, value, min)
		} else {
			const systems = getSystemIds(trimmed)
			if (!systems.length) return
			await renameAlertTarget({ name: alertKey, value, min, systems, oldTarget, newTarget: trimmed })
		}
		syncRule(trimmed, value, min)
	}

	function handleLevelChange(levelStr: string) {
		const newValue = parseInt(levelStr, 10)
		const persistedTarget = getPersistedTarget()
		setValue(newValue)
		sendUpsert(persistedTarget, newValue, min)
		syncRule(persistedTarget, newValue, min)
	}

	return (
		<div className="flex items-center gap-2 p-2 rounded border border-muted-foreground/10 bg-muted/30">
			<Input
				type="text"
				placeholder={alertData.targetPlaceholder || (alertData.targetRequired ? "e.g. nginx" : t`Empty = all`)}
				value={target}
				onChange={(e) => setTarget(e.target.value)}
				onBlur={handleTargetBlur}
				className="h-8 flex-1 min-w-24"
				autoFocus={!rule}
			/>
			{hasLevelOptions && (
				<Select value={String(value)} onValueChange={handleLevelChange}>
					<SelectTrigger className="h-8 w-[110px] text-xs">
						<SelectValue />
					</SelectTrigger>
					<SelectContent>
						{alertData.levelOptions?.map((opt) => (
							<SelectItem key={opt.value} value={String(opt.value)}>
								{opt.label()}
							</SelectItem>
						))}
					</SelectContent>
				</Select>
			)}
			{!isBooleanType && !hasLevelOptions && (
				<Suspense fallback={null}>
					<Input
						type="number"
						value={value}
						onChange={(e) => {
							let val = parseFloat(e.target.value)
							if (!Number.isNaN(val)) {
								if (alertData.max != null) val = Math.min(val, alertData.max)
								if (alertData.min != null) val = Math.max(val, alertData.min)
								const persistedTarget = getPersistedTarget()
								setValue(val)
								sendUpsert(persistedTarget, val, min)
								syncRule(persistedTarget, val, min)
							}
						}}
						step={alertData.step ?? 1}
						min={alertData.min ?? 1}
						max={alertData.max ?? 99}
						className="w-16 h-8 text-center px-1"
					/>
					<span className="text-xs text-muted-foreground whitespace-nowrap">{alertData.unit}</span>
				</Suspense>
			)}
			{!hasFixedMin && (
				<Input
					type="number"
					value={min}
					onChange={(e) => {
						let val = parseInt(e.target.value, 10)
						if (!Number.isNaN(val)) {
							val = Math.max(1, Math.min(val, 60))
							const persistedTarget = getPersistedTarget()
							setMin(val)
							sendUpsert(persistedTarget, value, val)
							syncRule(persistedTarget, value, val)
						}
					}}
					min={1}
					max={60}
					className="w-14 h-8 text-center px-1"
					title={t`Minutes`}
				/>
			)}
			<Button
				variant="ghost"
				size="icon"
				className="h-8 w-8 shrink-0"
				onMouseDown={(e) => e.preventDefault()}
				onClick={handleDelete}
			>
				<XIcon className="h-3.5 w-3.5" />
			</Button>
		</div>
	)
}
