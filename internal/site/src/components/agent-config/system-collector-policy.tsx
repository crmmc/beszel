import { t } from "@lingui/core/macro"
import { Trans } from "@lingui/react/macro"
import { SlidersHorizontalIcon } from "lucide-react"
import { useCallback, useEffect, useRef, useState } from "react"
import { CollectorPolicyForm } from "@/components/agent-config/collector-policy-form"
import {
	AlertDialog,
	AlertDialogAction,
	AlertDialogCancel,
	AlertDialogContent,
	AlertDialogDescription,
	AlertDialogFooter,
	AlertDialogHeader,
	AlertDialogTitle,
} from "@/components/ui/alert-dialog"
import { Button } from "@/components/ui/button"
import { Label } from "@/components/ui/label"
import { Sheet, SheetContent, SheetFooter, SheetHeader, SheetTitle } from "@/components/ui/sheet"
import { Switch } from "@/components/ui/switch"
import { toast } from "@/components/ui/use-toast"
import { getSystemAgentConfig, refreshSystemAgentCapabilities, saveSystemAgentConfig } from "@/lib/agent-config"
import type { AgentPolicy, SystemAgentConfigResponse, SystemRecord } from "@/types"

export function SystemCollectorPolicy({ system }: { system: SystemRecord }) {
	const [open, setOpen] = useState(false)
	const [discardOpen, setDiscardOpen] = useState(false)
	const [config, setConfig] = useState<SystemAgentConfigResponse>()
	const [inherit, setInherit] = useState(true)
	const [draft, setDraft] = useState<AgentPolicy>()
	const [loading, setLoading] = useState(false)
	const [loadError, setLoadError] = useState<string>()
	const [saving, setSaving] = useState(false)
	const [refreshing, setRefreshing] = useState(false)
	const requestID = useRef(0)
	const loadedSystemID = useRef<string | undefined>(undefined)

	const loadConfig = useCallback(async () => {
		const id = ++requestID.current
		if (loadedSystemID.current !== system.id) {
			loadedSystemID.current = system.id
			setConfig(undefined)
			setDraft(undefined)
			setInherit(true)
		}
		setLoading(true)
		setLoadError(undefined)
		try {
			const nextConfig = await getSystemAgentConfig(system.id)
			if (id !== requestID.current) return
			resetDraft(nextConfig, setConfig, setInherit, setDraft)
		} catch (error) {
			if (id !== requestID.current) return
			setLoadError(error instanceof Error ? error.message : "")
			toast({ title: t`Failed to load agent collection policy`, variant: "destructive" })
		} finally {
			if (id === requestID.current) setLoading(false)
		}
	}, [system.id])

	useEffect(() => {
		if (!open) return
		loadConfig()
		return () => {
			requestID.current += 1
		}
	}, [open, loadConfig])

	useEffect(() => {
		return () => {
			requestID.current += 1
		}
	}, [])

	const dirty = isDirty(config, inherit, draft)

	function openSheet() {
		requestID.current += 1
		setRefreshing(false)
		setOpen(true)
	}

	function handleOpenChange(nextOpen: boolean) {
		if (nextOpen || !dirty) {
			if (!nextOpen) {
				requestID.current += 1
				setRefreshing(false)
			}
			setOpen(nextOpen)
			return
		}
		setDiscardOpen(true)
	}

	async function refreshCapabilities() {
		if (!config || refreshing) return
		const id = ++requestID.current
		const preserveDraft = isDirty(config, inherit, draft)
		setRefreshing(true)
		try {
			const nextConfig = await refreshSystemAgentCapabilities(system.id)
			if (id !== requestID.current) return
			setConfig(nextConfig)
			if (!preserveDraft) resetDraft(nextConfig, setConfig, setInherit, setDraft)
			toast({ title: t`Capabilities refreshed` })
		} catch {
			if (id !== requestID.current) return
			toast({ title: t`Failed to refresh capabilities`, variant: "destructive" })
		} finally {
			if (id === requestID.current) setRefreshing(false)
		}
	}

	return (
		<>
			<Button
				aria-label={t`Agent Collection`}
				variant="outline"
				size="icon"
				className="flex shrink-0 p-0 text-primary"
				onClick={openSheet}
			>
				<SlidersHorizontalIcon className="size-4 opacity-90" />
			</Button>
			<Sheet open={open} onOpenChange={handleOpenChange}>
				<SheetContent className="w-full sm:max-w-120">
					<SheetHeader>
						<SheetTitle>
							<Trans>Agent Collection</Trans>
						</SheetTitle>
					</SheetHeader>
					<div className="grid min-w-0 gap-4 overflow-y-auto px-4 pb-2">
						<div className="flex items-center justify-between gap-3 rounded-md border p-3">
							<Label htmlFor="inherit-agent-policy">
								<Trans>Inherit global default</Trans>
							</Label>
							<Switch
								id="inherit-agent-policy"
								checked={inherit}
								disabled={saving || loading || refreshing}
								onCheckedChange={setInherit}
							/>
						</div>
						{loading && !config && (
							<output className="text-sm text-muted-foreground">
								<Trans>Loading agent collection policy…</Trans>
							</output>
						)}
						{loadError && (
							<div className="grid gap-2 rounded-md border border-destructive/40 p-3" role="alert">
								<p className="text-sm font-medium">
									<Trans>Failed to load agent collection policy</Trans>
								</p>
								{loadError && <p className="break-words text-sm text-muted-foreground">{loadError}</p>}
								<Button type="button" variant="outline" size="sm" onClick={() => loadConfig()}>
									<Trans>Retry</Trans>
								</Button>
							</div>
						)}
						{config && draft && (
							<>
								<CapabilityStatus
									config={config}
									refreshing={refreshing}
									disabled={saving || loading}
									onRefresh={() => refreshCapabilities()}
								/>
								<CollectorPolicyForm
									policy={draft}
									status={config.status}
									capabilities={config.capabilities}
									disabled={saving || inherit || refreshing || loading}
									onChange={setDraft}
								/>
							</>
						)}
					</div>
					<SheetFooter>
						<Button
							disabled={!dirty || saving || refreshing || loading || !draft}
							onClick={() => draft && savePolicy(system.id, inherit, draft, setConfig, setInherit, setDraft, setSaving)}
						>
							<Trans>Save policy</Trans>
						</Button>
					</SheetFooter>
				</SheetContent>
			</Sheet>
			<DiscardDialog
				open={discardOpen}
				setOpen={setDiscardOpen}
				onDiscard={() => {
					requestID.current += 1
					setRefreshing(false)
					setOpen(false)
				}}
			/>
		</>
	)
}

export function CapabilityStatus({
	config,
	refreshing,
	disabled,
	onRefresh,
}: {
	config: SystemAgentConfigResponse
	refreshing: boolean
	disabled: boolean
	onRefresh: () => void
}) {
	const capabilities = config.capabilities
	const refreshedAt = capabilities?.refreshedAt ?? config.capabilityRefreshedAt
	const discoverySupported = capabilities?.discoverySupported
	const legacyReason = capabilities?.reason

	return (
		<div className="grid gap-3 rounded-md border p-3">
			<div className="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
				<div className="min-w-0">
					<div className="font-medium">
						<Trans>Agent capabilities</Trans>
					</div>
					<p title={legacyReason} className="break-words text-sm text-muted-foreground">
						{capabilitySummary(capabilities, refreshedAt)}
					</p>
					{discoverySupported === false && refreshedAt ? (
						<p className="mt-1 text-sm text-muted-foreground">{t`Last checked: ${formatRefreshTime(refreshedAt)}`}</p>
					) : null}
				</div>
				<Button
					type="button"
					variant="outline"
					size="sm"
					aria-label={t`Refresh agent capabilities`}
					disabled={disabled || refreshing}
					onClick={onRefresh}
				>
					{refreshing ? <Trans>Refreshing…</Trans> : <Trans>Refresh capabilities</Trans>}
				</Button>
			</div>
		</div>
	)
}

function capabilitySummary(capabilities: SystemAgentConfigResponse["capabilities"], refreshedAt?: number) {
	if (capabilities && !capabilities.discoverySupported) {
		// The raw reason (for example "unknown action: 12") stays in the title attribute.
		return /unknown action/i.test(capabilities.reason ?? "")
			? t`This agent does not support collector policies`
			: t`Agent does not report capabilities`
	}
	if (!refreshedAt) {
		return t`Not checked yet`
	}
	return t`Last checked: ${formatRefreshTime(refreshedAt)}`
}

function formatRefreshTime(seconds: number) {
	return new Date(seconds * 1000).toLocaleString(undefined, { dateStyle: "medium", timeStyle: "short" })
}

function resetDraft(
	config: SystemAgentConfigResponse,
	setConfig: (config: SystemAgentConfigResponse) => void,
	setInherit: (inherit: boolean) => void,
	setDraft: (policy: AgentPolicy) => void
) {
	setConfig(config)
	setInherit(config.inherit)
	setDraft(config.override ?? config.resolved)
}

function isDirty(config: SystemAgentConfigResponse | undefined, inherit: boolean, draft: AgentPolicy | undefined) {
	if (!config || !draft) return false
	const baseline = config.override ?? config.resolved
	return config.inherit !== inherit || JSON.stringify(baseline) !== JSON.stringify(draft)
}

async function savePolicy(
	systemId: string,
	inherit: boolean,
	draft: AgentPolicy,
	setConfig: (config: SystemAgentConfigResponse) => void,
	setInherit: (inherit: boolean) => void,
	setDraft: (policy: AgentPolicy) => void,
	setSaving: (saving: boolean) => void
) {
	setSaving(true)
	try {
		const saved = await saveSystemAgentConfig(systemId, { inherit, policy: draft })
		resetDraft(saved, setConfig, setInherit, setDraft)
		toast({ title: t`Agent collection policy saved` })
	} catch {
		toast({ title: t`Failed to save settings`, variant: "destructive" })
	} finally {
		setSaving(false)
	}
}

function DiscardDialog({
	open,
	setOpen,
	onDiscard,
}: {
	open: boolean
	setOpen: (open: boolean) => void
	onDiscard: () => void
}) {
	return (
		<AlertDialog open={open} onOpenChange={setOpen}>
			<AlertDialogContent>
				<AlertDialogHeader>
					<AlertDialogTitle>
						<Trans>Discard unsaved changes?</Trans>
					</AlertDialogTitle>
					<AlertDialogDescription>
						<Trans>Your changes have not been saved.</Trans>
					</AlertDialogDescription>
				</AlertDialogHeader>
				<AlertDialogFooter>
					<AlertDialogCancel>
						<Trans>Cancel</Trans>
					</AlertDialogCancel>
					<AlertDialogAction onClick={onDiscard}>
						<Trans>Discard</Trans>
					</AlertDialogAction>
				</AlertDialogFooter>
			</AlertDialogContent>
		</AlertDialog>
	)
}
