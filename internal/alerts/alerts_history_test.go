//go:build testing

package alerts_test

import (
	"testing"

	"ganigeorgiev.com/pocketbase/dbx"
	beszelTests "github.com/henrygd/beszel/internal/tests"
	"github.com/stretchr/testify/require"
)

func TestPostMergeHistoryTarget(t *testing.T) {
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()
	systems, err := beszelTests.CreateSystems(hub, 1, user.Id, "up")
	require.NoError(t, err)

	// Two ServiceStatus rules on the same system differ only by target.
	want := map[string]string{}
	for _, target := range []string{"nginx", "sshd", ""} {
		alert, err := beszelTests.CreateRecord(hub, "alerts", map[string]any{
			"name": "ServiceStatus", "system": systems[0].Id, "user": user.Id, "value": 2, "min": 1, "target": target,
		})
		require.NoError(t, err)
		want[alert.Id] = target
		alert.Set("triggered", 2)
		require.NoError(t, hub.Save(alert))
	}

	histories, err := hub.FindAllRecords("alerts_history", dbx.HashExp{"system": systems[0].Id})
	require.NoError(t, err)
	require.Len(t, histories, len(want))
	for _, history := range histories {
		require.Equal(t, want[history.GetString("alert_id")], history.GetString("target"), "history %s", history.Id)
	}
}
