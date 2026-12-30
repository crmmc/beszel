import { t } from "@lingui/core/macro"
import { Trans } from "@lingui/react/macro"
import { useCallback, useEffect, useState } from "react"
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
	AlertDialogTrigger,
} from "@/components/ui/alert-dialog"
import { Button } from "@/components/ui/button"
import { toast } from "@/components/ui/use-toast"
import { applyAgentConfigToAll, getAgentConfig, saveDefaultAgentConfig } from "@/lib/agent-config"
import { showLegacyEnvOverrideCount } from "@/lib/agent-config-utils"
import type { AgentConfigCounts, AgentPolicy } from "@/types"

export default function AgentCollectorsSettings() {
	const [policy, setPolicy] = useState<AgentPolicy>()
	const [draft, setDraft] = useState<AgentPolicy>()
	const [counts, setCounts] = useState<AgentConfigCounts>()
	const [loading, setLoading] = useState(true)
	const [loadError, setLoadError] = useState<string>()
	const [saving, setSaving] = useState(false)

	const loadConfig = useCallback(async () => {
		setLoading(true)
		setLoadError(undefined)
		try {
			const response = await getAgentConfig()
			setPolicy(response.policy)
			setDraft(response.policy)
			setCounts(response.counts)
		} catch (error) {
			setLoadError(error instanceof Error ? error.message : "")
			toast({ title: t`Failed to load agent collection settings`, variant: "destructive" })
		} finally {
			setLoading(false)
		}
	}, [])

	useEffect(() => {
		loadConfig()
	}, [loadConfig])

	if (!draft) {
		return (
			<div className="grid max-w-3xl gap-3">
				{loading && (
					<output className="text-sm text-muted-foreground">
						<Trans>Loading agent collection settings…</Trans>
					</output>
				)}
				{loadError && <LoadError message={loadError} onRetry={() => loadConfig()} />}
			</div>
		)
	}

	const dirty = JSON.stringify(policy) !== JSON.stringify(draft)
	return (
		<div className="grid gap-5 max-w-3xl">
			{loadError && <LoadError message={loadError} onRetry={() => loadConfig()} />}
			<CollectorPolicyForm policy={draft} onChange={setDraft} disabled={saving || loading} />
			{counts && <AgentConfigCountsRow counts={counts} />}
			<div className="flex flex-wrap justify-end gap-2">
				<Button variant="outline" disabled={!dirty || saving || loading} onClick={() => setDraft(policy)}>
					<Trans>Reset</Trans>
				</Button>
				<ApplyAllButton policy={draft} disabled={saving || loading} setCounts={setCounts} />
				<Button
					disabled={!dirty || saving || loading}
					onClick={() => savePolicy(draft, setPolicy, setDraft, setCounts, setSaving)}
				>
					<Trans>Save default policy</Trans>
				</Button>
			</div>
		</div>
	)
}

function LoadError({ message, onRetry }: { message: string; onRetry: () => void }) {
	return (
		<div className="grid gap-2 rounded-md border border-destructive/40 p-3" role="alert">
			<p className="text-sm font-medium">
				<Trans>Failed to load agent collection settings</Trans>
			</p>
			{message && <p className="break-words text-sm text-muted-foreground">{message}</p>}
			<Button type="button" variant="outline" size="sm" className="justify-self-start" onClick={onRetry}>
				<Trans>Retry</Trans>
			</Button>
		</div>
	)
}

function AgentConfigCountsRow({ counts }: { counts: AgentConfigCounts }) {
	return (
		<div className="grid grid-cols-2 gap-2 text-sm sm:grid-cols-4">
			<CountPill label={t`Inherited`} value={counts.inherited} />
			<CountPill label={t`Overridden`} value={counts.overridden} />
			<CountPill label={t`Unsupported`} value={counts.unsupported ?? 0} />
			<CountPill label={t`Unavailable`} value={counts.unavailable ?? 0} />
			{showLegacyEnvOverrideCount(counts.envOverridden) && (
				<CountPill label={t`Env override`} value={counts.envOverridden ?? 0} />
			)}
		</div>
	)
}

function CountPill({ label, value }: { label: string; value: number }) {
	return (
		<div className="rounded-md border px-3 py-2">
			<div className="text-muted-foreground">{label}</div>
			<div className="text-lg font-semibold">{value}</div>
		</div>
	)
}

function ApplyAllButton({
	policy,
	disabled,
	setCounts,
}: {
	policy: AgentPolicy
	disabled: boolean
	setCounts: (counts: AgentConfigCounts) => void
}) {
	const [open, setOpen] = useState(false)
	const [applying, setApplying] = useState(false)
	return (
		<AlertDialog open={open} onOpenChange={setOpen}>
			<AlertDialogTrigger asChild>
				<Button variant="outline" disabled={disabled || applying}>
					<Trans>Apply to all agents</Trans>
				</Button>
			</AlertDialogTrigger>
			<AlertDialogContent>
				<AlertDialogHeader>
					<AlertDialogTitle>
						<Trans>Apply to all agents?</Trans>
					</AlertDialogTitle>
					<AlertDialogDescription>
						<Trans>Existing per-agent overrides will be replaced.</Trans>
					</AlertDialogDescription>
				</AlertDialogHeader>
				<AlertDialogFooter>
					<AlertDialogCancel>
						<Trans>Cancel</Trans>
					</AlertDialogCancel>
					<AlertDialogAction onClick={() => applyToAll(policy, setOpen, setCounts, setApplying)}>
						<Trans>Apply</Trans>
					</AlertDialogAction>
				</AlertDialogFooter>
			</AlertDialogContent>
		</AlertDialog>
	)
}

async function savePolicy(
	draft: AgentPolicy,
	setPolicy: (policy: AgentPolicy) => void,
	setDraft: (policy: AgentPolicy) => void,
	setCounts: (counts: AgentConfigCounts) => void,
	setSaving: (saving: boolean) => void
) {
	setSaving(true)
	try {
		const saved = await saveDefaultAgentConfig(draft)
		const refreshed = await getAgentConfig()
		setPolicy(saved)
		setDraft(saved)
		setCounts(refreshed.counts)
		toast({ title: t`Agent collection policy saved` })
	} catch {
		toast({ title: t`Failed to save settings`, variant: "destructive" })
	} finally {
		setSaving(false)
	}
}

async function applyToAll(
	policy: AgentPolicy,
	setOpen: (open: boolean) => void,
	setCounts: (counts: AgentConfigCounts) => void,
	setApplying: (applying: boolean) => void
) {
	setApplying(true)
	try {
		await applyAgentConfigToAll({ policy, clearOverrides: false })
		const refreshed = await getAgentConfig()
		setCounts(refreshed.counts)
		toast({ title: t`Agent collection policy applied` })
	} catch {
		toast({ title: t`Failed to save settings`, variant: "destructive" })
	} finally {
		setApplying(false)
		setOpen(false)
	}
}
