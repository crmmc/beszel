import { Plural, Trans } from "@lingui/react/macro"
import { lazy, Suspense, useEffect, useState } from "react"
import { Switch } from "@/components/ui/switch"
import { Input } from "@/components/ui/input"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import type { AlertDraftInput, AlertTargetRename } from "@/lib/alert-drafts"
import { cn } from "@/lib/utils"
import type { AlertInfo, AlertRecord, AlertUnit, SystemRecord } from "@/types"

const Slider = lazy(() => import("@/components/ui/slider"))
const MultiAlertContent = lazy(() => import("./multi-alert-content"))

function getUnitIndex(units: AlertUnit[], value: number) {
	if (value <= units[0].max) {
		return 0
	}
	for (let i = units.length - 1; i > 0; i--) {
		const { min, max, factor } = units[i]
		const val = value / factor
		if (val >= min && val <= max) {
			return i
		}
	}
	return 0
}

export interface AlertContentProps {
	alertKey: string
	data: AlertInfo
	system: SystemRecord
	alert?: AlertRecord
	alerts?: AlertRecord[]
	global?: boolean
	overwriteExisting?: boolean
	initialAlertsState?: Record<string, Map<string, AlertRecord>>
	draft: AlertDraftHandlers
}

export interface AlertDraftHandlers {
	getSystemIds: (name: string, target?: string) => string[]
	onUpsert: (alert: AlertDraftInput) => void
	onDelete: (name: string, target?: string) => void
	onRenameTarget: (alert: AlertTargetRename) => void
}

export function AlertContent(props: AlertContentProps) {
	if (props.data.supportsTarget) {
		return (
			<Suspense fallback={<div className="h-16" />}>
				<MultiAlertContent {...props} alerts={props.alerts ?? []} />
			</Suspense>
		)
	}
	return <SingleAlertContent {...props} />
}

function SingleAlertContent({ alertKey, data: alertData, alert, global = false, draft }: AlertContentProps) {
	const { name } = alertData

	const singleDescription = alertData.singleDesc?.()
	const noDuration = alertData.noDuration === true
	const noThreshold = !!singleDescription || alertData.noThreshold === true
	const { valueOptions, units } = alertData
	const hasControls = !(noThreshold && noDuration) || !!valueOptions

	const [checked, setChecked] = useState(global ? false : !!alert)
	const [min, setMin] = useState(alert?.min || (noDuration ? 0 : 10))
	const [unitIndex, setUnitIndex] = useState(() => (units ? getUnitIndex(units, alert?.value ?? 0) : 0))
	const unit = units?.[unitIndex]
	const factor = unit?.factor ?? 1
	const [value, setValue] = useState(() =>
		Number(((alert?.value ?? (noThreshold ? 0 : (alertData.start ?? 80))) / factor).toFixed(6))
	)
	const unitLabel = unit?.unit ?? alertData.unit
	const valueMin = unit?.min ?? alertData.min ?? 1
	const valueMax = unit?.max ?? alertData.max ?? 99
	const valueStep = unit?.step ?? alertData.step ?? 1

	const Icon = alertData.icon

	useEffect(() => {
		if (global) return
		setChecked(!!alert)
		setMin(alert?.min || (noDuration ? 0 : 10))
		setValue(Number(((alert?.value ?? (noThreshold ? 0 : (alertData.start ?? 80))) / factor).toFixed(6)))
	}, [alert, alertData.start, global, noDuration, noThreshold, factor])

	function sendUpsert(min: number, value: number) {
		draft.onUpsert({ name: alertKey, value: Number((value * factor).toFixed(6)), min })
	}

	return (
		<div className="rounded-lg border border-muted-foreground/15 hover:border-muted-foreground/20 transition-colors duration-100 group">
			<label
				htmlFor={`s${name}`}
				className={cn("flex flex-row items-center justify-between gap-4 cursor-pointer p-4", {
					"pb-0": checked,
				})}
			>
				<div className="grid gap-1 select-none">
					<p className="font-semibold flex gap-3 items-center">
						<Icon className="h-4 w-4 opacity-85" /> {alertData.name()}
					</p>
					{!checked && <span className="block text-sm text-muted-foreground">{alertData.desc()}</span>}
				</div>
				<Switch
					id={`s${name}`}
					checked={checked}
					onCheckedChange={(newChecked) => {
						setChecked(newChecked)
						if (newChecked) {
							sendUpsert(min, value)
						} else {
							draft.onDelete(alertKey)
						}
					}}
				/>
			</label>
			{checked && hasControls && (
				<div className="grid sm:grid-cols-2 mt-1.5 gap-5 px-4 pb-5 tabular-nums text-muted-foreground">
					<Suspense fallback={<div className="h-10" />}>
						{valueOptions && (
							<div>
								<p className="text-sm block h-6">{valueOptions.label()}</p>
								<Select
									value={String(value)}
									onValueChange={(next) => {
										const val = Number(next)
										setValue(val)
										sendUpsert(min, val)
									}}
								>
									<SelectTrigger className="h-8 w-44">
										<SelectValue />
									</SelectTrigger>
									<SelectContent>
										{valueOptions.options.map((opt) => (
											<SelectItem key={opt.value} value={String(opt.value)}>
												{opt.label()}
											</SelectItem>
										))}
									</SelectContent>
								</Select>
							</div>
						)}
						{!noThreshold && !valueOptions && (
							<div>
								<p id={`v${name}`} className="text-sm block h-6">
									{units && (
										<Select value={String(unitIndex)} onValueChange={(next) => setUnitIndex(Number(next))}>
											<SelectTrigger className="h-6 w-24 mb-1 text-xs">
												<SelectValue />
											</SelectTrigger>
											<SelectContent>
												{units.map((u, i) => (
													<SelectItem key={u.unit} value={String(i)}>
														{u.unit.trim()}
													</SelectItem>
												))}
											</SelectContent>
										</Select>
									)}
									{alertData.invert ? (
										<Trans>
											Average drops below{" "}
											<strong className="text-foreground">
												{value}
												{unitLabel}
											</strong>
										</Trans>
									) : (
										<Trans>
											Average exceeds{" "}
											<strong className="text-foreground">
												{value}
												{unitLabel}
											</strong>
										</Trans>
									)}
								</p>
								<div className="flex gap-3 items-center">
									<Slider
										aria-labelledby={`v${name}`}
										value={[value]}
										onValueCommit={(val) => sendUpsert(min, val[0])}
										onValueChange={(val) => setValue(val[0])}
										step={valueStep}
										min={valueMin}
										max={valueMax}
									/>
									<Input
										type="number"
										value={value}
										onChange={(e) => {
											let val = parseFloat(e.target.value)
											if (!Number.isNaN(val)) {
												val = Math.min(val, valueMax)
												val = Math.max(val, valueMin)
												setValue(val)
												sendUpsert(min, val)
											}
										}}
										step={valueStep}
										min={valueMin}
										max={valueMax}
										className="w-16 h-8 text-center px-1"
									/>
								</div>
							</div>
						)}
						{!noDuration && (
							<div className={cn(singleDescription && "col-span-full lowercase")}>
								<p id={`t${name}`} className="text-sm block h-6 first-letter:uppercase">
									{singleDescription && (
										<>
											{singleDescription}
											{` `}
										</>
									)}
									<Trans>
										For <strong className="text-foreground">{min}</strong>{" "}
										<Plural value={min} one="minute" other="minutes" />
									</Trans>
								</p>
								<div className="flex gap-3 items-center">
									<Slider
										aria-labelledby={`t${name}`}
										value={[min]}
										onValueCommit={(val) => sendUpsert(val[0], value)}
										onValueChange={(val) => setMin(val[0])}
										min={1}
										max={60}
									/>
									<Input
										type="number"
										value={min}
										onChange={(e) => {
											let val = parseInt(e.target.value, 10)
											if (!Number.isNaN(val)) {
												val = Math.max(1, Math.min(val, 60))
												setMin(val)
												sendUpsert(val, value)
											}
										}}
										min={1}
										max={60}
										className="w-16 h-8 text-center px-1"
									/>
								</div>
							</div>
						)}
					</Suspense>
				</div>
			)}
		</div>
	)
}
