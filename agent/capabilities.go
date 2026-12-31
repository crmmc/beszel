package agent

import (
	"runtime"

	"github.com/henrygd/beszel/agent/battery"
	"github.com/henrygd/beszel/agent/wifi"
	shared "github.com/henrygd/beszel/internal/entities/agentconfig"
)

func (a *Agent) capabilityReport() shared.CapabilityReport {
	report := shared.CapabilityReport{ProtocolVersion: 1, Collectors: make([]shared.CollectorCapability, 0, 15)}
	dockerAvailable := false
	if a.dockerManager != nil {
		dockerAvailable = a.dockerManager.available()
	}
	for _, definition := range shared.CollectorDefinitions() {
		supported, available, reason := a.collectorCapability(definition.Name, dockerAvailable)
		report.Collectors = append(report.Collectors, shared.CollectorCapability{
			Name: definition.Name, Supported: supported, Available: supported && available, Reason: reason,
		})
	}
	return report
}

func (a *Agent) collectorCapability(name string, dockerAvailable bool) (bool, bool, string) {
	switch name {
	case shared.CollectorDocker:
		if dockerAvailable {
			return true, true, ""
		}
		return true, false, "docker endpoint unavailable"
	case shared.CollectorDockerImageUpdates:
		if dockerAvailable {
			return true, true, ""
		}
		return true, false, "docker endpoint unavailable"
	case shared.CollectorSystemd:
		if runtime.GOOS != "linux" {
			return false, false, "unsupported on this platform"
		}
		if a.systemdManager == nil {
			return true, false, "systemd unavailable"
		}
		return true, true, ""
	case shared.CollectorSystemdLogs:
		if runtime.GOOS != "linux" {
			return false, false, "unsupported on this platform"
		}
		if a.systemdManager == nil || !a.systemdManager.logsEnabled {
			return true, false, "system journal unavailable"
		}
		return true, true, ""
	case shared.CollectorGPU:
		if runtime.GOOS == "openbsd" {
			return false, false, "unsupported on this platform"
		}
		if a.gpuManager == nil {
			return true, false, "no supported GPU collector"
		}
		return a.gpuManager.capability()
	case shared.CollectorSensors:
		if a.sensorConfig == nil || a.sensorConfig.skipCollection {
			return true, false, "sensor collection unavailable"
		}
		return true, true, ""
	case shared.CollectorFans:
		if a.sensorConfig == nil || a.sensorConfig.skipFans {
			return true, false, "fan sensor configuration unavailable"
		}
		return true, true, ""
	case shared.CollectorBattery:
		batteries, err := battery.GetBatteryStats()
		if err != nil || len(batteries) == 0 {
			return true, false, "no battery detected"
		}
		return true, true, ""
	case shared.CollectorWifi:
		if runtime.GOOS != "linux" && runtime.GOOS != "windows" && runtime.GOOS != "darwin" {
			return false, false, "unsupported on this platform"
		}
		if !wifi.Available() {
			return true, false, "no Wi-Fi interface detected"
		}
		return true, true, ""
	case shared.CollectorSmart:
		if a.smartManager == nil {
			return true, false, "smartctl and sysfs devices unavailable"
		}
		return true, true, ""
	case shared.CollectorStoragePools:
		if runtime.GOOS != "linux" && runtime.GOOS != "freebsd" {
			return false, false, "unsupported on this platform"
		}
		if a.storagePoolManager == nil {
			return true, false, "storage pool backend unavailable"
		}
		return true, true, ""
	case shared.CollectorPackageUpdates:
		if runtime.GOOS != "linux" {
			return false, false, "unsupported on this platform"
		}
		if a.packageUpdates == nil {
			return true, false, "no supported package manager"
		}
		return true, true, ""
	case shared.CollectorProxmox:
		if a.proxmoxManager == nil {
			return true, false, "Proxmox credentials not configured"
		}
		return true, true, ""
	case shared.CollectorProcessMonitor, shared.CollectorNetworkMonitors:
		return true, true, ""
	default:
		return false, false, "unsupported collector"
	}
}
