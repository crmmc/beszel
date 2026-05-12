import { t } from "@lingui/core/macro"
import { Trans } from "@lingui/react/macro"
import { SlidersHorizontalIcon } from "lucide-react"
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
} from "@/components/ui/alert-dialog"
import { Button } from "@/components/ui/button"
import { Label } from "@/components/ui/label"
import { Sheet, SheetContent, SheetFooter, SheetHeader, SheetTitle } from "@/components/ui/sheet"
import { Switch } from "@/components/ui/switch"
import { toast } from "@/components/ui/use-toast"
import { getSystemAgentConfig, saveSystemAgentConfig } from "@/lib/agent-config"
import type { AgentPolicy, SystemAgentConfigResponse, SystemRecord } from "@/types"

export function SystemCollectorPolicy({ system }: { system: SystemRecord }) {
	const [open, setOpen] = useState(false)
	const [discardOpen, setDiscardOpen] = useState(false)
	const [config, setConfig] = useState<SystemAgentConfigResponse>()
	const [inherit, setInherit] = useState(true)
	const [draft, setDraft] = useState<AgentPolicy>()
	const [saving, setSaving] = useState(false)

	useEffect(() => {
		if (!open) return
		getSystemAgentConfig(system.id).then((nextConfig) => resetDraft(nextConfig, setConfig, setInherit, setDraft))
	}, [open, system.id])

	const dirty = isDirty(config, inherit, draft)
	return (
		<>
			<Button
				aria-label={t`Agent Collection`}
				variant="outline"
				size="icon"
				className="flex shrink-0 p-0 text-primary"
				onClick={() => setOpen(true)}
			>
				<SlidersHorizontalIcon className="size-4 opacity-90" />
			</Button>
			<Sheet open={open} onOpenChange={(nextOpen) => handleOpenChange(nextOpen, dirty, setOpen, setDiscardOpen)}>
				<SheetContent className="w-full sm:max-w-120">
					<SheetHeader>
						<SheetTitle>
							<Trans>Agent Collection</Trans>
						</SheetTitle>
					</SheetHeader>
					<div className="grid gap-4 px-4">
						<div className="flex items-center justify-between gap-3 rounded-md border p-3">
							<Label htmlFor="inherit-agent-policy">
								<Trans>Inherit global default</Trans>
							</Label>
							<Switch id="inherit-agent-policy" checked={inherit} disabled={saving} onCheckedChange={setInherit} />
						</div>
						{draft && (
							<CollectorPolicyForm
								policy={draft}
								status={config?.status}
								disabled={saving || inherit}
								onChange={setDraft}
							/>
						)}
					</div>
					<SheetFooter>
						<Button
							disabled={!dirty || saving || !draft}
							onClick={() => draft && savePolicy(system.id, inherit, draft, setConfig, setInherit, setDraft, setSaving)}
						>
							<Trans>Save policy</Trans>
						</Button>
					</SheetFooter>
				</SheetContent>
			</Sheet>
			<DiscardDialog open={discardOpen} setOpen={setDiscardOpen} onDiscard={() => setOpen(false)} />
		</>
	)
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

function handleOpenChange(
	nextOpen: boolean,
	dirty: boolean,
	setOpen: (open: boolean) => void,
	setDiscardOpen: (open: boolean) => void
) {
	if (nextOpen || !dirty) {
		setOpen(nextOpen)
		return
	}
	setDiscardOpen(true)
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
