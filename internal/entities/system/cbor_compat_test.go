//go:build testing

package system

import (
	"encoding/json"
	"testing"

	"github.com/fxamacker/cbor/v2"
	"github.com/henrygd/beszel/internal/entities/container"
	"github.com/henrygd/beszel/internal/entities/monitor"
	"github.com/henrygd/beszel/internal/entities/proxmox"
	"github.com/henrygd/beszel/internal/entities/systemd"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// legacyForkCombinedPayload builds the pre-merge fork wire map: Processes at
// key 5 (map) and container State at key 11 (text string).
func legacyForkCombinedPayload() map[int]any {
	return map[int]any{
		0: map[int]any{0: 42.5},
		1: map[int]any{10: "0.18.7"},
		2: []any{
			map[int]any{0: "web", 6: "Up 2 hours", 11: "running"},
		},
		5: map[string]bool{"nginx": true},
	}
}

// TestCombinedDataCBORLegacyKey5Processes decodes the pre-merge fork layout and
// pins null, invalid-type and JSON behavior.
func TestCombinedDataCBORLegacyKey5Processes(t *testing.T) {
	t.Run("legacy key 5 map and nested container key 11 string", func(t *testing.T) {
		payload, err := cbor.Marshal(legacyForkCombinedPayload())
		require.NoError(t, err)

		var data CombinedData
		require.NoError(t, cbor.Unmarshal(payload, &data))
		assert.Equal(t, 42.5, data.Stats.Cpu)
		assert.Equal(t, "0.18.7", data.Info.AgentVersion)
		assert.False(t, data.SystemdServicesUpdated)
		assert.Equal(t, map[string]bool{"nginx": true}, data.Processes)
		require.Len(t, data.Containers, 1)
		assert.Equal(t, "web", data.Containers[0].Name)
		assert.Equal(t, "Up 2 hours", data.Containers[0].Status)
		assert.Equal(t, "running", data.Containers[0].State)
	})

	t.Run("key 5 bool sets SystemdServicesUpdated", func(t *testing.T) {
		payload, err := cbor.Marshal(map[int]any{5: true})
		require.NoError(t, err)
		var data CombinedData
		require.NoError(t, cbor.Unmarshal(payload, &data))
		assert.True(t, data.SystemdServicesUpdated)
		assert.Nil(t, data.Processes)
	})

	t.Run("key 5 empty map keeps non-nil empty Processes", func(t *testing.T) {
		payload, err := cbor.Marshal(map[int]any{5: map[string]bool{}})
		require.NoError(t, err)
		var data CombinedData
		require.NoError(t, cbor.Unmarshal(payload, &data))
		assert.NotNil(t, data.Processes)
		assert.Empty(t, data.Processes)
		assert.False(t, data.SystemdServicesUpdated)
	})

	t.Run("top-level null decodes to zero values", func(t *testing.T) {
		data := CombinedData{
			Processes:              map[string]bool{"stale": true},
			SystemdServicesUpdated: true,
			Containers:             []*container.Stats{{Name: "stale"}},
		}
		require.NoError(t, cbor.Unmarshal([]byte{0xf6}, &data))
		assert.Equal(t, CombinedData{}, data)
	})

	t.Run("invalid key 5 types return error", func(t *testing.T) {
		for _, value := range []any{"running", uint64(3), []any{true}, []byte("x")} {
			payload, err := cbor.Marshal(map[int]any{5: value})
			require.NoError(t, err)
			var data CombinedData
			assert.Error(t, cbor.Unmarshal(payload, &data), "key 5 value %#v", value)
		}
	})

	t.Run("invalid key 8 types return error", func(t *testing.T) {
		for _, value := range []any{"running", uint64(3), []any{true}} {
			payload, err := cbor.Marshal(map[int]any{8: value})
			require.NoError(t, err)
			var data CombinedData
			assert.Error(t, cbor.Unmarshal(payload, &data), "key 8 value %#v", value)
		}
	})

	t.Run("JSON round trip unchanged", func(t *testing.T) {
		original := CombinedData{
			Stats:                  Stats{Cpu: 12.5},
			Info:                   Info{Uptime: 42},
			Containers:             []*container.Stats{{Name: "web", State: "running", UpdateAvailable: true}},
			Processes:              map[string]bool{"nginx": true},
			SystemdServicesUpdated: true,
		}
		encoded, err := json.Marshal(original)
		require.NoError(t, err)

		var raw map[string]any
		require.NoError(t, json.Unmarshal(encoded, &raw))
		assert.Equal(t, map[string]any{"nginx": true}, raw["processes"])
		assert.Equal(t, true, raw["systemdUpdated"])
		containers, ok := raw["container"].([]any)
		require.True(t, ok)
		stats, ok := containers[0].(map[string]any)
		require.True(t, ok)
		assert.Equal(t, "running", stats["st"])
		assert.Equal(t, true, stats["u"])

		var decoded CombinedData
		require.NoError(t, json.Unmarshal(encoded, &decoded))
		assert.Equal(t, original.Processes, decoded.Processes)
		assert.Equal(t, original.SystemdServicesUpdated, decoded.SystemdServicesUpdated)
		require.Len(t, decoded.Containers, 1)
		assert.Equal(t, "running", decoded.Containers[0].State)
		assert.True(t, decoded.Containers[0].UpdateAvailable)
	})
}

// upstreamContainerStats mirrors the upstream v0.22.0 container wire schema.
type upstreamContainerStats struct {
	Name            string                 `cbor:"0,keyasint"`
	Cpu             float64                `cbor:"1,keyasint"`
	Mem             float64                `cbor:"2,keyasint"`
	NetworkSent     float64                `cbor:"3,keyasint,omitzero"`
	NetworkRecv     float64                `cbor:"4,keyasint,omitzero"`
	Bandwidth       [2]uint64              `cbor:"9,keyasint,omitzero"`
	DiskIO          *[2]uint64             `cbor:"13,keyasint,omitempty"`
	Health          container.DockerHealth `cbor:"5,keyasint"`
	Status          string                 `cbor:"6,keyasint"`
	Id              string                 `cbor:"7,keyasint"`
	Image           string                 `cbor:"8,keyasint"`
	Ports           string                 `cbor:"10,keyasint"`
	UpdateAvailable bool                   `cbor:"11,keyasint,omitzero"`
	Stack           string                 `cbor:"12,keyasint,omitzero"`
}

// upstreamCombinedData mirrors the upstream v0.22.0 CombinedData wire schema
// (no Processes at key 8, no container State at key 14).
type upstreamCombinedData struct {
	Containers             []*upstreamContainerStats `cbor:"2,keyasint"`
	SystemdServicesUpdated bool                      `cbor:"5,keyasint,omitempty"`
	Monitors               map[string]monitor.Result `cbor:"6,keyasint"`
	Proxmox                []*proxmox.Guest          `cbor:"7,keyasint,omitempty"`
}

// legacyForkContainerStats mirrors the pre-merge fork container wire schema.
type legacyForkContainerStats struct {
	Name        string                 `cbor:"0,keyasint"`
	NetworkSent float64                `cbor:"3,keyasint,omitzero"`
	NetworkRecv float64                `cbor:"4,keyasint,omitzero"`
	Bandwidth   [2]uint64              `cbor:"9,keyasint,omitzero"`
	Health      container.DockerHealth `cbor:"5,keyasint"`
	Status      string                 `cbor:"6,keyasint"`
	State       string                 `cbor:"11,keyasint,omitzero"`
	Id          string                 `cbor:"7,keyasint"`
	Image       string                 `cbor:"8,keyasint"`
	Ports       string                 `cbor:"10,keyasint"`
}

// legacyForkCombinedData mirrors the pre-merge fork CombinedData wire schema.
type legacyForkCombinedData struct {
	Stats           Stats                       `cbor:"0,keyasint"`
	Info            Info                        `cbor:"1,keyasint"`
	Containers      []*legacyForkContainerStats `cbor:"2,keyasint"`
	SystemdServices []*systemd.Service          `cbor:"3,keyasint,omitempty"`
	Details         *Details                    `cbor:"4,keyasint,omitempty"`
	Processes       map[string]bool             `cbor:"5,keyasint,omitempty"`
}

func safeCombinedDataPayload(t *testing.T) []byte {
	t.Helper()
	payload, err := cbor.Marshal(CombinedData{
		Stats:                  Stats{Cpu: 10},
		Info:                   Info{AgentVersion: "0.22.0"},
		Containers:             []*container.Stats{{Name: "web", State: "running"}},
		Monitors:               map[string]monitor.Result{"m": {AvgResponse: 12}},
		Proxmox:                []*proxmox.Guest{{VMID: 101, Name: "vm", Type: "qemu", Status: "running"}},
		Processes:              map[string]bool{"nginx": true},
		SystemdServicesUpdated: false,
	})
	require.NoError(t, err)
	return payload
}

// TestCombinedDataCBORModernKey5AndKey8Precedence pins key 8 precedence and the
// safe payload shape (neither key 5 nor container key 11, both schema decoders).
func TestCombinedDataCBORModernKey5AndKey8Precedence(t *testing.T) {
	t.Run("non-nil key 8 map wins over key 5 map", func(t *testing.T) {
		payload, err := cbor.Marshal(map[int]any{
			5: map[string]bool{"legacy": true},
			8: map[string]bool{"modern": true},
		})
		require.NoError(t, err)
		var data CombinedData
		require.NoError(t, cbor.Unmarshal(payload, &data))
		assert.Equal(t, map[string]bool{"modern": true}, data.Processes)
		assert.False(t, data.SystemdServicesUpdated)
	})

	t.Run("explicit empty key 8 map wins over key 5 map", func(t *testing.T) {
		payload, err := cbor.Marshal(map[int]any{
			5: map[string]bool{"legacy": true},
			8: map[string]bool{},
		})
		require.NoError(t, err)
		var data CombinedData
		require.NoError(t, cbor.Unmarshal(payload, &data))
		assert.NotNil(t, data.Processes)
		assert.Empty(t, data.Processes)
	})

	t.Run("key 5 bool and key 8 map both apply", func(t *testing.T) {
		payload, err := cbor.Marshal(map[int]any{
			5: true,
			8: map[string]bool{"modern": true},
		})
		require.NoError(t, err)
		var data CombinedData
		require.NoError(t, cbor.Unmarshal(payload, &data))
		assert.True(t, data.SystemdServicesUpdated)
		assert.Equal(t, map[string]bool{"modern": true}, data.Processes)
	})

	t.Run("key 5 map fills when key 8 absent", func(t *testing.T) {
		payload, err := cbor.Marshal(map[int]any{5: map[string]bool{"legacy": true}})
		require.NoError(t, err)
		var data CombinedData
		require.NoError(t, cbor.Unmarshal(payload, &data))
		assert.Equal(t, map[string]bool{"legacy": true}, data.Processes)
	})

	t.Run("safe payload omits colliding keys", func(t *testing.T) {
		payload := safeCombinedDataPayload(t)
		var top map[int]cbor.RawMessage
		require.NoError(t, cbor.Unmarshal(payload, &top))
		assert.NotContains(t, top, 5, "safe payload must omit key 5")
		assert.Contains(t, top, 8, "fork-only Processes key 8 remains")
		assert.Contains(t, top, 6, "upstream Monitors key 6 remains")
		assert.Contains(t, top, 7, "upstream Proxmox key 7 remains")

		var containers []cbor.RawMessage
		require.NoError(t, cbor.Unmarshal(top[2], &containers))
		require.Len(t, containers, 1)
		var containerRaw map[int]cbor.RawMessage
		require.NoError(t, cbor.Unmarshal(containers[0], &containerRaw))
		assert.NotContains(t, containerRaw, 11, "safe payload must omit container key 11")
		assert.Contains(t, containerRaw, 14, "fork-only container State key 14 remains")

		var data CombinedData
		require.NoError(t, cbor.Unmarshal(payload, &data))
		assert.False(t, data.SystemdServicesUpdated)
		assert.Equal(t, map[string]bool{"nginx": true}, data.Processes)
		require.Len(t, data.Containers, 1)
		assert.Equal(t, "running", data.Containers[0].State)
		assert.False(t, data.Containers[0].UpdateAvailable)
		assert.Equal(t, int64(12), data.Monitors["m"].AvgResponse)
		require.Len(t, data.Proxmox, 1)
	})

	t.Run("old fork struct decodes safe payload", func(t *testing.T) {
		payload := safeCombinedDataPayload(t)
		var decoded legacyForkCombinedData
		require.NoError(t, cbor.Unmarshal(payload, &decoded))
		require.Len(t, decoded.Containers, 1)
		assert.Equal(t, "web", decoded.Containers[0].Name)
		assert.Empty(t, decoded.Containers[0].State)
		assert.Nil(t, decoded.Processes)
	})

	t.Run("upstream struct decodes safe payload and reads monitors and proxmox", func(t *testing.T) {
		payload := safeCombinedDataPayload(t)
		var decoded upstreamCombinedData
		require.NoError(t, cbor.Unmarshal(payload, &decoded))
		require.Len(t, decoded.Containers, 1)
		assert.Equal(t, "web", decoded.Containers[0].Name)
		assert.False(t, decoded.Containers[0].UpdateAvailable)
		assert.False(t, decoded.SystemdServicesUpdated)
		assert.Equal(t, int64(12), decoded.Monitors["m"].AvgResponse)
		require.Len(t, decoded.Proxmox, 1)
		assert.Equal(t, uint32(101), decoded.Proxmox[0].VMID)
	})

	t.Run("legacy payload also decodes with old fork struct", func(t *testing.T) {
		payload, err := cbor.Marshal(legacyForkCombinedPayload())
		require.NoError(t, err)
		var decoded legacyForkCombinedData
		require.NoError(t, cbor.Unmarshal(payload, &decoded))
		assert.Equal(t, 42.5, decoded.Stats.Cpu)
		require.Len(t, decoded.Containers, 1)
		assert.Equal(t, "running", decoded.Containers[0].State)
		assert.Equal(t, map[string]bool{"nginx": true}, decoded.Processes)
	})
}
