//go:build testing

package container

import (
	"testing"

	"github.com/fxamacker/cbor/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestStatsCBORLegacyKey11State decodes the pre-merge fork layout where key 11
// carries the container State as a text string instead of UpdateAvailable bool.
func TestStatsCBORLegacyKey11State(t *testing.T) {
	payload, err := cbor.Marshal(map[int]any{
		0:  "web",
		6:  "Up 2 hours",
		11: "running",
	})
	require.NoError(t, err)

	var stats Stats
	require.NoError(t, cbor.Unmarshal(payload, &stats))
	assert.Equal(t, "web", stats.Name)
	assert.Equal(t, "Up 2 hours", stats.Status)
	assert.Equal(t, "running", stats.State)
	assert.False(t, stats.UpdateAvailable)
}

// TestStatsCBORPrecedenceAndNull pins the tolerant key 11 decoding rules for
// mixed or malformed payloads.
func TestStatsCBORPrecedenceAndNull(t *testing.T) {
	t.Run("non-empty key 14 state wins over key 11 string", func(t *testing.T) {
		payload, err := cbor.Marshal(map[int]any{11: "running", 14: "exited"})
		require.NoError(t, err)
		var stats Stats
		require.NoError(t, cbor.Unmarshal(payload, &stats))
		assert.Equal(t, "exited", stats.State)
		assert.False(t, stats.UpdateAvailable)
	})

	t.Run("empty key 14 falls back to key 11 string", func(t *testing.T) {
		payload, err := cbor.Marshal(map[int]any{11: "running", 14: ""})
		require.NoError(t, err)
		var stats Stats
		require.NoError(t, cbor.Unmarshal(payload, &stats))
		assert.Equal(t, "running", stats.State)
	})

	t.Run("key 11 bool sets UpdateAvailable", func(t *testing.T) {
		payload, err := cbor.Marshal(map[int]any{11: true, 14: "running"})
		require.NoError(t, err)
		var stats Stats
		require.NoError(t, cbor.Unmarshal(payload, &stats))
		assert.True(t, stats.UpdateAvailable)
		assert.Equal(t, "running", stats.State)
	})

	t.Run("null decodes to zero values", func(t *testing.T) {
		stats := Stats{Name: "stale", State: "running", UpdateAvailable: true}
		require.NoError(t, cbor.Unmarshal([]byte{0xf6}, &stats))
		assert.Equal(t, Stats{}, stats)
	})

	t.Run("invalid key 11 types return error", func(t *testing.T) {
		for _, value := range []any{uint64(3), 1.5, []string{"running"}, map[string]bool{"running": true}, []byte("running")} {
			payload, err := cbor.Marshal(map[int]any{11: value})
			require.NoError(t, err)
			var stats Stats
			assert.Error(t, cbor.Unmarshal(payload, &stats), "key 11 value %#v", value)
		}
	})
}

// TestStatsCBORModernKey11UpdateAvailable guards the current layout: key 11 is
// the UpdateAvailable bool and key 14 is State.
func TestStatsCBORModernKey11UpdateAvailable(t *testing.T) {
	payload, err := cbor.Marshal(map[int]any{0: "web", 11: true, 14: "running"})
	require.NoError(t, err)
	var stats Stats
	require.NoError(t, cbor.Unmarshal(payload, &stats))
	assert.True(t, stats.UpdateAvailable)
	assert.Equal(t, "running", stats.State)
	assert.Equal(t, "web", stats.Name)

	stack := "app"
	diskIO := [2]uint64{100, 200}
	encoded, err := cbor.Marshal(Stats{
		Name:            "web",
		State:           "exited",
		UpdateAvailable: true,
		Stack:           stack,
		DiskIO:          &diskIO,
	})
	require.NoError(t, err)
	var decoded Stats
	require.NoError(t, cbor.Unmarshal(encoded, &decoded))
	assert.Equal(t, "exited", decoded.State)
	assert.True(t, decoded.UpdateAvailable)
	assert.Equal(t, stack, decoded.Stack)
	require.NotNil(t, decoded.DiskIO)
	assert.Equal(t, diskIO, *decoded.DiskIO)
}
