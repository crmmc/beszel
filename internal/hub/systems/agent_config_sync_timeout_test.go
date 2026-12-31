//go:build testing

package systems

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/blang/semver"
	"github.com/fxamacker/cbor/v2"
	"github.com/lxzan/gws"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/ssh"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"github.com/henrygd/beszel/internal/common"
	shared "github.com/henrygd/beszel/internal/entities/agentconfig"
	"github.com/henrygd/beszel/internal/entities/monitor"
	esystem "github.com/henrygd/beszel/internal/entities/system"
	hubconfig "github.com/henrygd/beszel/internal/hub/agentconfig"
	"github.com/henrygd/beszel/internal/hub/expirymap"
	"github.com/henrygd/beszel/internal/hub/ws"
)

// configSyncWSAgent answers GetData, GetAgentCapabilities, and SyncNetworkMonitors over WebSocket.
type configSyncWSAgent struct {
	gws.BuiltinEventHandler
}

func (a *configSyncWSAgent) OnMessage(conn *gws.Conn, message *gws.Message) {
	defer message.Close()
	var req common.HubRequest[cbor.RawMessage]
	if err := cbor.Unmarshal(message.Bytes(), &req); err != nil {
		return
	}
	resp := common.AgentResponse{Id: req.Id}
	switch req.Action {
	case common.GetData:
		resp.SystemData = &esystem.CombinedData{}
	case common.GetAgentCapabilities:
		resp.Data, _ = cbor.Marshal(shared.CapabilityReport{ProtocolVersion: 1})
	case common.SyncNetworkMonitors:
		resp.Data, _ = cbor.Marshal(monitor.SyncResponse{})
	default:
		return
	}
	response, _ := cbor.Marshal(resp)
	_ = conn.WriteMessage(gws.OpcodeBinary, response)
}

func attachConfigSyncWS(t *testing.T, sys *System) {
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
	conn, _, err := gws.NewClient(&configSyncWSAgent{}, &gws.ClientOption{Addr: "ws" + strings.TrimPrefix(server.URL, "http")})
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.NetConn().Close() })
	go conn.ReadLoop()
	select {
	case sys.WsConn = <-connections:
	case <-time.After(3 * time.Second):
		t.Fatal("websocket connection was not established")
	}
}

func savePendingVersionOneOverride(t *testing.T, app core.App, systemID string) {
	t.Helper()
	require.NoError(t, hubconfig.NewStore(app).SaveOverride(systemID, &shared.Policy{
		Version:    1,
		Collectors: []shared.CollectorPolicy{{Name: shared.CollectorDocker, Enabled: true, IntervalSeconds: 60}},
	}))
}

func overrideAgentConfigSyncTimeout(t *testing.T, timeout time.Duration) {
	original := agentConfigSyncTimeout
	agentConfigSyncTimeout = timeout
	t.Cleanup(func() { agentConfigSyncTimeout = original })
}

func syncSuccessRequestFunc() func(context.Context, common.WebSocketAction, any, any) error {
	return func(_ context.Context, action common.WebSocketAction, req any, dest any) error {
		if action != common.SyncAgentConfig {
			return fmt.Errorf("unexpected action %d", action)
		}
		policy, ok := req.(shared.Policy)
		if !ok {
			return fmt.Errorf("unexpected policy payload %T", req)
		}
		status, ok := dest.(*shared.Status)
		if !ok {
			return fmt.Errorf("unexpected status destination %T", dest)
		}
		*status = shared.Status{
			AppliedVersion:      policy.Version,
			ProcessPatternsHash: shared.HashProcessPatterns(policy.ProcessPatterns),
		}
		return nil
	}
}

// configSyncSSHServer is a loopback SSH agent fixture. It answers data,
// capability, and monitor requests. SyncAgentConfig requests are held open
// without a reply while holdSync is set, until the client closes the connection.
type configSyncSSHServer struct {
	listener       net.Listener
	host           string
	port           string
	holdSync       atomic.Bool
	syncSeen       chan struct{}
	capabilitySeen chan struct{}
	connCount      atomic.Int32
	firstClosed    chan struct{}
	firstCloseOnce sync.Once
}

func startConfigSyncSSHServer(t *testing.T, holdSync bool) *configSyncSSHServer {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	signer, err := ssh.NewSignerFromKey(key)
	require.NoError(t, err)
	config := &ssh.ServerConfig{NoClientAuth: true, ServerVersion: "SSH-2.0-beszel_0.22.0"}
	config.AddHostKey(signer)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	host, port, err := net.SplitHostPort(listener.Addr().String())
	require.NoError(t, err)
	srv := &configSyncSSHServer{
		listener:       listener,
		host:           host,
		port:           port,
		syncSeen:       make(chan struct{}, 16),
		capabilitySeen: make(chan struct{}, 16),
		firstClosed:    make(chan struct{}),
	}
	srv.holdSync.Store(holdSync)
	go srv.serve(config)
	t.Cleanup(func() { _ = listener.Close() })
	return srv
}

func (s *configSyncSSHServer) serve(config *ssh.ServerConfig) {
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			return
		}
		s.connCount.Add(1)
		go s.handleConn(conn, config)
	}
}

func (s *configSyncSSHServer) recordClosed() {
	s.firstCloseOnce.Do(func() { close(s.firstClosed) })
}

func (s *configSyncSSHServer) handleConn(conn net.Conn, config *ssh.ServerConfig) {
	server, channels, reqs, err := ssh.NewServerConn(conn, config)
	if err != nil {
		_ = conn.Close()
		s.recordClosed()
		return
	}
	connDone := make(chan struct{})
	var doneOnce sync.Once
	markDone := func() {
		doneOnce.Do(func() {
			close(connDone)
			s.recordClosed()
		})
	}
	go func() {
		_ = server.Wait()
		markDone()
	}()
	go ssh.DiscardRequests(reqs)
	for channel := range channels {
		ch, chReqs, err := channel.Accept()
		if err != nil {
			continue
		}
		go s.handleChannel(ch, chReqs, connDone)
	}
	_ = server.Close()
	markDone()
}

func (s *configSyncSSHServer) handleChannel(ch ssh.Channel, reqs <-chan *ssh.Request, connDone <-chan struct{}) {
	defer ch.Close()
	for req := range reqs {
		if req.Type != "shell" {
			_ = req.Reply(false, nil)
			continue
		}
		_ = req.Reply(true, nil)
		var request common.HubRequest[cbor.RawMessage]
		if cbor.NewDecoder(ch).Decode(&request) != nil {
			return
		}
		response := common.AgentResponse{}
		switch request.Action {
		case common.GetData:
			response.SystemData = &esystem.CombinedData{}
		case common.GetAgentCapabilities:
			select {
			case s.capabilitySeen <- struct{}{}:
			default:
			}
			response.Data, _ = cbor.Marshal(shared.CapabilityReport{ProtocolVersion: 1})
		case common.SyncNetworkMonitors:
			response.Data, _ = cbor.Marshal(monitor.SyncResponse{})
		case common.SyncAgentConfig:
			select {
			case s.syncSeen <- struct{}{}:
			default:
			}
			if s.holdSync.Load() {
				<-connDone
				return
			}
			var policy shared.Policy
			if cbor.Unmarshal(request.Data, &policy) == nil {
				status := shared.Status{
					AppliedVersion:      policy.Version,
					ProcessPatternsHash: shared.HashProcessPatterns(policy.ProcessPatterns),
				}
				response.Data, _ = cbor.Marshal(status)
			}
		default:
			return
		}
		if err := cbor.NewEncoder(ch).Encode(response); err != nil {
			return
		}
		_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{0}))
		return
	}
}

func waitForSSHConnectionClosed(t *testing.T, srv *configSyncSSHServer) {
	t.Helper()
	select {
	case <-srv.firstClosed:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for the SSH connection to close")
	}
}

func waitForBackgroundCapabilityRefresh(t *testing.T, sys *System, srv *configSyncSSHServer) {
	t.Helper()
	if sys.capabilitiesNeedRefresh.Load() {
		return
	}
	select {
	case <-srv.capabilitySeen:
	case <-time.After(2 * time.Second):
		t.Fatal("expected a background GetAgentCapabilities request")
	}
	waitForCapabilityRefreshIdle(t, sys)
}

func waitForConfigSyncWG(t *testing.T, sm *SystemManager) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		sm.configSyncWG.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("config sync did not finish within the timeout")
	}
}

func TestSyncAgentConfigTimeoutReleasesLock(t *testing.T) {
	overrideAgentConfigSyncTimeout(t, 50*time.Millisecond)
	sys, app := newTestSystemWithHub(t)
	sys.ctx = context.Background()
	savePendingVersionOneOverride(t, app, sys.Id)
	sys.MarkAgentConfigPending()

	deadlines := make(chan time.Duration, 1)
	sys.SetRequestFuncForTest(func(ctx context.Context, action common.WebSocketAction, _ any, _ any) error {
		if action != common.SyncAgentConfig {
			return fmt.Errorf("unexpected action %d", action)
		}
		if deadline, ok := ctx.Deadline(); ok {
			select {
			case deadlines <- time.Until(deadline):
			default:
			}
		}
		<-ctx.Done()
		return ctx.Err()
	})

	errCh := make(chan error, 1)
	go func() { errCh <- sys.SyncAgentConfigIfNeeded() }()
	var err error
	select {
	case err = <-errCh:
	case <-time.After(2 * time.Second):
		t.Fatal("SyncAgentConfigIfNeeded did not return within the bounded config sync timeout")
	}
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.True(t, sys.agentConfigPending.Load())
	select {
	case remaining := <-deadlines:
		require.Greater(t, remaining, time.Duration(0))
		require.LessOrEqual(t, remaining, 50*time.Millisecond+100*time.Millisecond)
	default:
		t.Fatal("config sync request context had no deadline")
	}

	sys.SetRequestFuncForTest(syncSuccessRequestFunc())
	require.NoError(t, sys.SyncAgentConfigIfNeeded())
	require.False(t, sys.agentConfigPending.Load())
	status, err := hubconfig.NewStore(app).GetStatus(sys.Id)
	require.NoError(t, err)
	require.Equal(t, uint64(1), status.AppliedVersion)
}

func TestUpdateBoundedWhenConfigSyncHangs(t *testing.T) {
	overrideAgentConfigSyncTimeout(t, 50*time.Millisecond)
	sys, app := newTestSystemWithHub(t)
	sys.ctx = context.Background()
	savePendingVersionOneOverride(t, app, sys.Id)
	sys.MarkAgentConfigPending()
	attachConfigSyncWS(t, sys)

	sys.SetRequestFuncForTest(func(ctx context.Context, action common.WebSocketAction, _ any, dest any) error {
		switch action {
		case common.SyncAgentConfig:
			<-ctx.Done()
			return ctx.Err()
		case common.GetAgentCapabilities:
			*(dest.(*shared.CapabilityReport)) = shared.CapabilityReport{ProtocolVersion: 1}
			return nil
		default:
			return nil
		}
	})

	start := time.Now()
	errCh := make(chan error, 1)
	go func() { errCh <- sys.update() }()
	var err error
	select {
	case err = <-errCh:
	case <-time.After(2 * time.Second):
		t.Fatal("update() did not return within the bounded config sync timeout")
	}
	require.True(t, err == nil || errors.Is(err, context.DeadlineExceeded))
	require.Less(t, time.Since(start), 2*time.Second)
	require.True(t, sys.agentConfigPending.Load())
	waitForCapabilityRefreshIdle(t, sys)
}

func TestUpdateBoundedWhenSSHSyncHangs(t *testing.T) {
	overrideAgentConfigSyncTimeout(t, 50*time.Millisecond)
	sys, app := newTestSystemWithHub(t)
	sys.ctx = context.Background()
	sys.setAgentVersion(semver.MustParse("0.22.0"))
	sys.manager.zfsFetchMap = expirymap.New[zfsFetchState](time.Hour)
	t.Cleanup(sys.manager.zfsFetchMap.StopCleaner)
	savePendingVersionOneOverride(t, app, sys.Id)
	sys.MarkAgentConfigPending()

	srv := startConfigSyncSSHServer(t, true)
	sys.Host, sys.Port = srv.host, srv.port
	sys.manager.sshConfig = &ssh.ClientConfig{User: "test", HostKeyCallback: ssh.InsecureIgnoreHostKey(), Timeout: time.Second}
	t.Cleanup(func() {
		_ = srv.listener.Close()
		sys.closeSSHConnection()
	})

	start := time.Now()
	errCh := make(chan error, 1)
	go func() { errCh <- sys.update() }()
	var err error
	select {
	case err = <-errCh:
	case <-time.After(2 * time.Second):
		t.Fatal("update() did not return within the bounded config sync timeout over SSH")
	}
	require.True(t, err == nil || errors.Is(err, context.DeadlineExceeded))
	require.Less(t, time.Since(start), 2*time.Second)
	require.True(t, sys.agentConfigPending.Load())
	waitForSSHConnectionClosed(t, srv)
	waitForBackgroundCapabilityRefresh(t, sys, srv)
}

func TestSyncAgentConfigConcurrentWaiterBounded(t *testing.T) {
	overrideAgentConfigSyncTimeout(t, 50*time.Millisecond)
	sys, app := newTestSystemWithHub(t)
	sys.ctx = context.Background()
	savePendingVersionOneOverride(t, app, sys.Id)
	sys.MarkAgentConfigPending()

	firstStarted := make(chan struct{})
	var calls atomic.Int32
	sys.SetRequestFuncForTest(func(ctx context.Context, action common.WebSocketAction, _ any, _ any) error {
		if action != common.SyncAgentConfig {
			return fmt.Errorf("unexpected action %d", action)
		}
		if calls.Add(1) == 1 {
			close(firstStarted)
		}
		<-ctx.Done()
		return ctx.Err()
	})

	errCh := make(chan error, 2)
	go func() { errCh <- sys.SyncAgentConfigIfNeeded() }()
	select {
	case <-firstStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("first config sync did not start")
	}
	go func() { errCh <- sys.SyncAgentConfigIfNeeded() }()
	for range 2 {
		select {
		case err := <-errCh:
			require.ErrorIs(t, err, context.DeadlineExceeded)
		case <-time.After(2 * time.Second):
			t.Fatal("config sync waiters did not return within the bounded timeout")
		}
	}
	require.True(t, sys.agentConfigPending.Load())

	sys.SetRequestFuncForTest(syncSuccessRequestFunc())
	require.NoError(t, sys.SyncAgentConfigIfNeeded())
	require.False(t, sys.agentConfigPending.Load())
	status, err := hubconfig.NewStore(app).GetStatus(sys.Id)
	require.NoError(t, err)
	require.Equal(t, uint64(1), status.AppliedVersion)
}

func TestSyncAgentConfigAPIPathTimeout(t *testing.T) {
	overrideAgentConfigSyncTimeout(t, 50*time.Millisecond)
	base, app := newTestSystemWithHub(t)
	savePendingVersionOneOverride(t, app, base.Id)

	sm := NewSystemManager(stubHub{app})
	t.Cleanup(sm.cancel)
	t.Cleanup(sm.smartFetchMap.StopCleaner)
	t.Cleanup(sm.zfsFetchMap.StopCleaner)
	sys := &System{Id: base.Id, manager: sm, ctx: context.Background()}
	sm.systems.Set(sys.Id, sys)

	deadlines := make(chan time.Duration, 1)
	var deadlineOnce sync.Once
	sys.SetRequestFuncForTest(func(ctx context.Context, action common.WebSocketAction, _ any, _ any) error {
		if action != common.SyncAgentConfig {
			return fmt.Errorf("unexpected action %d", action)
		}
		if deadline, ok := ctx.Deadline(); ok {
			deadlineOnce.Do(func() {
				deadlines <- time.Until(deadline)
			})
		}
		<-ctx.Done()
		return ctx.Err()
	})

	sm.SyncAgentConfig(sys.Id)
	waitForConfigSyncWG(t, sm)
	select {
	case remaining := <-deadlines:
		require.Greater(t, remaining, time.Duration(0))
		require.LessOrEqual(t, remaining, agentConfigSyncTimeout+100*time.Millisecond)
	default:
		t.Fatal("config sync request context had no deadline")
	}
	require.True(t, sys.agentConfigPending.Load())

	sys.SetRequestFuncForTest(syncSuccessRequestFunc())
	sm.SyncAgentConfig(sys.Id)
	waitForConfigSyncWG(t, sm)
	status, err := hubconfig.NewStore(app).GetStatus(sys.Id)
	require.NoError(t, err)
	require.Equal(t, uint64(1), status.AppliedVersion)
	require.False(t, sys.agentConfigPending.Load())
}

func TestAgentConfigSyncTimeoutDefault(t *testing.T) {
	require.Equal(t, 5*time.Second, agentConfigSyncTimeout)
}
