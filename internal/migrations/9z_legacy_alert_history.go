package migrations

import (
	"time"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	m "ganigeorgiev.com/pocketbase/pocketbase/migrations"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/types"
)

// alertNamesRenamedByRawSql are alert names that migrations 2 and 9 renamed or
// deleted with raw SQL, which bypassed the record hooks that close open history rows.
const alertNamesRenamedByRawSql = "('DockerStatus', 'DockerHealth', 'CPUIOwait')"

func init() {
	m.Register(func(app core.App) error {
		// The alert was renamed and is still triggered: keep the row open and
		// refresh its name so the UI labels it like the renamed alert.
		_, err := app.DB().NewQuery(`
			UPDATE alerts_history
			SET name = (SELECT name FROM alerts WHERE alerts.id = alerts_history.alert_id)
			WHERE resolved = '' AND name IN ` + alertNamesRenamedByRawSql + `
			AND EXISTS (SELECT 1 FROM alerts WHERE alerts.id = alerts_history.alert_id AND alerts.triggered > 0)
		`).Execute()
		if err != nil {
			return err
		}
		// The alert was deleted or is no longer triggered: nothing else will
		// close the row, so resolve it now.
		_, err = app.DB().NewQuery(`
			UPDATE alerts_history
			SET resolved = {:now}
			WHERE resolved = '' AND name IN ` + alertNamesRenamedByRawSql + `
			AND NOT EXISTS (SELECT 1 FROM alerts WHERE alerts.id = alerts_history.alert_id AND alerts.triggered > 0)
		`).Bind(dbx.Params{"now": time.Now().UTC().Format(types.DefaultDateLayout)}).Execute()
		return err
	}, func(app core.App) error {
		return nil
	})
}
