package agent

// This file has no `testing` build tag on purpose: golangci-lint must see a
// user of systemdStats, whose production user (systemd.go) is Linux-only, or it
// reports the type as unused when linting on other systems.

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/henrygd/beszel/internal/entities/systemd"
	"github.com/stretchr/testify/require"
)

func TestPostMergeSystemd(t *testing.T) {
	for _, tc := range []struct {
		name     string
		services int
	}{
		{"empty service list", 0},
		{"non-empty service list", 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stats := &systemdStats{serviceStatsMap: make(map[string]*systemd.Service)}
			for i := range tc.services {
				stats.serviceStatsMap[fmt.Sprintf("svc%d.service", i)] = &systemd.Service{Name: fmt.Sprintf("svc%d", i), State: systemd.StatusActive}
			}

			// One snapshot is handed out per completed collection, even when empty,
			// so the hub can tell a fresh empty list from a stale one.
			stats.hasFreshStats = true
			first := stats.takeFreshServices()
			require.NotNil(t, first)
			require.Len(t, first, tc.services)
			require.Nil(t, stats.takeFreshServices(), "not fresh again until the worker collects")

			live := make(map[*systemd.Service]bool)
			for _, service := range stats.serviceStatsMap {
				live[service] = true
			}
			for _, service := range first {
				require.False(t, live[service], "a snapshot must copy the worker's entries")
			}

			// The worker writes under the lock while requests keep taking snapshots
			// and changing their own copies outside it.
			stop := make(chan struct{})
			var wg sync.WaitGroup
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := 0; ; i++ {
					select {
					case <-stop:
						return
					default:
					}
					stats.Lock()
					stats.hasFreshStats = i%2 == 0
					for _, service := range stats.serviceStatsMap {
						service.State = systemd.StatusFailed
						service.Mem = uint64(i)
					}
					if i%3 == 0 {
						stats.serviceStatsMap["extra.service"] = &systemd.Service{Name: "extra"}
					} else {
						delete(stats.serviceStatsMap, "extra.service")
					}
					stats.Unlock()
				}
			}()
			var snapshots atomic.Int32
			for start := time.Now(); time.Since(start) < 100*time.Millisecond; {
				services := stats.takeFreshServices()
				if services == nil {
					continue
				}
				snapshots.Add(1)
				for _, service := range services {
					service.State = systemd.StatusActive
					service.Mem = 0
				}
			}
			close(stop)
			wg.Wait()
			require.Positive(t, snapshots.Load(), "requests must observe completed collections")
		})
	}
}
