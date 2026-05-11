import { t } from "@lingui/core/macro"
import { Trans } from "@lingui/react/macro"
import { PlusIcon } from "lucide-react"
import { useEffect, useMemo, useState } from "react"
import { Button } from "@/components/ui/button"
import { hasAlertByNameAndTarget } from "@/lib/alert-map"
import { $systems } from "@/lib/stores"
import type { AlertContentProps } from "./alert-content"
import { MultiAlertRule, type RuleUpdate } from "./multi-alert-rule"
import type { AlertRecord } from "@/types"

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

	// Keep localRules in sync with the alerts prop. Without this, external
	// changes (subscription updates, parent refreshes) wouldn't propagate
	// because useState only honors the initial value on mount.
	useEffect(() => {
		setLocalRules(alerts)
	}, [alerts])

	const Icon = alertData.icon

	// Pure helper: returns the system ids that should receive an upsert for the
	// given target. Must not setState — it gets called from input change handlers
	// and triggering a re-render mid-input causes thrash.
	function getSystemIds(target = ""): string[] {
		if (!global) return [system.id]
		const allSystems = $systems.get()
		const systemIds: string[] = []
		for (const s of allSystems) {
			const systemAlerts = initialAlertsState[s.id] ?? new Map()
			if (overwriteExisting || !hasAlertByNameAndTarget(systemAlerts, alertKey, target)) {
				systemIds.push(s.id)
			}
		}
		return systemIds
	}

	// Total skipped (system, target) pairs across all currently displayed rules
	// in global mode. Derived from observable state so we never need to setState
	// from inside getSystemIds. Recomputes when localRules change (e.g. on
	// add/delete/target rename) which is when the count can actually shift.
	const skippedCount = useMemo(() => {
		if (!global || overwriteExisting) return 0
		const allSystems = $systems.get()
		const targets = Array.from(new Set(localRules.map((r) => r.target || "")))
		let total = 0
		for (const target of targets) {
			for (const s of allSystems) {
				const systemAlerts = initialAlertsState[s.id] ?? new Map()
				if (hasAlertByNameAndTarget(systemAlerts, alertKey, target)) {
					total++
				}
			}
		}
		return total
	}, [global, overwriteExisting, localRules, alertKey, initialAlertsState])

	function handleAddRule() {
		setAdding(true)
	}

	function handleRuleCreated(rule: AlertRecord) {
		setLocalRules((prev) => [...prev, rule])
		setAdding(false)
	}

	function handleRuleDeleted(ruleId?: string) {
		if (!ruleId) return
		setLocalRules((prev) => prev.filter((r) => r.id !== ruleId))
	}

	function handleRuleUpdated(ruleId: string, update: RuleUpdate) {
		setLocalRules((prev) => prev.map((r) => (r.id === ruleId ? { ...r, ...update } : r)))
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
				{skippedCount > 0 && (
					<span className="text-xs text-muted-foreground">
						<Trans>{skippedCount} system(s) already have this rule</Trans>
					</span>
				)}
			</div>
			{hasRules && (
				<div className="px-4 pb-4 grid gap-2">
					{/* Column headers */}
					<div className="flex items-center gap-2 px-2 text-xs text-muted-foreground">
						<span className="flex-1 min-w-24">{alertData.targetLabel?.() ?? t`Target`}</span>
						{alertData.levelOptions && <span className="w-[110px] text-center">{t`State`}</span>}
						{!alertData.singleDesc && !alertData.levelOptions && (
							<span className="w-16 text-center">{t`Threshold`}</span>
						)}
						{!alertData.singleDesc && !alertData.levelOptions && <span className="w-fit" />}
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
							onUpdate={handleRuleUpdated}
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
