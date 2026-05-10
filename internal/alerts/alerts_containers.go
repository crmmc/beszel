package alerts

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/henrygd/beszel/internal/entities/container"

	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tools/types"
)

var dockerAlertNames = map[string]struct{}{
	"DockerState":  {},
	"DockerCPU":    {},
	"DockerMemory": {},
}

func IsDockerAlert(name string) bool {
	_, ok := dockerAlertNames[name]
	return ok
}

// containerSeverity returns the severity level of a container's state.
// 0 = normal (running + healthy), 1 = unhealthy, 2 = stopped
func containerSeverity(c *container.Stats) uint8 {
	if c.Status != "running" {
		return 2 // stopped
	}
	if c.Health != container.DockerHealthNone && c.Health != container.DockerHealthHealthy {
		return 1 // unhealthy
	}
	return 0 // normal
}

// decodeDockerStateLevel returns the configured trigger level from alert value.
// value=0: no health check, trigger on stopped (level 2)
// value=1: health check enabled, trigger on unhealthy (level 1, also triggers on stopped)
// value=2: health check enabled, trigger on stopped only (level 2)
func decodeDockerStateLevel(value float64) uint8 {
	switch uint8(value) {
	case 1:
		return 1 // unhealthy threshold
	case 2:
		return 2 // stopped only
	default:
		return 2 // no health check = stopped only
	}
}

func (am *AlertManager) HandleContainerAlerts(systemRecord *core.Record) error {
	allAlerts := am.alertsCache.GetSystemAlerts(systemRecord.Id)
	var dockerAlerts []CachedAlertData
	for _, a := range allAlerts {
		if IsDockerAlert(a.Name) {
			dockerAlerts = append(dockerAlerts, a)
		}
	}
	if len(dockerAlerts) == 0 {
		return nil
	}

	// Build index of containers that have specific (non-empty target) rules per alert type
	specificTargets := make(map[string]map[string]struct{})
	for _, a := range dockerAlerts {
		if a.Target != "" {
			if specificTargets[a.Name] == nil {
				specificTargets[a.Name] = make(map[string]struct{})
			}
			specificTargets[a.Name][a.Target] = struct{}{}
		}
	}

	now := systemRecord.GetDateTime("updated").Time().UTC()

	oldestTime := now
	for _, alert := range dockerAlerts {
		min := max(1, alert.Min)
		t := now.Add(-time.Duration(min) * time.Minute)
		if t.Before(oldestTime) {
			oldestTime = t
		}
	}

	containerStats := []struct {
		Stats   []byte         `db:"stats"`
		Created types.DateTime `db:"created"`
	}{}

	err := am.hub.DB().
		Select("stats", "created").
		From("container_stats").
		Where(dbx.NewExp(
			"system={:system} AND type='1m' AND created > {:created}",
			dbx.Params{
				"system":  systemRecord.Id,
				"created": oldestTime.Add(-time.Second * 90),
			},
		)).
		OrderBy("created").
		All(&containerStats)
	if err != nil || len(containerStats) == 0 {
		return err
	}

	for _, alertData := range dockerAlerts {
		min := max(1, alertData.Min)
		alertTime := now.Add(-time.Duration(min) * time.Minute)

		var matchCount uint8
		var valSum float64
		var maxSeverity uint8

		for _, stat := range containerStats {
			statTime := stat.Created.Time().Add(-time.Second * 10)
			if statTime.Before(alertTime) {
				continue
			}

			var containers []container.Stats
			if err := json.Unmarshal(stat.Stats, &containers); err != nil {
				continue
			}

			for i := range containers {
				c := &containers[i]
				if alertData.Target != "" && c.Name != alertData.Target {
					continue
				}

				// Skip containers that have a specific rule when this is an "all" rule
				if alertData.Target == "" {
					if targets, ok := specificTargets[alertData.Name]; ok {
						if _, hasSpecific := targets[c.Name]; hasSpecific {
							continue
						}
					}
				}

				switch alertData.Name {
				case "DockerState":
					matchCount++
					sev := containerSeverity(c)
					if sev > maxSeverity {
						maxSeverity = sev
					}
				case "DockerCPU":
					matchCount++
					valSum += c.Cpu
				case "DockerMemory":
					matchCount++
					valSum += c.Mem
				}

				if alertData.Target != "" {
					break
				}
			}
		}

		if matchCount == 0 {
			continue
		}

		minCount := float32(min) / 1.2
		if float32(matchCount) < minCount && min > 1 {
			continue
		}

		triggered := alertData.Triggered
		switch alertData.Name {
		case "DockerState":
			configuredLevel := decodeDockerStateLevel(alertData.Value)
			if maxSeverity >= configuredLevel && maxSeverity > triggered {
				// Trigger or upgrade alert
				go am.sendContainerAlert(alertData, systemRecord, maxSeverity)
			} else if maxSeverity < configuredLevel && triggered > 0 {
				// Recovery
				go am.sendContainerAlert(alertData, systemRecord, 0)
			}
		case "DockerCPU", "DockerMemory":
			avg := valSum / float64(matchCount)
			threshold := alertData.Value
			if triggered == 0 && avg > threshold {
				go am.sendContainerAlert(alertData, systemRecord, 1)
			} else if triggered > 0 && avg <= threshold {
				go am.sendContainerAlert(alertData, systemRecord, 0)
			}
		}
	}
	return nil
}

func (am *AlertManager) sendContainerAlert(alertData CachedAlertData, systemRecord *core.Record, level uint8) {
	systemName := systemRecord.GetString("name")
	target := alertData.Target
	if target == "" {
		target = "any container"
	}

	var subject string
	switch alertData.Name {
	case "DockerState":
		if level == 0 {
			subject = fmt.Sprintf("%s: container %s recovered", systemName, target)
		} else if level == 1 {
			subject = fmt.Sprintf("%s: container %s unhealthy", systemName, target)
		} else {
			subject = fmt.Sprintf("%s: container %s not running", systemName, target)
		}
	case "DockerCPU":
		if level > 0 {
			subject = fmt.Sprintf("%s: container %s CPU above threshold", systemName, target)
		} else {
			subject = fmt.Sprintf("%s: container %s CPU below threshold", systemName, target)
		}
	case "DockerMemory":
		if level > 0 {
			subject = fmt.Sprintf("%s: container %s memory above threshold", systemName, target)
		} else {
			subject = fmt.Sprintf("%s: container %s memory below threshold", systemName, target)
		}
	}

	if err := am.setAlertTriggered(alertData, level); err != nil {
		return
	}
	am.SendAlert(AlertMessageData{
		UserID:   alertData.UserID,
		SystemID: systemRecord.Id,
		Title:    subject,
		Message:  subject,
		Link:     am.hub.MakeLink("system", systemRecord.Id),
		LinkText: "View " + systemName,
	})
}
