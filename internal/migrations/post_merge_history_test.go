//go:build testing

package migrations_test

import (
	"testing"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	beszelTests "github.com/henrygd/beszel/internal/tests"
	"github.com/stretchr/testify/require"
)

func findMigration(t *testing.T, file string) *core.Migration {
	t.Helper()
	for _, item := range core.AppMigrations.Items() {
		if item.File == file {
			return item
		}
	}
	require.FailNow(t, "migration is not registered", file)
	return nil
}

func TestPostMergeMigrationSnapshotGuard(t *testing.T) {
	hub, _ := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()
	snapshot := findMigration(t, "0_collections_snapshot_0_19_0_dev_1.go")

	// The test hub applied every migration, so 0_20_0 is recorded like on an
	// upstream database. The older snapshot must be skipped instead of
	// overwriting the collection definitions with the pre-fork ones.
	_, err := hub.DB().NewQuery("UPDATE _collections SET listRule = 'sentinel' WHERE name = 'alerts'").Execute()
	require.NoError(t, err)
	require.NoError(t, snapshot.Up(hub))

	var rule string
	require.NoError(t, hub.DB().NewQuery("SELECT listRule FROM _collections WHERE name = 'alerts'").Row(&rule))
	require.Equal(t, "sentinel", rule)
	alerts, err := hub.FindCollectionByNameOrId("alerts")
	require.NoError(t, err)
	_, isNumber := alerts.Fields.GetByName("triggered").(*core.NumberField)
	require.True(t, isNumber, "triggered must keep the numeric level field")
	require.NotNil(t, alerts.Fields.GetByName("target"))
}

func TestPostMergeMigrationHistoryTarget(t *testing.T) {
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()

	systems, err := beszelTests.CreateSystems(hub, 1, user.Id, "up")
	require.NoError(t, err)
	alert, err := beszelTests.CreateRecord(hub, "alerts", map[string]any{
		"name": "ServiceStatus", "system": systems[0].Id, "user": user.Id, "value": 2, "target": "nginx",
	})
	require.NoError(t, err)
	expected := map[string]string{}
	for label, alertID := range map[string]string{"live": alert.Id, "orphan": "missing_alert", "no id": ""} {
		history, err := beszelTests.CreateRecord(hub, "alerts_history", map[string]any{
			"system": systems[0].Id, "user": user.Id, "alert_id": alertID, "name": "ServiceStatus", "value": 2,
		})
		require.NoError(t, err)
		expected[history.Id] = label
	}

	require.NoError(t, findMigration(t, "9z_alerts_history_target.go").Up(hub))

	collection, err := hub.FindCollectionByNameOrId("alerts_history")
	require.NoError(t, err)
	require.NotNil(t, collection.Fields.GetByName("target"))
	wantTarget := map[string]string{"live": "nginx", "orphan": "", "no id": ""}
	for id, label := range expected {
		var target string
		require.NoError(t, hub.DB().NewQuery("SELECT target FROM alerts_history WHERE id = {:id}").Bind(dbx.Params{"id": id}).Row(&target))
		require.Equal(t, wantTarget[label], target, label)
	}
}

func TestPostMergeMigrationHistory(t *testing.T) {
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()

	systems, err := beszelTests.CreateSystems(hub, 1, user.Id, "up")
	require.NoError(t, err)
	createAlert := func(alert map[string]any) string {
		alert["system"], alert["user"] = systems[0].Id, user.Id
		record, err := beszelTests.CreateRecord(hub, "alerts", alert)
		require.NoError(t, err)
		return record.Id
	}
	live := createAlert(map[string]any{"name": "DockerState", "value": 0, "triggered": 1})
	idle := createAlert(map[string]any{"name": "CPUIOWait", "value": 5, "triggered": 0})

	type want struct {
		alertID, name, wantName string
		wantResolved            bool
	}
	// Open rows left behind by the raw SQL in migrations 2 (DockerStatus,
	// DockerHealth) and 9 (CPUIOwait), plus rows it must leave alone.
	rows := map[string]want{
		"renamed": {live, "DockerStatus", "DockerState", false},                       // alert renamed and still triggered
		"idle":    {idle, "CPUIOwait", "CPUIOwait", true},                             // alert no longer triggered
		"orphan":  {"deleted_alert", "DockerHealth", "DockerHealth", true},            // alert deleted
		"closed":  {live, "DockerStatus", "DockerStatus", true},                       // already resolved
		"current": {live, "DockerState", "DockerState", false},                        // not a legacy name
		"pool":    {"pool_record", "Storage Pool: tank", "Storage Pool: tank", false}, // never referenced an alert
	}
	ids := map[string]string{}
	for label, row := range rows {
		history, err := beszelTests.CreateRecord(hub, "alerts_history", map[string]any{
			"system": systems[0].Id, "user": user.Id, "alert_id": row.alertID, "name": row.name,
		})
		require.NoError(t, err)
		ids[label] = history.Id
	}
	_, err = hub.DB().NewQuery("UPDATE alerts_history SET resolved = '2026-01-02 00:00:00.000Z' WHERE id = {:id}").Bind(dbx.Params{"id": ids["closed"]}).Execute()
	require.NoError(t, err)

	require.NoError(t, findMigration(t, "9z_legacy_alert_history.go").Up(hub))

	for label, row := range rows {
		history, err := hub.FindRecordById("alerts_history", ids[label])
		require.NoError(t, err)
		require.Equal(t, row.wantName, history.GetString("name"), label)
		require.Equal(t, row.wantResolved, !history.GetDateTime("resolved").IsZero(), label)
	}
	closed, err := hub.FindRecordById("alerts_history", ids["closed"])
	require.NoError(t, err)
	require.Equal(t, "2026-01-02 00:00:00.000Z", closed.GetDateTime("resolved").String(), "already resolved rows keep their time")
}
