package migrations

import (
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	m "ganigeorgiev.com/pocketbase/pocketbase/migrations"
)

func init() {
	m.Register(func(app core.App) error {
		collection, err := app.FindCollectionByNameOrId("alerts_history")
		if err != nil {
			return err
		}
		if collection.Fields.GetByName("target") == nil {
			collection.Fields.Add(&core.TextField{Name: "target"})
			if err := app.Save(collection); err != nil {
				return err
			}
		}
		// Backfill from the alert record while it still exists. Rows whose alert
		// was deleted, or that never referenced one (ZFS pools), keep "".
		_, err = app.DB().NewQuery(`
			UPDATE alerts_history
			SET target = (SELECT target FROM alerts WHERE alerts.id = alerts_history.alert_id)
			WHERE target = '' AND EXISTS (SELECT 1 FROM alerts WHERE alerts.id = alerts_history.alert_id)
		`).Execute()
		return err
	}, func(app core.App) error {
		collection, err := app.FindCollectionByNameOrId("alerts_history")
		if err != nil {
			return err
		}
		collection.Fields.RemoveByName("target")
		return app.Save(collection)
	})
}
