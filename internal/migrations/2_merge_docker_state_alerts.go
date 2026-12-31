package migrations

import (
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	m "ganigeorgiev.com/pocketbase/pocketbase/migrations"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/types"
)

func init() {
	m.Register(func(app core.App) error {
		collection, err := app.FindCollectionByNameOrId("alerts")
		if err != nil {
			return err
		}

		// Fix indexes config: migration 1 updated the actual index via raw SQL
		// but didn't update the collection's indexes metadata. Fix it here.
		// Drop the existing index first so PocketBase can recreate it from config.
		_, _ = app.DB().NewQuery(`DROP INDEX IF EXISTS idx_alerts_user_system_name_target`).Execute()
		_, _ = app.DB().NewQuery(`DROP INDEX IF EXISTS idx_MnhEt21L5r`).Execute()

		collection.Indexes = types.JSONArray[string]{
			"CREATE UNIQUE INDEX `idx_alerts_user_system_name_target` ON `alerts` (`user`, `system`, `name`, `target`)",
		}

		// 1. Add DockerState to name select field
		nameField := collection.Fields.GetByName("name")
		if selectField, ok := nameField.(*core.SelectField); ok {
			selectField.Values = append(selectField.Values, "DockerState")
		}

		if err := app.Save(collection); err != nil {
			return err
		}

		// Normalize NULL targets to empty string for SQL equality comparison
		_, err = app.DB().NewQuery(`UPDATE alerts SET target = '' WHERE target IS NULL`).Execute()
		if err != nil {
			return err
		}

		// 2. Migrate DockerStatus records → DockerState (value=0)
		_, err = app.DB().NewQuery(`
			UPDATE alerts SET name = 'DockerState', value = 0
			WHERE name = 'DockerStatus'
		`).Execute()
		if err != nil {
			return err
		}

		// 3. Migrate DockerHealth records → DockerState (value=1)
		// Handle conflicts: if same (user, system, target) already has DockerState from step 2, delete the DockerHealth record.
		// We surface the dropped IDs so operators can audit which Health rules were silently removed in favor of the more lenient
		// Status (DockerState value=0) rule.
		conflictRows := []struct {
			Id     string `db:"id"`
			User   string `db:"user"`
			System string `db:"system"`
			Target string `db:"target"`
		}{}
		err = app.DB().NewQuery(`
			SELECT alerts.id, alerts.user, alerts.system, alerts.target
			FROM alerts
			WHERE alerts.name = 'DockerHealth'
			AND EXISTS (
				SELECT 1 FROM alerts AS a2
				WHERE a2.name = 'DockerState'
				AND a2.user = alerts.user
				AND a2.system = alerts.system
				AND a2.target = alerts.target
			)
		`).All(&conflictRows)
		if err != nil {
			return err
		}
		if len(conflictRows) > 0 {
			ids := make([]string, 0, len(conflictRows))
			for _, r := range conflictRows {
				ids = append(ids, r.Id)
			}
			app.Logger().Warn(
				"Dropping DockerHealth alerts that conflict with existing DockerState (kept the DockerStatus-derived rule)",
				"count", len(conflictRows),
				"ids", ids,
			)
		}

		_, err = app.DB().NewQuery(`
			DELETE FROM alerts WHERE name = 'DockerHealth'
			AND EXISTS (
				SELECT 1 FROM alerts AS a2
				WHERE a2.name = 'DockerState'
				AND a2.user = alerts.user
				AND a2.system = alerts.system
				AND a2.target = alerts.target
			)
		`).Execute()
		if err != nil {
			return err
		}

		// Migrate remaining DockerHealth → DockerState with value=1
		_, err = app.DB().NewQuery(`
			UPDATE alerts SET name = 'DockerState', value = 1
			WHERE name = 'DockerHealth'
		`).Execute()
		if err != nil {
			return err
		}

		// 4. Remove DockerStatus and DockerHealth from select field values
		collection, err = app.FindCollectionByNameOrId("alerts")
		if err != nil {
			return err
		}
		nameField = collection.Fields.GetByName("name")
		if selectField, ok := nameField.(*core.SelectField); ok {
			filtered := make([]string, 0, len(selectField.Values))
			for _, v := range selectField.Values {
				if v != "DockerStatus" && v != "DockerHealth" {
					filtered = append(filtered, v)
				}
			}
			selectField.Values = filtered
		}

		return app.Save(collection)
	}, func(app core.App) error {
		// Rollback: restore DockerStatus/DockerHealth, remove DockerState
		collection, err := app.FindCollectionByNameOrId("alerts")
		if err != nil {
			return err
		}

		nameField := collection.Fields.GetByName("name")
		if selectField, ok := nameField.(*core.SelectField); ok {
			selectField.Values = append(selectField.Values, "DockerStatus", "DockerHealth")
			filtered := make([]string, 0, len(selectField.Values))
			for _, v := range selectField.Values {
				if v != "DockerState" {
					filtered = append(filtered, v)
				}
			}
			selectField.Values = filtered
		}

		if err := app.Save(collection); err != nil {
			return err
		}

		// Restore DockerState value=0 → DockerStatus
		_, err = app.DB().NewQuery(`
			UPDATE alerts SET name = 'DockerStatus'
			WHERE name = 'DockerState' AND value = 0
		`).Execute()
		if err != nil {
			return err
		}

		// Restore DockerState value=1 → DockerHealth
		_, err = app.DB().NewQuery(`
			UPDATE alerts SET name = 'DockerHealth'
			WHERE name = 'DockerState' AND value = 1
		`).Execute()
		return err
	})
}
