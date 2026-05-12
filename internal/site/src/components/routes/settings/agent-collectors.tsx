import { t } from "@lingui/core/macro"
import { Trans } from "@lingui/react/macro"
import { useEffect, useState } from "react"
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
import type { AgentConfigCounts, AgentPolicy } from "@/types"

export default function AgentCollectorsSettings() {
	const [policy, setPolicy] = useState<AgentPolicy>()
	const [draft, setDraft] = useState<AgentPolicy>()
	const [counts, setCounts] = useState<AgentConfigCounts>()
	const [saving, setSaving] = useState(false)

	useEffect(() => {
		getAgentConfig().then((response) => {
			setPolicy(response.policy)
			setDraft(response.policy)
			setCounts(response.counts)
		})
	}, [])

	if (!draft) {
		return null
	}

	const dirty = JSON.stringify(policy) !== JSON.stringify(draft)
	return (
		<div className="grid gap-5 max-w-3xl">
			<CollectorPolicyForm policy={draft} onChange={setDraft} disabled={saving} />
			{counts && <AgentConfigCountsRow counts={counts} />}
			<div className="flex flex-wrap justify-end gap-2">
				<Button variant="outline" disabled={!dirty || saving} onClick={() => setDraft(policy)}>
					<Trans>Reset</Trans>
				</Button>
				<ApplyAllButton policy={draft} disabled={saving} setCounts={setCounts} />
				<Button
					disabled={!dirty || saving}
					onClick={() => savePolicy(draft, setPolicy, setDraft, setCounts, setSaving)}
				>
					<Trans>Save default policy</Trans>
				</Button>
			</div>
		</div>
	)
}

function AgentConfigCountsRow({ counts }: { counts: AgentConfigCounts }) {
	return (
		<div className="grid grid-cols-2 gap-2 text-sm sm:grid-cols-4">
			<CountPill label={t`Inherited`} value={counts.inherited} />
			<CountPill label={t`Overridden`} value={counts.overridden} />
			<CountPill label={t`Env override`} value={counts.envOverridden} />
			<CountPill label={t`Unsupported`} value={counts.unsupported} />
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
