//go:build testing

package agent

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/blang/semver"
	"github.com/fxamacker/cbor/v2"
	"github.com/henrygd/beszel/internal/common"
	shared "github.com/henrygd/beszel/internal/entities/agentconfig"
	"github.com/henrygd/beszel/internal/entities/container"
	"github.com/henrygd/beszel/internal/entities/monitor"
	"github.com/henrygd/beszel/internal/entities/proxmox"
	"github.com/henrygd/beszel/internal/entities/system"
	"github.com/henrygd/beszel/internal/entities/systemd"
	"github.com/lxzan/gws"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestHubFormatSelection covers the pure format-selection rules for SSH
// versions, the GetData marker, action 6 payload shapes, and actions 7-12.
func TestHubFormatSelection(t *testing.T) {
	unknown, modern, legacyFork := hubDataFormatUnknown, hubDataFormatModern, hubDataFormatLegacyFork
	var _ hubDataFormat = unknown
	sshFormat := hubFormatFromSSHVersion
	learn := learnHubDataFormat
	newResponse := newAgentResponseForHub
	isLegacy := isLegacySyncAgentConfigRequest

	t.Run("ssh version selects layout", func(t *testing.T) {
		assert.Equal(t, legacyFork, sshFormat(semver.MustParse("0.18.7")))
		assert.Equal(t, legacyFork, sshFormat(semver.MustParse("0.18.9")))
		assert.Equal(t, modern, sshFormat(semver.MustParse("0.19.0")))
		assert.Equal(t, modern, sshFormat(semver.MustParse("0.22.0")))
	})

	t.Run("get data marker selects modern", func(t *testing.T) {
		markerOne := common.DataRequestOptions{CombinedDataVersion: common.CombinedDataVersionModern}
		markerTwo := common.DataRequestOptions{CombinedDataVersion: 2}
		assert.Equal(t, modern, learn(unknown, common.GetData, nil, markerOne))
		assert.Equal(t, modern, learn(legacyFork, common.GetData, nil, markerOne))
		assert.Equal(t, unknown, learn(unknown, common.GetData, nil, markerTwo))
		assert.Equal(t, legacyFork, learn(legacyFork, common.GetData, nil, markerTwo))
		assert.Equal(t, legacyFork, learn(legacyFork, common.GetData, nil, common.DataRequestOptions{}))
		assert.Equal(t, modern, learn(modern, common.GetData, nil, common.DataRequestOptions{}))
	})

	t.Run("actions 1 to 5 leave format unchanged with marker", func(t *testing.T) {
		marker := common.DataRequestOptions{CombinedDataVersion: common.CombinedDataVersionModern}
		for action := common.CheckFingerprint; action <= common.GetSystemdInfo; action++ {
			assert.Equal(t, unknown, learn(unknown, action, nil, marker), "action %d", action)
			assert.Equal(t, legacyFork, learn(legacyFork, action, nil, marker), "action %d", action)
		}
	})

	t.Run("action 6 policy selects legacy fork", func(t *testing.T) {
		for _, payload := range [][]byte{
			mustCBOR(t, shared.Policy{Version: 0}),
			mustCBOR(t, shared.Policy{Version: 7}),
			mustCBOR(t, shared.Policy{
				Version:            3,
				Collectors:         []shared.CollectorPolicy{{Name: shared.CollectorDocker, Enabled: true}},
				ProcessPatterns:    []string{"nginx"},
				ProcessPatternsSet: true,
			}),
			{0xa1, 0x00, 0x00},
			{0xa1, 0x00, 0x01},
		} {
			assert.Equal(t, legacyFork, learn(unknown, common.GetZfsData, payload, common.DataRequestOptions{}))
			assert.Equal(t, legacyFork, learn(modern, common.GetZfsData, payload, common.DataRequestOptions{}))
		}
		assert.True(t, isLegacy(mustCBOR(t, shared.Policy{Version: 1})))
	})

	t.Run("action 6 zfs forms select modern", func(t *testing.T) {
		for _, payload := range [][]byte{
			nil,
			{},
			{0xf6},
			{0xa0},
			{0xa1, 0x00, 0xf4},
			{0xa1, 0x00, 0xf5},
		} {
			assert.Equal(t, modern, learn(unknown, common.GetZfsData, payload, common.DataRequestOptions{}))
			assert.Equal(t, modern, learn(legacyFork, common.GetZfsData, payload, common.DataRequestOptions{}))
		}
	})

	t.Run("actions 7 to 12 select modern", func(t *testing.T) {
		for action := common.SyncNetworkMonitors; action <= common.GetAgentCapabilities; action++ {
			assert.Equal(t, modern, learn(unknown, action, nil, common.DataRequestOptions{}), "action %d", action)
			assert.Equal(t, modern, learn(legacyFork, action, nil, common.DataRequestOptions{}), "action %d", action)
		}
	})

	t.Run("malformed action 6 leaves format unchanged", func(t *testing.T) {
		for _, payload := range [][]byte{
			{0x01},
			{0x61, 0x78},
			{0xa1, 0x00, 0x20},
			{0xa1, 0x00, 0x61, 0x78},
			{0xa1, 0x00, 0x80},
			{0xa1, 0x00, 0x01, 0xa1, 0x01, 0x61, 0x78},
			{0xff},
		} {
			assert.Equal(t, unknown, learn(unknown, common.GetZfsData, payload, common.DataRequestOptions{}))
			assert.Equal(t, legacyFork, learn(legacyFork, common.GetZfsData, payload, common.DataRequestOptions{}))
		}
	})

	t.Run("unknown current format selection stays safe", func(t *testing.T) {
		format := learn(unknown, common.WebSocketAction(99), nil, common.DataRequestOptions{})
		assert.Equal(t, unknown, format)
		encoded := mustCBOR(t, newResponse(&system.CombinedData{
			SystemdServicesUpdated: true,
			Containers:             []*container.Stats{{Name: "web", State: "running", UpdateAvailable: true}},
			Processes:              map[string]bool{"nginx": true},
		}, nil, format))
		var envelope map[int]cbor.RawMessage
		require.NoError(t, cbor.Unmarshal(encoded, &envelope))
		require.Contains(t, envelope, 1)
		var systemData map[int]cbor.RawMessage
		require.NoError(t, cbor.Unmarshal(envelope[1], &systemData))
		assert.NotContains(t, systemData, 5)
		assert.Contains(t, systemData, 8)
		var containers []cbor.RawMessage
		require.NoError(t, cbor.Unmarshal(systemData[2], &containers))
		require.Len(t, containers, 1)
		var containerStats map[int]cbor.RawMessage
		require.NoError(t, cbor.Unmarshal(containers[0], &containerStats))
		assert.NotContains(t, containerStats, 11)
		assert.Contains(t, containerStats, 14)
	})
}

func TestIsLegacySyncAgentConfigRequest(t *testing.T) {
	cases := []struct {
		name    string
		payload []byte
		want    bool
	}{
		{name: "empty", payload: nil},
		{name: "null", payload: []byte{0xf6}},
		{name: "empty map", payload: []byte{0xa0}},
		{name: "zfs force false", payload: []byte{0xa1, 0x00, 0xf4}},
		{name: "zfs force true", payload: []byte{0xa1, 0x00, 0xf5}},
		{name: "policy version 0", payload: mustCBOR(t, shared.Policy{Version: 0}), want: true},
		{name: "policy version 7", payload: mustCBOR(t, shared.Policy{Version: 7}), want: true},
		{
			name: "policy with patterns",
			payload: mustCBOR(t, shared.Policy{
				Version:            4,
				Collectors:         []shared.CollectorPolicy{{Name: shared.CollectorDocker, Enabled: true}},
				ProcessPatterns:    []string{"nginx"},
				ProcessPatternsSet: true,
			}),
			want: true,
		},
		{name: "positive uint policy", payload: []byte{0xa1, 0x00, 0x01}, want: true},
		{name: "malformed scalar", payload: []byte{0x01}},
		{name: "malformed negative", payload: []byte{0xa1, 0x00, 0x20}},
		{name: "malformed string key", payload: []byte{0xa1, 0x00, 0x61, 0x78}},
		{name: "malformed policy body", payload: []byte{0xa1, 0x00, 0x01, 0xa1, 0x01, 0x61, 0x78}},
		{name: "malformed bytes", payload: []byte{0xff}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, isLegacySyncAgentConfigRequest(tc.payload))
		})
	}
}

func TestAgentResponseForHubLayouts(t *testing.T) {
	id := uint32(9)
	diskIO := [2]uint64{7, 8}
	source := &system.CombinedData{
		Stats: system.Stats{Cpu: 12.5, DiskReadPs: 5, DiskWritePs: 6},
		Info:  system.Info{AgentVersion: "0.22.0"},
		Containers: []*container.Stats{
			nil,
			{
				Name:            "web",
				Id:              "abc",
				Image:           "nginx",
				Ports:           "80",
				State:           "running",
				Status:          "Up 1 hour",
				Health:          container.DockerHealthHealthy,
				UpdateAvailable: true,
				Stack:           "app",
				DiskIO:          &diskIO,
			},
		},
		SystemdServices:        []*systemd.Service{{Name: "nginx"}},
		Details:                &system.Details{Hostname: "host"},
		SystemdServicesUpdated: true,
		Monitors:               map[string]monitor.Result{"m1": {AvgResponse: 5}},
		Proxmox:                []*proxmox.Guest{{VMID: 100, Name: "vm", Type: "qemu", Status: "running"}},
		Processes:              map[string]bool{"nginx": true},
	}

	t.Run("modern reuses input without copying", func(t *testing.T) {
		response, ok := newAgentResponseForHub(source, &id, hubDataFormatModern).(common.AgentResponse)
		require.True(t, ok)
		require.Same(t, source, response.SystemData)
		assert.Equal(t, newAgentResponse(source, &id), response)
	})

	t.Run("legacy fork layout", func(t *testing.T) {
		encoded := mustCBOR(t, newAgentResponseForHub(source, &id, hubDataFormatLegacyFork))

		var envelope map[int]cbor.RawMessage
		require.NoError(t, cbor.Unmarshal(encoded, &envelope))
		assert.Contains(t, envelope, 0)
		require.Contains(t, envelope, 1)
		assert.NotContains(t, envelope, 7)

		var systemData map[int]cbor.RawMessage
		require.NoError(t, cbor.Unmarshal(envelope[1], &systemData))
		assert.Contains(t, systemData, 5)
		assert.NotContains(t, systemData, 6)
		assert.NotContains(t, systemData, 7)

		var systemStats map[int]cbor.RawMessage
		require.NoError(t, cbor.Unmarshal(systemData[0], &systemStats))
		assert.Contains(t, systemStats, 12)
		assert.Contains(t, systemStats, 13)

		var containers []cbor.RawMessage
		require.NoError(t, cbor.Unmarshal(systemData[2], &containers))
		require.Len(t, containers, 1)
		var containerStats map[int]cbor.RawMessage
		require.NoError(t, cbor.Unmarshal(containers[0], &containerStats))
		assert.NotContains(t, containerStats, 12)
		assert.NotContains(t, containerStats, 13)
		assert.NotContains(t, containerStats, 14)
		var state string
		require.NoError(t, cbor.Unmarshal(containerStats[11], &state))
		assert.Equal(t, "running", state)

		var decoded oldForkResponse
		require.NoError(t, cbor.Unmarshal(encoded, &decoded))
		require.NotNil(t, decoded.SystemData)
		assert.Equal(t, map[string]bool{"nginx": true}, decoded.SystemData.Processes)
		require.Len(t, decoded.SystemData.Containers, 1)
		assert.Equal(t, "running", decoded.SystemData.Containers[0].State)
		assert.Equal(t, "Up 1 hour", decoded.SystemData.Containers[0].Status)
		assert.Equal(t, 5.0, decoded.SystemData.Stats.DiskReadPs)
		assert.Equal(t, 6.0, decoded.SystemData.Stats.DiskWritePs)
	})

	t.Run("safe layout", func(t *testing.T) {
		encoded := mustCBOR(t, newAgentResponseForHub(source, &id, hubDataFormatUnknown))

		var envelope map[int]cbor.RawMessage
		require.NoError(t, cbor.Unmarshal(encoded, &envelope))
		require.Contains(t, envelope, 1)
		assert.NotContains(t, envelope, 7)

		var systemData map[int]cbor.RawMessage
		require.NoError(t, cbor.Unmarshal(envelope[1], &systemData))
		assert.NotContains(t, systemData, 5)
		assert.Contains(t, systemData, 6)
		assert.Contains(t, systemData, 7)
		assert.Contains(t, systemData, 8)

		var containers []cbor.RawMessage
		require.NoError(t, cbor.Unmarshal(systemData[2], &containers))
		require.Len(t, containers, 1)
		var containerStats map[int]cbor.RawMessage
		require.NoError(t, cbor.Unmarshal(containers[0], &containerStats))
		assert.NotContains(t, containerStats, 11)
		assert.Contains(t, containerStats, 14)

		var current common.AgentResponse
		require.NoError(t, cbor.Unmarshal(encoded, &current))
		require.NotNil(t, current.SystemData)
		require.Len(t, current.SystemData.Containers, 1)
		require.NotNil(t, current.SystemData.Containers[0])
		assert.False(t, current.SystemData.SystemdServicesUpdated)
		assert.False(t, current.SystemData.Containers[0].UpdateAvailable)
		assert.Equal(t, "running", current.SystemData.Containers[0].State)
		assert.Equal(t, map[string]bool{"nginx": true}, current.SystemData.Processes)

		var oldFork oldForkResponse
		require.NoError(t, cbor.Unmarshal(encoded, &oldFork))
		require.NotNil(t, oldFork.SystemData)
		require.Len(t, oldFork.SystemData.Containers, 1)
		assert.Empty(t, oldFork.SystemData.Containers[0].State)
		assert.Nil(t, oldFork.SystemData.Processes)

		var upstream upstreamResponse
		require.NoError(t, cbor.Unmarshal(encoded, &upstream))
		require.NotNil(t, upstream.SystemData)
		require.Len(t, upstream.SystemData.Containers, 1)
		assert.False(t, upstream.SystemData.Containers[0].UpdateAvailable)
		assert.Equal(t, "app", upstream.SystemData.Containers[0].Stack)
		require.NotNil(t, upstream.SystemData.Containers[0].DiskIO)
		assert.Equal(t, diskIO, *upstream.SystemData.Containers[0].DiskIO)
		assert.False(t, upstream.SystemData.SystemdServicesUpdated)
		require.Len(t, upstream.SystemData.Monitors, 1)
		assert.Equal(t, int64(5), upstream.SystemData.Monitors["m1"].AvgResponse)
		require.Len(t, upstream.SystemData.Proxmox, 1)
		assert.Equal(t, uint32(100), upstream.SystemData.Proxmox[0].VMID)
	})

	t.Run("non-CombinedData keeps existing encoding", func(t *testing.T) {
		status := shared.Status{
			AppliedVersion: 12,
			Collectors: []shared.CollectorStatus{{
				Name:    shared.CollectorDocker,
				State:   shared.StateApplied,
				Desired: shared.CollectorPolicy{Name: shared.CollectorDocker, Enabled: true},
			}},
		}
		for _, format := range []hubDataFormat{hubDataFormatModern, hubDataFormatLegacyFork, hubDataFormatUnknown} {
			response, ok := newAgentResponseForHub(status, &id, format).(common.AgentResponse)
			require.True(t, ok, "format %v", format)
			assert.Nil(t, response.SystemData)
			require.NotEmpty(t, response.Data)
			var decoded shared.Status
			require.NoError(t, cbor.Unmarshal(response.Data, &decoded))
			assert.Equal(t, status.AppliedVersion, decoded.AppliedVersion)
			assert.Equal(t, status.Collectors, decoded.Collectors)
		}
		response, ok := newAgentResponseForHub("hello", &id, hubDataFormatLegacyFork).(common.AgentResponse)
		require.True(t, ok)
		require.NotNil(t, response.String)
		assert.Equal(t, "hello", *response.String)
	})

	t.Run("cached source is not mutated", func(t *testing.T) {
		assert.True(t, source.SystemdServicesUpdated)
		require.Len(t, source.Containers, 2)
		assert.Nil(t, source.Containers[0])
		stats := source.Containers[1]
		require.NotNil(t, stats)
		assert.True(t, stats.UpdateAvailable)
		assert.Equal(t, "running", stats.State)
		assert.Equal(t, "app", stats.Stack)
		require.NotNil(t, stats.DiskIO)
		assert.Equal(t, diskIO, *stats.DiskIO)
		assert.Equal(t, map[string]bool{"nginx": true}, source.Processes)
	})
}

func TestDataRequestOptionsIgnoresUnknownKey(t *testing.T) {
	type oldForkDataRequestOptions struct {
		CacheTimeMs    uint16 `cbor:"0,keyasint"`
		IncludeDetails bool   `cbor:"1,keyasint"`
	}

	assert.Equal(t, uint8(1), common.CombinedDataVersionModern)

	encoded := mustCBOR(t, common.DataRequestOptions{
		CacheTimeMs:         60000,
		IncludeDetails:      true,
		CombinedDataVersion: common.CombinedDataVersionModern,
	})
	var raw map[int]cbor.RawMessage
	require.NoError(t, cbor.Unmarshal(encoded, &raw))
	versionRaw, ok := raw[2]
	require.True(t, ok, "marker key 2 must be present")
	var version uint8
	require.NoError(t, cbor.Unmarshal(versionRaw, &version))
	assert.Equal(t, common.CombinedDataVersionModern, version)

	var oldFork oldForkDataRequestOptions
	require.NoError(t, cbor.Unmarshal(encoded, &oldFork))
	assert.Equal(t, uint16(60000), oldFork.CacheTimeMs)
	assert.True(t, oldFork.IncludeDetails)

	zero := mustCBOR(t, common.DataRequestOptions{CacheTimeMs: 5})
	raw = nil
	require.NoError(t, cbor.Unmarshal(zero, &raw))
	assert.NotContains(t, raw, 2, "zero marker is omitted")
}

func TestHubFormatDebugLogOnFormatChange(t *testing.T) {
	newAgentWithCache := func(t *testing.T) *Agent {
		t.Helper()
		agent := createTestAgent(t)
		agent.cache.Set(&system.CombinedData{
			SystemdServicesUpdated: true,
			Containers:             []*container.Stats{{Name: "web", State: "running", UpdateAvailable: true}},
			Processes:              map[string]bool{"nginx": true},
		}, defaultDataCacheTimeMs)
		return agent
	}

	t.Run("initial format change logged once", func(t *testing.T) {
		logs := captureDebugLogs(t)
		agent := newAgentWithCache(t)
		client := newTestWSClient(t, agent)
		client.hubVerified = true
		recorder, server := newTestWSHub(t)
		conn := dialTestWSHub(t, server)

		for i := range 2 {
			id := uint32(i + 1)
			data := mustCBOR(t, common.DataRequestOptions{
				CacheTimeMs:         defaultDataCacheTimeMs,
				CombinedDataVersion: common.CombinedDataVersionModern,
			})
			request := &common.HubRequest[cbor.RawMessage]{Action: common.GetData, Data: data, Id: &id}
			require.NoError(t, client.handleHubRequest(request, &id, conn))
			assertModernLayout(t, waitWSMessage(t, recorder.messages))
		}

		records := logs.recordsFor("hub data format changed")
		require.Len(t, records, 1)
		attributes := recordAttributes(records[0])
		assert.Equal(t, "ws", attributes["connection"])
		assert.Equal(t, "unknown", attributes["old"])
		assert.Equal(t, "modern", attributes["new"])
	})

	t.Run("safe fallback logged once then change to modern logged", func(t *testing.T) {
		logs := captureDebugLogs(t)
		agent := newAgentWithCache(t)
		client := newTestWSClient(t, agent)
		client.hubVerified = true
		recorder, server := newTestWSHub(t)
		conn := dialTestWSHub(t, server)

		for i := range 2 {
			id := uint32(10 + i)
			data := mustCBOR(t, common.DataRequestOptions{CacheTimeMs: defaultDataCacheTimeMs})
			request := &common.HubRequest[cbor.RawMessage]{Action: common.GetData, Data: data, Id: &id}
			require.NoError(t, client.handleHubRequest(request, &id, conn))
			assertSafeLayout(t, waitWSMessage(t, recorder.messages))
		}
		safeRecords := logs.recordsFor("safe fallback")
		require.Len(t, safeRecords, 1)
		assert.Equal(t, "ws", recordAttributes(safeRecords[0])["connection"])
		assert.Empty(t, logs.recordsFor("hub data format changed"))

		id := uint32(12)
		data := mustCBOR(t, common.DataRequestOptions{
			CacheTimeMs:         defaultDataCacheTimeMs,
			CombinedDataVersion: common.CombinedDataVersionModern,
		})
		request := &common.HubRequest[cbor.RawMessage]{Action: common.GetData, Data: data, Id: &id}
		require.NoError(t, client.handleHubRequest(request, &id, conn))
		assertModernLayout(t, waitWSMessage(t, recorder.messages))

		changeRecords := logs.recordsFor("hub data format changed")
		require.Len(t, changeRecords, 1)
		attributes := recordAttributes(changeRecords[0])
		assert.Equal(t, "ws", attributes["connection"])
		assert.Equal(t, "unknown", attributes["old"])
		assert.Equal(t, "modern", attributes["new"])
	})
}

func TestWSFirstResponseUsesMarkerModernLayout(t *testing.T) {
	agent := createTestAgent(t)
	agent.cache.Set(&system.CombinedData{
		SystemdServicesUpdated: true,
		Containers:             []*container.Stats{{Name: "web", State: "running", UpdateAvailable: true}},
	}, defaultDataCacheTimeMs)
	client := newTestWSClient(t, agent)
	client.hubVerified = true
	recorder, server := newTestWSHub(t)
	conn := dialTestWSHub(t, server)

	id := uint32(5)
	data := mustCBOR(t, common.DataRequestOptions{
		CacheTimeMs:         defaultDataCacheTimeMs,
		CombinedDataVersion: common.CombinedDataVersionModern,
	})
	request := &common.HubRequest[cbor.RawMessage]{Action: common.GetData, Data: data, Id: &id}
	require.NoError(t, client.handleHubRequest(request, &id, conn))
	assertModernLayout(t, waitWSMessage(t, recorder.messages))
}

func TestWSFirstResponseAfterAction6PolicyUsesLegacyLayout(t *testing.T) {
	agent := createTestAgent(t)
	cached := &system.CombinedData{
		SystemdServicesUpdated: true,
		Containers:             []*container.Stats{{Name: "web", State: "running", UpdateAvailable: true}},
		Processes:              map[string]bool{"nginx": true},
	}
	agent.cache.Set(cached, defaultDataCacheTimeMs)
	client := newTestWSClient(t, agent)
	client.hubVerified = true
	recorder, server := newTestWSHub(t)
	conn := dialTestWSHub(t, server)

	// An old-fork hub sends the collector policy as action 6.
	policy := mustCBOR(t, shared.Policy{
		Version:    9,
		Collectors: []shared.CollectorPolicy{{Name: shared.CollectorDocker, Enabled: true, IntervalSeconds: 60}},
	})
	policyID := uint32(1)
	policyRequest := &common.HubRequest[cbor.RawMessage]{Action: common.GetZfsData, Data: policy, Id: &policyID}
	require.NoError(t, client.handleHubRequest(policyRequest, &policyID, conn))
	waitWSMessage(t, recorder.messages)
	// Applying the policy clears the agent cache; re-seed the fixture for GetData.
	agent.cache.Set(cached, defaultDataCacheTimeMs)

	// The subsequent GetData (no marker) must already use the legacy layout.
	id := uint32(2)
	data := mustCBOR(t, common.DataRequestOptions{CacheTimeMs: defaultDataCacheTimeMs})
	request := &common.HubRequest[cbor.RawMessage]{Action: common.GetData, Data: data, Id: &id}
	require.NoError(t, client.handleHubRequest(request, &id, conn))
	message := waitWSMessage(t, recorder.messages)

	var envelope map[int]cbor.RawMessage
	require.NoError(t, cbor.Unmarshal(message, &envelope))
	require.Contains(t, envelope, 1)
	assert.NotContains(t, envelope, 7)
	var systemData map[int]cbor.RawMessage
	require.NoError(t, cbor.Unmarshal(envelope[1], &systemData))
	assert.NotContains(t, systemData, 6)
	assert.NotContains(t, systemData, 7)
	require.Contains(t, systemData, 5)
	var processes map[string]bool
	require.NoError(t, cbor.Unmarshal(systemData[5], &processes))
	assert.Equal(t, map[string]bool{"nginx": true}, processes)
	var containers []cbor.RawMessage
	require.NoError(t, cbor.Unmarshal(systemData[2], &containers))
	require.Len(t, containers, 1)
	var containerStats map[int]cbor.RawMessage
	require.NoError(t, cbor.Unmarshal(containers[0], &containerStats))
	assert.NotContains(t, containerStats, 12)
	assert.NotContains(t, containerStats, 13)
	assert.NotContains(t, containerStats, 14)
	var state string
	require.NoError(t, cbor.Unmarshal(containerStats[11], &state))
	assert.Equal(t, "running", state)
}

func TestWSHubFormatOverride(t *testing.T) {
	t.Run("legacy-fork override sends legacy layout without hub signal", func(t *testing.T) {
		agent := createTestAgent(t)
		agent.cache.Set(&system.CombinedData{
			SystemdServicesUpdated: true,
			Containers:             []*container.Stats{{Name: "web", State: "running", UpdateAvailable: true}},
			Processes:              map[string]bool{"nginx": true},
		}, defaultDataCacheTimeMs)
		t.Setenv("BESZEL_AGENT_HUB_FORMAT", "legacy-fork")
		client := newTestWSClient(t, agent)
		assert.Equal(t, hubDataFormatLegacyFork, client.currentHubFormat())
		client.hubVerified = true
		recorder, server := newTestWSHub(t)
		conn := dialTestWSHub(t, server)

		id := uint32(1)
		data := mustCBOR(t, common.DataRequestOptions{CacheTimeMs: defaultDataCacheTimeMs})
		request := &common.HubRequest[cbor.RawMessage]{Action: common.GetData, Data: data, Id: &id}
		require.NoError(t, client.handleHubRequest(request, &id, conn))
		message := waitWSMessage(t, recorder.messages)

		var envelope map[int]cbor.RawMessage
		require.NoError(t, cbor.Unmarshal(message, &envelope))
		require.Contains(t, envelope, 1)
		assert.NotContains(t, envelope, 7)
		var systemData map[int]cbor.RawMessage
		require.NoError(t, cbor.Unmarshal(envelope[1], &systemData))
		assert.NotContains(t, systemData, 6)
		assert.NotContains(t, systemData, 7)
		var processes map[string]bool
		require.NoError(t, cbor.Unmarshal(systemData[5], &processes))
		assert.Equal(t, map[string]bool{"nginx": true}, processes)
		var containers []cbor.RawMessage
		require.NoError(t, cbor.Unmarshal(systemData[2], &containers))
		require.Len(t, containers, 1)
		var containerStats map[int]cbor.RawMessage
		require.NoError(t, cbor.Unmarshal(containers[0], &containerStats))
		var state string
		require.NoError(t, cbor.Unmarshal(containerStats[11], &state))
		assert.Equal(t, "running", state)

		// A modern hub marker still upgrades the connection format.
		id = 2
		data = mustCBOR(t, common.DataRequestOptions{
			CacheTimeMs:         defaultDataCacheTimeMs,
			CombinedDataVersion: common.CombinedDataVersionModern,
		})
		request = &common.HubRequest[cbor.RawMessage]{Action: common.GetData, Data: data, Id: &id}
		require.NoError(t, client.handleHubRequest(request, &id, conn))
		assertModernLayout(t, waitWSMessage(t, recorder.messages))
	})

	t.Run("modern override sends modern layout without marker", func(t *testing.T) {
		agent := createTestAgent(t)
		agent.cache.Set(&system.CombinedData{
			SystemdServicesUpdated: true,
			Containers:             []*container.Stats{{Name: "web", State: "running", UpdateAvailable: true}},
		}, defaultDataCacheTimeMs)
		t.Setenv("BESZEL_AGENT_HUB_FORMAT", "modern")
		client := newTestWSClient(t, agent)
		assert.Equal(t, hubDataFormatModern, client.currentHubFormat())
		client.hubVerified = true
		recorder, server := newTestWSHub(t)
		conn := dialTestWSHub(t, server)

		id := uint32(3)
		data := mustCBOR(t, common.DataRequestOptions{CacheTimeMs: defaultDataCacheTimeMs})
		request := &common.HubRequest[cbor.RawMessage]{Action: common.GetData, Data: data, Id: &id}
		require.NoError(t, client.handleHubRequest(request, &id, conn))
		assertModernLayout(t, waitWSMessage(t, recorder.messages))
	})
}

// oldForkResponse mirrors the pre-merge fork (bc7246b6) hub structs.
type oldForkContainerStats struct {
	Name        string                 `cbor:"0,keyasint"`
	NetworkSent float64                `cbor:"3,keyasint,omitzero"`
	NetworkRecv float64                `cbor:"4,keyasint,omitzero"`
	Bandwidth   [2]uint64              `cbor:"9,keyasint,omitzero"`
	Health      container.DockerHealth `cbor:"5,keyasint"`
	Status      string                 `cbor:"6,keyasint"`
	Id          string                 `cbor:"7,keyasint"`
	Image       string                 `cbor:"8,keyasint"`
	Ports       string                 `cbor:"10,keyasint"`
	State       string                 `cbor:"11,keyasint,omitzero"`
}

type oldForkCombinedData struct {
	Stats           system.Stats             `cbor:"0,keyasint"`
	Info            system.Info              `cbor:"1,keyasint"`
	Containers      []*oldForkContainerStats `cbor:"2,keyasint"`
	SystemdServices []*systemd.Service       `cbor:"3,keyasint,omitempty"`
	Details         *system.Details          `cbor:"4,keyasint,omitempty"`
	Processes       map[string]bool          `cbor:"5,keyasint,omitempty"`
}

type oldForkResponse struct {
	Id         *uint32              `cbor:"0,keyasint,omitempty"`
	SystemData *oldForkCombinedData `cbor:"1,keyasint,omitempty,omitzero"`
	Data       cbor.RawMessage      `cbor:"7,keyasint,omitempty,omitzero"`
}

// upstreamResponse mirrors the upstream v0.22.0 (53cedefe) hub structs.
type upstreamContainerStats struct {
	Name            string                 `cbor:"0,keyasint"`
	Health          container.DockerHealth `cbor:"5,keyasint"`
	Status          string                 `cbor:"6,keyasint"`
	Id              string                 `cbor:"7,keyasint"`
	Image           string                 `cbor:"8,keyasint"`
	Bandwidth       [2]uint64              `cbor:"9,keyasint,omitzero"`
	Ports           string                 `cbor:"10,keyasint"`
	UpdateAvailable bool                   `cbor:"11,keyasint,omitzero"`
	Stack           string                 `cbor:"12,keyasint,omitzero"`
	DiskIO          *[2]uint64             `cbor:"13,keyasint,omitempty"`
}

type upstreamCombinedData struct {
	Stats                  system.Stats              `cbor:"0,keyasint"`
	Info                   system.Info               `cbor:"1,keyasint"`
	Containers             []*upstreamContainerStats `cbor:"2,keyasint"`
	SystemdServices        []*systemd.Service        `cbor:"3,keyasint,omitempty"`
	Details                *system.Details           `cbor:"4,keyasint,omitempty"`
	SystemdServicesUpdated bool                      `cbor:"5,keyasint,omitempty"`
	Monitors               map[string]monitor.Result `cbor:"6,keyasint"`
	Proxmox                []*proxmox.Guest          `cbor:"7,keyasint,omitempty"`
}

type upstreamResponse struct {
	Id         *uint32               `cbor:"0,keyasint,omitempty"`
	SystemData *upstreamCombinedData `cbor:"1,keyasint,omitempty,omitzero"`
	Data       cbor.RawMessage       `cbor:"7,keyasint,omitempty,omitzero"`
}

func mustCBOR(t *testing.T, value any) []byte {
	t.Helper()
	data, err := cbor.Marshal(value)
	require.NoError(t, err)
	return data
}

func assertSafeLayout(t *testing.T, message []byte) {
	t.Helper()
	var envelope map[int]cbor.RawMessage
	require.NoError(t, cbor.Unmarshal(message, &envelope))
	require.Contains(t, envelope, 1)
	var systemData map[int]cbor.RawMessage
	require.NoError(t, cbor.Unmarshal(envelope[1], &systemData))
	assert.NotContains(t, systemData, 5)
	assert.Contains(t, systemData, 8, "fork-only Processes key 8 remains in safe layout")
	var containers []cbor.RawMessage
	require.NoError(t, cbor.Unmarshal(systemData[2], &containers))
	require.Len(t, containers, 1)
	var containerStats map[int]cbor.RawMessage
	require.NoError(t, cbor.Unmarshal(containers[0], &containerStats))
	assert.NotContains(t, containerStats, 11)
	assert.Contains(t, containerStats, 14, "fork-only container State key 14 remains")

	var decoded system.CombinedData
	require.NoError(t, cbor.Unmarshal(envelope[1], &decoded))
	assert.False(t, decoded.SystemdServicesUpdated)
	require.Len(t, decoded.Containers, 1)
	require.NotNil(t, decoded.Containers[0])
	assert.False(t, decoded.Containers[0].UpdateAvailable, "container UpdateAvailable is cleared")
	assert.Equal(t, "running", decoded.Containers[0].State)
}

func assertModernLayout(t *testing.T, message []byte) {
	t.Helper()
	var response common.AgentResponse
	require.NoError(t, cbor.Unmarshal(message, &response))
	require.NotNil(t, response.SystemData)
	assert.True(t, response.SystemData.SystemdServicesUpdated)
	require.Len(t, response.SystemData.Containers, 1)
	require.NotNil(t, response.SystemData.Containers[0])
	assert.True(t, response.SystemData.Containers[0].UpdateAvailable)
}

func newTestWSClient(t *testing.T, agent *Agent) *WebSocketClient {
	t.Helper()
	t.Setenv("BESZEL_AGENT_HUB_URL", "http://localhost:8080")
	t.Setenv("BESZEL_AGENT_TOKEN", "test-token")
	client, err := newWebSocketClient(agent)
	require.NoError(t, err)
	return client
}

type wsMessageRecorder struct {
	gws.BuiltinEventHandler
	messages chan []byte
}

func (r *wsMessageRecorder) OnMessage(_ *gws.Conn, message *gws.Message) {
	defer message.Close()
	r.messages <- bytes.Clone(message.Bytes())
}

func newTestWSHub(t *testing.T) (*wsMessageRecorder, *httptest.Server) {
	t.Helper()
	recorder := &wsMessageRecorder{messages: make(chan []byte, 16)}
	upgrader := gws.NewUpgrader(recorder, nil)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if conn, err := upgrader.Upgrade(w, r); err == nil {
			conn.ReadLoop()
		}
	}))
	t.Cleanup(server.Close)
	return recorder, server
}

func dialTestWSHub(t *testing.T, server *httptest.Server) *gws.Conn {
	t.Helper()
	conn, _, err := gws.NewClient(&gws.BuiltinEventHandler{}, &gws.ClientOption{
		Addr: "ws" + strings.TrimPrefix(server.URL, "http"),
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.NetConn().Close() })
	return conn
}

func waitWSMessage(t *testing.T, messages <-chan []byte) []byte {
	t.Helper()
	select {
	case message := <-messages:
		return message
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for agent response")
		return nil
	}
}

type debugLogCapture struct {
	mu      sync.Mutex
	records []slog.Record
}

func (c *debugLogCapture) Enabled(_ context.Context, level slog.Level) bool {
	return level >= slog.LevelDebug
}

func (c *debugLogCapture) Handle(_ context.Context, record slog.Record) error {
	c.mu.Lock()
	c.records = append(c.records, record.Clone())
	c.mu.Unlock()
	return nil
}

func (c *debugLogCapture) WithAttrs([]slog.Attr) slog.Handler { return c }
func (c *debugLogCapture) WithGroup(string) slog.Handler      { return c }

func (c *debugLogCapture) recordsFor(message string) []slog.Record {
	c.mu.Lock()
	defer c.mu.Unlock()
	var matched []slog.Record
	for _, record := range c.records {
		if record.Message == message {
			matched = append(matched, record)
		}
	}
	return matched
}

func captureDebugLogs(t *testing.T) *debugLogCapture {
	t.Helper()
	capture := &debugLogCapture{}
	previous := slog.Default()
	slog.SetDefault(slog.New(capture))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return capture
}

func recordAttributes(record slog.Record) map[string]string {
	attributes := make(map[string]string, record.NumAttrs())
	record.Attrs(func(attr slog.Attr) bool {
		attributes[attr.Key] = attr.Value.String()
		return true
	})
	return attributes
}

func TestGetZfsDataHandlerLegacySyncAgentConfig(t *testing.T) {
	policy := shared.Policy{
		Version:            7,
		Collectors:         []shared.CollectorPolicy{{Name: shared.CollectorDocker, Enabled: false, IntervalSeconds: 60}},
		ProcessPatterns:    []string{"nginx"},
		ProcessPatternsSet: true,
	}
	policyData := mustCBOR(t, policy)

	disabledPolicyState := func(t *testing.T) *collectorPolicyState {
		t.Helper()
		state := newCollectorPolicyState(t.TempDir())
		base := shared.BuiltInDefault()
		base.Version = 1
		for i := range base.Collectors {
			if base.Collectors[i].Name == shared.CollectorStoragePools {
				base.Collectors[i].Enabled = false
			}
		}
		state.Apply(base)
		return state
	}
	enabledPolicyState := func(t *testing.T) *collectorPolicyState {
		t.Helper()
		return newCollectorPolicyState(t.TempDir())
	}
	handle := func(agent *Agent, payload []byte) (any, error) {
		var response any
		responseSet := false
		hctx := &HandlerContext{
			Agent:     agent,
			Request:   &common.HubRequest[cbor.RawMessage]{Action: common.GetZfsData, Data: payload},
			RequestID: new(uint32),
			SendResponse: func(data any, _ *uint32) error {
				response = data
				responseSet = true
				return nil
			},
		}
		err := (&GetZfsDataHandler{}).Handle(hctx)
		if !responseSet {
			response = nil
		}
		return response, err
	}

	t.Run("policy applies with storage pools disabled", func(t *testing.T) {
		agent := &Agent{collectorPolicy: disabledPolicyState(t), processMonitor: newProcessMonitor()}
		response, err := handle(agent, policyData)
		require.NoError(t, err)
		status, ok := response.(shared.Status)
		require.True(t, ok, "expected config status response, got %T", response)
		assert.Equal(t, uint64(7), status.AppliedVersion)
		assert.Equal(t, uint64(7), agent.collectorPolicy.Policy().Version)
		assert.Equal(t, []string{"nginx"}, agent.processMonitor.raw)
	})

	t.Run("policy applies with nil storage pool manager", func(t *testing.T) {
		agent := &Agent{collectorPolicy: enabledPolicyState(t), processMonitor: newProcessMonitor()}
		response, err := handle(agent, policyData)
		require.NoError(t, err)
		status, ok := response.(shared.Status)
		require.True(t, ok, "expected config status response, got %T", response)
		assert.Equal(t, uint64(7), status.AppliedVersion)
	})

	t.Run("version zero policy applies", func(t *testing.T) {
		agent := &Agent{collectorPolicy: disabledPolicyState(t), processMonitor: newProcessMonitor()}
		response, err := handle(agent, mustCBOR(t, shared.Policy{Version: 0}))
		require.NoError(t, err)
		_, ok := response.(shared.Status)
		require.True(t, ok, "expected config status response, got %T", response)
	})

	zfsForms := map[string][]byte{
		"nil":         nil,
		"null":        {0xf6},
		"empty map":   {0xa0},
		"force false": {0xa1, 0x00, 0xf4},
		"force true":  {0xa1, 0x00, 0xf5},
	}
	t.Run("valid zfs forms keep zfs behavior", func(t *testing.T) {
		for name, payload := range zfsForms {
			t.Run(name, func(t *testing.T) {
				disabled := &Agent{collectorPolicy: disabledPolicyState(t), processMonitor: newProcessMonitor()}
				_, err := handle(disabled, payload)
				require.ErrorContains(t, err, "storage pool collector is disabled")

				noManager := &Agent{collectorPolicy: enabledPolicyState(t), processMonitor: newProcessMonitor()}
				response, err := handle(noManager, payload)
				require.NoError(t, err)
				assert.Nil(t, response, "zfs handler with nil manager sends nil data")
			})
		}
	})

	malformed := map[string][]byte{
		"non-map scalar": {0x01},
		"key 0 negative": {0xa1, 0x00, 0x20},
		"key 0 string":   {0xa1, 0x00, 0x61, 0x78},
		"key 0 array":    {0xa1, 0x00, 0x80},
		"decode failure": {0xff},
	}
	t.Run("malformed payloads keep zfs behavior", func(t *testing.T) {
		for name, payload := range malformed {
			t.Run(name, func(t *testing.T) {
				disabled := &Agent{collectorPolicy: disabledPolicyState(t), processMonitor: newProcessMonitor()}
				_, err := handle(disabled, payload)
				require.ErrorContains(t, err, "storage pool collector is disabled")

				noManager := &Agent{collectorPolicy: enabledPolicyState(t), processMonitor: newProcessMonitor()}
				response, err := handle(noManager, payload)
				require.NoError(t, err)
				assert.Nil(t, response)

				withManager := &Agent{
					collectorPolicy:    enabledPolicyState(t),
					processMonitor:     newProcessMonitor(),
					storagePoolManager: &StoragePoolManager{},
				}
				_, err = handle(withManager, payload)
				require.Error(t, err, "malformed zfs payload must fail decode")
			})
		}
	})
}
