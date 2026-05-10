import { t } from "@lingui/core/macro"
import { CpuIcon, HardDriveIcon, MemoryStickIcon, ServerIcon } from "lucide-react"
import type { RecordSubscription } from "pocketbase"
import { EthernetIcon, GpuIcon, DockerIcon } from "@/components/ui/icons"
import { $alerts } from "@/lib/stores"
import type { AlertInfo, AlertRecord } from "@/types"
import { pb } from "./api"
import { ThermometerIcon, BatteryMediumIcon, HourglassIcon } from "@/components/ui/icons"

/** Alert info for each alert type */
export const alertInfo: Record<string, AlertInfo> = {
	Status: {
		name: () => t`Status`,
		unit: "",
		icon: ServerIcon,
		desc: () => t`Triggers when status switches between up and down`,
		/** "for x minutes" is appended to desc when only one value */
		singleDesc: () => `${t`System`} ${t`Down`}`,
	},
	CPU: {
		name: () => t`CPU Usage`,
		unit: "%",
		icon: CpuIcon,
		desc: () => t`Triggers when CPU usage exceeds a threshold`,
	},
	Memory: {
		name: () => t`Memory Usage`,
		unit: "%",
		icon: MemoryStickIcon,
		desc: () => t`Triggers when memory usage exceeds a threshold`,
	},
	Disk: {
		name: () => t`Disk Usage`,
		unit: "%",
		icon: HardDriveIcon,
		desc: () => t`Triggers when usage of any disk exceeds a threshold`,
	},
	Bandwidth: {
		name: () => t`Bandwidth`,
		unit: " MB/s",
		icon: EthernetIcon,
		desc: () => t`Triggers when combined up/down exceeds a threshold`,
		max: 250,
	},
	GPU: {
		name: () => t`GPU Usage`,
		unit: "%",
		icon: GpuIcon,
		desc: () => t`Triggers when GPU usage exceeds a threshold`,
	},
	Temperature: {
		name: () => t`Temperature`,
		unit: "°C",
		icon: ThermometerIcon,
		desc: () => t`Triggers when any sensor exceeds a threshold`,
	},
	LoadAvg1: {
		name: () => t`Load Average 1m`,
		unit: "",
		icon: HourglassIcon,
		max: 100,
		min: 0.1,
		start: 10,
		step: 0.1,
		desc: () => t`Triggers when 1 minute load average exceeds a threshold`,
	},
	LoadAvg5: {
		name: () => t`Load Average 5m`,
		unit: "",
		icon: HourglassIcon,
		max: 100,
		min: 0.1,
		start: 10,
		step: 0.1,
		desc: () => t`Triggers when 5 minute load average exceeds a threshold`,
	},
	LoadAvg15: {
		name: () => t`Load Average 15m`,
		unit: "",
		icon: HourglassIcon,
		min: 0.1,
		max: 100,
		start: 10,
		step: 0.1,
		desc: () => t`Triggers when 15 minute load average exceeds a threshold`,
	},
	Battery: {
		name: () => t`Battery`,
		unit: "%",
		icon: BatteryMediumIcon,
		desc: () => t`Triggers when battery charge drops below a threshold`,
		start: 20,
		invert: true,
	},
	Swap: {
		name: () => t`Swap Usage`,
		unit: "%",
		icon: MemoryStickIcon,
		desc: () => t`Triggers when swap usage exceeds a threshold`,
	},
	Services: {
		name: () => t`Failed Services`,
		unit: "",
		icon: ServerIcon,
		desc: () => t`Triggers when number of failed services exceeds a threshold`,
		max: 50,
		start: 1,
	},
	DiskIO: {
		name: () => t`Disk IO Utilization`,
		unit: "%",
		icon: HardDriveIcon,
		desc: () => t`Triggers when disk IO utilization exceeds a threshold`,
	},
	CPUIOwait: {
		name: () => t`CPU IOwait`,
		unit: "%",
		icon: CpuIcon,
		desc: () => t`Triggers when CPU iowait exceeds a threshold`,
	},
	GPUMemory: {
		name: () => t`GPU Memory`,
		unit: "%",
		icon: GpuIcon,
		desc: () => t`Triggers when GPU memory usage exceeds a threshold`,
	},
	DockerState: {
		name: () => t`Container State`,
		unit: "",
		icon: DockerIcon,
		desc: () => t`Triggers when container deviates from expected state`,
		singleDesc: () => t`Container state changed`,
		supportsTarget: true,
		targetLabel: () => t`Container`,
		levelOptions: [
			{ value: 0, label: () => t`Running` },
			{ value: 1, label: () => t`Healthy` },
			{ value: 2, label: () => t`Stopped` },
			{ value: 3, label: () => t`Unhealthy` },
		],
	},
	DockerCPU: {
		name: () => t`Container CPU`,
		unit: "%",
		icon: DockerIcon,
		desc: () => t`Triggers when container CPU usage exceeds a threshold`,
		supportsTarget: true,
		targetLabel: () => t`Container`,
	},
	DockerMemory: {
		name: () => t`Container Memory`,
		unit: " MB",
		icon: DockerIcon,
		desc: () => t`Triggers when container memory usage exceeds a threshold`,
		max: 16384,
		start: 512,
		supportsTarget: true,
		targetLabel: () => t`Container`,
	},
	ServiceStatus: {
		name: () => t`Service Status`,
		unit: "",
		icon: ServerIcon,
		desc: () => t`Triggers when a systemd service stops running`,
		singleDesc: () => t`Service not active`,
		supportsTarget: true,
		targetRequired: true,
		targetPlaceholder: "e.g. nginx",
		fixedMin: 1,
		targetLabel: () => t`Service`,
		levelOptions: [
			{ value: 0, label: () => t`Inactive` },
			{ value: 2, label: () => t`Failed` },
		],
	},
} as const

/** Get all alerts of a given type for a system */
export function getAlertsByName(systemAlerts: Map<string, AlertRecord>, name: string): AlertRecord[] {
	const results: AlertRecord[] = []
	for (const alert of systemAlerts.values()) {
		if (alert.name === name) {
			results.push(alert)
		}
	}
	return results
}

/** Get the first alert of a given type (for non-target alert types) */
export function getFirstAlert(systemAlerts: Map<string, AlertRecord>, name: string): AlertRecord | undefined {
	for (const alert of systemAlerts.values()) {
		if (alert.name === name) {
			return alert
		}
	}
	return undefined
}

/** Helper to manage user alerts */
export const alertManager = (() => {
	const collection = pb.collection<AlertRecord>("alerts")
	let unsub: () => void

	/** Fields to fetch from alerts collection */
	const fields = "id,name,system,value,min,triggered,target"

	/** Fetch alerts from collection */
	async function fetchAlerts(): Promise<AlertRecord[]> {
		return await collection.getFullList<AlertRecord>({ fields, sort: "updated" })
	}

	/** Format alerts into a map of system id to alert name to alert record */
	function add(alerts: AlertRecord[]) {
		for (const alert of alerts) {
			const systemId = alert.system
			const systemAlerts = $alerts.get()[systemId] ?? new Map()
			const newAlerts = new Map(systemAlerts)
			newAlerts.set(alert.id, alert)
			$alerts.setKey(systemId, newAlerts)
		}
	}

	function remove(alerts: Pick<AlertRecord, "id" | "system">[]) {
		for (const alert of alerts) {
			const systemId = alert.system
			const systemAlerts = $alerts.get()[systemId]
			const newAlerts = new Map(systemAlerts)
			newAlerts.delete(alert.id)
			$alerts.setKey(systemId, newAlerts)
		}
	}

	const actionFns = {
		create: add,
		update: add,
		delete: remove,
	}

	// batch alert updates to prevent unnecessary re-renders when adding many alerts at once
	const batchUpdate = (() => {
		const batch = new Map<string, RecordSubscription<AlertRecord>>()
		let timeout: ReturnType<typeof setTimeout>

		return (data: RecordSubscription<AlertRecord>) => {
			const { record } = data
			batch.set(`${record.system}${record.name}${record.target || ""}`, data)
			clearTimeout(timeout)
			timeout = setTimeout(() => {
				const groups = { create: [], update: [], delete: [] } as Record<string, AlertRecord[]>
				for (const { action, record } of batch.values()) {
					groups[action]?.push(record)
				}
				for (const key in groups) {
					if (groups[key].length) {
						actionFns[key as keyof typeof actionFns]?.(groups[key])
					}
				}
				batch.clear()
			}, 50)
		}
	})()

	async function subscribe() {
		unsub = await collection.subscribe("*", batchUpdate, { fields })
	}

	function unsubscribe() {
		unsub?.()
	}

	async function refresh() {
		const records = await fetchAlerts()
		// Full replace: build new state from server, then set all at once
		const newState: Record<string, Map<string, AlertRecord>> = {}
		for (const alert of records) {
			const map = newState[alert.system] ?? new Map()
			map.set(alert.id, alert)
			newState[alert.system] = map
		}
		const current = $alerts.get()
		// Clear systems that no longer have alerts
		for (const systemId in current) {
			if (!newState[systemId]) {
				$alerts.setKey(systemId, new Map())
			}
		}
		// Set new state
		for (const systemId in newState) {
			$alerts.setKey(systemId, newState[systemId])
		}
	}

	return {
		/** Add alerts to store */
		add,
		/** Remove alerts from store */
		remove,
		/** Subscribe to alerts */
		subscribe,
		/** Unsubscribe from alerts */
		unsubscribe,
		/** Refresh alerts with latest data from hub */
		refresh,
	}
})()
