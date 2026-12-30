package migrations

import (
	"slices"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	m "ganigeorgiev.com/pocketbase/pocketbase/migrations"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/types"
)

// This migration runs after all upstream and local migrations and normalizes
// databases coming from either side of the fork.
func init() {
	m.Register(func(app core.App) error {
		collection, err := app.FindCollectionByNameOrId("alerts")
		if err != nil {
			return err
		}

		if collection.Fields.GetByName("target") == nil {
			collection.Fields.Add(&core.TextField{Name: "target"})
		}
		if _, ok := collection.Fields.GetByName("triggered").(*core.NumberField); !ok {
			collection.Fields.RemoveByName("triggered")
			collection.Fields.Add(&core.NumberField{Name: "triggered", OnlyInt: true})
		}

		if nameField, ok := collection.Fields.GetByName("name").(*core.SelectField); ok {
			nameField.Values = slices.DeleteFunc(nameField.Values, func(v string) bool {
				return v == "CPUIOwait"
			})
			for _, value := range []string{
				"Swap", "DiskIO", "CPUIOWait", "GPUMemory",
				"DockerCPU", "DockerMemory", "ServiceStatus", "DockerState", "ProcessStatus",
				"ContainerHealth", "SystemdFailed", "CPUSteal", "NetworkMonitorLoss",
				"Inodes", "NetworkMonitorCert", "PackageUpdates", "Reboot",
			} {
				if !slices.Contains(nameField.Values, value) {
					nameField.Values = append(nameField.Values, value)
				}
			}
		}

		collection.Indexes = types.JSONArray[string]{
			"CREATE INDEX `idx_alerts_system_name` ON `alerts` (`system`, `name`)",
			"CREATE UNIQUE INDEX `idx_alerts_user_system_name_target` ON `alerts` (`user`, `system`, `name`, `target`)",
		}
		if err := app.Save(collection); err != nil {
			return err
		}

		_, err = app.DB().NewQuery(`UPDATE alerts SET target = '' WHERE target IS NULL`).Execute()
		if err != nil {
			return err
		}

		_, err = app.DB().NewQuery(`
			DELETE FROM alerts
			WHERE name = 'CPUIOwait'
			AND EXISTS (
				SELECT 1 FROM alerts AS a2
				WHERE a2.name = 'CPUIOWait'
				AND a2.user = alerts.user
				AND a2.system = alerts.system
				AND a2.target = alerts.target
			)
		`).Execute()
		if err != nil {
			return err
		}
		_, err = app.DB().NewQuery(`UPDATE alerts SET name = 'CPUIOWait' WHERE name = 'CPUIOwait'`).Execute()
		if err != nil {
			return err
		}

		if err := addAgentConfigDefaults(app); err != nil {
			return err
		}
		return addSystemAgentConfigFields(app)
	}, func(app core.App) error {
		return nil
	})
}
