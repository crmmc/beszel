import { t } from "@lingui/core/macro"
import { Trans } from "@lingui/react/macro"
import { Badge } from "@/components/ui/badge"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { Switch } from "@/components/ui/switch"
import {
	collectorGroupOrder,
	collectorLabel as fallbackCollectorLabel,
	collectorMetadataFor,
	type CollectorGroup,
} from "@/lib/agent-config-utils"
import type {
	AgentCapabilitiesCache,
	AgentCapability,
	AgentCollectorState,
	AgentConfigStatus,
	AgentPolicy,
} from "@/types"

interface CollectorPolicyFormProps {
	policy: AgentPolicy
	status?: AgentConfigStatus
	capabilities?: AgentCapabilitiesCache
	disabled?: boolean
	onChange: (policy: AgentPolicy) => void
}

export function CollectorPolicyForm({ policy, status, capabilities, disabled, onChange }: CollectorPolicyFormProps) {
	const statusByName = new Map(status?.collectors.map((collector) => [collector.name, collector]))
	const capabilityByName = new Map(capabilities?.collectors?.map((capability) => [capability.name, capability]))
	const groups = collectorGroupOrder
		.map((group) => ({
			group,
			collectors: policy.collectors.filter((collector) => collectorMetadataFor(collector.name).group === group),
		}))
		.filter(({ collectors }) => collectors.length > 0)

	return (
		<div className="grid gap-4">
			{groups.map(({ group, collectors }) => (
				<section key={group} className="grid gap-2">
					<h3 className="text-sm font-medium text-muted-foreground">{groupLabel(group)}</h3>
					<div className="grid gap-3">
						{collectors.map((collector) => {
							const metadata = collectorMetadataFor(collector.name)
							const label = collectorDisplayName(collector.name)
							const collectorStatus = statusByName.get(collector.name)
							const capability = capabilityByName.get(collector.name)
							const secondaryState = collector.enabled ? undefined : capabilityState(capability)
							const capabilityReason =
								collectorStatus?.state === "unsupported" || collectorStatus?.state === "unavailable" || secondaryState
									? capability?.reason
									: undefined
							const reason = collectorStatus?.reason || capabilityReason
							const reasonState = collectorStatus?.reason
								? collectorStatus.state
								: (secondaryState ?? collectorStatus?.state)
							const reasonLabel = reason && statusReasonLabel(reasonState, reason)
							const intervalId = `${collector.name}-interval`

							return (
								<div key={collector.name} className="rounded-md border p-3">
									<div className="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
										<div className="min-w-0 flex-1">
											<div className="break-words font-medium">{label}</div>
											{(collectorStatus || secondaryState) && (
												<div className="mt-1 flex flex-wrap gap-1.5">
													{collectorStatus && <StatusBadge state={collectorStatus.state} />}
													{secondaryState && <StatusBadge state={secondaryState} />}
												</div>
											)}
											{reasonLabel && (
												<p
													title={reasonLabel === reason ? undefined : reason}
													className="mt-1 break-words text-sm text-muted-foreground"
												>
													{reasonLabel}
												</p>
											)}
										</div>
										<div className="flex shrink-0 items-center gap-2">
											<Switch
												checked={collector.enabled}
												disabled={disabled}
												aria-label={t`Enable ${label}`}
												onCheckedChange={(enabled) => onChange(updateCollector(policy, collector.name, { enabled }))}
											/>
										</div>
									</div>
									{metadata.supportsInterval && (
										<div className="mt-3 grid gap-2 sm:grid-cols-[minmax(0,1fr)_7rem] sm:items-center">
											<Label htmlFor={intervalId}>
												<Trans>Interval (seconds)</Trans>
											</Label>
											<Input
												id={intervalId}
												min={1}
												type="number"
												value={collector.intervalSeconds}
												disabled={disabled || !collector.enabled}
												aria-label={t`${label} interval in seconds`}
												onChange={(event) =>
													onChange(
														updateCollector(policy, collector.name, {
															intervalSeconds: Number(event.target.value),
														})
													)
												}
											/>
										</div>
									)}
								</div>
							)
						})}
					</div>
				</section>
			))}
		</div>
	)
}

function groupLabel(group: CollectorGroup) {
	switch (group) {
		case "containers":
			return t`Containers`
		case "services":
			return t`Services`
		case "host":
			return t`Host`
		case "storage":
			return t`Storage and updates`
		case "monitoring":
			return t`Monitoring`
	}
}

function collectorDisplayName(name: string) {
	switch (name) {
		case "docker":
			return t`Docker`
		case "dockerImageUpdates":
			return t`Docker image updates`
		case "systemd":
			return t`systemd`
		case "systemdLogs":
			return t`systemd logs`
		case "gpu":
			return t`GPU`
		case "sensors":
			return t`Temperature sensors`
		case "fans":
			return t`Fans`
		case "battery":
			return t`Battery`
		case "wifi":
			return t`Wi-Fi`
		case "smart":
			return t`SMART`
		case "storagePools":
			return t`Storage pools`
		case "packageUpdates":
			return t`Package updates`
		case "proxmox":
			return t`Proxmox`
		case "processMonitor":
			return t`Process monitor`
		case "networkMonitors":
			return t`Network monitors`
		default:
			return fallbackCollectorLabel(name)
	}
}

function capabilityState(capability: AgentCapability | undefined) {
	if (!capability) return undefined
	if (!capability.supported) return "unsupported"
	if (!capability.available) return "unavailable"
	return undefined
}

function StatusBadge({ state }: { state: string }) {
	return <Badge variant={statusBadgeVariant(state)}>{statusLabel(state)}</Badge>
}

function statusBadgeVariant(state: string) {
	if (state === "invalid" || state === "unsupported" || state === "unavailable" || state === "overridden_by_env") {
		return "warning"
	}
	return "secondary"
}

function updateCollector(
	policy: AgentPolicy,
	name: AgentPolicy["collectors"][number]["name"],
	patch: Partial<AgentPolicy["collectors"][number]>
): AgentPolicy {
	return {
		...policy,
		collectors: policy.collectors.map((collector) =>
			collector.name === name ? { ...collector, ...patch } : collector
		),
	}
}

function statusLabel(state: string) {
	switch (state) {
		case "applied":
			return t`Applied`
		case "overridden_by_env":
			return t`Overridden by env`
		case "unsupported":
			return t`Unsupported`
		case "unavailable":
			return t`Unavailable`
		case "disabled":
			return t`Disabled`
		case "pending":
			return t`Pending`
		case "invalid":
			return t`Invalid`
		default:
			return state
	}
}

// Translates the states a reason can explain; the raw reason stays available as the
// element title. Unrecognized reasons are shown as-is so nothing renders empty.
function statusReasonLabel(state: AgentCollectorState | undefined, reason: string) {
	if (/unknown action/i.test(reason)) return t`This agent does not support collector policies`
	switch (state) {
		case "unsupported":
			return t`Not supported by this agent`
		case "unavailable":
			return t`Not available on this agent`
		case "overridden_by_env":
			return t`Overridden by the agent's environment variables`
		case "invalid":
			return t`Rejected by the agent`
		case "disabled":
			return t`Disabled because its parent collector is disabled`
	}
	return reason
}
