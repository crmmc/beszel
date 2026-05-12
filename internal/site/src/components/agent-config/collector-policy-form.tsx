import { Trans } from "@lingui/react/macro"
import { Badge } from "@/components/ui/badge"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { Switch } from "@/components/ui/switch"
import type { AgentCollectorName, AgentConfigStatus, AgentPolicy } from "@/types"

interface CollectorPolicyFormProps {
	policy: AgentPolicy
	status?: AgentConfigStatus
	disabled?: boolean
	onChange: (policy: AgentPolicy) => void
}

const collectorOrder: AgentCollectorName[] = ["docker", "systemd"]

export function CollectorPolicyForm({ policy, status, disabled, onChange }: CollectorPolicyFormProps) {
	const statusByName = new Map(status?.collectors.map((collector) => [collector.name, collector]))

	return (
		<div className="grid gap-3">
			{collectorOrder.map((name) => {
				const collector = policy.collectors.find((item) => item.name === name)
				if (!collector) {
					return null
				}
				return (
					<div key={name} className="rounded-md border p-3">
						<div className="flex items-center justify-between gap-3">
							<div className="min-w-0">
								<div className="font-medium">{collectorLabel(name)}</div>
								{statusByName.has(name) && <StatusBadge state={statusByName.get(name)?.state ?? "applied"} />}
							</div>
							<Switch
								checked={collector.enabled}
								disabled={disabled}
								onCheckedChange={(enabled) => onChange(updateCollector(policy, name, { enabled }))}
							/>
						</div>
						<div className="mt-3 grid grid-cols-[1fr_7rem] items-center gap-3">
							<Label htmlFor={`${name}-interval`}>
								<Trans>Interval</Trans>
							</Label>
							<Input
								id={`${name}-interval`}
								min={1}
								type="number"
								value={collector.intervalSeconds}
								disabled={disabled || !collector.enabled}
								onChange={(event) =>
									onChange(updateCollector(policy, name, { intervalSeconds: Number(event.target.value) }))
								}
							/>
						</div>
					</div>
				)
			})}
		</div>
	)
}

function StatusBadge({ state }: { state: AgentConfigStatus["collectors"][number]["state"] }) {
	const variant = state === "invalid" || state === "unsupported" ? "warning" : "secondary"
	return (
		<Badge variant={variant} className="mt-1">
			{statusLabel(state)}
		</Badge>
	)
}

function updateCollector(
	policy: AgentPolicy,
	name: AgentCollectorName,
	patch: Partial<AgentPolicy["collectors"][number]>
): AgentPolicy {
	return {
		...policy,
		collectors: policy.collectors.map((collector) =>
			collector.name === name ? { ...collector, ...patch } : collector
		),
	}
}

function collectorLabel(name: AgentCollectorName) {
	return name === "docker" ? "Docker" : "systemd"
}

function statusLabel(state: AgentConfigStatus["collectors"][number]["state"]) {
	switch (state) {
		case "overridden_by_env":
			return <Trans>Overridden by env</Trans>
		case "unsupported":
			return <Trans>Agent unsupported</Trans>
		case "invalid":
			return <Trans>Invalid</Trans>
		default:
			return <Trans>Applied</Trans>
	}
}
