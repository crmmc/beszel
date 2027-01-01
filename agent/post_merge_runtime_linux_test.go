//go:build linux && testing

package agent

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/henrygd/beszel/agent/deltatracker"
	"github.com/henrygd/beszel/internal/common"
	shared "github.com/henrygd/beszel/internal/entities/agentconfig"
	"github.com/henrygd/beszel/internal/entities/system"
	"github.com/henrygd/beszel/internal/entities/systemd"
	"github.com/stretchr/testify/require"
)

// TestPostMergeSystemdGatherStatsRace runs the real gatherStats read path while
// the systemd worker writes under the manager lock. Run with -race.
func TestPostMergeSystemdGatherStatsRace(t *testing.T) {
	for _, tc := range []struct {
		name     string
		services int
	}{
		{"empty service list", 0},
		{"non-empty service list", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			policy := shared.BuiltInDefault()
			for i := range policy.Collectors {
				policy.Collectors[i].Enabled = policy.Collectors[i].Name == shared.CollectorSystemd
			}
			state := newCollectorPolicyState(t.TempDir())
			state.Apply(policy)

			sm := &systemdManager{
				systemdStats: systemdStats{
					serviceStatsMap: make(map[string]*systemd.Service),
					hasFreshStats:   true,
				},
				refreshInterval: defaultSystemdRefreshInterval,
				enabled:         true,
				refreshNow:      make(chan struct{}, 1),
				isRunning:       true, // keeps ApplyPolicy from starting a worker below
			}
			if tc.services > 0 {
				sm.serviceStatsMap["test.service"] = &systemd.Service{Name: "test", State: systemd.StatusActive}
			}
			a := &Agent{
				cache:                     NewSystemDataCache(),
				fsStats:                   make(map[string]*system.FsStats),
				diskPrev:                  make(map[uint16]map[string]prevDisk),
				diskBaseline:              make(map[string]prevDisk),
				netInterfaces:             make(map[string]bool),
				netIoStats:                make(map[uint16]system.NetIoStats),
				netInterfaceDeltaTrackers: make(map[uint16]*deltatracker.DeltaTracker[string, uint64]),
				collectorPolicy:           state,
				systemdManager:            sm,
				processMonitor:            newProcessMonitor(),
				storagePoolManager:        newStoragePoolManager(),
				sensorConfig:              &SensorConfig{context: context.Background(), timeout: time.Second, skipCollection: true, skipFans: true},
			}

			// Warm the collectors once before the concurrent access.
			a.gatherStats(common.DataRequestOptions{CacheTimeMs: defaultDataCacheTimeMs})

			var stop atomic.Bool
			var wg sync.WaitGroup
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := 0; !stop.Load(); i++ {
					sm.Lock()
					sm.hasFreshStats = i%2 == 0
					if tc.services > 0 {
						sm.serviceStatsMap["test.service"].State = systemd.StatusFailed
					}
					// Add and remove a unit so unlocked map reads (getServiceStatsCount)
					// race with map growth and deletion, not only with entry updates.
					if i%2 == 0 {
						sm.serviceStatsMap["churn.service"] = &systemd.Service{Name: "churn", State: systemd.StatusActive}
					} else {
						delete(sm.serviceStatsMap, "churn.service")
					}
					sm.Unlock()
				}
			}()

			var updated atomic.Int32
			for range 20 {
				a.cache = NewSystemDataCache()
				data := a.gatherStats(common.DataRequestOptions{CacheTimeMs: defaultDataCacheTimeMs})
				if data.SystemdServicesUpdated {
					updated.Add(1)
					require.NotNil(t, data.Info.Services)
					services := 0
					for _, service := range data.SystemdServices {
						if service.Name != "churn" {
							services++
						}
					}
					require.Equal(t, tc.services, services)
				}
			}
			stop.Store(true)
			wg.Wait()
			require.Positive(t, updated.Load(), "fresh collections must reach the response")
		})
	}
}
