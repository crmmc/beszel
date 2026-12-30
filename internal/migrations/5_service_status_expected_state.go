package migrations

import (
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	m "ganigeorgiev.com/pocketbase/pocketbase/migrations"
)

func init() {
	m.Register(func(app core.App) error {
		_, err := app.DB().NewQuery(`
			UPDATE alerts SET value = 0
			WHERE name = 'ServiceStatus' AND value = 2
		`).Execute()
		return err
	}, func(app core.App) error {
		// Irreversible: after this migration, value=2 means "expected failed"
		// and cannot be distinguished from the old "failed-only alert" meaning.
		return nil
	})
}
