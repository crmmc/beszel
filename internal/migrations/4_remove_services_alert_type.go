package migrations

import (
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	m "ganigeorgiev.com/pocketbase/pocketbase/migrations"
)

const servicesAlertName = "Services"

func init() {
	m.Register(func(app core.App) error {
		if err := removeServicesAlertRecords(app); err != nil {
			return err
		}
		return updateAlertNameValues(app, removeServicesAlertValue)
	}, func(app core.App) error {
		return updateAlertNameValues(app, appendServicesAlertValue)
	})
}

func removeServicesAlertRecords(app core.App) error {
	_, err := app.DB().NewQuery(`DELETE FROM alerts WHERE name = 'Services'`).Execute()
	return err
}

func updateAlertNameValues(app core.App, update func([]string) []string) error {
	collection, err := app.FindCollectionByNameOrId("alerts")
	if err != nil {
		return err
	}

	nameField := collection.Fields.GetByName("name")
	if selectField, ok := nameField.(*core.SelectField); ok {
		selectField.Values = update(selectField.Values)
	}

	return app.Save(collection)
}

func removeServicesAlertValue(values []string) []string {
	filtered := make([]string, 0, len(values))
	for _, value := range values {
		if value != servicesAlertName {
			filtered = append(filtered, value)
		}
	}
	return filtered
}

func appendServicesAlertValue(values []string) []string {
	for _, value := range values {
		if value == servicesAlertName {
			return values
		}
	}
	return append(values, servicesAlertName)
}
