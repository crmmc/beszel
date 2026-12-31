package transport

import (
	"testing"

	"github.com/fxamacker/cbor/v2"
	"github.com/henrygd/beszel/internal/common"
	"github.com/henrygd/beszel/internal/entities/smart"
	"github.com/henrygd/beszel/internal/entities/system"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestUnmarshalResponseLegacyForkPayload decodes a raw pre-merge fork
// AgentResponse (container State at key 11, Processes at key 5) through both
// the SystemData and generic Data response fields.
func TestUnmarshalResponseLegacyForkPayload(t *testing.T) {
	legacyPayload := map[int]any{
		2: []any{map[int]any{0: "web", 6: "Up 2 hours", 11: "running"}},
		5: map[string]bool{"nginx": true},
	}

	for _, test := range []struct {
		name       string
		response   map[int]any
		expectData bool
	}{
		{name: "SystemData field", response: map[int]any{1: legacyPayload}, expectData: false},
		{name: "generic Data field", response: map[int]any{7: legacyPayload}, expectData: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			raw, err := cbor.Marshal(test.response)
			require.NoError(t, err)
			var resp common.AgentResponse
			require.NoError(t, cbor.Unmarshal(raw, &resp))
			if test.expectData {
				require.NotEmpty(t, resp.Data)
			} else {
				require.NotNil(t, resp.SystemData)
			}

			var data system.CombinedData
			require.NoError(t, UnmarshalResponse(resp, common.GetData, &data))
			assert.Equal(t, map[string]bool{"nginx": true}, data.Processes)
			require.Len(t, data.Containers, 1)
			assert.Equal(t, "web", data.Containers[0].Name)
			assert.Equal(t, "running", data.Containers[0].State)
		})
	}
}

func TestUnmarshalSmartDataResponse(t *testing.T) {
	for _, test := range []struct {
		name     string
		complete bool
	}{
		{name: "complete response", complete: true},
		{name: "older agent defaults to incomplete", complete: false},
	} {
		t.Run(test.name, func(t *testing.T) {
			response := common.AgentResponse{
				SmartData: map[string]smart.SmartData{
					"AAA": {SerialNumber: "AAA"},
				},
				SmartComplete: test.complete,
			}
			var result smart.SmartDataResponse
			require.NoError(t, UnmarshalResponse(response, common.GetSmartData, &result))
			assert.Equal(t, test.complete, result.Complete)
			assert.Equal(t, "AAA", result.Data["AAA"].SerialNumber)
		})
	}
}

func TestUnmarshalSystemdLogsResponse(t *testing.T) {
	logs := "2026-09-27T12:00:00+00:00 host nginx[1]: started"
	response := common.AgentResponse{String: &logs}

	var result string
	require.NoError(t, UnmarshalResponse(response, common.GetSystemdLogs, &result))
	assert.Equal(t, logs, result)
}

func TestUnmarshalEmptySmartDataResponse(t *testing.T) {
	payload, err := cbor.Marshal(common.AgentResponse{SmartData: map[string]smart.SmartData{}})
	require.NoError(t, err)
	var response common.AgentResponse
	require.NoError(t, cbor.Unmarshal(payload, &response))

	var result smart.SmartDataResponse
	require.NoError(t, UnmarshalResponse(response, common.GetSmartData, &result))
	assert.NotNil(t, result.Data)
	assert.Empty(t, result.Data)
}
