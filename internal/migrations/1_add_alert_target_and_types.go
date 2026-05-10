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

		// Add target text field
		collection.Fields.Add(&core.TextField{
			Name: "target",
		})

		// Extend name select field with new values
		nameField := collection.Fields.GetByName("name")
		if selectField, ok := nameField.(*core.SelectField); ok {
			selectField.Values = append(selectField.Values,
				"Swap", "Services", "DiskIO", "CPUIOwait", "GPUMemory",
				"DockerStatus", "DockerHealth", "DockerCPU", "DockerMemory",
				"ServiceStatus",
			)
		}

		if err := app.Save(collection); err != nil {
			return err
		}

		// Drop old unique index and create new one with target
		_, err = app.DB().NewQuery(`
			DROP INDEX IF EXISTS idx_MnhEt21L5r;
			CREATE UNIQUE INDEX idx_alerts_user_system_name_target ON alerts (user, system, name, target);
		`).Execute()
		return err
	}, func(app core.App) error {
		// Rollback: remove target field and restore old index
		collection, err := app.FindCollectionByNameOrId("alerts")
		if err != nil {
			return err
		}
		collection.Fields.RemoveByName("target")
		if err := app.Save(collection); err != nil {
			return err
		}
		_, err = app.DB().NewQuery(`
			DROP INDEX IF EXISTS idx_alerts_user_system_name_target;
			CREATE UNIQUE INDEX idx_MnhEt21L5r ON alerts (user, system, name);
		`).Execute()
		return err
	})
}
