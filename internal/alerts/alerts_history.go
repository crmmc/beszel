package alerts

import (
	"time"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

// On triggered alert record delete, set matching alert history record to resolved
func resolveHistoryOnAlertDelete(e *core.RecordEvent) error {
	if isNetworkMonitorAlert(e.Record.GetString("name")) {
		if err := resolveNetworkMonitorHistory(e.App, e.Record.Id); err != nil {
			return err
		}
		return e.Next()
	}
	if e.Record.GetInt("triggered") == 0 {
		return e.Next()
	}
	_ = resolveAlertHistoryRecord(e.App, e.Record.Id)
	return e.Next()
}

// On alert record update, update alert history record
func updateHistoryOnAlertUpdate(e *core.RecordEvent) error {
	// Network monitor incidents have separate history entries per monitor.
	if isNetworkMonitorAlert(e.Record.GetString("name")) {
		return e.Next()
	}
	original := e.Record.Original()
	new := e.Record

	originalTriggered := original.GetInt("triggered")
	newTriggered := new.GetInt("triggered")

	// no need to update alert history if triggered level has not changed
	if originalTriggered == newTriggered {
		return e.Next()
	}

	// History is visible to the subscriber, including after system access is removed.
	if !userHasSystem(e.App, new.GetString("user"), new.GetString("system")) {
		return e.Next()
	}

	// Any time the level changes (including 1↔2 upgrades/downgrades), close the
	// currently open history record (if the alert was triggered before).
	if originalTriggered > 0 {
		_ = resolveAlertHistoryRecord(e.App, new.Id)
	}

	// If the alert is still (or newly) triggered, open a new history record so
	// each distinct level period gets its own row with its own resolved time.
	if newTriggered > 0 {
		_, _ = createAlertHistoryRecord(e.App, new)
	}

	return e.Next()
}

// resolveAlertHistoryRecord sets the resolved field to the current time
func resolveAlertHistoryRecord(app core.App, alertRecordID string) error {
	alertHistoryRecord, err := app.FindFirstRecordByFilter("alerts_history", "alert_id={:alert_id} && resolved=null", dbx.Params{"alert_id": alertRecordID})
	if err != nil || alertHistoryRecord == nil {
		return err
	}
	alertHistoryRecord.Set("resolved", time.Now().UTC())
	err = app.Save(alertHistoryRecord)
	if err != nil {
		app.Logger().Error("Failed to resolve alert history", "err", err)
	}
	return err
}

// createAlertHistoryRecord creates a new alert history record
func createAlertHistoryRecord(app core.App, alertRecord *core.Record) (alertHistoryRecord *core.Record, err error) {
	alertHistoryCollection, err := app.FindCachedCollectionByNameOrId("alerts_history")
	if err != nil {
		return nil, err
	}
	alertHistoryRecord = core.NewRecord(alertHistoryCollection)
	alertHistoryRecord.Set("alert_id", alertRecord.Id)
	alertHistoryRecord.Set("user", alertRecord.GetString("user"))
	alertHistoryRecord.Set("system", alertRecord.GetString("system"))
	alertHistoryRecord.Set("name", alertRecord.GetString("name"))
	alertHistoryRecord.Set("value", alertRecord.GetFloat("value"))
	alertHistoryRecord.Set("target", alertRecord.GetString("target"))
	err = app.Save(alertHistoryRecord)
	if err != nil {
		app.Logger().Error("Failed to save alert history", "err", err)
	}
	return alertHistoryRecord, err
}
