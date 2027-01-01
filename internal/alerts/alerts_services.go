package alerts

import (
	"fmt"
	"time"

	shared "github.com/henrygd/beszel/internal/entities/agentconfig"
	"github.com/henrygd/beszel/internal/entities/system"
	"github.com/henrygd/beszel/internal/entities/systemd"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

const (
	serviceDeviationRecovered uint8 = 0
	serviceDeviationMinor     uint8 = 1
	serviceDeviationMajor     uint8 = 2
)

type serviceAlertEvent struct {
	alertData     CachedAlertData
	systemID      string
	systemName    string
	level         uint8
	state         systemd.ServiceState
	expectedState systemd.ServiceState
	missing       bool
}

type serviceAlertInfo struct {
	event         serviceAlertEvent
	firstObserved time.Time
}

func (am *AlertManager) HandleServiceAlerts(systemRecord *core.Record, data *system.CombinedData) error {
	alerts := am.alertsCache.GetAlertsByName(systemRecord.Id, "ServiceStatus")
	if len(alerts) == 0 {
		return nil
	}
	if !am.collectorEnabled(systemRecord.Id, shared.CollectorSystemd) {
		am.cancelPendingServiceAlerts(alerts)
		return nil
	}
	rows, err := am.queryLatestServiceStates(systemRecord.Id)
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		if confirmedEmptySystemdSnapshot(systemRecord, data) {
			am.cancelPendingServiceAlerts(alerts)
		}
		return nil
	}

	serviceStates := mapServiceStates(rows)
	for _, alertData := range alerts {
		if alertData.Target == "" {
			am.cancelPendingServiceAlert(alertData.Id)
			continue
		}
		event, err := newServiceAlertEvent(systemRecord, serviceStates, alertData)
		if err != nil {
			// Keep evaluating the system's other alerts; an invalid record must not block them.
			am.hub.Logger().Error("Skipping service alert", "alert", alertData.Id, "err", err)
			am.cancelPendingServiceAlert(alertData.Id)
			continue
		}
		am.handleServiceAlertEvent(event)
	}
	return nil
}

func mapServiceStates(rows []serviceStateRow) map[string]systemd.ServiceState {
	states := make(map[string]systemd.ServiceState, len(rows))
	for _, row := range rows {
		states[row.Name] = row.State
	}
	return states
}

func newServiceAlertEvent(
	systemRecord *core.Record,
	serviceStates map[string]systemd.ServiceState,
	alertData CachedAlertData,
) (serviceAlertEvent, error) {
	expectedState, err := expectedServiceState(alertData.Value)
	if err != nil {
		return serviceAlertEvent{}, err
	}
	state, exists := serviceStates[alertData.Target]
	level := serviceDeviationMajor
	if exists {
		level = serviceDeviation(state, expectedState)
	}
	return serviceAlertEvent{
		alertData:     alertData,
		systemID:      systemRecord.Id,
		systemName:    systemRecord.GetString("name"),
		level:         level,
		state:         state,
		expectedState: expectedState,
		missing:       !exists,
	}, nil
}

func (am *AlertManager) handleServiceAlertEvent(event serviceAlertEvent) {
	alertID := event.alertData.Id
	if event.level == event.alertData.Triggered {
		am.cancelPendingServiceAlert(alertID)
		return
	}
	if event.level == serviceDeviationRecovered {
		am.cancelPendingServiceAlert(alertID)
		if event.alertData.Triggered > 0 {
			go am.sendServiceAlert(event)
		}
		return
	}
	if event.alertData.Min <= 1 {
		am.cancelPendingServiceAlert(alertID)
		go am.sendServiceAlert(event)
		return
	}
	if am.isServiceAlertDurationSatisfied(event, time.Now()) {
		am.cancelPendingServiceAlert(alertID)
		go am.sendServiceAlert(event)
	}
}

func (am *AlertManager) isServiceAlertDurationSatisfied(event serviceAlertEvent, now time.Time) bool {
	alertID := event.alertData.Id
	if value, loaded := am.servicePendingAlerts.Load(alertID); loaded {
		info := value.(*serviceAlertInfo)
		if !samePendingServiceAlert(info.event, event) {
			am.servicePendingAlerts.Store(alertID, newServiceAlertInfo(event, now))
			return false
		}
		return now.Sub(info.firstObserved) >= serviceAlertDuration(event)
	}
	am.servicePendingAlerts.Store(alertID, newServiceAlertInfo(event, now))
	return false
}

func newServiceAlertInfo(event serviceAlertEvent, now time.Time) *serviceAlertInfo {
	return &serviceAlertInfo{event: event, firstObserved: now}
}

func serviceAlertDuration(event serviceAlertEvent) time.Duration {
	return time.Duration(max(1, int(event.alertData.Min))) * time.Minute
}

func samePendingServiceAlert(left, right serviceAlertEvent) bool {
	return left.level == right.level &&
		left.state == right.state &&
		left.missing == right.missing &&
		left.alertData.Target == right.alertData.Target &&
		left.alertData.Value == right.alertData.Value &&
		left.alertData.Min == right.alertData.Min
}

func (am *AlertManager) cancelPendingServiceAlert(alertID string) bool {
	_, loaded := am.servicePendingAlerts.LoadAndDelete(alertID)
	return loaded
}

func (am *AlertManager) cancelPendingServiceAlerts(alerts []CachedAlertData) {
	for _, alertData := range alerts {
		am.cancelPendingServiceAlert(alertData.Id)
	}
}

func expectedServiceState(value float64) (systemd.ServiceState, error) {
	state, err := alertEnumValue("ServiceStatus", value)
	if err != nil {
		return systemd.StatusActive, err
	}
	return systemd.ServiceState(state), nil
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
	subject := serviceAlertSubject(event)
	if err := am.setAlertTriggered(event.alertData, event.level); err != nil {
		am.hub.Logger().Error("Failed to update service alert triggered state",
			"alert", event.alertData.Id, "target", event.alertData.Target, "level", event.level, "err", err)
		return
	}
	am.SendAlert(AlertMessageData{
		UserID:   event.alertData.UserID,
		SystemID: event.systemID,
		Title:    subject,
		Message:  subject,
		Link:     am.hub.MakeLink("system", event.systemID),
		LinkText: "View " + event.systemName,
	})
}

func serviceAlertSubject(event serviceAlertEvent) string {
	target := event.alertData.Target
	if event.level == serviceDeviationRecovered {
		return fmt.Sprintf("%s: service %s recovered", event.systemName, target)
	}
	expected := serviceStateLabel(event.expectedState)
	if event.missing {
		return fmt.Sprintf("%s: service %s not found (expected %s)", event.systemName, target, expected)
	}
	return fmt.Sprintf("%s: service %s %s (expected %s)",
		event.systemName, target, serviceStateLabel(event.state), expected)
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
