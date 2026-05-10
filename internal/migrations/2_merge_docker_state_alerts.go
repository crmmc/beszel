package migrations

import (
	"github.com/pocketbase/pocketbase/core"
	m "github.com/pocketbase/pocketbase/migrations"
)

func init() {
	m.Register(func(app core.App) error {
		collection, err := app.FindCollectionByNameOrId("alerts")
		if err != nil {
			return err
		}

		// 1. Add DockerState and ServiceStatus to name select field (ServiceStatus already exists)
		nameField := collection.Fields.GetByName("name")
		if selectField, ok := nameField.(*core.SelectField); ok {
			selectField.Values = append(selectField.Values, "DockerState")
		}

		if err := app.Save(collection); err != nil {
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
		// Handle conflicts: if same (user, system, target) already has DockerState from step 2, delete the DockerHealth record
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
