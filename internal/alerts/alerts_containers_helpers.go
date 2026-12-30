package alerts

import (
	"fmt"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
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
