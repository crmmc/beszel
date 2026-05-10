package alerts

import (
	"encoding/json"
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
		if !isRunning && !isRestarting {
			return 2 // stopped = major
		}
		if isRestarting || !isUnhealthy {
			return 1 // healthy/no healthcheck/restarting = minor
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

	specificTargets := newSpecificContainerTargets(dockerAlerts)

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

		var perContainer map[string]*containerMetric
		var statePerContainer map[string]*containerStateMetric

		isEmptyTargetState := alertData.Target == "" && alertData.Name == "DockerState"
		isEmptyTargetMetric := alertData.Target == "" && (alertData.Name == "DockerCPU" || alertData.Name == "DockerMemory")
		if isEmptyTargetState {
			statePerContainer = make(map[string]*containerStateMetric)
		}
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
				if alertData.Target == "" && specificTargets.has(alertData, c.Name) {
					continue
				}

				switch alertData.Name {
				case "DockerState":
					expectedState := uint8(alertData.Value)
					dev := containerDeviation(c, expectedState)
					if isEmptyTargetState {
						recordContainerStateMetric(statePerContainer, c.Name, dev)
					} else {
						matchCount++
						if dev > maxDeviation {
							maxDeviation = dev
						}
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
			if isEmptyTargetState {
				var hasEligibleState bool
				maxDeviation, hasEligibleState = aggregateContainerStateDeviation(statePerContainer, min)
				if !hasEligibleState {
					continue
				}
			} else if !isDurationSatisfied(matchCount, min) {
				continue
			}
			if maxDeviation > 0 && maxDeviation > triggered {
				go am.sendContainerAlertSafe(alertData, systemRecord, maxDeviation)
			} else if maxDeviation > 0 && maxDeviation < triggered {
				go am.sendContainerAlertSafe(alertData, systemRecord, maxDeviation)
			} else if maxDeviation == 0 && triggered > 0 {
				go am.sendContainerAlertSafe(alertData, systemRecord, 0)
			}
		case "DockerCPU", "DockerMemory":
			if isEmptyTargetMetric {
				if len(perContainer) == 0 {
					continue
				}
				anyExceeds := false
				for _, m := range perContainer {
					if !isDurationSatisfied(m.count, min) {
						continue
					}
					if m.sum/float64(m.count) > alertData.Value {
						anyExceeds = true
						break
					}
				}
				if triggered == 0 && anyExceeds {
					go am.sendContainerAlertSafe(alertData, systemRecord, 1)
				} else if triggered > 0 && !anyExceeds {
					go am.sendContainerAlertSafe(alertData, systemRecord, 0)
				}
			} else {
				if !isDurationSatisfied(matchCount, min) {
					continue
				}
				avg := valSum / float64(matchCount)
				if triggered == 0 && avg > alertData.Value {
					go am.sendContainerAlertSafe(alertData, systemRecord, 1)
				} else if triggered > 0 && avg <= alertData.Value {
					go am.sendContainerAlertSafe(alertData, systemRecord, 0)
				}
			}
		}
	}
	return nil
}
