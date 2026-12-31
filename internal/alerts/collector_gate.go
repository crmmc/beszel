package alerts

import shared "github.com/henrygd/beszel/internal/entities/agentconfig"

type collectorConfigGate interface {
	AgentConfigEnabled(systemID, collector string) bool
}

var alertCollectorSources = map[string][]string{
	"DockerState":        {shared.CollectorDocker},
	"DockerCPU":          {shared.CollectorDocker},
	"DockerMemory":       {shared.CollectorDocker},
	"ContainerHealth":    {shared.CollectorDocker},
	"SystemdFailed":      {shared.CollectorSystemd},
	"ServiceStatus":      {shared.CollectorSystemd},
	"GPU":                {shared.CollectorGPU},
	"GPUMemory":          {shared.CollectorGPU},
	"Temperature":        {shared.CollectorSensors, shared.CollectorGPU},
	"Battery":            {shared.CollectorBattery},
	"PackageUpdates":     {shared.CollectorPackageUpdates},
	"ProcessStatus":      {shared.CollectorProcessMonitor},
	"NetworkMonitorLoss": {shared.CollectorNetworkMonitors},
	"NetworkMonitorCert": {shared.CollectorNetworkMonitors},
}

func (am *AlertManager) collectorEnabled(systemID, collector string) bool {
	gate, ok := am.hub.(collectorConfigGate)
	if !ok {
		return true
	}
	return gate.AgentConfigEnabled(systemID, collector)
}

func (am *AlertManager) alertSourceEnabled(systemID, alertName string) bool {
	sources := alertCollectorSources[alertName]
	if len(sources) == 0 {
		return true
	}
	for _, source := range sources {
		if am.collectorEnabled(systemID, source) {
			return true
		}
	}
	return false
}
