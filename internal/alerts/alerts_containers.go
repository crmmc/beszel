package alerts

import (
	"strings"
	"time"

	shared "github.com/henrygd/beszel/internal/entities/agentconfig"
	"github.com/henrygd/beszel/internal/entities/container"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

var dockerAlertNames = map[string]struct{}{
	"DockerState":  {},
	"DockerCPU":    {},
	"DockerMemory": {},
}

// containerStatLookbackBuffer extends the SQL lookback window to absorb slight
// clock skew between the hub clock (used for `now`) and the `created` column
// timestamp written by the DB itself.
const containerStatLookbackBuffer = 90 * time.Second

// containerStatCreatedSkew shifts the `created` timestamp slightly earlier when
// determining whether a stat record falls inside the alert time range, giving
// us a small grace period against per-record latency.
const containerStatCreatedSkew = 10 * time.Second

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

// canonicalContainerState normalizes a Stats value to Docker's State enum.
// New agents populate Stats.State directly. Older agents (and legacy records
// from before the json:"s" tag existed) only have Stats.Status with display
// strings like "Up 2 hours" produced by parseDockerStatus. We fall back to
// matching those.
func canonicalContainerState(c *container.Stats) string {
	if c.State != "" {
		return c.State
	}
	s := c.Status
	// Docker reports a paused container as "Up 2 hours (Paused)". It has no running
	// stats (see container.IsStoppedStatus), so the suffix wins over the "Up" prefix.
	if strings.HasSuffix(s, "(Paused)") {
		return "paused"
	}
	if strings.HasPrefix(s, "Up") {
		return "running"
	}
	if strings.HasPrefix(s, "Restarting") {
		return "restarting"
	}
	if strings.HasPrefix(s, "Exited") {
		return "exited"
	}
	if strings.HasPrefix(s, "Created") {
		return "created"
	}
	if strings.HasPrefix(s, "Paused") {
		return "paused"
	}
	if strings.HasPrefix(s, "Dead") {
		return "dead"
	}
	return ""
}

// containerDeviationByState returns how far a container deviates from the expected state.
// 0 = matches expected, 1 = minor deviation, 2 = major deviation
func containerDeviationByState(state string, health container.DockerHealth, expectedState uint8) uint8 {
	isRunning := state == "running"
	isRestarting := state == "restarting"
	isUnhealthy := health != container.DockerHealthNone && health != container.DockerHealthHealthy

	switch expectedState {
	case ExpectRunning:
		if !isRunning && !isRestarting {
			return 2 // stopped = major
		}
		if isRestarting {
			return 1 // restarting = minor
		}
	case ExpectHealthy:
		if isRestarting || isUnhealthy {
			return 1 // unhealthy/restarting = minor
		}
		if !isRunning {
			return 2 // stopped = major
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

func containerDeviation(c *container.Stats, expectedState uint8) uint8 {
	return containerDeviationByState(canonicalContainerState(c), c.Health, expectedState)
}

func (am *AlertManager) HandleDockerAlerts(systemRecord *core.Record) error {
	if !am.collectorEnabled(systemRecord.Id, shared.CollectorDocker) {
		return nil
	}
	known, knownGen := am.snapshotKnownContainers(systemRecord.Id)
	allAlerts := am.alertsCache.GetSystemAlerts(systemRecord.Id)
	var dockerAlerts []CachedAlertData
	hasEmptyTargetState := false
	for _, a := range allAlerts {
		if !IsDockerAlert(a.Name) {
			continue
		}
		dockerAlerts = append(dockerAlerts, a)
		if a.Name == "DockerState" && a.Target == "" {
			hasEmptyTargetState = true
		}
	}
	if !hasEmptyTargetState {
		am.clearKnownContainers(systemRecord.Id)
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

	rows := []containerStatRow{}
	err := am.hub.DB().
		Select("stats", "created").
		From("container_stats").
		Where(dbx.NewExp(
			"system={:system} AND type='1m' AND created > {:created}",
			dbx.Params{
				"system":  systemRecord.Id,
				"created": oldestTime.Add(-containerStatLookbackBuffer),
			},
		)).
		OrderBy("created").
		All(&rows)
	if err != nil || len(rows) == 0 {
		return err
	}

	samples := parseContainerStatSamples(rows)

	for _, alertData := range dockerAlerts {
		expectedState, err := alertEnumValue(alertData.Name, alertData.Value)
		if err != nil {
			am.hub.Logger().Error("Skipping docker alert", "alert", alertData.Id, "err", err)
			continue
		}
		min := max(1, alertData.Min)
		alertTime := now.Add(-time.Duration(min) * time.Minute)

		var matchCount uint8
		var statSampleCount uint8
		var missingTargetCount uint8
		var valSum float64
		var maxDeviation uint8

		var perContainer map[string]*containerMetric
		var statePerContainer map[string]*containerStateMetric

		isEmptyTargetState := alertData.Target == "" && alertData.Name == "DockerState"
		isEmptyTargetMetric := alertData.Target == "" && (alertData.Name == "DockerCPU" || alertData.Name == "DockerMemory")
		if isEmptyTargetMetric {
			perContainer = make(map[string]*containerMetric)
		}

		switch {
		case isEmptyTargetState:
			statePerContainer = evaluateEmptyTargetDockerState(samples, alertData, expectedState, specificTargets, alertTime, known)
			am.mergeKnownContainers(systemRecord.Id, knownGen, known)
		case alertData.Target != "" && alertData.Name == "DockerState":
			// Specific-target DockerState: a missing target in a sample means the
			// container is not running (Docker API /containers/json only returns
			// running containers). Treat absence as an "exited" data point.
			for _, sample := range samples {
				if sample.statTime.Before(alertTime) {
					continue
				}
				found := false
				for i := range sample.containers {
					c := &sample.containers[i]
					if c.Name != alertData.Target {
						continue
					}
					found = true
					// Skip legacy records with no state info
					if c.Status == "" && c.State == "" {
						break
					}
					matchCount++
					dev := containerDeviation(c, expectedState)
					if dev > maxDeviation {
						maxDeviation = dev
					}
					break
				}
				if !found {
					matchCount++
					dev := containerDeviationByState("exited", container.DockerHealthNone, expectedState)
					if dev > maxDeviation {
						maxDeviation = dev
					}
				}
			}
		default:
			for _, sample := range samples {
				if sample.statTime.Before(alertTime) {
					continue
				}
				statSampleCount++
				containers := sample.containers
				targetMatched := alertData.Target == ""
				for i := range containers {
					c := &containers[i]
					if alertData.Target != "" && c.Name != alertData.Target {
						continue
					}
					if alertData.Target != "" {
						targetMatched = true
					}

					// Skip containers that have a specific rule when this is an "all" rule
					if alertData.Target == "" && specificTargets.has(alertData, c.Name) {
						continue
					}

					// Skip legacy container_stats records that lack the Status field.
					// These were stored before the json:"s" / json:"h" tags were added,
					// so unmarshal yields Status="" / Health=0 which would be misread
					// as "stopped" → major deviation, causing spurious alerts during
					// the first min-minute window after upgrade. CPU/Memory fields are
					// always serialized so DockerCPU / DockerMemory remain unaffected.
					if alertData.Name == "DockerState" && c.Status == "" && c.State == "" {
						if alertData.Target != "" {
							break
						}
						continue
					}

					switch alertData.Name {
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
				if !targetMatched && (alertData.Name == "DockerCPU" || alertData.Name == "DockerMemory") {
					missingTargetCount++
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
			if maxDeviation > 0 && maxDeviation != triggered {
				go am.sendContainerAlertSafe(alertData, systemRecord, maxDeviation)
			} else if maxDeviation == 0 && triggered > 0 {
				go am.sendContainerAlertSafe(alertData, systemRecord, 0)
			}
		case "DockerCPU", "DockerMemory":
			if isEmptyTargetMetric {
				if len(perContainer) == 0 {
					if triggered > 0 && isDurationSatisfied(statSampleCount, min) {
						go am.sendContainerAlertSafe(alertData, systemRecord, 0)
					}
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
				if matchCount == 0 && triggered > 0 && isDurationSatisfied(missingTargetCount, min) {
					go am.sendContainerAlertSafe(alertData, systemRecord, 0)
					continue
				}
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
