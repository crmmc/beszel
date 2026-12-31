import { useStore } from "@nanostores/react"
import { Plural, Trans } from "@lingui/react/macro"
import { lazy, Suspense, useEffect, useState } from "react"
import { Switch } from "@/components/ui/switch"
import { Input } from "@/components/ui/input"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import type { AlertDraftInput, AlertTargetRename } from "@/lib/alert-drafts"
import {
	convertToUnit,
	getAlertRange,
	getInputRange,
	getUnitIndex,
	normalizeAlertInput,
	toDisplayValue,
	toStoredValue,
} from "@/lib/alert-thresholds"
import { Unit } from "@/lib/enums"
import { $userSettings } from "@/lib/stores"
import { cn } from "@/lib/utils"
import type { AlertInfo, AlertRecord, SystemRecord } from "@/types"

const Slider = lazy(() => import("@/components/ui/slider"))
const MultiAlertContent = lazy(() => import("./multi-alert-content"))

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
	const singleDescription = alertData.singleDesc?.()
	const noDuration = alertData.noDuration === true
	const noThreshold = !!singleDescription || alertData.noThreshold === true
	const { valueOptions, units } = alertData
	const hasControls = !(noThreshold && noDuration) || !!valueOptions

	const [checked, setChecked] = useState(global ? false : !!alert)
	const [min, setMin] = useState(alert?.min || (noDuration ? 0 : 10))
	const storedValue = alert?.value ?? (noThreshold ? 0 : (alertData.start ?? 80))
	const { unitTemp } = useStore($userSettings, { keys: ["unitTemp"] })
	// biome-ignore lint/suspicious/noDoubleEquals: settings form stores the unit as a string
	const fahrenheit = alertKey === "Temperature" && unitTemp == Unit.Fahrenheit
	const [unitIndex, setUnitIndex] = useState(() => (units ? getUnitIndex(units, storedValue) : 0))
	const unit = units?.[unitIndex]
	const factor = unit?.factor ?? 1
	const unitLabel = fahrenheit ? "°F" : (unit?.unit ?? alertData.unit)
	const { min: valueMin, max: valueMax, step: valueStep = 1 } = unit ?? alertData
	const { min: inputMin, step: inputStep } = unit ? getInputRange(unit) : { min: valueMin, step: valueStep }
	const [rangeMin, rangeMax] = getAlertRange(fahrenheit, valueMin, valueMax)
	const [value, setValue] = useState(() => toDisplayValue(storedValue, fahrenheit, factor))

	const Icon = alertData.icon

	useEffect(() => {
		if (global) return
		setChecked(!!alert)
		setMin(alert?.min || (noDuration ? 0 : 10))
		setValue(toDisplayValue(alert?.value ?? (noThreshold ? 0 : (alertData.start ?? 80)), fahrenheit, factor))
	}, [alert, alertData.start, global, noDuration, noThreshold, factor])

	function sendUpsert(min: number, value: number, valueFactor = factor) {
		draft.onUpsert({ name: alertKey, value: toStoredValue(value, fahrenheit, valueFactor), min })
	}

	return (
		<div className="rounded-lg border border-muted-foreground/15 hover:border-muted-foreground/20 transition-colors duration-100 group">
			<label
				htmlFor={`s-${alertKey}`}
				className={cn("flex flex-row items-center justify-between gap-4 cursor-pointer p-4", {
					"pb-0": checked && hasControls,
				})}
			>
				<div className="grid gap-1 select-none">
					<p className="font-semibold flex gap-3 items-center">
						<Icon className="h-4 w-4 opacity-85" /> {alertData.name()}
					</p>
					{(!checked || !hasControls) && (
						<span className="block text-sm text-muted-foreground">{alertData.desc()}</span>
					)}
				</div>
				<Switch
					id={`s-${alertKey}`}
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
							<div className="col-span-full">
								<p id={`v-${alertKey}`} className="text-sm block h-6">
									{valueOptions.label()}
								</p>
								<Select
									value={String(value)}
									onValueChange={(next) => {
										const val = Number(next)
										setValue(val)
										sendUpsert(min, val)
									}}
								>
									<SelectTrigger aria-labelledby={`v-${alertKey}`} className="h-8 w-full sm:w-64">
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
							<div className={cn(noDuration && "col-span-full")}>
								<p id={`v-${alertKey}`} className="text-sm block h-6">
									{units && (
										<Select
											value={String(unitIndex)}
											onValueChange={(index) => {
												const next = units[Number(index)]
												const clamped = convertToUnit(value, factor, next)
												setUnitIndex(Number(index))
												setValue(clamped)
												sendUpsert(min, clamped, next.factor)
											}}
										>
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
									{alertKey === "NetworkMonitorCert" ? (
										<Trans>
											Expires within{" "}
											<strong className="text-foreground">
												<Plural value={value} one="# day" other="# days" />
											</strong>
										</Trans>
									) : alertData.invert ? (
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
										aria-labelledby={`v-${alertKey}`}
										value={[value]}
										onValueCommit={(val) => sendUpsert(min, val[0])}
										onValueChange={(val) => setValue(val[0])}
										step={valueStep}
										min={rangeMin}
										max={rangeMax}
									/>
									<Input
										type="number"
										aria-labelledby={`v-${alertKey}`}
										value={value}
										onChange={(e) => {
											const parsed = parseFloat(e.target.value)
											if (!Number.isNaN(parsed)) {
												const val = normalizeAlertInput(parsed, {
													unit,
													isCert: alertKey === "NetworkMonitorCert",
													min: inputMin,
													max: valueMax,
												})
												setValue(val)
												sendUpsert(min, val)
											}
										}}
										step={inputStep}
										min={inputMin ?? rangeMin}
										max={rangeMax}
										className="w-16 h-8 text-center px-1"
									/>
								</div>
							</div>
						)}
						{!noDuration && (
							<div className={cn(singleDescription && "col-span-full lowercase")}>
								<p id={`t-${alertKey}`} className="text-sm block h-6 first-letter:uppercase">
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
										aria-labelledby={`t-${alertKey}`}
										value={[min]}
										onValueCommit={(val) => sendUpsert(val[0], value)}
										onValueChange={(val) => setMin(val[0])}
										min={1}
										max={60}
									/>
									<Input
										type="number"
										aria-labelledby={`t-${alertKey}`}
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
					{checked && alertData.note && (
						<span className="block col-span-full text-sm text-muted-foreground -mt-3">{alertData.note()}</span>
					)}
				</div>
			)}
		</div>
	)
}
