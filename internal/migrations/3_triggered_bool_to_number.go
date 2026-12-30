package migrations

import (
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	m "ganigeorgiev.com/pocketbase/pocketbase/migrations"
)

func init() {
	m.Register(func(app core.App) error {
		// PocketBase doesn't allow changing field type directly.
		// Since SQLite stores bool as INTEGER (0/1), we backup triggered
		// values, swap the field type, then restore.
		_, err := app.DB().NewQuery(`
			CREATE TEMP TABLE _triggered_backup AS
			SELECT id, triggered FROM alerts WHERE triggered != 0
		`).Execute()
		if err != nil {
			return err
		}

		collection, err := app.FindCollectionByNameOrId("alerts")
		if err != nil {
			return err
		}

		collection.Fields.RemoveByName("triggered")
		collection.Fields.Add(&core.NumberField{
			Name:    "triggered",
			OnlyInt: true,
		})

		if err := app.Save(collection); err != nil {
			return err
		}

		_, err = app.DB().NewQuery(`
			UPDATE alerts SET triggered = (
				SELECT triggered FROM _triggered_backup b WHERE b.id = alerts.id
			) WHERE id IN (SELECT id FROM _triggered_backup)
		`).Execute()
		if err != nil {
			return err
		}

		_, err = app.DB().NewQuery(`DROP TABLE IF EXISTS _triggered_backup`).Execute()
		return err
	}, func(app core.App) error {
		collection, err := app.FindCollectionByNameOrId("alerts")
		if err != nil {
			return err
		}

		collection.Fields.RemoveByName("triggered")
		collection.Fields.Add(&core.BoolField{
			Name: "triggered",
		})

		return app.Save(collection)
	})
}
