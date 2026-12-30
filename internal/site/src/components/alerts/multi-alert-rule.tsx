import { t } from "@lingui/core/macro"
import { XIcon } from "lucide-react"
import { Suspense, useState } from "react"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import type { AlertInfo, AlertRecord } from "@/types"
import type { AlertDraftHandlers } from "./alert-content"

export type RuleUpdate = Pick<AlertRecord, "target" | "value" | "min">

export function MultiAlertRule({
	alertKey,
	alertData,
	rule,
	getSystemIds,
	draft,
	onDelete,
	onCreated,
	onUpdate,
}: {
	alertKey: string
	alertData: AlertInfo
	rule: AlertRecord | null
	getSystemIds: (target?: string) => string[]
	draft: AlertDraftHandlers
	onDelete: (id?: string) => void
	onCreated?: (rule: AlertRecord) => void
	onUpdate?: (id: string, update: RuleUpdate) => void
}) {
	const [target, setTarget] = useState(rule?.target || "")
	const initialValue = rule?.value ?? alertData.start ?? alertData.levelOptions?.[0]?.value ?? 80
	const [value, setValue] = useState(initialValue)
	const [min, setMin] = useState(rule?.min || (alertData.fixedMin ?? 10))
	const [targetError, setTargetError] = useState("")

	const isBooleanType = !!alertData.singleDesc
	const hasFixedMin = alertData.fixedMin != null
	const hasLevelOptions = !!alertData.levelOptions

	function sendUpsert(newTarget: string, newValue: number, newMin: number) {
		const trimmedTarget = newTarget.trim()
		if (alertData.targetRequired && !trimmedTarget) return
		if (alertKey === "ProcessStatus") {
			try {
				new RegExp(trimmedTarget)
				setTargetError("")
			} catch (e) {
				setTargetError((e as Error).message)
				return
			}
		}
		if (!getSystemIds(trimmedTarget).length) return
		draft.onUpsert({ name: alertKey, value: newValue, min: newMin, target: trimmedTarget })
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
			draft.onDelete(alertKey, rule.target || "")
			onDelete(rule.id)
		} else {
			onDelete()
		}
	}

	function handleTargetBlur() {
		const oldTarget = rule?.target || ""
		const trimmed = target.trim()
		if (alertData.targetRequired && !trimmed) return
		if (alertKey === "ProcessStatus") {
			try {
				new RegExp(trimmed)
				setTargetError("")
			} catch (e) {
				setTargetError((e as Error).message)
				return
			}
		}
		if (!rule && onCreated) {
			if (!getSystemIds(trimmed).length) return
			draft.onUpsert({ name: alertKey, value, min, target: trimmed })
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
			if (!getSystemIds(trimmed).length) return
			draft.onRenameTarget({ name: alertKey, value, min, oldTarget, newTarget: trimmed })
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
		<div>
			<div className="flex items-center gap-2 p-2 rounded border border-muted-foreground/10 bg-muted/30">
				<Input
					type="text"
					placeholder={alertData.targetPlaceholder || (alertData.targetRequired ? "e.g. nginx" : t`Empty = all`)}
					value={target}
					onChange={(e) => {
						setTarget(e.target.value)
						if (targetError) setTargetError("")
					}}
					onBlur={handleTargetBlur}
					className={`h-8 flex-1 min-w-24${targetError ? " border-destructive" : ""}`}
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
			{targetError && <p className="text-xs text-destructive mt-1 px-2">{targetError}</p>}
		</div>
	)
}
