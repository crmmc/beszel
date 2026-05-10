import { t } from "@lingui/core/macro"
import { Trans } from "@lingui/react/macro"
import { PlusIcon, XIcon } from "lucide-react"
import { lazy, Suspense, useState } from "react"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { getAlertsByName } from "@/lib/alerts"
import { pb } from "@/lib/api"
import { $systems } from "@/lib/stores"
import { debounce } from "@/lib/utils"
import type { AlertContentProps } from "./alert-content"
import type { AlertInfo, AlertRecord } from "@/types"
import { Checkbox } from "@/components/ui/checkbox"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"

const Slider = lazy(() => import("@/components/ui/slider"))

const endpoint = "/api/beszel/user-alerts"
const alertDebounce = 400

const upsertAlert = debounce(
	async (params: { name: string; value: number; min: number; systems: string[]; target: string }) => {
		await pb.send(endpoint, { method: "POST", body: { ...params, overwrite: true } })
	},
	alertDebounce
)

const deleteAlert = debounce(
	async (params: { name: string; systems: string[]; target: string }) => {
		await pb.send(endpoint, { method: "DELETE", body: params })
	},
	alertDebounce
)

export default function MultiAlertContent({
	alertKey,
	data: alertData,
	system,
	alerts = [],
	global = false,
	overwriteExisting = false,
	initialAlertsState = {},
}: AlertContentProps & { alerts: AlertRecord[] }) {
	const [localRules, setLocalRules] = useState<AlertRecord[]>(alerts)
	const [adding, setAdding] = useState(false)

	const Icon = alertData.icon

	function getSystemIds(): string[] {
		if (!global) return [system.id]
		const allSystems = $systems.get()
		const systemIds: string[] = []
		for (const s of allSystems) {
			if (overwriteExisting || !getAlertsByName(initialAlertsState[s.id] ?? new Map(), alertKey).length) {
				systemIds.push(s.id)
			}
		}
		return systemIds
	}

	function handleAddRule() {
		setAdding(true)
	}

	function handleRuleCreated(rule: AlertRecord) {
		setLocalRules((prev) => [...prev, rule])
		setAdding(false)
	}

	function handleRuleDeleted(ruleId: string) {
		setLocalRules((prev) => prev.filter((r) => r.id !== ruleId))
	}

	const hasRules = localRules.length > 0 || adding

	return (
		<div className="rounded-lg border border-muted-foreground/15 hover:border-muted-foreground/20 transition-colors duration-100 group">
			<div className="flex flex-row items-center justify-between gap-4 p-4">
				<div className="grid gap-1 select-none">
					<p className="font-semibold flex gap-3 items-center">
						<Icon className="h-4 w-4 opacity-85" /> {alertData.name()}
					</p>
					{!hasRules && <span className="block text-sm text-muted-foreground">{alertData.desc()}</span>}
				</div>
				<Button variant="outline" size="sm" onClick={handleAddRule} className="gap-1.5 text-xs">
					<PlusIcon className="h-3.5 w-3.5" />
					<Trans>Add Rule</Trans>
				</Button>
			</div>
			{hasRules && (
				<div className="px-4 pb-4 grid gap-2">
					{/* Column headers */}
					<div className="flex items-center gap-2 px-2 text-xs text-muted-foreground">
						<span className="flex-1 min-w-24">{alertData.targetLabel?.() ?? t`Target`}</span>
						{!alertData.singleDesc && <span className="w-16 text-center">{t`Threshold`}</span>}
						{!alertData.singleDesc && <span className="w-fit" />}
						{alertData.fixedMin == null && <span className="w-14 text-center">{t`Minutes`}</span>}
						<span className="w-8" />
					</div>
					{localRules.map((rule) => (
						<MultiAlertRule
							key={rule.id}
							alertKey={alertKey}
							alertData={alertData}
							rule={rule}
							getSystemIds={getSystemIds}
							onDelete={handleRuleDeleted}
						/>
					))}
					{adding && (
						<MultiAlertRule
							alertKey={alertKey}
							alertData={alertData}
							rule={null}
							getSystemIds={getSystemIds}
							onDelete={() => setAdding(false)}
							onCreated={handleRuleCreated}
						/>
					)}
				</div>
			)}
		</div>
	)
}

function MultiAlertRule({
	alertKey,
	alertData,
	rule,
	getSystemIds,
	onDelete,
	onCreated,
}: {
	alertKey: string
	alertData: AlertInfo
	rule: AlertRecord | null
	getSystemIds: () => string[]
	onDelete: (id?: string) => void
	onCreated?: (rule: AlertRecord) => void
}) {
	const [target, setTarget] = useState(rule?.target || "")
	// For healthToggle types: value encodes health+level (0=no health/stopped, 1=health/unhealthy, 2=health/stopped)
	const initialValue = rule?.value ?? (alertData.start ?? (alertData.healthToggle ? 0 : alertData.levelOptions?.[0]?.value ?? 80))
	const [value, setValue] = useState(initialValue)
	const [min, setMin] = useState(rule?.min || (alertData.fixedMin ?? 10))

	// Health toggle state: value > 0 means health is enabled
	const healthEnabled = alertData.healthToggle ? value > 0 : false

	const isBooleanType = !!alertData.singleDesc
	const hasFixedMin = alertData.fixedMin != null
	const hasLevelOptions = !!alertData.levelOptions

	function sendUpsert(newTarget: string, newValue: number, newMin: number) {
		if (alertData.targetRequired && !newTarget.trim()) return
		const systems = getSystemIds()
		if (!systems.length) return
		upsertAlert({ name: alertKey, value: newValue, min: newMin, systems, target: newTarget.trim() })
	}

	function handleDelete() {
		if (rule) {
			const systems = getSystemIds()
			if (systems.length) {
				deleteAlert({ name: alertKey, systems, target: rule.target || "" })
			}
			onDelete(rule.id)
		} else {
			onDelete()
		}
	}

	function handleTargetBlur() {
		const trimmed = target.trim()
		if (alertData.targetRequired && !trimmed) return
		if (!rule && onCreated) {
			sendUpsert(trimmed, value, min)
			onCreated({ id: `temp-${Date.now()}`, name: alertKey, system: "", target: trimmed, value, min, triggered: 0 } as AlertRecord)
		} else {
			sendUpsert(trimmed, value, min)
		}
	}

	function handleHealthToggle(checked: boolean) {
		const newValue = checked ? 1 : 0
		setValue(newValue)
		sendUpsert(target, newValue, min)
	}

	function handleLevelChange(levelStr: string) {
		const newValue = parseInt(levelStr, 10)
		setValue(newValue)
		sendUpsert(target, newValue, min)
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
			{alertData.healthToggle && (
				<label className="flex items-center gap-1.5 text-xs whitespace-nowrap cursor-pointer">
					<Checkbox checked={healthEnabled} onCheckedChange={handleHealthToggle} className="h-3.5 w-3.5" />
					<Trans>Health</Trans>
				</label>
			)}
			{hasLevelOptions && (!alertData.healthToggle || healthEnabled) && (
				<Select value={String(value)} onValueChange={handleLevelChange}>
					<SelectTrigger className="h-8 w-[110px] text-xs">
						<SelectValue />
					</SelectTrigger>
					<SelectContent>
						{alertData.levelOptions!.map((opt) => (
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
								setValue(val)
								sendUpsert(target, val, min)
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
							setMin(val)
							sendUpsert(target, value, val)
						}
					}}
					min={1}
					max={60}
					className="w-14 h-8 text-center px-1"
					title={t`Minutes`}
				/>
			)}
			<Button variant="ghost" size="icon" className="h-8 w-8 shrink-0" onMouseDown={(e) => e.preventDefault()} onClick={handleDelete}>
				<XIcon className="h-3.5 w-3.5" />
			</Button>
		</div>
	)
}
