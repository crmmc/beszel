package migrations

import (
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	m "ganigeorgiev.com/pocketbase/pocketbase/migrations"
)

func init() {
	m.Register(func(app core.App) error {
		if err := addAgentConfigDefaults(app); err != nil {
			return err
		}
		return addSystemAgentConfigFields(app)
	}, func(app core.App) error {
		if err := removeSystemAgentConfigFields(app); err != nil {
			return err
		}
		collection, err := app.FindCollectionByNameOrId("agent_config_defaults")
		if err != nil {
			return nil
		}
		return app.Delete(collection)
	})
}

func addAgentConfigDefaults(app core.App) error {
	if _, err := app.FindCollectionByNameOrId("agent_config_defaults"); err == nil {
		return nil
	}
	collection := core.NewBaseCollection("agent_config_defaults")
	collection.Fields.Add(&core.TextField{Name: "name", Required: true})
	collection.Fields.Add(&core.JSONField{Name: "config", MaxSize: 200000})
	collection.Fields.Add(&core.NumberField{Name: "version", OnlyInt: true})
	collection.AddIndex("idx_agent_config_defaults_name", true, "name", "")
	return app.Save(collection)
}

func addSystemAgentConfigFields(app core.App) error {
	collection, err := app.FindCollectionByNameOrId("systems")
	if err != nil {
		return err
	}
	addJSONField(collection, "agent_config_override")
	addJSONField(collection, "agent_config_status")
	if collection.Fields.GetByName("agent_config_version") == nil {
		collection.Fields.Add(&core.NumberField{Name: "agent_config_version", OnlyInt: true})
	}
	return app.Save(collection)
}

func removeSystemAgentConfigFields(app core.App) error {
	collection, err := app.FindCollectionByNameOrId("systems")
	if err != nil {
		return nil
	}
	collection.Fields.RemoveByName("agent_config_override")
	collection.Fields.RemoveByName("agent_config_status")
	collection.Fields.RemoveByName("agent_config_version")
	return app.Save(collection)
}

func addJSONField(collection *core.Collection, name string) {
	if collection.Fields.GetByName(name) != nil {
		return
	}
	collection.Fields.Add(&core.JSONField{Name: name, MaxSize: 200000})
}
