//go:build testing

package alerts_test

import (
	"fmt"
	"net/http"
	"testing"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"

	beszelTests "github.com/henrygd/beszel/internal/tests"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	postMergeUserAlerts = "/api/beszel/user-alerts"
	postMergeRecords    = "/api/collections/alerts/records"
)

// newPostMergeAlertAPI returns a started hub, a user token, the user id and a paused
// system the user owns, so alerts can be written through every API path.
func newPostMergeAlertAPI(t *testing.T) (*beszelTests.TestHub, string, string, string) {
	t.Helper()
	hub, user := beszelTests.GetHubWithUser(t)
	t.Cleanup(hub.Cleanup)
	systems, err := beszelTests.CreateSystems(hub, 1, user.Id, "paused")
	require.NoError(t, err)
	token, err := user.NewAuthToken()
	require.NoError(t, err)
	return hub, token, user.Id, systems[0].Id
}

func countAlerts(t *testing.T, hub *beszelTests.TestHub, filter dbx.HashExp) int64 {
	t.Helper()
	count, err := hub.CountRecords("alerts", filter)
	require.NoError(t, err)
	return count
}

func TestPostMergeAlertValidation(t *testing.T) {
	invalid := []struct {
		name  string
		value float64
	}{
		{"ServiceStatus", 256},
		{"ServiceStatus", -1},
		{"ServiceStatus", 1.5},
		{"DockerState", 258},
		{"ProcessStatus", 1.5},
	}

	t.Run("user alerts API", func(t *testing.T) {
		hub, token, _, systemID := newPostMergeAlertAPI(t)
		handler := alertAPIRouter(t, hub)
		for _, tc := range invalid {
			res := alertAPIRequest(t, handler, token, http.MethodPost, postMergeUserAlerts, map[string]any{
				"name": tc.name, "value": tc.value, "min": 1, "target": "nginx", "systems": []string{systemID},
			}, http.StatusBadRequest)
			assert.Contains(t, fmt.Sprint(res["data"]), fmt.Sprintf("Invalid %s alert value: %v", tc.name, tc.value))
			assert.Zero(t, countAlerts(t, hub, dbx.HashExp{"name": tc.name}), "%s=%v must not be saved", tc.name, tc.value)
		}

		alertAPIRequest(t, handler, token, http.MethodPost, postMergeUserAlerts, map[string]any{
			"name": "ServiceStatus", "value": 2, "min": 1, "target": "nginx", "systems": []string{systemID},
		}, http.StatusOK)
		assert.EqualValues(t, 1, countAlerts(t, hub, dbx.HashExp{"name": "ServiceStatus", "value": 2}), "a valid enum value is still saved")
	})

	t.Run("collection API", func(t *testing.T) {
		hub, token, userID, systemID := newPostMergeAlertAPI(t)
		handler := alertAPIRouter(t, hub)
		for _, tc := range invalid {
			res := alertAPIRequest(t, handler, token, http.MethodPost, postMergeRecords, map[string]any{
				"name": tc.name, "system": systemID, "user": userID, "value": tc.value, "min": 1, "target": "nginx",
			}, http.StatusBadRequest)
			assert.Contains(t, fmt.Sprint(res["data"]), fmt.Sprintf("Invalid %s alert value: %v", tc.name, tc.value))
			assert.Zero(t, countAlerts(t, hub, dbx.HashExp{"name": tc.name}), "%s=%v must not be saved", tc.name, tc.value)
		}

		created := alertAPIRequest(t, handler, token, http.MethodPost, postMergeRecords, map[string]any{
			"name": "ServiceStatus", "system": systemID, "user": userID, "value": 2, "min": 1, "target": "nginx",
		}, http.StatusOK)
		assert.EqualValues(t, 1, countAlerts(t, hub, dbx.HashExp{"name": "ServiceStatus", "value": 2}), "a valid enum value is still saved")

		res := alertAPIRequest(t, handler, token, http.MethodPatch, postMergeRecords+"/"+created["id"].(string), map[string]any{"value": 256}, http.StatusBadRequest)
		assert.Contains(t, fmt.Sprint(res["data"]), "Invalid ServiceStatus alert value: 256")
		assert.EqualValues(t, 1, countAlerts(t, hub, dbx.HashExp{"name": "ServiceStatus", "value": 2}), "an invalid update must not overwrite the stored value")
	})

	t.Run("SaveNoValidate cannot bypass", func(t *testing.T) {
		hub, _, userID, systemID := newPostMergeAlertAPI(t)
		collection, err := hub.FindCachedCollectionByNameOrId("alerts")
		require.NoError(t, err)
		record := core.NewRecord(collection)
		record.Set("name", "ServiceStatus")
		record.Set("system", systemID)
		record.Set("user", userID)
		record.Set("value", 256)
		record.Set("min", 1)
		record.Set("target", "nginx")

		require.Error(t, hub.SaveNoValidate(record), "internal writes must not bypass enum validation")
		assert.Zero(t, countAlerts(t, hub, dbx.HashExp{"name": "ServiceStatus"}))
	})
}

func TestPostMergeAlertRegex(t *testing.T) {
	// RE2 has no lookbehind; the agent matches with Go's regexp, so the hub rejects it too.
	const (
		re2Only     = "(?i)nginx"
		lookbehind  = "(?<=nginx)worker"
		processName = "ProcessStatus"
	)

	t.Run("user alerts API", func(t *testing.T) {
		hub, token, _, systemID := newPostMergeAlertAPI(t)
		handler := alertAPIRouter(t, hub)
		upsert := func(target string, status int) map[string]any {
			return alertAPIRequest(t, handler, token, http.MethodPost, postMergeUserAlerts, map[string]any{
				"name": processName, "value": 1, "min": 1, "target": target, "systems": []string{systemID},
			}, status)
		}

		upsert(re2Only, http.StatusOK)
		res := upsert(lookbehind, http.StatusBadRequest)
		assert.Contains(t, fmt.Sprint(res["data"]), "Invalid regex pattern")

		saved, err := hub.FindAllRecords("alerts", dbx.HashExp{"name": processName})
		require.NoError(t, err)
		require.Len(t, saved, 1, "only the RE2 pattern is stored")
		assert.Equal(t, re2Only, saved[0].GetString("target"))
	})

	t.Run("collection API", func(t *testing.T) {
		hub, token, userID, systemID := newPostMergeAlertAPI(t)
		handler := alertAPIRouter(t, hub)
		create := func(target string, status int) map[string]any {
			return alertAPIRequest(t, handler, token, http.MethodPost, postMergeRecords, map[string]any{
				"name": processName, "system": systemID, "user": userID, "value": 1, "min": 1, "target": target,
			}, status)
		}

		res := create(lookbehind, http.StatusBadRequest)
		assert.Contains(t, fmt.Sprint(res["data"]), "Invalid regex pattern")
		assert.Zero(t, countAlerts(t, hub, dbx.HashExp{"name": processName}), "a non-RE2 pattern must not be stored")

		created := create(re2Only, http.StatusOK)
		assert.EqualValues(t, 1, countAlerts(t, hub, dbx.HashExp{"name": processName, "target": re2Only}), "an RE2 pattern is stored")

		res = alertAPIRequest(t, handler, token, http.MethodPatch, postMergeRecords+"/"+created["id"].(string), map[string]any{"target": lookbehind}, http.StatusBadRequest)
		assert.Contains(t, fmt.Sprint(res["data"]), "Invalid regex pattern")
		assert.EqualValues(t, 1, countAlerts(t, hub, dbx.HashExp{"name": processName, "target": re2Only}), "a non-RE2 update must not overwrite the stored pattern")
	})

	t.Run("SaveNoValidate cannot bypass", func(t *testing.T) {
		hub, _, userID, systemID := newPostMergeAlertAPI(t)
		collection, err := hub.FindCachedCollectionByNameOrId("alerts")
		require.NoError(t, err)
		record := core.NewRecord(collection)
		record.Set("name", processName)
		record.Set("system", systemID)
		record.Set("user", userID)
		record.Set("value", 1)
		record.Set("min", 1)
		record.Set("target", lookbehind)

		require.Error(t, hub.SaveNoValidate(record), "internal writes must not bypass regex validation")
		assert.Zero(t, countAlerts(t, hub, dbx.HashExp{"name": processName}))
	})
}
