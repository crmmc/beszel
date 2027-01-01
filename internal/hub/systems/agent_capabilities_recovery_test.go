//go:build testing

package systems

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/blang/semver"
	"github.com/fxamacker/cbor/v2"
	"github.com/lxzan/gws"
	"github.com/stretchr/testify/require"

	"github.com/henrygd/beszel/internal/common"
	shared "github.com/henrygd/beszel/internal/entities/agentconfig"
	"github.com/henrygd/beszel/internal/entities/smart"
	esystem "github.com/henrygd/beszel/internal/entities/system"
	"github.com/henrygd/beszel/internal/entities/zfs"
	hubconfig "github.com/henrygd/beszel/internal/hub/agentconfig"
	"github.com/henrygd/beszel/internal/hub/expirymap"
	"github.com/henrygd/beszel/internal/hub/ws"
)

// recoveryDataClient answers GetData requests with empty data while not failing.
type recoveryDataClient struct {
	gws.BuiltinEventHandler
	failData atomic.Bool
}

func (c *recoveryDataClient) OnMessage(conn *gws.Conn, message *gws.Message) {
	defer message.Close()
	var req common.HubRequest[cbor.RawMessage]
	if err := cbor.Unmarshal(message.Bytes(), &req); err != nil || req.Action != common.GetData {
		return
	}
	if c.failData.Load() {
		response, _ := cbor.Marshal(common.AgentResponse{Id: req.Id, Error: "test data failure"})
		_ = conn.WriteMessage(gws.OpcodeBinary, response)
		return
	}
	response, _ := cbor.Marshal(common.AgentResponse{Id: req.Id, SystemData: &esystem.CombinedData{}})
	_ = conn.WriteMessage(gws.OpcodeBinary, response)
}

func attachRecoveryWS(t *testing.T, sys *System, client *recoveryDataClient) {
	t.Helper()
	connections := make(chan *ws.WsConn, 1)
	upgrader := gws.NewUpgrader(&monitorSyncServer{}, nil)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r)
		if err != nil {
			t.Error(err)
			return
		}
		wsConn := ws.NewWsConnection(conn, semver.MustParse("0.20.0"))
		conn.Session().Store("wsConn", wsConn)
		connections <- wsConn
		conn.ReadLoop()
	}))
	t.Cleanup(server.Close)
	conn, _, err := gws.NewClient(client, &gws.ClientOption{Addr: "ws" + strings.TrimPrefix(server.URL, "http")})
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.NetConn().Close() })
	go conn.ReadLoop()
	select {
	case sys.WsConn = <-connections:
	case <-time.After(3 * time.Second):
		t.Fatal("websocket connection was not established")
	}
}

type capabilityProbeRecorder struct {
	requests atomic.Int32
	probed   chan struct{}
	deadline chan time.Time
}

func newCapabilityProbeRecorder() *capabilityProbeRecorder {
	return &capabilityProbeRecorder{
		probed:   make(chan struct{}, 16),
		deadline: make(chan time.Time, 1),
	}
}

func (r *capabilityProbeRecorder) recordProbe(ctx context.Context) {
	r.requests.Add(1)
	if deadline, ok := ctx.Deadline(); ok {
		select {
		case r.deadline <- deadline:
		default:
		}
	}
	select {
	case r.probed <- struct{}{}:
	default:
	}
}

func (r *capabilityProbeRecorder) waitForProbe(t *testing.T) {
	t.Helper()
	select {
	case <-r.probed:
	case <-time.After(2 * time.Second):
		t.Fatal("expected a GetAgentCapabilities request")
	}
}

func waitForCapabilityRefreshIdle(t *testing.T, sys *System) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		sys.capabilitiesRefreshMu.Lock()
		done := sys.capabilitiesRefreshDone
		sys.capabilitiesRefreshMu.Unlock()
		if done == nil {
			return
		}
		select {
		case <-done:
		case <-time.After(5 * time.Millisecond):
		}
	}
	t.Fatal("capability refresh did not complete")
}

func newRecoveryTestSystem(t *testing.T) *System {
	t.Helper()
	sys, _ := newTestSystemWithHub(t)
	sys.ctx = context.Background()
	return sys
}

func unavailableDockerCache(refreshedAt int64) *shared.CapabilityCache {
	return &shared.CapabilityCache{
		DiscoverySupported: true,
		RefreshedAt:        refreshedAt,
		Collectors: []shared.CollectorCapability{
			{Name: shared.CollectorDocker, Supported: true, Available: false, Reason: "docker daemon not running"},
		},
	}
}

type probeResponder func(context.Context, *shared.CapabilityReport) error

func capabilityProbeFunc(rec *capabilityProbeRecorder, respond probeResponder) func(context.Context, common.WebSocketAction, any, any) error {
	return func(ctx context.Context, action common.WebSocketAction, _ any, dest any) error {
		if action != common.GetAgentCapabilities {
			return fmt.Errorf("unexpected action %d", action)
		}
		rec.recordProbe(ctx)
		return respond(ctx, dest.(*shared.CapabilityReport))
	}
}

func failProbe(context.Context, *shared.CapabilityReport) error {
	return context.DeadlineExceeded
}

func availableDockerProbe(_ context.Context, report *shared.CapabilityReport) error {
	*report = shared.CapabilityReport{
		ProtocolVersion: 1,
		Collectors: []shared.CollectorCapability{
			{Name: shared.CollectorDocker, Supported: true, Available: true},
		},
	}
	return nil
}

func TestCapabilityRefreshDebouncedByFailedPoll(t *testing.T) {
	t.Setenv("DISABLE_SSH", "true")

	sys := newRecoveryTestSystem(t)
	sys.setAgentCapabilities(unavailableDockerCache(time.Now().Add(-time.Hour).Unix()))
	sys.MarkAgentCapabilitiesForRefresh()

	client := &recoveryDataClient{}
	client.failData.Store(true)
	attachRecoveryWS(t, sys, client)

	rec := newCapabilityProbeRecorder()
	sys.SetRequestFuncForTest(capabilityProbeFunc(rec, failProbe))

	err := sys.update()
	require.ErrorIs(t, err, errSSHDisabled)

	flagStillSet := sys.capabilitiesNeedRefresh.Load()
	if !flagStillSet {
		// Pre-fix path: the old pre-fetch block requested capabilities even on a
		// failed poll. Let that refresh finish before asserting or cleaning up.
		rec.waitForProbe(t)
		waitForCapabilityRefreshIdle(t, sys)
	}
	require.True(t, flagStillSet, "a failed poll must not consume the connect-time capability refresh flag")
	require.Zero(t, rec.requests.Load(), "a failed poll must not request capabilities")

	// The error path closed the socket; reconnect the fake agent and answer GetData.
	attachRecoveryWS(t, sys, &recoveryDataClient{})
	require.NoError(t, sys.update())
	rec.waitForProbe(t)
	waitForCapabilityRefreshIdle(t, sys)
	require.EqualValues(t, 1, rec.requests.Load(), "the next successful poll must consume the flag once")
	require.False(t, sys.capabilitiesNeedRefresh.Load())
}

func TestCapabilityUnavailableRecoversAfterRefresh(t *testing.T) {
	sys, app := newTestSystemWithHub(t)
	sys.ctx = context.Background()
	previous := unavailableDockerCache(time.Now().Add(-time.Hour).Unix())
	require.NoError(t, hubconfig.NewStore(app).SaveCapabilities(sys.Id, *previous))
	sys.setAgentCapabilities(previous)
	require.False(t, sys.CollectorAvailable(shared.CollectorDocker))

	attachRecoveryWS(t, sys, &recoveryDataClient{})
	rec := newCapabilityProbeRecorder()
	gate := make(chan struct{})
	sys.SetRequestFuncForTest(capabilityProbeFunc(rec, func(ctx context.Context, report *shared.CapabilityReport) error {
		select {
		case <-gate:
		case <-ctx.Done():
			return ctx.Err()
		}
		return availableDockerProbe(ctx, report)
	}))

	require.NoError(t, sys.update())
	close(gate)
	rec.waitForProbe(t)
	waitForCapabilityRefreshIdle(t, sys)

	select {
	case deadline := <-rec.deadline:
		require.LessOrEqual(t, time.Until(deadline), capabilityRefreshTimeout+100*time.Millisecond,
			"background capability refresh must be bounded by capabilityRefreshTimeout")
	default:
		t.Fatal("capability refresh request had no deadline")
	}
	require.True(t, sys.CollectorAvailable(shared.CollectorDocker))
	cache, err := hubconfig.NewStore(app).GetCapabilities(sys.Id)
	require.NoError(t, err)
	require.NotNil(t, cache)
	require.True(t, cache.DiscoverySupported)
	require.Equal(t, []shared.CollectorCapability{{Name: shared.CollectorDocker, Supported: true, Available: true}}, cache.Collectors)
}

func TestPeriodicCapabilityRefreshForUnavailable(t *testing.T) {
	t.Run("due after interval", func(t *testing.T) {
		sys := newRecoveryTestSystem(t)
		sys.setAgentCapabilities(unavailableDockerCache(time.Now().Add(-time.Hour).Unix()))
		rec := newCapabilityProbeRecorder()
		sys.SetRequestFuncForTest(capabilityProbeFunc(rec, availableDockerProbe))

		sys.maybeRefreshAgentCapabilities()
		rec.waitForProbe(t)
		waitForCapabilityRefreshIdle(t, sys)

		require.EqualValues(t, 1, rec.requests.Load())
		require.True(t, sys.CollectorAvailable(shared.CollectorDocker))
	})

	t.Run("not due with large interval and recent refresh", func(t *testing.T) {
		original := capabilityRefreshInterval
		capabilityRefreshInterval = time.Hour
		t.Cleanup(func() { capabilityRefreshInterval = original })

		sys := newRecoveryTestSystem(t)
		sys.setAgentCapabilities(unavailableDockerCache(time.Now().Unix()))
		rec := newCapabilityProbeRecorder()
		sys.SetRequestFuncForTest(capabilityProbeFunc(rec, availableDockerProbe))

		sys.maybeRefreshAgentCapabilities()
		require.Zero(t, rec.requests.Load())
	})

	t.Run("all available", func(t *testing.T) {
		sys := newRecoveryTestSystem(t)
		sys.setAgentCapabilities(&shared.CapabilityCache{
			DiscoverySupported: true,
			RefreshedAt:        time.Now().Add(-time.Hour).Unix(),
			Collectors:         []shared.CollectorCapability{{Name: shared.CollectorDocker, Supported: true, Available: true}},
		})
		rec := newCapabilityProbeRecorder()
		sys.SetRequestFuncForTest(capabilityProbeFunc(rec, availableDockerProbe))

		sys.maybeRefreshAgentCapabilities()
		require.Zero(t, rec.requests.Load())
	})

	t.Run("discovery unsupported", func(t *testing.T) {
		sys := newRecoveryTestSystem(t)
		cache := unavailableDockerCache(time.Now().Unix())
		cache.DiscoverySupported = false
		sys.setAgentCapabilities(cache)
		require.False(t, sys.agentCapabilitiesRefreshDue(), "a rejected probe waits for the backoff")

		cache.RefreshedAt = time.Now().Add(-2 * time.Hour).Unix()
		sys.setAgentCapabilities(cache)
		require.True(t, sys.agentCapabilitiesRefreshDue(), "a rejected probe is asked again after the backoff")

		sys.setAgentVersion(semver.MustParse("0.21.9"))
		require.False(t, sys.agentCapabilitiesRefreshDue(), "the version gate is only re-evaluated on connect")
	})

	t.Run("nil cache", func(t *testing.T) {
		sys := newRecoveryTestSystem(t)
		sys.setAgentCapabilities(nil)
		rec := newCapabilityProbeRecorder()
		sys.SetRequestFuncForTest(capabilityProbeFunc(rec, availableDockerProbe))

		require.True(t, sys.agentCapabilitiesRefreshDue(), "a nil cache is probed on the first tick")
		sys.maybeRefreshAgentCapabilities()
		rec.waitForProbe(t)
		waitForCapabilityRefreshIdle(t, sys)
		require.EqualValues(t, 1, rec.requests.Load())
		require.NotNil(t, sys.agentCapabilitiesSnapshot())
		require.False(t, sys.agentCapabilitiesRefreshDue(), "a discovered cache with every collector available stops probing")
	})

	t.Run("unsupported collector only", func(t *testing.T) {
		sys := newRecoveryTestSystem(t)
		sys.setAgentCapabilities(&shared.CapabilityCache{
			DiscoverySupported: true,
			RefreshedAt:        time.Now().Add(-time.Hour).Unix(),
			Collectors:         []shared.CollectorCapability{{Name: shared.CollectorSmart, Supported: false, Available: false}},
		})
		rec := newCapabilityProbeRecorder()
		sys.SetRequestFuncForTest(capabilityProbeFunc(rec, availableDockerProbe))

		sys.maybeRefreshAgentCapabilities()
		require.Zero(t, rec.requests.Load())
		require.False(t, sys.agentCapabilitiesRefreshDue())
	})

	t.Run("failed refresh throttled until interval", func(t *testing.T) {
		sys := newRecoveryTestSystem(t)
		sys.setAgentCapabilities(unavailableDockerCache(time.Now().Add(-time.Hour).Unix()))
		rec := newCapabilityProbeRecorder()
		sys.SetRequestFuncForTest(capabilityProbeFunc(rec, failProbe))

		sys.maybeRefreshAgentCapabilities()
		rec.waitForProbe(t)
		waitForCapabilityRefreshIdle(t, sys)
		require.EqualValues(t, 1, rec.requests.Load())
		lastAttempt := sys.capabilitiesLastAttempt.Load()
		require.NotZero(t, lastAttempt, "failed refresh must record the last attempt")
		require.WithinDuration(t, time.Now(), time.Unix(0, lastAttempt), time.Minute)

		sys.maybeRefreshAgentCapabilities()
		require.EqualValues(t, 1, rec.requests.Load(), "a failed refresh must wait for the next interval")

		sys.capabilitiesLastAttempt.Store(time.Now().Add(-6 * time.Minute).UnixNano())
		sys.maybeRefreshAgentCapabilities()
		rec.waitForProbe(t)
		waitForCapabilityRefreshIdle(t, sys)
		require.EqualValues(t, 2, rec.requests.Load())
	})

	t.Run("persistent unavailable and failed refresh across update ticks", func(t *testing.T) {
		sys := newRecoveryTestSystem(t)
		sys.setAgentCapabilities(unavailableDockerCache(time.Now().Add(-time.Hour).Unix()))
		attachRecoveryWS(t, sys, &recoveryDataClient{})
		rec := newCapabilityProbeRecorder()
		sys.SetRequestFuncForTest(capabilityProbeFunc(rec, failProbe))

		require.NoError(t, sys.update())
		rec.waitForProbe(t)
		waitForCapabilityRefreshIdle(t, sys)
		require.EqualValues(t, 1, rec.requests.Load())

		require.NoError(t, sys.update())
		require.EqualValues(t, 1, rec.requests.Load(), "the next tick must not probe before the interval elapses")

		sys.capabilitiesLastAttempt.Store(time.Now().Add(-6 * time.Minute).UnixNano())
		require.NoError(t, sys.update())
		rec.waitForProbe(t)
		waitForCapabilityRefreshIdle(t, sys)
		require.EqualValues(t, 2, rec.requests.Load())
	})
}

func TestSmartAndZfsFetchResumeAfterCapabilityRecovery(t *testing.T) {
	sys := newRecoveryTestSystem(t)
	sys.setAgentVersion(semver.MustParse("0.22.0"))
	sys.manager.zfsFetchMap = expirymap.New[zfsFetchState](time.Hour)
	t.Cleanup(sys.manager.zfsFetchMap.StopCleaner)
	sys.setAgentCapabilities(&shared.CapabilityCache{
		DiscoverySupported: true,
		RefreshedAt:        time.Now().Add(-time.Hour).Unix(),
		Collectors: []shared.CollectorCapability{
			{Name: shared.CollectorSmart, Supported: true, Available: false, Reason: "smartctl unavailable"},
			{Name: shared.CollectorStoragePools, Supported: true, Available: false, Reason: "zfs unavailable"},
		},
	})
	require.False(t, sys.CollectorAvailable(shared.CollectorSmart))
	require.False(t, sys.CollectorAvailable(shared.CollectorStoragePools))
	require.ErrorIs(t, sys.FetchAndSaveSmartDevices(), errCollectorDisabled)
	require.ErrorIs(t, sys.FetchAndSaveZfsPools(false), errCollectorDisabled)

	rec := newCapabilityProbeRecorder()
	sys.SetRequestFuncForTest(func(ctx context.Context, action common.WebSocketAction, _ any, dest any) error {
		switch action {
		case common.GetAgentCapabilities:
			rec.recordProbe(ctx)
			*(dest.(*shared.CapabilityReport)) = shared.CapabilityReport{
				ProtocolVersion: 1,
				Collectors: []shared.CollectorCapability{
					{Name: shared.CollectorSmart, Supported: true, Available: true},
					{Name: shared.CollectorStoragePools, Supported: true, Available: true},
				},
			}
			return nil
		case common.GetSmartData:
			*(dest.(*smart.SmartDataResponse)) = smart.SmartDataResponse{
				Data:     map[string]smart.SmartData{"AAA": {SerialNumber: "AAA", DiskName: "sda", ModelName: "Disk A"}},
				Complete: true,
			}
			return nil
		case common.GetZfsData:
			*(dest.(*zfs.ZfsData)) = zfs.ZfsData{
				Complete: true,
				Pools:    []*zfs.PoolDetail{{Name: "tank", Health: "ONLINE"}},
			}
			return nil
		default:
			return fmt.Errorf("unexpected action %d", action)
		}
	})

	sys.maybeRefreshAgentCapabilities()
	rec.waitForProbe(t)
	waitForCapabilityRefreshIdle(t, sys)

	require.True(t, sys.CollectorAvailable(shared.CollectorSmart))
	require.True(t, sys.CollectorAvailable(shared.CollectorStoragePools))
	require.NoError(t, sys.FetchAndSaveSmartDevices())
	require.NoError(t, sys.FetchAndSaveZfsPools(false))
}

func TestUnsupportedCapabilityStillGates(t *testing.T) {
	sys := newRecoveryTestSystem(t)
	sys.setAgentCapabilities(&shared.CapabilityCache{
		DiscoverySupported: true,
		RefreshedAt:        time.Now().Add(-time.Hour).Unix(),
		Collectors:         []shared.CollectorCapability{{Name: shared.CollectorSmart, Supported: false, Available: false, Reason: "unsupported"}},
	})
	rec := newCapabilityProbeRecorder()
	sys.SetRequestFuncForTest(capabilityProbeFunc(rec, availableDockerProbe))

	require.False(t, sys.CollectorAvailable(shared.CollectorSmart))
	require.False(t, sys.agentCapabilitiesRefreshDue())
	sys.maybeRefreshAgentCapabilities()
	require.Zero(t, rec.requests.Load())
	require.ErrorIs(t, sys.FetchAndSaveSmartDevices(), errCollectorDisabled)
}

func TestCapabilityRefreshFlagConsumedAfterFetch(t *testing.T) {
	original := capabilityRefreshInterval
	capabilityRefreshInterval = time.Hour
	t.Cleanup(func() { capabilityRefreshInterval = original })

	sys := newRecoveryTestSystem(t)
	sys.setAgentCapabilities(unavailableDockerCache(time.Now().Unix()))
	attachRecoveryWS(t, sys, &recoveryDataClient{})
	rec := newCapabilityProbeRecorder()
	sys.SetRequestFuncForTest(capabilityProbeFunc(rec, func(context.Context, *shared.CapabilityReport) error {
		return errors.New("probe failed")
	}))
	sys.MarkAgentCapabilitiesForRefresh()

	require.NoError(t, sys.update())
	rec.waitForProbe(t)
	waitForCapabilityRefreshIdle(t, sys)

	require.EqualValues(t, 1, rec.requests.Load(), "the connect-time flag must bypass the interval")
	require.False(t, sys.capabilitiesNeedRefresh.Load())
}

func TestCapabilityRefreshDefaults(t *testing.T) {
	require.Equal(t, 5*time.Minute, capabilityRefreshInterval)
	require.Equal(t, 5*time.Second, capabilityRefreshTimeout)
}

func TestCapabilityRefreshVersionGate(t *testing.T) {
	for _, version := range []string{"0.18.7", "0.21.9"} {
		t.Run("skips probe for "+version, func(t *testing.T) {
			sys, app := newTestSystemWithHub(t)
			sys.ctx = context.Background()
			sys.setAgentVersion(semver.MustParse(version))
			var requests atomic.Int32
			sys.SetRequestFuncForTest(func(context.Context, common.WebSocketAction, any, any) error {
				requests.Add(1)
				return errors.New("unexpected capability probe")
			})

			require.NoError(t, sys.RefreshAgentCapabilities(context.Background()))
			require.Zero(t, requests.Load())
			cache, err := hubconfig.NewStore(app).GetCapabilities(sys.Id)
			require.NoError(t, err)
			require.NotNil(t, cache)
			require.False(t, cache.DiscoverySupported)
			require.Equal(t, version, cache.AgentVersion)
			require.Contains(t, cache.Reason, "capability discovery")
			require.NotZero(t, cache.RefreshedAt)
			require.True(t, sys.CollectorAvailable(shared.CollectorSmart))
		})
	}

	t.Run("probes at minimum supported version", func(t *testing.T) {
		sys, app := newTestSystemWithHub(t)
		sys.ctx = context.Background()
		sys.setAgentVersion(semver.MustParse("0.22.0"))
		rec := newCapabilityProbeRecorder()
		sys.SetRequestFuncForTest(capabilityProbeFunc(rec, availableDockerProbe))

		require.NoError(t, sys.RefreshAgentCapabilities(context.Background()))
		require.EqualValues(t, 1, rec.requests.Load())
		cache, err := hubconfig.NewStore(app).GetCapabilities(sys.Id)
		require.NoError(t, err)
		require.NotNil(t, cache)
		require.True(t, cache.DiscoverySupported)
	})
}
