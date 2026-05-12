package alerts

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/henrygd/beszel/internal/entities/system"
	"github.com/henrygd/beszel/internal/entities/systemd"

	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tools/types"
)

func (am *AlertManager) HandleSystemAlerts(systemRecord *core.Record, data *system.CombinedData) error {
	alerts := am.alertsCache.GetAlertsExcludingNames(systemRecord.Id, "Status", "ServiceStatus", "DockerState", "DockerCPU", "DockerMemory")
	if len(alerts) == 0 {
		return nil
	}

	var validAlerts []SystemAlertData
	now := systemRecord.GetDateTime("updated").Time().UTC()
	oldestTime := now

	for _, alertData := range alerts {
		name := alertData.Name
		var val float64
		unit := "%"

		switch name {
		case "CPU":
			val = data.Info.Cpu
		case "Memory":
			val = data.Info.MemPct
		case "Bandwidth":
			val = float64(data.Info.BandwidthBytes) / (1024 * 1024)
			unit = " MB/s"
		case "Disk":
			maxUsedPct := data.Info.DiskPct
			for _, fs := range data.Stats.ExtraFs {
				usedPct := fs.DiskUsed / fs.DiskTotal * 100
				if usedPct > maxUsedPct {
					maxUsedPct = usedPct
				}
			}
			val = maxUsedPct
		case "Temperature":
			if data.Info.DashboardTemp < 1 {
				continue
			}
			val = data.Info.DashboardTemp
			unit = "°C"
		case "LoadAvg1":
			val = data.Info.LoadAvg[0]
			unit = ""
		case "LoadAvg5":
			val = data.Info.LoadAvg[1]
			unit = ""
		case "LoadAvg15":
			val = data.Info.LoadAvg[2]
			unit = ""
		case "GPU":
			val = data.Info.GpuPct
		case "Battery":
			if data.Stats.Battery[0] == 0 {
				continue
			}
			val = float64(data.Stats.Battery[0])
		case "Swap":
			if data.Stats.Swap == 0 {
				continue
			}
			val = data.Stats.SwapUsed / data.Stats.Swap * 100
		case "DiskIO":
			val = data.Stats.DiskIoStats[2]
		case "CPUIOwait":
			if len(data.Stats.CpuBreakdown) < 3 {
				continue
			}
			val = data.Stats.CpuBreakdown[2]
		case "GPUMemory":
			maxMemPct := 0.0
			for _, gpu := range data.Stats.GPUData {
				if gpu.MemoryTotal > 0 {
					pct := gpu.MemoryUsed / gpu.MemoryTotal * 100
					if pct > maxMemPct {
						maxMemPct = pct
					}
				}
			}
			val = maxMemPct
		}

		triggered := alertData.Triggered
		threshold := alertData.Value

		// Battery alert has inverted logic: trigger when value is BELOW threshold
		lowAlert := isLowAlert(name)

		// CONTINUE
		// For normal alerts: IF not triggered and curValue <= threshold, OR triggered and curValue > threshold
		// For low alerts (Battery): IF not triggered and curValue >= threshold, OR triggered and curValue < threshold
		if lowAlert {
			if (triggered == 0 && val >= threshold) || (triggered > 0 && val < threshold) {
				continue
			}
		} else {
			if (triggered == 0 && val <= threshold) || (triggered > 0 && val > threshold) {
				continue
			}
		}

		min := max(1, alertData.Min)

		alert := SystemAlertData{
			systemRecord: systemRecord,
			alertData:    alertData,
			name:         name,
			unit:         unit,
			val:          val,
			threshold:    threshold,
			triggered:    triggered,
			min:          min,
		}

		// send alert immediately if min is 1 - no need to sum up values.
		if min == 1 {
			if lowAlert {
				if val < threshold {
					alert.triggered = 1
				} else {
					alert.triggered = 0
				}
			} else {
				if val > threshold {
					alert.triggered = 1
				} else {
					alert.triggered = 0
				}
			}
			go am.sendSystemAlert(alert)
			continue
		}

		alert.time = now.Add(-time.Duration(min) * time.Minute)
		if alert.time.Before(oldestTime) {
			oldestTime = alert.time
		}

		validAlerts = append(validAlerts, alert)
	}

	systemStats := []struct {
		Stats   []byte         `db:"stats"`
		Created types.DateTime `db:"created"`
	}{}

	err := am.hub.DB().
		Select("stats", "created").
		From("system_stats").
		Where(dbx.NewExp(
			"system={:system} AND type='1m' AND created > {:created}",
			dbx.Params{
				"system": systemRecord.Id,
				// subtract some time to give us a bit of buffer
				"created": oldestTime.Add(-time.Second * 90),
			},
		)).
		OrderBy("created").
		All(&systemStats)
	if err != nil || len(systemStats) == 0 {
		return err
	}

	// get oldest record creation time from first record in the slice
	oldestRecordTime := systemStats[0].Created.Time()
	// log.Println("oldestRecordTime", oldestRecordTime.String())

	// Filter validAlerts to keep only those with time newer than oldestRecord
	filteredAlerts := make([]SystemAlertData, 0, len(validAlerts))
	for _, alert := range validAlerts {
		if alert.time.After(oldestRecordTime) {
			filteredAlerts = append(filteredAlerts, alert)
		}
	}
	validAlerts = filteredAlerts

	if len(validAlerts) == 0 {
		// log.Println("no valid alerts found")
		return nil
	}

	var stats SystemAlertStats

	// we can skip the latest systemStats record since it's the current value
	for i := range systemStats {
		stat := systemStats[i]
		// subtract 10 seconds to give a small time buffer
		systemStatsCreation := stat.Created.Time().Add(-time.Second * 10)
		if err := json.Unmarshal(stat.Stats, &stats); err != nil {
			return err
		}
		// log.Println("stats", stats)
		for j := range validAlerts {
			alert := &validAlerts[j]
			// reset alert val on first iteration
			if i == 0 {
				alert.val = 0
			}
			// continue if system_stats is older than alert time range
			if systemStatsCreation.Before(alert.time) {
				continue
			}
			// add to alert value
			switch alert.name {
			case "CPU":
				alert.val += stats.Cpu
			case "Memory":
				alert.val += stats.Mem
			case "Bandwidth":
				alert.val += float64(stats.Bandwidth[0]+stats.Bandwidth[1]) / (1024 * 1024)
			case "Disk":
				if alert.mapSums == nil {
					alert.mapSums = make(map[string]float32, len(stats.ExtraFs)+1)
				}
				// add root disk
				if _, ok := alert.mapSums["root"]; !ok {
					alert.mapSums["root"] = 0.0
				}
				alert.mapSums["root"] += float32(stats.Disk)
				// add extra disks from historical record
				for key, fs := range stats.ExtraFs {
					if fs.DiskTotal > 0 {
						if _, ok := alert.mapSums[key]; !ok {
							alert.mapSums[key] = 0.0
						}
						alert.mapSums[key] += float32(fs.DiskUsed / fs.DiskTotal * 100)
					}
				}
			case "Temperature":
				if alert.mapSums == nil {
					alert.mapSums = make(map[string]float32, len(stats.Temperatures))
				}
				for key, temp := range stats.Temperatures {
					if _, ok := alert.mapSums[key]; !ok {
						alert.mapSums[key] = float32(0)
					}
					alert.mapSums[key] += temp
				}
			case "LoadAvg1":
				alert.val += stats.LoadAvg[0]
			case "LoadAvg5":
				alert.val += stats.LoadAvg[1]
			case "LoadAvg15":
				alert.val += stats.LoadAvg[2]
			case "GPU":
				if len(stats.GPU) == 0 {
					continue
				}
				maxUsage := 0.0
				for _, gpu := range stats.GPU {
					if gpu.Usage > maxUsage {
						maxUsage = gpu.Usage
					}
				}
				alert.val += maxUsage
			case "Battery":
				alert.val += float64(stats.Battery[0])
			case "Swap":
				if stats.Swap > 0 {
					alert.val += stats.SwapUsed / stats.Swap * 100
				}
			case "DiskIO":
				alert.val += stats.DiskIoStats[2]
			case "CPUIOwait":
				if len(stats.CpuBreakdown) >= 3 {
					alert.val += stats.CpuBreakdown[2]
				}
			case "GPUMemory":
				maxMemPct := 0.0
				for _, gpu := range stats.GPU {
					if gpu.MemoryTotal > 0 {
						pct := gpu.MemoryUsed / gpu.MemoryTotal * 100
						if pct > maxMemPct {
							maxMemPct = pct
						}
					}
				}
				alert.val += maxMemPct
			default:
				continue
			}
			alert.count++
		}
	}
	// sum up vals for each alert
	for _, alert := range validAlerts {
		switch alert.name {
		case "Disk":
			maxPct := float32(0)
			for key, value := range alert.mapSums {
				sumPct := float32(value)
				if sumPct > maxPct {
					maxPct = sumPct
					alert.descriptor = fmt.Sprintf("Usage of %s", key)
				}
			}
			alert.val = float64(maxPct / float32(alert.count))
		case "Temperature":
			maxTemp := float32(0)
			for key, value := range alert.mapSums {
				sumTemp := float32(value) / float32(alert.count)
				if sumTemp > maxTemp {
					maxTemp = sumTemp
					alert.descriptor = fmt.Sprintf("Highest sensor %s", key)
				}
			}
			alert.val = float64(maxTemp)
		default:
			alert.val = alert.val / float64(alert.count)
		}
		minCount := float32(alert.min) / 1.2
		// log.Println("alert", alert.name, "val", alert.val, "threshold", alert.threshold, "triggered", alert.triggered)
		// log.Printf("%s: val %f | count %d | min-count %f | threshold %f\n", alert.name, alert.val, alert.count, minCount, alert.threshold)
		// pass through alert if count is greater than or equal to minCount
		if float32(alert.count) >= minCount {
			// Battery alert has inverted logic: trigger when value is BELOW threshold
			lowAlert := isLowAlert(alert.name)
			if lowAlert {
				if alert.triggered == 0 && alert.val < alert.threshold {
					alert.triggered = 1
					go am.sendSystemAlert(alert)
				} else if alert.triggered > 0 && alert.val >= alert.threshold {
					alert.triggered = 0
					go am.sendSystemAlert(alert)
				}
			} else {
				if alert.triggered == 0 && alert.val > alert.threshold {
					alert.triggered = 1
					go am.sendSystemAlert(alert)
				} else if alert.triggered > 0 && alert.val <= alert.threshold {
					alert.triggered = 0
					go am.sendSystemAlert(alert)
				}
			}
		}
	}
	return nil
}

func (am *AlertManager) sendSystemAlert(alert SystemAlertData) {
	// log.Printf("Sending alert %s: val %f | count %d | threshold %f\n", alert.name, alert.val, alert.count, alert.threshold)
	systemName := alert.systemRecord.GetString("name")

	// change Disk to Disk usage
	if alert.name == "Disk" {
		alert.name += " usage"
	}
	// format LoadAvg5 and LoadAvg15
	if after, ok := strings.CutPrefix(alert.name, "LoadAvg"); ok {
		alert.name = after + "m Load"
	}

	// make title alert name lowercase if not CPU or GPU
	titleAlertName := alert.name
	if titleAlertName != "CPU" && titleAlertName != "GPU" {
		titleAlertName = strings.ToLower(titleAlertName)
	}

	var subject string
	lowAlert := isLowAlert(alert.name)
	if alert.triggered > 0 {
		if lowAlert {
			subject = fmt.Sprintf("%s %s below threshold", systemName, titleAlertName)
		} else {
			subject = fmt.Sprintf("%s %s above threshold", systemName, titleAlertName)
		}
	} else {
		if lowAlert {
			subject = fmt.Sprintf("%s %s above threshold", systemName, titleAlertName)
		} else {
			subject = fmt.Sprintf("%s %s below threshold", systemName, titleAlertName)
		}
	}
	minutesLabel := "minute"
	if alert.min > 1 {
		minutesLabel += "s"
	}
	if alert.descriptor == "" {
		alert.descriptor = alert.name
	}
	body := fmt.Sprintf("%s averaged %.2f%s for the previous %v %s.", alert.descriptor, alert.val, alert.unit, alert.min, minutesLabel)

	if err := am.setAlertTriggered(alert.alertData, alert.triggered); err != nil {
		am.hub.Logger().Error("Failed to update system alert triggered state",
			"alert", alert.alertData.Id, "name", alert.name, "level", alert.triggered, "err", err)
		return
	}
	am.SendAlert(AlertMessageData{
		UserID:   alert.alertData.UserID,
		SystemID: alert.systemRecord.Id,
		Title:    subject,
		Message:  body,
		Link:     am.hub.MakeLink("system", alert.systemRecord.Id),
		LinkText: "View " + systemName,
	})
}

func isLowAlert(name string) bool {
	return name == "Battery"
}

const (
	serviceDeviationRecovered uint8 = 0
	serviceDeviationMinor     uint8 = 1
	serviceDeviationMajor     uint8 = 2
)

func (am *AlertManager) HandleServiceAlerts(systemRecord *core.Record, data *system.CombinedData) error {
	if len(data.SystemdServices) == 0 {
		return nil
	}
	alerts := am.alertsCache.GetAlertsByName(systemRecord.Id, "ServiceStatus")
	if len(alerts) == 0 {
		return nil
	}

	// Build map of service name -> state for quick lookup
	serviceStates := make(map[string]systemd.ServiceState, len(data.SystemdServices))
	for _, svc := range data.SystemdServices {
		serviceStates[svc.Name] = svc.State
	}

	for _, alertData := range alerts {
		target := alertData.Target
		if target == "" {
			continue
		}
		state, exists := serviceStates[target]
		if !exists {
			continue
		}

		expectedState, err := expectedServiceState(alertData.Value)
		if err != nil {
			return err
		}
		deviation := serviceDeviation(state, expectedState)
		triggered := alertData.Triggered

		if deviation > serviceDeviationRecovered && deviation != triggered {
			// Trigger or upgrade/downgrade alert
			go am.sendServiceAlert(serviceAlertEvent{
				alertData:     alertData,
				systemRecord:  systemRecord,
				level:         deviation,
				state:         state,
				expectedState: expectedState,
			})
		} else if deviation == serviceDeviationRecovered && triggered > 0 {
			// Recovery
			go am.sendServiceAlert(serviceAlertEvent{
				alertData:     alertData,
				systemRecord:  systemRecord,
				level:         serviceDeviationRecovered,
				state:         state,
				expectedState: expectedState,
			})
		}
	}
	return nil
}

type serviceAlertEvent struct {
	alertData     CachedAlertData
	systemRecord  *core.Record
	level         uint8
	state         systemd.ServiceState
	expectedState systemd.ServiceState
}

func expectedServiceState(value float64) (systemd.ServiceState, error) {
	state := systemd.ServiceState(uint8(value))
	switch state {
	case systemd.StatusActive, systemd.StatusInactive, systemd.StatusFailed:
		return state, nil
	default:
		return systemd.StatusActive, fmt.Errorf("invalid ServiceStatus alert value: %.0f", value)
	}
}

func serviceDeviation(state, expectedState systemd.ServiceState) uint8 {
	if state == expectedState {
		return serviceDeviationRecovered
	}
	if isServiceTransition(state) {
		return serviceDeviationMinor
	}
	switch state {
	case systemd.StatusFailed, systemd.StatusActive:
		return serviceDeviationMajor
	default:
		return serviceDeviationMinor
	}
}

func isServiceTransition(state systemd.ServiceState) bool {
	switch state {
	case systemd.StatusActivating, systemd.StatusDeactivating, systemd.StatusReloading:
		return true
	default:
		return false
	}
}

func (am *AlertManager) sendServiceAlert(event serviceAlertEvent) {
	systemName := event.systemRecord.GetString("name")
	target := event.alertData.Target

	var subject string
	if event.level == serviceDeviationRecovered {
		subject = fmt.Sprintf("%s: service %s recovered", systemName, target)
	} else {
		subject = fmt.Sprintf("%s: service %s %s (expected %s)",
			systemName, target, serviceStateLabel(event.state), serviceStateLabel(event.expectedState))
	}

	if err := am.setAlertTriggered(event.alertData, event.level); err != nil {
		am.hub.Logger().Error("Failed to update service alert triggered state",
			"alert", event.alertData.Id, "target", target, "level", event.level, "err", err)
		return
	}
	am.SendAlert(AlertMessageData{
		UserID:   event.alertData.UserID,
		SystemID: event.systemRecord.Id,
		Title:    subject,
		Message:  subject,
		Link:     am.hub.MakeLink("system", event.systemRecord.Id),
		LinkText: "View " + systemName,
	})
}

func serviceStateLabel(state systemd.ServiceState) string {
	switch state {
	case systemd.StatusActive:
		return "active"
	case systemd.StatusInactive:
		return "inactive"
	case systemd.StatusFailed:
		return "failed"
	case systemd.StatusActivating:
		return "activating"
	case systemd.StatusDeactivating:
		return "deactivating"
	case systemd.StatusReloading:
		return "reloading"
	default:
		return "unknown"
	}
}
