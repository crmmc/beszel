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

// Expected container states (encoded in alert value field)
const (
	ExpectRunning   uint8 = 0 // backwards compatible with old DockerStatus
	ExpectHealthy   uint8 = 1 // backwards compatible with old DockerHealth
	ExpectStopped   uint8 = 2
	ExpectUnhealthy uint8 = 3
)

// containerDeviation returns how far a container deviates from the expected state.
// 0 = matches expected, 1 = minor deviation, 2 = major deviation
func containerDeviation(c *container.Stats, expectedState uint8) uint8 {
	isRunning := c.Status == "running"
	isRestarting := c.Status == "restarting"
	isHealthy := c.Health == container.DockerHealthHealthy
	isUnhealthy := c.Health != container.DockerHealthNone && c.Health != container.DockerHealthHealthy

	switch expectedState {
	case ExpectRunning:
		if !isRunning && !isRestarting {
			return 2 // stopped = major
		}
		if isRestarting {
			return 1 // restarting = minor
		}
	case ExpectHealthy:
		if !isRunning {
			return 2 // stopped = major
		}
		if isRestarting || isUnhealthy {
			return 1 // unhealthy/restarting = minor
		}
	case ExpectStopped:
		if isRunning && !isRestarting {
			return 2 // running = major
		}
		if isRestarting {
			return 1 // restarting = minor
		}
	case ExpectUnhealthy:
		if !isRunning {
			return 2 // stopped = major
		}
		if isRestarting || isHealthy {
			return 1 // healthy/restarting = minor
		}
	}
	return 0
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
		var maxDeviation uint8

		type containerMetric struct {
			sum   float64
			count uint8
		}
		var perContainer map[string]*containerMetric

		isEmptyTargetMetric := alertData.Target == "" && (alertData.Name == "DockerCPU" || alertData.Name == "DockerMemory")
		if isEmptyTargetMetric {
			perContainer = make(map[string]*containerMetric)
		}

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
					expectedState := uint8(alertData.Value)
					dev := containerDeviation(c, expectedState)
					if dev > maxDeviation {
						maxDeviation = dev
					}
				case "DockerCPU":
					if isEmptyTargetMetric {
						m := perContainer[c.Name]
						if m == nil {
							m = &containerMetric{}
							perContainer[c.Name] = m
						}
						m.count++
						m.sum += c.Cpu
					} else {
						matchCount++
						valSum += c.Cpu
					}
				case "DockerMemory":
					if isEmptyTargetMetric {
						m := perContainer[c.Name]
						if m == nil {
							m = &containerMetric{}
							perContainer[c.Name] = m
						}
						m.count++
						m.sum += c.Mem
					} else {
						matchCount++
						valSum += c.Mem
					}
				}

				if alertData.Target != "" {
					break
				}
			}
		}

		triggered := alertData.Triggered
		switch alertData.Name {
		case "DockerState":
			if matchCount == 0 {
				continue
			}
			minCount := float32(min) / 1.2
			if float32(matchCount) < minCount && min > 1 {
				continue
			}
			if maxDeviation > 0 && maxDeviation > triggered {
				go am.sendContainerAlert(alertData, systemRecord, maxDeviation)
			} else if maxDeviation == 0 && triggered > 0 {
				go am.sendContainerAlert(alertData, systemRecord, 0)
			}
		case "DockerCPU", "DockerMemory":
			if isEmptyTargetMetric {
				if len(perContainer) == 0 {
					continue
				}
				minCount := float32(min) / 1.2
				anyExceeds := false
				for _, m := range perContainer {
					if min > 1 && float32(m.count) < minCount {
						continue
					}
					if m.sum/float64(m.count) > alertData.Value {
						anyExceeds = true
						break
					}
				}
				if triggered == 0 && anyExceeds {
					go am.sendContainerAlert(alertData, systemRecord, 1)
				} else if triggered > 0 && !anyExceeds {
					go am.sendContainerAlert(alertData, systemRecord, 0)
				}
			} else {
				if matchCount == 0 {
					continue
				}
				minCount := float32(min) / 1.2
				if float32(matchCount) < minCount && min > 1 {
					continue
				}
				avg := valSum / float64(matchCount)
				if triggered == 0 && avg > alertData.Value {
					go am.sendContainerAlert(alertData, systemRecord, 1)
				} else if triggered > 0 && avg <= alertData.Value {
					go am.sendContainerAlert(alertData, systemRecord, 0)
				}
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
		} else {
			expectedState := uint8(alertData.Value)
			subject = fmt.Sprintf("%s: container %s %s (expected %s)",
				systemName, target,
				containerStateDesc(level, expectedState),
				expectedStateLabel(expectedState))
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

func containerStateDesc(level, expectedState uint8) string {
	switch expectedState {
	case ExpectRunning:
		if level == 2 {
			return "not running"
		}
		return "restarting"
	case ExpectHealthy:
		if level == 2 {
			return "not running"
		}
		return "unhealthy"
	case ExpectStopped:
		if level == 2 {
			return "running"
		}
		return "restarting"
	case ExpectUnhealthy:
		if level == 2 {
			return "not running"
		}
		return "healthy"
	}
	return "state changed"
}

func expectedStateLabel(state uint8) string {
	switch state {
	case ExpectRunning:
		return "running"
	case ExpectHealthy:
		return "healthy"
	case ExpectStopped:
		return "stopped"
	case ExpectUnhealthy:
		return "unhealthy"
	}
	return "unknown"
}
