//go:build testing

package agent

import (
	"io"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/fxamacker/cbor/v2"
	"github.com/henrygd/beszel/agent/zfs"
	"github.com/henrygd/beszel/internal/common"
	shared "github.com/henrygd/beszel/internal/entities/agentconfig"
	"github.com/henrygd/beszel/internal/entities/container"
	zfsentity "github.com/henrygd/beszel/internal/entities/zfs"
	"github.com/stretchr/testify/require"
)

func TestPostMergeStoragePoolInterval(t *testing.T) {
	// The agent mirrors a hub-managed policy the way the real handlers do: the
	// sync handler runs applyCollectorPolicy, GetZfsData reads the detail cache
	// without the agent lock.
	newPoolAgent := func(t *testing.T) (*Agent, *poolBackend, *int) {
		collections := 0
		backend := &poolBackend{
			name: "zfs",
			poolStatsFn: func() ([]zfs.PoolStat, error) {
				collections++
				return []zfs.PoolStat{{Name: "tank", Alloc: uint64(collections)}}, nil
			},
			poolStatusesFn: func() ([]zfs.PoolStatus, error) { return nil, nil },
			datasetsFn:     func() ([]zfs.Dataset, error) { return nil, nil },
		}
		agent := &Agent{
			collectorPolicy:    newCollectorPolicyState(t.TempDir()),
			storagePoolManager: &StoragePoolManager{backends: []*poolBackend{backend}, detailInterval: time.Hour},
		}
		return agent, backend, &collections
	}
	syncPoolsInterval := func(agent *Agent, seconds uint32) error {
		data, err := cbor.Marshal(shared.Policy{Collectors: []shared.CollectorPolicy{{
			Name: shared.CollectorStoragePools, Enabled: true, IntervalSeconds: seconds,
		}}})
		if err != nil {
			return err
		}
		return (&SyncAgentConfigHandler{}).Handle(&HandlerContext{
			Agent:        agent,
			Request:      &common.HubRequest[cbor.RawMessage]{Action: common.SyncAgentConfig, Data: data},
			SendResponse: func(any, *uint32) error { return nil },
		})
	}
	getDetail := func(t *testing.T, agent *Agent) *zfsentity.ZfsData {
		data, err := cbor.Marshal(common.ZfsDataRequest{})
		require.NoError(t, err)
		var result *zfsentity.ZfsData
		require.NoError(t, (&GetZfsDataHandler{}).Handle(&HandlerContext{
			Agent:   agent,
			Request: &common.HubRequest[cbor.RawMessage]{Action: common.GetZfsData, Data: data},
			SendResponse: func(data any, _ *uint32) error {
				result = data.(*zfsentity.ZfsData)
				return nil
			},
		}))
		return result
	}

	t.Run("policy interval controls the detail cache", func(t *testing.T) {
		agent, backend, collections := newPoolAgent(t)
		require.NoError(t, syncPoolsInterval(agent, 300))
		require.Equal(t, 300*time.Second, agent.systemDetails.ZfsInterval)

		first := getDetail(t, agent)
		require.Equal(t, uint64(1), first.Pools[0].Alloc)

		// The hub asks again 6 minutes later: the 300s policy interval has passed.
		backend.lastDetailRefresh = time.Now().Add(-6 * time.Minute)
		second := getDetail(t, agent)
		require.Equal(t, 2, *collections, "GetZfsData(Force=false) must refresh after the 300s policy interval")
		require.Equal(t, uint64(2), second.Pools[0].Alloc, "the hub must receive the refreshed pool")
	})

	t.Run("policy update while details are read", func(t *testing.T) {
		agent, _, _ := newPoolAgent(t)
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
				_ = syncPoolsInterval(agent, uint32(300+i%2*300))
			}
		}()
		for range 20 {
			getDetail(t, agent)
		}
		close(stop)
		wg.Wait()
	})
}

func TestPostMergeDockerInterval(t *testing.T) {
	policy := shared.CollectorPolicy{Name: shared.CollectorDocker, Enabled: true, IntervalSeconds: 60}
	eachPoll := []int{2, 3, 4, 5, 6, 7}

	// newTimedDockerManager answers the Docker API on the fake clock; one
	// collection takes 100ms and bumps the returned counter.
	newTimedDockerManager := func() (*dockerManager, *int) {
		collections := 0
		return &dockerManager{
			client: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				collections++
				time.Sleep(100 * time.Millisecond)
				return &http.Response{
					StatusCode: http.StatusOK,
					Status:     "200 OK",
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader("[]")),
					Request:    req,
				}, nil
			})},
			dockerVersionChecked: true,
			imageUpdatesDisabled: true,
			containerStatsMap:    make(map[string]*container.Stats),
		}, &collections
	}

	// pollSixTimes collects once, then polls on a ticker like the hub. Each poll
	// reaches the agent arrivalDelay after its tick. It returns the collection
	// count seen by each poll.
	pollSixTimes := func(t *testing.T, dm *dockerManager, collections *int, period time.Duration, arrivalDelay func(tick int) time.Duration) []int {
		ticker := time.NewTicker(period)
		defer ticker.Stop()
		_, err := dm.getCachedDockerStats(policy)
		require.NoError(t, err)
		require.Equal(t, 1, *collections, "initial collection")
		var counts []int
		for tick := 1; tick <= 6; tick++ {
			<-ticker.C
			time.Sleep(arrivalDelay(tick))
			_, err := dm.getCachedDockerStats(policy)
			require.NoError(t, err)
			counts = append(counts, *collections)
		}
		return counts
	}

	t.Run("polls at the interval collect every time", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			dm, collections := newTimedDockerManager()

			// Dating the cache from the collection end left every next poll inside
			// the interval, so stats only refreshed every second poll.
			counts := pollSixTimes(t, dm, collections, 60*time.Second, func(int) time.Duration { return 0 })
			require.Equal(t, eachPoll, counts, "a 60s policy interval must refresh on each 60s hub poll")

			// A poll inside the interval still reuses the cached sample.
			time.Sleep(30 * time.Second)
			_, err := dm.getCachedDockerStats(policy)
			require.NoError(t, err)
			require.Equal(t, 7, *collections, "a poll inside the interval must not collect")
		})
	})

	t.Run("arrival jitter does not skip polls", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			dm, collections := newTimedDockerManager()

			// Requests reach the agent alternately 50ms and 0ms after their tick.
			counts := pollSixTimes(t, dm, collections, 60*time.Second, func(tick int) time.Duration {
				return time.Duration(tick%2) * 50 * time.Millisecond
			})
			require.Equal(t, eachPoll, counts, "a request arriving earlier than the previous one must still collect")
		})
	})

	t.Run("a faster hub clock does not skip polls", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			dm, collections := newTimedDockerManager()

			// The hub's clock runs slightly fast, so each poll reaches the agent
			// 20ms before a full interval has passed there.
			counts := pollSixTimes(t, dm, collections, 60*time.Second-20*time.Millisecond, func(int) time.Duration { return 0 })
			require.Equal(t, eachPoll, counts, "a poll a little early must still collect")
		})
	})
}

func TestPostMergeProcessPatternsRestore(t *testing.T) {
	t.Run("restart applies persisted patterns before the hub resends them", func(t *testing.T) {
		dir := t.TempDir()
		policy := shared.BuiltInDefault()
		policy.Version = 1
		policy.ProcessPatterns = []string{"nginx"}
		policy.ProcessPatternsSet = true
		require.Empty(t, newCollectorPolicyState(dir).Apply(policy).Errors)

		agent, err := NewAgent(dir)
		require.NoError(t, err)
		require.Equal(t, []string{"nginx"}, agent.processMonitor.raw, "restart must restore the persisted patterns without a hub sync")

		data := agent.gatherStats(common.DataRequestOptions{CacheTimeMs: defaultDataCacheTimeMs})
		require.Contains(t, data.Processes, "nginx", "the first stats response must report the restored pattern")
	})

	t.Run("empty policy patterns replace stale monitor patterns", func(t *testing.T) {
		agent := &Agent{collectorPolicy: newCollectorPolicyState(t.TempDir()), processMonitor: newProcessMonitor()}
		agent.processMonitor.UpdatePatterns([]string{"stale"})

		agent.applyCollectorPolicy()

		require.Empty(t, agent.processMonitor.raw)
		require.Nil(t, agent.processMonitor.Match())
	})

	t.Run("nil monitor", func(t *testing.T) {
		agent := &Agent{collectorPolicy: newCollectorPolicyState(t.TempDir())}
		require.NotPanics(t, func() { agent.applyCollectorPolicy() })
	})
}

func TestPostMergeDockerProbe(t *testing.T) {
	newAgent := func(t *testing.T, dockerEnabled bool) (*Agent, *int) {
		policy := shared.BuiltInDefault()
		policy.Version = 1
		for i := range policy.Collectors {
			if policy.Collectors[i].Name == shared.CollectorDocker {
				policy.Collectors[i].Enabled = dockerEnabled
			}
		}
		state := newCollectorPolicyState(t.TempDir())
		state.Apply(policy)
		probes := 0
		return &Agent{
			collectorPolicy: state,
			dockerManager: &dockerManager{client: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				probes++
				return &http.Response{
					StatusCode: http.StatusOK,
					Status:     "200 OK",
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader(`{"NCPU":2}`)),
					Request:    req,
				}, nil
			})}},
		}, &probes
	}

	t.Run("disabled collector never probes the socket", func(t *testing.T) {
		agent, probes := newAgent(t, false)

		agent.refreshSystemDetails()

		require.Zero(t, *probes, "a disabled docker collector must not send GET /info at startup")
	})

	t.Run("enabled collector reads host info where docker runs on this host", func(t *testing.T) {
		agent, probes := newAgent(t, true)

		agent.refreshSystemDetails()

		// Docker's daemon runs in a VM on macOS and Windows, so its host info is
		// not this host's and is never requested there.
		if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
			require.Zero(t, *probes)
			return
		}
		require.Equal(t, 1, *probes, "an enabled docker collector keeps reading GET /info at startup")
	})
}
