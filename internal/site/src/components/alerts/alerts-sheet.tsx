import { t } from "@lingui/core/macro"
import { Trans } from "@lingui/react/macro"
import { useStore } from "@nanostores/react"
import { getPagePath } from "@nanostores/router"
import { ChevronDownIcon, GlobeIcon, SaveIcon, ServerIcon } from "lucide-react"
import { DockerIcon } from "@/components/ui/icons"
import { memo, useCallback, useEffect, useMemo, useState } from "react"
import { $router, Link } from "@/components/router"
import { Button } from "@/components/ui/button"
import { Checkbox } from "@/components/ui/checkbox"
import { DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "@/components/ui/dropdown-menu"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { toast } from "@/components/ui/use-toast"
import { buildAlertBatch, cloneAlertMap, hasAlertBatchChanges, replaceSystemDraftAlerts } from "@/lib/alert-drafts"
import { getSystemIdsWithAlertByNameAndTarget, hasAlertByNameAndTarget } from "@/lib/alert-map"
import { alertInfo, alertManager, getAlertsByName, getFirstAlert } from "@/lib/alerts"
import { $alerts, $systems } from "@/lib/stores"
import type { AlertMap, SystemRecord } from "@/types"
import { deleteDraftTarget, renameDraftTarget, saveAlertBatch, updateDraftAlert } from "./alert-draft-actions"
import { AlertContent, type AlertDraftHandlers } from "./alert-content"
export { AlertContent }
export type { AlertContentProps } from "./alert-content"

const alertKeys = Object.keys(alertInfo) as (keyof typeof alertInfo)[]
export const alertsSheetClassName = "max-h-full overflow-auto w-160 !max-w-full p-4 sm:p-6"
const systemAlertKeys = alertKeys.filter((k) => !k.startsWith("Docker"))
const dockerAlertKeys = alertKeys.filter((k) => k.startsWith("Docker"))

const failedUpdateToast = (error: unknown) => {
	console.error(error)
	toast({
		title: t`Failed to update alert`,
		description: t`Please check logs for more details.`,
		variant: "destructive",
	})
}

export const AlertDialogContent = memo(function AlertDialogContent({
	system,
	onDirtyChange,
}: {
	system: SystemRecord
	onDirtyChange?: (dirty: boolean) => void
}) {
	const alerts = useStore($alerts)
	const systems = useStore($systems)
	const [baseAlerts, setBaseAlerts] = useState<AlertMap>(() => cloneAlertMap(alerts))
	const [draftAlerts, setDraftAlerts] = useState<AlertMap>(() => cloneAlertMap(alerts))
	const [globalBaseline, setGlobalBaseline] = useState<AlertMap>(() => cloneAlertMap(alerts))
	const [overwriteExisting, setOverwriteExisting] = useState(false)
	const [currentTab, setCurrentTab] = useState("system")
	const [saving, setSaving] = useState(false)
	// copyKey is used to force remount AlertContent components with
	// new alert data after copying alerts from another system
	const [copyKey, setCopyKey] = useState(0)

	const systemAlerts = draftAlerts[system.id] ?? new Map()
	const changes = useMemo(() => buildAlertBatch(baseAlerts, draftAlerts), [baseAlerts, draftAlerts])
	const hasChanges = hasAlertBatchChanges(changes)

	// Systems that have at least one alert configured (excluding the current system)
	const systemsWithAlerts = useMemo(
		() => systems.filter((s) => s.id !== system.id && draftAlerts[s.id]?.size),
		[systems, draftAlerts, system.id]
	)

	useEffect(() => {
		onDirtyChange?.(hasChanges)
	}, [hasChanges, onDirtyChange])

	useEffect(() => {
		if (hasChanges) return
		const latestAlerts = cloneAlertMap(alerts)
		setBaseAlerts(latestAlerts)
		setDraftAlerts(latestAlerts)
		if (currentTab === "global") {
			setGlobalBaseline(latestAlerts)
		}
	}, [alerts, currentTab, hasChanges])

	const getTargetSystemIds = useCallback(
		(name: string, target = "") => {
			if (currentTab !== "global") return [system.id]
			return systems
				.filter((s) => overwriteExisting || !hasAlertByNameAndTarget(globalBaseline[s.id] ?? new Map(), name, target))
				.map((s) => s.id)
		},
		[currentTab, globalBaseline, overwriteExisting, system.id, systems]
	)

	const getDeleteTargetSystemIds = useCallback(
		(name: string, target = "") => {
			if (currentTab !== "global") return [system.id]
			return getSystemIdsWithAlertByNameAndTarget(draftAlerts, systems, name, target)
		},
		[currentTab, draftAlerts, system.id, systems]
	)

	const draft = useMemo<AlertDraftHandlers>(
		() => ({
			getSystemIds: getTargetSystemIds,
			onUpsert: (alert) => updateDraftAlert(getTargetSystemIds, setDraftAlerts, alert),
			onDelete: (name, target) => deleteDraftTarget(getDeleteTargetSystemIds, setDraftAlerts, name, target),
			onRenameTarget: (alert) => renameDraftTarget(getTargetSystemIds, setDraftAlerts, alert),
		}),
		[getDeleteTargetSystemIds, getTargetSystemIds]
	)

	function copyAlertsFromSystem(sourceSystemId: string) {
		const sourceAlerts = Array.from(draftAlerts[sourceSystemId]?.values() ?? [])
		if (!sourceAlerts.length) return
		setDraftAlerts((currentAlerts) => replaceSystemDraftAlerts(currentAlerts, system.id, sourceAlerts))
		setCopyKey((k) => k + 1)
	}

	function handleTabChange(tab: string) {
		setCurrentTab(tab)
		if (tab === "global") {
			setGlobalBaseline(cloneAlertMap(draftAlerts))
		}
	}

	async function saveConfig() {
		if (!hasChanges || saving) return
		setSaving(true)
		try {
			await saveAlertBatch(changes)
			await alertManager.refresh()
			const latestAlerts = cloneAlertMap($alerts.get())
			setBaseAlerts(latestAlerts)
			setDraftAlerts(latestAlerts)
			if (currentTab === "global") {
				setGlobalBaseline(latestAlerts)
			}
			toast({ title: t`Alert configuration saved` })
		} catch (error) {
			failedUpdateToast(error)
		} finally {
			setSaving(false)
		}
	}

	return (
		<>
			<DialogHeader>
				<DialogTitle className="text-xl">
					<Trans>Alerts</Trans>
				</DialogTitle>
				<DialogDescription>
					<Trans>
						See{" "}
						<Link href={getPagePath($router, "settings", { name: "notifications" })} className="link">
							notification settings
						</Link>{" "}
						to configure how you receive alerts.
					</Trans>
				</DialogDescription>
			</DialogHeader>
			<Tabs defaultValue="system" onValueChange={handleTabChange}>
				<div className="flex items-center justify-between mb-1 -mt-0.5">
					<TabsList>
						<TabsTrigger value="system">
							<ServerIcon className="me-2 h-3.5 w-3.5" />
							<span className="truncate max-w-60">{system.name}</span>
						</TabsTrigger>
						<TabsTrigger value="global">
							<GlobeIcon className="me-1.5 h-3.5 w-3.5" />
							<Trans>All Systems</Trans>
						</TabsTrigger>
					</TabsList>
					{systemsWithAlerts.length > 0 && currentTab === "system" && (
						<DropdownMenu>
							<DropdownMenuTrigger asChild>
								<Button variant="ghost" size="sm" className="text-muted-foreground text-xs gap-1.5">
									<Trans context="Copy alerts from another system">Copy from</Trans>
									<ChevronDownIcon className="h-3.5 w-3.5" />
								</Button>
							</DropdownMenuTrigger>
							<DropdownMenuContent align="end" className="max-h-100 overflow-auto">
								{systemsWithAlerts.map((s) => (
									<DropdownMenuItem key={s.id} className="min-w-44" onSelect={() => copyAlertsFromSystem(s.id)}>
										{s.name}
									</DropdownMenuItem>
								))}
							</DropdownMenuContent>
						</DropdownMenu>
					)}
				</div>
				<TabsContent value="system">
					<div key={copyKey} className="grid gap-3">
						{systemAlertKeys.map((name) => (
							<AlertContent
								key={name}
								alertKey={name}
								data={alertInfo[name as keyof typeof alertInfo]}
								alert={getFirstAlert(systemAlerts, name)}
								alerts={getAlertsByName(systemAlerts, name)}
								system={system}
								draft={draft}
							/>
						))}
						<div className="flex items-center gap-2 mt-2 mb--1 text-sm font-semibold text-muted-foreground">
							<DockerIcon className="h-4 w-4" />
							<Trans>Docker</Trans>
						</div>
						{dockerAlertKeys.map((name) => (
							<AlertContent
								key={name}
								alertKey={name}
								data={alertInfo[name as keyof typeof alertInfo]}
								alert={getFirstAlert(systemAlerts, name)}
								alerts={getAlertsByName(systemAlerts, name)}
								system={system}
								draft={draft}
							/>
						))}
					</div>
				</TabsContent>
				<TabsContent value="global">
					<label
						htmlFor="ovw"
						className="mb-3 flex cursor-pointer items-start gap-3 rounded-md border border-muted-foreground/15 bg-muted/25 px-3 py-2.5 text-sm transition-colors hover:bg-muted/35"
					>
						<Checkbox
							id="ovw"
							checked={overwriteExisting}
							onCheckedChange={(checked) => setOverwriteExisting(checked === true)}
						/>
						<span className="grid gap-0.5">
							<span className="font-medium text-foreground">
								<Trans>Overwrite existing alerts</Trans>
							</span>
							<span className="text-xs leading-5 text-muted-foreground">
								<Trans>Apply global changes to systems that already have matching alert rules.</Trans>
							</span>
						</span>
					</label>
					<div className="grid gap-3">
						{systemAlertKeys.map((name) => (
							<AlertContent
								key={name}
								alertKey={name}
								system={system}
								alert={getFirstAlert(systemAlerts, name)}
								alerts={getAlertsByName(systemAlerts, name)}
								data={alertInfo[name as keyof typeof alertInfo]}
								global={true}
								overwriteExisting={!!overwriteExisting}
								initialAlertsState={globalBaseline}
								draft={draft}
							/>
						))}
						<div className="flex items-center gap-2 mt-2 mb--1 text-sm font-semibold text-muted-foreground">
							<DockerIcon className="h-4 w-4" />
							<Trans>Docker</Trans>
						</div>
						{dockerAlertKeys.map((name) => (
							<AlertContent
								key={name}
								alertKey={name}
								system={system}
								alert={getFirstAlert(systemAlerts, name)}
								alerts={getAlertsByName(systemAlerts, name)}
								data={alertInfo[name as keyof typeof alertInfo]}
								global={true}
								overwriteExisting={!!overwriteExisting}
								initialAlertsState={globalBaseline}
								draft={draft}
							/>
						))}
					</div>
				</TabsContent>
			</Tabs>
			<div className="sticky bottom-[-1rem] -mx-4 mt-2 border-t bg-background/95 px-4 py-3 backdrop-blur sm:bottom-[-1.5rem] sm:-mx-6 sm:px-6">
				<div className="flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between">
					<p className="text-xs text-muted-foreground">
						{hasChanges ? <Trans>Unsaved alert configuration changes</Trans> : <Trans>No unsaved changes</Trans>}
					</p>
					<Button onClick={saveConfig} disabled={!hasChanges || saving} className="gap-2">
						<SaveIcon className="h-4 w-4" />
						{saving ? <Trans>Saving...</Trans> : <Trans>Save configuration</Trans>}
					</Button>
				</div>
			</div>
		</>
	)
})
