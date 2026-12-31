//go:build testing

package migrations_test

import (
	"strings"
	"testing"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	beszelTests "github.com/henrygd/beszel/internal/tests"
	"github.com/stretchr/testify/require"
)

func TestAgentCapabilitiesMigrationIdempotent(t *testing.T) {
	hub, _ := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()
	var migration *core.Migration
	for _, item := range core.AppMigrations.Items() {
		if strings.HasSuffix(item.File, "_agent_capabilities.go") {
			migration = item
		}
	}
	require.NotNil(t, migration)
	require.NoError(t, migration.Up(hub))
	collection, err := hub.FindCollectionByNameOrId("systems")
	require.NoError(t, err)
	require.NotNil(t, collection.Fields.GetByName("agent_capabilities"))
	require.NoError(t, migration.Up(hub))
	require.NoError(t, migration.Down(hub))
	collection, err = hub.FindCollectionByNameOrId("systems")
	require.NoError(t, err)
	require.Nil(t, collection.Fields.GetByName("agent_capabilities"))
}
