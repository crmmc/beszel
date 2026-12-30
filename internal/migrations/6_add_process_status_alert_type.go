package migrations

import (
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	m "ganigeorgiev.com/pocketbase/pocketbase/migrations"
)

func init() {
	m.Register(func(app core.App) error {
		collection, err := app.FindCollectionByNameOrId("alerts")
		if err != nil {
			return err
		}

		nameField := collection.Fields.GetByName("name")
		if selectField, ok := nameField.(*core.SelectField); ok {
			selectField.Values = append(selectField.Values, "ProcessStatus")
		}

		return app.Save(collection)
	}, func(app core.App) error {
		return nil
	})
}
