package alerts

import (
	"fmt"
	"time"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	shared "github.com/henrygd/beszel/internal/entities/agentconfig"
	"github.com/henrygd/beszel/internal/entities/system"
)

type processAlertInfo struct {
	exists        bool
	firstObserved time.Time
}

func (am *AlertManager) HandleProcessAlerts(systemRecord *core.Record, data *system.CombinedData) error {
	alerts := am.alertsCache.GetAlertsByName(systemRecord.Id, "ProcessStatus")
	if len(alerts) == 0 {
		return nil
	}
	if !am.collectorEnabled(systemRecord.Id, shared.CollectorProcessMonitor) {
		am.cancelPendingProcessAlerts(alerts)
		return nil
	}
	// nil means no snapshot this round (old agent, policy not synced yet); only a
	// real map, even an empty one, says something about the processes.
	if data.Processes == nil {
		return nil
	}

	systemName := systemRecord.GetString("name")
	for _, alertData := range alerts {
		if alertData.Target == "" {
			am.cancelPendingProcessAlert(alertData.Id)
			continue
		}
		if _, err := alertEnumValue(alertData.Name, alertData.Value); err != nil {
			am.hub.Logger().Error("Skipping process alert", "alert", alertData.Id, "err", err)
			am.cancelPendingProcessAlert(alertData.Id)
			continue
		}
		actual := data.Processes[alertData.Target]
		expected := alertData.Value == 1
		am.handleProcessAlertCheck(alertData, actual, expected, systemName)
	}
	return nil
}

func (am *AlertManager) handleProcessAlertCheck(alertData CachedAlertData, actual, expected bool, systemName string) {
	alertID := alertData.Id
	if actual == expected {
		am.cancelPendingProcessAlert(alertID)
		if alertData.Triggered > 0 {
			go am.sendProcessAlert(alertData, systemName, actual, true)
		}
		return
	}
	if alertData.Min <= 1 {
		am.cancelPendingProcessAlert(alertID)
		if alertData.Triggered == 0 {
			go am.sendProcessAlert(alertData, systemName, actual, false)
		}
		return
	}
	if am.isProcessAlertDurationSatisfied(alertData, actual, time.Now()) {
		am.cancelPendingProcessAlert(alertID)
		if alertData.Triggered == 0 {
			go am.sendProcessAlert(alertData, systemName, actual, false)
		}
	}
}

func (am *AlertManager) isProcessAlertDurationSatisfied(alertData CachedAlertData, actual bool, now time.Time) bool {
	alertID := alertData.Id
	if value, loaded := am.processPendingAlerts.Load(alertID); loaded {
		info := value.(*processAlertInfo)
		if info.exists != actual {
			am.processPendingAlerts.Store(alertID, &processAlertInfo{exists: actual, firstObserved: now})
			return false
		}
		duration := time.Duration(max(1, int(alertData.Min))) * time.Minute
		return now.Sub(info.firstObserved) >= duration
	}
	am.processPendingAlerts.Store(alertID, &processAlertInfo{exists: actual, firstObserved: now})
	return false
}

func (am *AlertManager) sendProcessAlert(alertData CachedAlertData, systemName string, actual, recovered bool) {
	var level uint8
	var subject string
	if recovered {
		level = 0
		subject = fmt.Sprintf("%s: process %s recovered", systemName, alertData.Target)
	} else {
		level = 1
		status := "not found"
		if actual {
			status = "found"
		}
		subject = fmt.Sprintf("%s: process %s %s", systemName, alertData.Target, status)
	}
	if err := am.setAlertTriggered(alertData, level); err != nil {
		am.hub.Logger().Error("Failed to update process alert triggered state",
			"alert", alertData.Id, "target", alertData.Target, "level", level, "err", err)
		return
	}
	am.SendAlert(AlertMessageData{
		UserID:   alertData.UserID,
		SystemID: alertData.SystemID,
		Title:    subject,
		Message:  subject,
		Link:     am.hub.MakeLink("system", alertData.SystemID),
		LinkText: "View " + systemName,
	})
}

func (am *AlertManager) cancelPendingProcessAlert(alertID string) {
	am.processPendingAlerts.Delete(alertID)
}

func (am *AlertManager) cancelPendingProcessAlerts(alerts []CachedAlertData) {
	for _, alertData := range alerts {
		am.cancelPendingProcessAlert(alertData.Id)
	}
}
