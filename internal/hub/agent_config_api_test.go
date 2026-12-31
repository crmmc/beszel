//go:build testing

package hub_test

import (
	"encoding/json"
	"net/http"
	"testing"

	pbTests "ganigeorgiev.com/pocketbase/pocketbase/tests"
	shared "github.com/henrygd/beszel/internal/entities/agentconfig"
	beszelTests "github.com/henrygd/beszel/internal/tests"
	"github.com/stretchr/testify/require"
)

func TestAgentConfigApi(t *testing.T) {
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()
	adminUser, err := beszelTests.CreateUserWithRole(hub, "agent-config-admin@example.com", "password123", "admin")
	require.NoError(t, err)
	userToken, err := user.NewAuthToken()
	require.NoError(t, err)
	adminToken, err := adminUser.NewAuthToken()
	require.NoError(t, err)
	system, err := beszelTests.CreateRecord(hub, "systems", map[string]any{
		"name":  "agent-config-system",
		"host":  "127.0.0.1",
		"port":  "45876",
		"users": []string{user.Id},
	})
	require.NoError(t, err)
	secondSystem, err := beszelTests.CreateRecord(hub, "systems", map[string]any{
		"name":  "agent-config-system-2",
		"host":  "127.0.0.2",
		"port":  "45877",
		"users": []string{user.Id},
	})
	require.NoError(t, err)

	testAppFactory := func(t testing.TB) *pbTests.TestApp {
		return hub.TestApp
	}
	defaultPolicy := shared.Policy{
		Version: 101,
		Collectors: []shared.CollectorPolicy{
			{Name: shared.CollectorDocker, Enabled: true, IntervalSeconds: 120},
			{Name: shared.CollectorSystemd, Enabled: false, IntervalSeconds: 900},
		},
	}
	overridePolicy := shared.Policy{
		Version: 202,
		Collectors: []shared.CollectorPolicy{
			{Name: shared.CollectorDocker, Enabled: false, IntervalSeconds: 45},
		},
	}

	scenarios := []beszelTests.ApiScenario{
		{
			Name:            "GET agent config requires auth",
			Method:          http.MethodGet,
			URL:             "/api/beszel/agent-config",
			ExpectedStatus:  401,
			TestAppFactory:  testAppFactory,
			ExpectedContent: []string{"requires valid"},
		},
		{
			Name:   "GET agent config requires admin",
			Method: http.MethodGet,
			URL:    "/api/beszel/agent-config",
			Headers: map[string]string{
				"Authorization": userToken,
			},
			ExpectedStatus:  403,
			TestAppFactory:  testAppFactory,
			ExpectedContent: []string{"not allowed"},
		},
		{
			Name:   "GET agent config default",
			Method: http.MethodGet,
			URL:    "/api/beszel/agent-config",
			Headers: map[string]string{
				"Authorization": adminToken,
			},
			ExpectedStatus:  200,
			TestAppFactory:  testAppFactory,
			ExpectedContent: []string{`"version":0`, `"inherited":2`},
		},
		{
			Name:   "PUT agent config default",
			Method: http.MethodPut,
			URL:    "/api/beszel/agent-config/default",
			Headers: map[string]string{
				"Authorization": adminToken,
			},
			Body:            jsonReader(defaultPolicy),
			ExpectedStatus:  200,
			TestAppFactory:  testAppFactory,
			ExpectedContent: []string{`"intervalSeconds":120`},
			AfterTestFunc: func(t testing.TB, app *pbTests.TestApp, res *http.Response) {
				var response shared.Policy
				require.NoError(t, json.NewDecoder(res.Body).Decode(&response))
				require.NotZero(t, response.Version)
				require.NotEqual(t, defaultPolicy.Version, response.Version)
			},
		},
		{
			Name:   "PUT system override",
			Method: http.MethodPut,
			URL:    "/api/beszel/agent-config/system/" + system.Id,
			Headers: map[string]string{
				"Authorization": adminToken,
			},
			Body: jsonReader(map[string]any{
				"inherit": false,
				"policy":  overridePolicy,
			}),
			ExpectedStatus:  200,
			TestAppFactory:  testAppFactory,
			ExpectedContent: []string{`"inherit":false`, `"intervalSeconds":45`},
			AfterTestFunc: func(t testing.TB, app *pbTests.TestApp, res *http.Response) {
				var response struct {
					Override *shared.Policy `json:"override"`
				}
				require.NoError(t, json.NewDecoder(res.Body).Decode(&response))
				require.NotNil(t, response.Override)
				require.NotZero(t, response.Override.Version)
				require.NotEqual(t, overridePolicy.Version, response.Override.Version)
			},
		},
		{
			Name:   "PUT system inherit clears override",
			Method: http.MethodPut,
			URL:    "/api/beszel/agent-config/system/" + system.Id,
			Headers: map[string]string{
				"Authorization": adminToken,
			},
			Body: jsonReader(map[string]any{
				"inherit": true,
			}),
			ExpectedStatus:  200,
			TestAppFactory:  testAppFactory,
			ExpectedContent: []string{`"inherit":true`, `"intervalSeconds":120`},
		},
		{
			Name:   "POST apply all updates systems",
			Method: http.MethodPost,
			URL:    "/api/beszel/agent-config/apply-all",
			Headers: map[string]string{
				"Authorization": adminToken,
			},
			Body: jsonReader(map[string]any{
				"policy":         overridePolicy,
				"clearOverrides": false,
			}),
			ExpectedStatus:  200,
			TestAppFactory:  testAppFactory,
			ExpectedContent: []string{`"updated":2`},
			AfterTestFunc: func(t testing.TB, app *pbTests.TestApp, res *http.Response) {
				assertOverrideVersionBumped(t, hub, system.Id, overridePolicy.Version)
				assertOverrideVersionBumped(t, hub, secondSystem.Id, overridePolicy.Version)
			},
		},
		{
			Name:   "POST refresh capabilities requires admin",
			Method: http.MethodPost,
			URL:    "/api/beszel/agent-config/system/" + system.Id + "/refresh-capabilities",
			Headers: map[string]string{
				"Authorization": userToken,
			},
			ExpectedStatus:  403,
			TestAppFactory:  testAppFactory,
			ExpectedContent: []string{"not allowed"},
		},
		{
			Name:   "POST refresh capabilities rejects unknown system",
			Method: http.MethodPost,
			URL:    "/api/beszel/agent-config/system/does-not-exist/refresh-capabilities",
			Headers: map[string]string{
				"Authorization": adminToken,
			},
			ExpectedStatus:  400,
			TestAppFactory:  testAppFactory,
			ExpectedContent: []string{"Invalid system parameter"},
		},
	}

	for _, scenario := range scenarios {
		scenario.Test(t)
	}
}

func assertOverrideVersionBumped(t testing.TB, hub *beszelTests.TestHub, systemID string, inputVersion uint64) {
	t.Helper()
	record, err := hub.FindRecordById("systems", systemID)
	require.NoError(t, err)
	var policy shared.Policy
	require.NoError(t, record.UnmarshalJSONField("agent_config_override", &policy))
	require.NotZero(t, policy.Version)
	require.NotEqual(t, inputVersion, policy.Version)
}
