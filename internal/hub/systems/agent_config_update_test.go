//go:build testing

package systems

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/blang/semver"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/ssh"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"github.com/henrygd/beszel/internal/common"
	hubconfig "github.com/henrygd/beszel/internal/hub/agentconfig"
	"github.com/henrygd/beszel/internal/hub/expirymap"
)

type observedSystemStatus struct {
	hook  string
	value string
}

type statusHookRecorder struct {
	mu       sync.Mutex
	observed []observedSystemStatus
}

func (r *statusHookRecorder) record(hook, status string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.observed = append(r.observed, observedSystemStatus{hook: hook, value: status})
}

func (r *statusHookRecorder) sawStatus(status string) []observedSystemStatus {
	r.mu.Lock()
	defer r.mu.Unlock()
	var matched []observedSystemStatus
	for _, item := range r.observed {
		if item.value == status {
			matched = append(matched, item)
		}
	}
	return matched
}

func recordSystemStatusHooks(t *testing.T, app core.App) *statusHookRecorder {
	t.Helper()
	recorder := &statusHookRecorder{}
	app.OnRecordUpdate("systems").BindFunc(func(e *core.RecordEvent) error {
		recorder.record("OnRecordUpdate", e.Record.GetString("status"))
		return e.Next()
	})
	app.OnRecordAfterUpdateSuccess("systems").BindFunc(func(e *core.RecordEvent) error {
		recorder.record("OnRecordAfterUpdateSuccess", e.Record.GetString("status"))
		return e.Next()
	})
	return recorder
}

func prepareConfigUpdateTest(t *testing.T) (*System, core.App, *statusHookRecorder) {
	t.Helper()
	sys, app := newTestSystemWithHub(t)
	sys.ctx = context.Background()
	_, err := app.DB().NewQuery("UPDATE systems SET status = {:status} WHERE id = {:id}").
		Bind(map[string]any{"status": "up", "id": sys.Id}).Execute()
	require.NoError(t, err)
	recorder := recordSystemStatusHooks(t, app)
	savePendingVersionOneOverride(t, app, sys.Id)
	sys.MarkAgentConfigPending()
	return sys, app, recorder
}

func runUpdateBounded(t *testing.T, sys *System) error {
	t.Helper()
	errCh := make(chan error, 1)
	start := time.Now()
	go func() { errCh <- sys.update() }()
	var err error
	select {
	case err = <-errCh:
	case <-time.After(2 * time.Second):
		t.Fatal("update() did not return within the bounded config sync timeout")
	}
	require.Less(t, time.Since(start), 2*time.Second)
	return err
}

func requireSystemStaysUp(t *testing.T, sys *System, app core.App, recorder *statusHookRecorder) {
	t.Helper()
	record, err := app.FindRecordById("systems", sys.Id)
	require.NoError(t, err)
	require.Equal(t, "up", record.GetString("status"))
	require.Empty(t, recorder.sawStatus("down"), "no systems hook may observe status down")
}

func TestUpdateIgnoresConfigSyncError(t *testing.T) {
	cases := []struct {
		name string
		err  error
	}{
		{name: "deadline exceeded", err: context.DeadlineExceeded},
		{name: "ssh disabled", err: errSSHDisabled},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sys, app, recorder := prepareConfigUpdateTest(t)
			attachConfigSyncWS(t, sys)
			sys.SetRequestFuncForTest(func(ctx context.Context, action common.WebSocketAction, _ any, _ any) error {
				if action == common.SyncAgentConfig {
					return tc.err
				}
				return nil
			})

			err := sys.update()
			require.NoError(t, err)
			require.True(t, sys.setDownOnUpdateError(err))
			requireSystemStaysUp(t, sys, app, recorder)
			require.True(t, sys.agentConfigPending.Load())
			require.NotNil(t, sys.data)
			waitForCapabilityRefreshIdle(t, sys)
		})
	}
}

func TestUpdateRetriesConfigAfterSyncError(t *testing.T) {
	cases := []struct {
		name string
		err  error
	}{
		{name: "deadline exceeded", err: context.DeadlineExceeded},
		{name: "ssh disabled", err: errSSHDisabled},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sys, app, recorder := prepareConfigUpdateTest(t)
			attachConfigSyncWS(t, sys)
			sys.SetRequestFuncForTest(func(ctx context.Context, action common.WebSocketAction, _ any, _ any) error {
				if action == common.SyncAgentConfig {
					return tc.err
				}
				return nil
			})

			err := sys.update()
			require.NoError(t, err)
			require.True(t, sys.setDownOnUpdateError(err))
			requireSystemStaysUp(t, sys, app, recorder)
			require.True(t, sys.agentConfigPending.Load())

			sys.SetRequestFuncForTest(syncSuccessRequestFunc())
			err = sys.update()
			require.NoError(t, err)
			require.True(t, sys.setDownOnUpdateError(err))
			requireSystemStaysUp(t, sys, app, recorder)
			require.False(t, sys.agentConfigPending.Load())
			status, err := hubconfig.NewStore(app).GetStatus(sys.Id)
			require.NoError(t, err)
			require.Equal(t, uint64(1), status.AppliedVersion)
			waitForCapabilityRefreshIdle(t, sys)
		})
	}
}

func TestUpdateHandlesHangingConfigSync(t *testing.T) {
	overrideAgentConfigSyncTimeout(t, 50*time.Millisecond)
	sys, app, recorder := prepareConfigUpdateTest(t)
	attachConfigSyncWS(t, sys)
	sys.SetRequestFuncForTest(func(ctx context.Context, action common.WebSocketAction, _ any, _ any) error {
		if action == common.SyncAgentConfig {
			<-ctx.Done()
			return ctx.Err()
		}
		return nil
	})

	err := runUpdateBounded(t, sys)
	require.NoError(t, err)
	require.True(t, sys.setDownOnUpdateError(err))
	require.True(t, sys.agentConfigPending.Load())
	requireSystemStaysUp(t, sys, app, recorder)
	require.NotNil(t, sys.data)

	sys.SetRequestFuncForTest(syncSuccessRequestFunc())
	err = sys.update()
	require.NoError(t, err)
	require.True(t, sys.setDownOnUpdateError(err))
	require.False(t, sys.agentConfigPending.Load())
	requireSystemStaysUp(t, sys, app, recorder)
	status, err := hubconfig.NewStore(app).GetStatus(sys.Id)
	require.NoError(t, err)
	require.Equal(t, uint64(1), status.AppliedVersion)
	waitForCapabilityRefreshIdle(t, sys)
}

func TestUpdateSSHSucceedsAfterSyncTimeout(t *testing.T) {
	overrideAgentConfigSyncTimeout(t, 50*time.Millisecond)
	sys, app, recorder := prepareConfigUpdateTest(t)
	sys.setAgentVersion(semver.MustParse("0.22.0"))
	sys.manager.zfsFetchMap = expirymap.New[zfsFetchState](time.Hour)
	t.Cleanup(sys.manager.zfsFetchMap.StopCleaner)

	srv := startConfigSyncSSHServer(t, true)
	sys.Host, sys.Port = srv.host, srv.port
	sys.manager.sshConfig = &ssh.ClientConfig{User: "test", HostKeyCallback: ssh.InsecureIgnoreHostKey(), Timeout: time.Second}
	t.Cleanup(func() {
		_ = srv.listener.Close()
		sys.closeSSHConnection()
	})

	err := runUpdateBounded(t, sys)
	require.NoError(t, err)
	require.True(t, sys.setDownOnUpdateError(err))
	require.True(t, sys.agentConfigPending.Load())
	requireSystemStaysUp(t, sys, app, recorder)
	waitForSSHConnectionClosed(t, srv)
	waitForBackgroundCapabilityRefresh(t, sys, srv)

	srv.holdSync.Store(false)
	err = sys.update()
	require.NoError(t, err)
	require.True(t, sys.setDownOnUpdateError(err))
	require.False(t, sys.agentConfigPending.Load())
	require.NotNil(t, sys.data)
	requireSystemStaysUp(t, sys, app, recorder)
	status, err := hubconfig.NewStore(app).GetStatus(sys.Id)
	require.NoError(t, err)
	require.Equal(t, uint64(1), status.AppliedVersion)
}
