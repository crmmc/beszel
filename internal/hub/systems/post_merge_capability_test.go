package systems

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	pbtests "ganigeorgiev.com/pocketbase/pocketbase/tests"
	"github.com/blang/semver"
	"golang.org/x/crypto/ssh"

	"github.com/henrygd/beszel/internal/common"
	shared "github.com/henrygd/beszel/internal/entities/agentconfig"
	"github.com/henrygd/beszel/internal/entities/monitor"
	"github.com/henrygd/beszel/internal/entities/system"
	hubconfig "github.com/henrygd/beszel/internal/hub/agentconfig"
	_ "github.com/henrygd/beszel/internal/migrations"
	"github.com/stretchr/testify/require"
)

// capabilityTestHub lives here so these tests also run without the `testing`
// build tag; the package's shared stubHub is tagged.
type capabilityTestHub struct{ core.App }

func (capabilityTestHub) GetSSHKey(string) (ssh.Signer, error)                         { return nil, nil }
func (capabilityTestHub) HandleSystemAlerts(*core.Record, *system.CombinedData) error  { return nil }
func (capabilityTestHub) HandleServiceAlerts(*core.Record, *system.CombinedData) error { return nil }
func (capabilityTestHub) HandleProcessAlerts(*core.Record, *system.CombinedData) error { return nil }
func (capabilityTestHub) HandleDockerAlerts(*core.Record) error                        { return nil }
func (capabilityTestHub) HandleNetworkMonitorAlerts(*core.Record, map[string]monitor.Result) error {
	return nil
}
func (capabilityTestHub) HandleStatusAlerts(string, *core.Record) error { return nil }
func (capabilityTestHub) HandleRebootAlert(*core.Record) error          { return nil }
func (capabilityTestHub) HandleContainerAlerts(*core.Record, *system.CombinedData, func(string) (string, error)) error {
	return nil
}
func (capabilityTestHub) CancelPendingStatusAlerts(string)         {}
func (capabilityTestHub) CancelPendingContainerAlerts(string)      {}
func (capabilityTestHub) CancelPendingServiceProcessAlerts(string) {}
func (capabilityTestHub) Logger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// newPostMergeCapabilitySystem returns a system whose capability cache writes
// go to a real temporary database.
func newPostMergeCapabilitySystem(t *testing.T) (*System, hubconfig.Store) {
	t.Helper()
	app, err := pbtests.NewTestApp(t.TempDir())
	require.NoError(t, err)
	t.Cleanup(app.Cleanup)
	collection, err := app.FindCachedCollectionByNameOrId("systems")
	require.NoError(t, err)
	record := core.NewRecord(collection)
	record.Set("name", "capability-test")
	record.Set("host", "127.0.0.1")
	record.Set("port", "45876")
	require.NoError(t, app.SaveNoValidate(record))
	sys := &System{Id: record.Id, manager: &SystemManager{hub: capabilityTestHub{app}}, ctx: context.Background()}
	return sys, hubconfig.NewStore(app)
}

// newBubbleCapabilitySystem returns a system for synctest bubbles. It has no
// database, so every probe fails on the transport and nothing is persisted.
func newBubbleCapabilitySystem(version string) (*System, *atomic.Int32) {
	probes := &atomic.Int32{}
	sys := &System{Id: "capability-test", manager: &SystemManager{hub: capabilityTestHub{}}, ctx: context.Background()}
	sys.setAgentVersion(semver.MustParse(version))
	sys.requestFunc = func(context.Context, common.WebSocketAction, any, any) error {
		probes.Add(1)
		return context.DeadlineExceeded
	}
	return sys, probes
}

func waitForPostMergeCapabilityProbes(t *testing.T, probes *atomic.Int32, count int32) {
	t.Helper()
	require.Eventually(t, func() bool { return probes.Load() >= count }, 2*time.Second, 5*time.Millisecond,
		"expected %d capability probe(s)", count)
}

func waitForPostMergeCapabilityIdle(t *testing.T, sys *System) {
	t.Helper()
	require.Eventually(t, func() bool {
		sys.capabilitiesRefreshMu.Lock()
		defer sys.capabilitiesRefreshMu.Unlock()
		return sys.capabilitiesRefreshDone == nil
	}, 2*time.Second, 5*time.Millisecond, "capability refresh did not complete")
}

// TestPostMergeCapability: a first probe that fails on the transport must be retried
// while the connection stays up, and discovery must stop once it succeeds.
func TestPostMergeCapability(t *testing.T) {
	t.Run("first probe failure is retried on the same connection", func(t *testing.T) {
		sys, store := newPostMergeCapabilitySystem(t)
		sys.setAgentVersion(semver.MustParse("0.22.0"))
		var probes atomic.Int32
		var failProbes atomic.Bool
		failProbes.Store(true)
		sys.requestFunc = func(_ context.Context, action common.WebSocketAction, _ any, dest any) error {
			if action != common.GetAgentCapabilities {
				return errors.New("unexpected action")
			}
			probes.Add(1)
			if failProbes.Load() {
				return context.DeadlineExceeded
			}
			*dest.(*shared.CapabilityReport) = shared.CapabilityReport{
				ProtocolVersion: 1,
				Collectors:      []shared.CollectorCapability{{Name: shared.CollectorDocker, Supported: true, Available: true}},
			}
			return nil
		}

		// The connect-time flag runs the first probe, which times out and leaves no cache.
		sys.MarkAgentCapabilitiesForRefresh()
		sys.maybeRefreshAgentCapabilities()
		waitForPostMergeCapabilityProbes(t, &probes, 1)
		waitForPostMergeCapabilityIdle(t, sys)
		require.Nil(t, sys.agentCapabilitiesSnapshot())
		require.False(t, sys.capabilitiesNeedRefresh.Load())
		require.False(t, sys.agentCapabilitiesRefreshDue(), "inside the retry window")

		// Once the window elapses the periodic backoff retries without a reconnect or a manual refresh.
		failProbes.Store(false)
		sys.capabilitiesLastAttempt.Store(time.Now().Add(-6 * time.Minute).UnixNano())
		require.True(t, sys.agentCapabilitiesRefreshDue())
		sys.maybeRefreshAgentCapabilities()
		waitForPostMergeCapabilityProbes(t, &probes, 2)
		waitForPostMergeCapabilityIdle(t, sys)
		require.True(t, sys.CollectorAvailable(shared.CollectorDocker))
		cache, err := store.GetCapabilities(sys.Id)
		require.NoError(t, err)
		require.True(t, cache.DiscoverySupported)

		// Everything is available, so discovery stops probing.
		sys.capabilitiesLastAttempt.Store(time.Now().Add(-6 * time.Minute).UnixNano())
		require.False(t, sys.agentCapabilitiesRefreshDue())
	})

	t.Run("nil cache waits for the retry window between attempts", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			sys, probes := newBubbleCapabilitySystem("0.22.0")
			sys.maybeRefreshAgentCapabilities()
			synctest.Wait()
			require.EqualValues(t, 1, probes.Load(), "a nil cache is probed on the first tick")

			sys.maybeRefreshAgentCapabilities()
			synctest.Wait()
			require.EqualValues(t, 1, probes.Load(), "no retry inside the window")

			time.Sleep(capabilityRefreshInterval)
			sys.maybeRefreshAgentCapabilities()
			synctest.Wait()
			require.EqualValues(t, 2, probes.Load(), "retried once the window elapses")
		})
	})
}

// TestPostMergeCapabilityUpstream covers an upstream v0.22.0 agent, which reports
// the same version as the fork but rejects actions 11 and 12 as unknown.
func TestPostMergeCapabilityUpstream(t *testing.T) {
	t.Run("rejection is cached and a manual refresh probes again", func(t *testing.T) {
		sys, store := newPostMergeCapabilitySystem(t)
		sys.setAgentVersion(semver.MustParse("0.22.0"))
		var probes atomic.Int32
		sys.requestFunc = func(context.Context, common.WebSocketAction, any, any) error {
			probes.Add(1)
			return errors.New("unknown action: 12")
		}

		require.NoError(t, sys.RefreshAgentCapabilities(context.Background()))
		require.EqualValues(t, 1, probes.Load())
		cache, err := store.GetCapabilities(sys.Id)
		require.NoError(t, err)
		require.False(t, cache.DiscoverySupported)
		require.Equal(t, "unknown action: 12", cache.Reason)
		require.Equal(t, "0.22.0", cache.AgentVersion)
		require.True(t, sys.CollectorAvailable(shared.CollectorDocker), "unsupported discovery keeps collectors available")
		require.False(t, sys.agentCapabilitiesRefreshDue())

		// The manual refresh from the UI ignores the backoff.
		require.NoError(t, sys.RefreshAgentCapabilities(context.Background()))
		require.EqualValues(t, 2, probes.Load())
	})

	t.Run("reconnect inside the backoff does not repeat the probe", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			sys, probes := newBubbleCapabilitySystem("0.22.0")
			sys.setAgentCapabilities(&shared.CapabilityCache{
				DiscoverySupported: false, Reason: "unknown action: 12", AgentVersion: "0.22.0", RefreshedAt: time.Now().Unix(),
			})

			// Same state as AddWebSocketSystem / onSSHConnect at reconnect.
			sys.MarkAgentCapabilitiesForRefresh()
			sys.maybeRefreshAgentCapabilities()
			synctest.Wait()
			require.EqualValues(t, 0, probes.Load(), "a reconnect must not repeat the rejected probe")
			require.False(t, sys.capabilitiesNeedRefresh.Load())
			require.False(t, sys.agentCapabilitiesRefreshDue())

			time.Sleep(capabilityRejectedRetryInterval)
			require.True(t, sys.agentCapabilitiesRefreshDue())
			sys.maybeRefreshAgentCapabilities()
			synctest.Wait()
			require.EqualValues(t, 1, probes.Load(), "the backoff asks again once the interval elapses")
		})
	})

	t.Run("reconnect with a new agent version bypasses the backoff", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			sys, probes := newBubbleCapabilitySystem("0.22.0")
			sys.setAgentCapabilities(&shared.CapabilityCache{
				DiscoverySupported: false,
				Reason:             "agent version 0.21.9 does not support capability discovery (requires 0.22.0+)",
				AgentVersion:       "0.21.9",
				RefreshedAt:        time.Now().Unix(),
			})
			sys.MarkAgentCapabilitiesForRefresh()
			sys.maybeRefreshAgentCapabilities()
			synctest.Wait()
			require.EqualValues(t, 1, probes.Load(), "an upgraded agent is probed right away")
		})
	})
}
