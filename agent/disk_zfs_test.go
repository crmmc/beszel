//go:build testing

package agent

import (
	"testing"
	"time"

	"github.com/henrygd/beszel/agent/zfs"
	shared "github.com/henrygd/beszel/internal/entities/agentconfig"
	"github.com/henrygd/beszel/internal/entities/system"
	"github.com/shirou/gopsutil/v4/disk"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestUpdateDiskUsageZfsMountpoint verifies that a filesystem whose mountpoint
// is a ZFS dataset reports `zfs list` usage (which includes child datasets)
// instead of the dataset-scoped statfs values (#1541).
func TestUpdateDiskUsageZfsMountpoint(t *testing.T) {
	zm := &StoragePoolManager{detailInterval: time.Hour, backends: []*poolBackend{{name: "zfs"}}}
	zm.backends[0].datasetsFn = func() ([]zfs.Dataset, error) {
		return []zfs.Dataset{
			{Name: "tank", Used: 12000000000000, Avail: 11999000000000, Mountpoint: "/tank"},
		}, nil
	}
	agent := &Agent{
		fsStats: map[string]*system.FsStats{
			"tank": {Root: false, Mountpoint: "/tank"},
		},
		storagePoolManager: zm,
	}

	var stats system.Stats
	agent.updateDiskUsage(&stats)

	fs := agent.fsStats["tank"]
	require.NotNil(t, fs)
	assert.Equal(t, 22350.81, fs.DiskTotal) // (used + avail) in GiB
	assert.Equal(t, 11175.87, fs.DiskUsed)
	// Non-root filesystems do not populate system-level stats.
	assert.Equal(t, float64(0), stats.DiskTotal)
}

// TestUpdateDiskUsageZfsRootPopulatesSystemStats verifies the root disk values
// are derived from ZFS usage when the root mountpoint is a ZFS dataset.
func TestUpdateDiskUsageZfsRootPopulatesSystemStats(t *testing.T) {
	zm := &StoragePoolManager{detailInterval: time.Hour, backends: []*poolBackend{{name: "zfs"}}}
	zm.backends[0].datasetsFn = func() ([]zfs.Dataset, error) {
		return []zfs.Dataset{
			{Name: "rpool/ROOT/pve-1", Used: 900000000000, Avail: 300000000000, Mountpoint: "/"},
		}, nil
	}
	agent := &Agent{
		fsStats: map[string]*system.FsStats{
			"rpool/ROOT/pve-1": {Root: true, Mountpoint: "/"},
		},
		storagePoolManager: zm,
	}

	var stats system.Stats
	agent.updateDiskUsage(&stats)

	assert.Equal(t, 1117.59, agent.fsStats["rpool/ROOT/pve-1"].DiskTotal)
	assert.Equal(t, 838.19, agent.fsStats["rpool/ROOT/pve-1"].DiskUsed)
	assert.Equal(t, 75.0, stats.DiskPct)
	assert.Equal(t, 1117.59, stats.DiskTotal)
	assert.Equal(t, 838.19, stats.DiskUsed)
	assert.Zero(t, stats.InodesTotal, "ZFS has no fixed inode total")
}

// TestUpdateDiskUsageWithoutZfsManager falls back to statfs when no manager is
// present (e.g. tests constructing bare Agent values).
func TestUpdateDiskUsageWithoutZfsManager(t *testing.T) {
	agent := &Agent{
		fsStats: map[string]*system.FsStats{
			"root": {Root: true, Mountpoint: "/"},
		},
	}

	var stats system.Stats
	agent.updateDiskUsage(&stats)

	assert.True(t, agent.fsStats["root"].DiskTotal > 0, "root usage should come from statfs")
	assert.True(t, stats.DiskTotal > 0)
}

// TestInitializeDiskIoStatsSkipsZfsMountpoints verifies ZFS filesystems are
// excluded from diskstats I/O tracking instead of warning about a missing device.
func TestInitializeDiskIoStatsSkipsZfsMountpoints(t *testing.T) {
	zm := &StoragePoolManager{detailInterval: time.Hour, backends: []*poolBackend{{name: "zfs"}}}
	zm.backends[0].datasetsFn = func() ([]zfs.Dataset, error) {
		return []zfs.Dataset{{Name: "tank", Mountpoint: "/tank"}}, nil
	}
	agent := &Agent{
		fsStats: map[string]*system.FsStats{
			"tank": {Root: false, Mountpoint: "/tank"},
			"sda1": {Root: false, Mountpoint: "/mnt/data"},
		},
		storagePoolManager: zm,
		diskPrev:           make(map[uint16]map[string]prevDisk),
	}

	agent.initializeDiskIoStats(map[string]disk.IOCountersStat{
		"sda1": {Name: "sda1", ReadBytes: 100, WriteBytes: 100},
	})

	assert.Equal(t, []string{"sda1"}, agent.fsNames)
	assert.Equal(t, uint64(100), agent.fsStats["sda1"].TotalRead)
	// ZFS entry is present but untouched by diskstats initialization.
	assert.Equal(t, uint64(0), agent.fsStats["tank"].TotalRead)
}

func storagePoolsPolicyState(t *testing.T, enabled bool) *collectorPolicyState {
	t.Helper()
	state := newCollectorPolicyState(t.TempDir())
	policy := shared.BuiltInDefault()
	for i := range policy.Collectors {
		if policy.Collectors[i].Name == shared.CollectorStoragePools {
			policy.Collectors[i].Enabled = enabled
		}
	}
	state.Apply(policy)
	return state
}

func TestUpdateDiskUsageSkipsZfsWhenStoragePoolsDisabled(t *testing.T) {
	datasetsCalls := 0
	zm := &StoragePoolManager{detailInterval: time.Hour, backends: []*poolBackend{{name: "zfs"}}}
	zm.backends[0].datasetsFn = func() ([]zfs.Dataset, error) {
		datasetsCalls++
		return []zfs.Dataset{{Name: "tank", Used: 1, Avail: 1, Mountpoint: "/tank"}}, nil
	}
	agent := &Agent{
		fsStats: map[string]*system.FsStats{
			"/":    {Root: true, Mountpoint: "/"},
			"/tmp": {Root: false, Mountpoint: t.TempDir()},
		},
		storagePoolManager: zm,
		collectorPolicy:    storagePoolsPolicyState(t, false),
	}

	for cycle := range 3 {
		agent.lastDiskUsageUpdate = time.Time{}
		var stats system.Stats
		agent.updateDiskUsage(&stats)
		assert.Zero(t, datasetsCalls, "cycle %d must not call zfs list", cycle+1)
		assert.True(t, agent.fsStats["/"].DiskTotal > 0, "root usage must still refresh via statfs")
		assert.True(t, stats.DiskTotal > 0)
	}
	assert.Zero(t, datasetsCalls)
}

func TestInitializeDiskIoStatsSkipsZfsWhenStoragePoolsDisabled(t *testing.T) {
	datasetsCalls := 0
	zm := &StoragePoolManager{detailInterval: time.Hour, backends: []*poolBackend{{name: "zfs"}}}
	zm.backends[0].datasetsFn = func() ([]zfs.Dataset, error) {
		datasetsCalls++
		return []zfs.Dataset{{Name: "tank", Mountpoint: "/tank"}}, nil
	}
	agent := &Agent{
		fsStats: map[string]*system.FsStats{
			"tank": {Root: false, Mountpoint: "/tank"},
			"sda1": {Root: false, Mountpoint: "/mnt/data"},
		},
		storagePoolManager: zm,
		collectorPolicy:    storagePoolsPolicyState(t, false),
		diskPrev:           make(map[uint16]map[string]prevDisk),
	}

	agent.initializeDiskIoStats(map[string]disk.IOCountersStat{
		"sda1": {Name: "sda1", ReadBytes: 100, WriteBytes: 100},
	})

	assert.Zero(t, datasetsCalls, "initializeDiskIoStats must not call zfs list while disabled")
	assert.Equal(t, []string{"sda1"}, agent.fsNames)
}

func TestUpdateDiskUsageResumesStoragePoolsAfterEnable(t *testing.T) {
	datasetsCalls := 0
	zm := &StoragePoolManager{detailInterval: time.Hour, backends: []*poolBackend{{name: "zfs"}}}
	zm.backends[0].datasetsFn = func() ([]zfs.Dataset, error) {
		datasetsCalls++
		return []zfs.Dataset{{Name: "tank", Used: 1, Avail: 1, Mountpoint: "/tank"}}, nil
	}
	state := storagePoolsPolicyState(t, false)
	agent := &Agent{
		fsStats: map[string]*system.FsStats{
			"tank": {Root: false, Mountpoint: "/tank"},
		},
		storagePoolManager: zm,
		collectorPolicy:    state,
	}

	var stats system.Stats
	agent.updateDiskUsage(&stats)
	assert.Zero(t, datasetsCalls)

	state = storagePoolsPolicyState(t, true)
	agent.collectorPolicy = state
	agent.lastDiskUsageUpdate = time.Time{}
	var stats2 system.Stats
	agent.updateDiskUsage(&stats2)
	assert.Equal(t, 1, datasetsCalls, "re-enabling must resume DatasetUsage on the next tick")
}

func TestUpdateDiskUsageUsesCachedUsageWithinTTLAfterEnable(t *testing.T) {
	datasetsCalls := 0
	zm := &StoragePoolManager{detailInterval: time.Hour, backends: []*poolBackend{{name: "zfs"}}}
	zm.backends[0].datasetsFn = func() ([]zfs.Dataset, error) {
		datasetsCalls++
		return []zfs.Dataset{{Name: "tank", Used: 1, Avail: 1, Mountpoint: "/tank"}}, nil
	}
	agent := &Agent{
		fsStats: map[string]*system.FsStats{
			"tank": {Root: false, Mountpoint: "/tank"},
		},
		storagePoolManager: zm,
		collectorPolicy:    storagePoolsPolicyState(t, true),
	}

	var stats system.Stats
	agent.updateDiskUsage(&stats)
	assert.Equal(t, 1, datasetsCalls)

	agent.collectorPolicy = storagePoolsPolicyState(t, false)
	agent.lastDiskUsageUpdate = time.Time{}
	agent.updateDiskUsage(&stats)
	assert.Equal(t, 1, datasetsCalls)

	agent.collectorPolicy = storagePoolsPolicyState(t, true)
	agent.lastDiskUsageUpdate = time.Time{}
	agent.updateDiskUsage(&stats)
	assert.Equal(t, 1, datasetsCalls, "cached usage within the TTL must not re-run zfs list")
}
