package alerts

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/henrygd/beszel/internal/entities/container"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/types"
)

const sampleDurationTolerance = 1.2

type containerMetric struct {
	sum   float64
	count uint8
}

type containerStateMetric struct {
	count        uint8
	maxDeviation uint8
}

type containerStatSample struct {
	statTime   time.Time
	containers []container.Stats
}

type containerStatRow struct {
	Stats   []byte         `db:"stats"`
	Created types.DateTime `db:"created"`
}

func parseContainerStatSamples(rows []containerStatRow) []containerStatSample {
	samples := make([]containerStatSample, 0, len(rows))
	for _, row := range rows {
		var containers []container.Stats
		if err := json.Unmarshal(row.Stats, &containers); err != nil {
			continue
		}
		samples = append(samples, containerStatSample{
			statTime:   row.Created.Time().Add(-containerStatCreatedSkew),
			containers: containers,
		})
	}
	return samples
}

func evaluateEmptyTargetDockerState(
	samples []containerStatSample,
	alertData CachedAlertData,
	specificTargets specificContainerTargets,
	alertTime time.Time,
	known map[string]time.Time,
) map[string]*containerStateMetric {
	// Learning pass over all fetched samples, including pre-window lookback history.
	for _, sample := range samples {
		for i := range sample.containers {
			c := &sample.containers[i]
			if specificTargets.has(alertData, c.Name) {
				continue
			}
			if c.Status == "" && c.State == "" {
				continue
			}
			if existing, ok := known[c.Name]; !ok || sample.statTime.Before(existing) {
				known[c.Name] = sample.statTime
			}
		}
	}

	metrics := make(map[string]*containerStateMetric)
	expectedState := uint8(alertData.Value)
	for _, sample := range samples {
		if sample.statTime.Before(alertTime) {
			continue
		}
		present := make(map[string]struct{}, len(sample.containers))
		for i := range sample.containers {
			c := &sample.containers[i]
			if specificTargets.has(alertData, c.Name) {
				continue
			}
			present[c.Name] = struct{}{}
			// Legacy entries have no readable state; presence still counts, but no deviation.
			if c.Status == "" && c.State == "" {
				continue
			}
			recordContainerStateMetric(metrics, c.Name, containerDeviation(c, expectedState))
		}
		for name, firstSeen := range known {
			if specificTargets.has(alertData, name) {
				continue
			}
			if _, ok := present[name]; ok {
				continue
			}
			if firstSeen.After(sample.statTime) {
				continue
			}
			recordContainerStateMetric(metrics, name, containerDeviationByState("exited", container.DockerHealthNone, expectedState))
		}
	}
	return metrics
}

type specificTargetScope struct {
	userID string
	name   string
}

type specificContainerTargets map[specificTargetScope]map[string]struct{}

func newSpecificContainerTargets(alerts []CachedAlertData) specificContainerTargets {
	targets := make(specificContainerTargets)
	for _, alert := range alerts {
		if alert.Target == "" {
			continue
		}
		scope := specificTargetScope{userID: alert.UserID, name: alert.Name}
		if targets[scope] == nil {
			targets[scope] = make(map[string]struct{})
		}
		targets[scope][alert.Target] = struct{}{}
	}
	return targets
}

func (targets specificContainerTargets) has(alert CachedAlertData, containerName string) bool {
	scope := specificTargetScope{userID: alert.UserID, name: alert.Name}
	containers := targets[scope]
	if containers == nil {
		return false
	}
	_, ok := containers[containerName]
	return ok
}

func (am *AlertManager) ensureContainerKnownLocked() {
	if am.containerKnown == nil {
		am.containerKnown = make(map[string]map[string]time.Time)
	}
	if am.containerKnownGen == nil {
		am.containerKnownGen = make(map[string]uint64)
	}
}

func (am *AlertManager) snapshotKnownContainers(systemID string) (map[string]time.Time, uint64) {
	am.containerKnownMu.Lock()
	defer am.containerKnownMu.Unlock()
	am.ensureContainerKnownLocked()
	known := make(map[string]time.Time, len(am.containerKnown[systemID]))
	for name, firstSeen := range am.containerKnown[systemID] {
		known[name] = firstSeen
	}
	return known, am.containerKnownGen[systemID]
}

func (am *AlertManager) mergeKnownContainers(systemID string, gen uint64, observed map[string]time.Time) {
	am.containerKnownMu.Lock()
	defer am.containerKnownMu.Unlock()
	am.ensureContainerKnownLocked()
	if am.containerKnownGen[systemID] != gen {
		return
	}
	if len(observed) == 0 {
		return
	}
	known := am.containerKnown[systemID]
	if known == nil {
		known = make(map[string]time.Time, len(observed))
		am.containerKnown[systemID] = known
	}
	for name, firstSeen := range observed {
		existing, ok := known[name]
		if !ok || firstSeen.Before(existing) {
			known[name] = firstSeen
		}
	}
}

func (am *AlertManager) clearKnownContainers(systemID string) {
	am.containerKnownMu.Lock()
	defer am.containerKnownMu.Unlock()
	am.ensureContainerKnownLocked()
	delete(am.containerKnown, systemID)
	am.containerKnownGen[systemID]++
}

func (am *AlertManager) clearKnownContainersOnSystemDelete(e *core.RecordEvent) error {
	am.clearKnownContainers(e.Record.Id)
	return e.Next()
}

func (am *AlertManager) clearKnownContainersOnAlertDelete(e *core.RecordEvent) error {
	record := e.Record
	if record.GetString("name") != "DockerState" || record.GetString("target") != "" {
		return e.Next()
	}
	systemID := record.GetString("system")
	if systemID == "" {
		return e.Next()
	}
	remaining, err := am.hub.CountRecords("alerts", dbx.HashExp{
		"system": systemID,
		"name":   "DockerState",
		"target": "",
	})
	if err != nil {
		am.hub.Logger().Debug("Failed to query remaining empty-target DockerState alerts", "system", systemID, "err", err)
		return e.Next()
	}
	if remaining == 0 {
		am.clearKnownContainers(systemID)
	}
	return e.Next()
}

func isDurationSatisfied(count, min uint8) bool {
	if min <= 1 {
		return count > 0
	}
	return float32(count) >= float32(min)/sampleDurationTolerance
}

func recordContainerStateMetric(metrics map[string]*containerStateMetric, name string, deviation uint8) {
	m := metrics[name]
	if m == nil {
		m = &containerStateMetric{}
		metrics[name] = m
	}
	m.count++
	if deviation > m.maxDeviation {
		m.maxDeviation = deviation
	}
}

func aggregateContainerStateDeviation(metrics map[string]*containerStateMetric, min uint8) (uint8, bool) {
	var maxDeviation uint8
	hasEligibleContainer := false
	for _, m := range metrics {
		if !isDurationSatisfied(m.count, min) {
			continue
		}
		hasEligibleContainer = true
		if m.maxDeviation > maxDeviation {
			maxDeviation = m.maxDeviation
		}
	}
	return maxDeviation, hasEligibleContainer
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
		am.hub.Logger().Error("Failed to update container alert triggered state",
			"alert", alertData.Id, "name", alertData.Name, "level", level, "err", err)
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

func (am *AlertManager) sendContainerAlertSafe(alertData CachedAlertData, systemRecord *core.Record, level uint8) {
	// Key on (alertId, level) so 0→1 and 1→2 transitions for the same alert
	// don't deduplicate against each other while the first goroutine is still
	// in flight. Same level repeated is the only thing we want to drop.
	key := fmt.Sprintf("%s|%d", alertData.Id, level)
	if _, loaded := am.containerAlertInFlight.LoadOrStore(key, struct{}{}); loaded {
		return
	}
	defer am.containerAlertInFlight.Delete(key)
	am.sendContainerAlert(alertData, systemRecord, level)
}
