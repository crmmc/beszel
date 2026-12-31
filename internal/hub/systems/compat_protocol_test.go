//go:build testing

package systems

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/blang/semver"
	"github.com/fxamacker/cbor/v2"
	"github.com/henrygd/beszel/internal/common"
	shared "github.com/henrygd/beszel/internal/entities/agentconfig"
	esystem "github.com/henrygd/beszel/internal/entities/system"
	"github.com/henrygd/beszel/internal/entities/zfs"
	hubconfig "github.com/henrygd/beszel/internal/hub/agentconfig"
	"github.com/henrygd/beszel/internal/hub/expirymap"
	"github.com/henrygd/beszel/internal/hub/ws"
	"github.com/lxzan/gws"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/ssh"
)

// legacyForkCombinedPayload builds the pre-merge fork wire map: Processes at
// key 5 (map) and container State at key 11 (text string).
func legacyForkCombinedPayload() map[int]any {
	return map[int]any{
		2: []any{map[int]any{0: "web", 6: "Up 2 hours", 11: "running"}},
		5: map[string]bool{"nginx": true},
	}
}

// legacyForkWSAgent answers GetData with a raw pre-merge fork AgentResponse.
type legacyForkWSAgent struct {
	gws.BuiltinEventHandler
	requests chan common.DataRequestOptions
}

func (a *legacyForkWSAgent) OnMessage(conn *gws.Conn, message *gws.Message) {
	defer message.Close()
	var req common.HubRequest[cbor.RawMessage]
	if err := cbor.Unmarshal(message.Bytes(), &req); err != nil || req.Action != common.GetData {
		return
	}
	if a.requests != nil {
		var options common.DataRequestOptions
		_ = cbor.Unmarshal(req.Data, &options)
		a.requests <- options
	}
	response := map[int]any{1: legacyForkCombinedPayload()}
	if req.Id != nil {
		response[0] = *req.Id
	}
	raw, _ := cbor.Marshal(response)
	_ = conn.WriteMessage(gws.OpcodeBinary, raw)
}

// newFakeWSAgentConn starts a hub-side WebSocket connection to a fake agent.
func newFakeWSAgentConn(t *testing.T, agent gws.Event, agentVersion string) *ws.WsConn {
	t.Helper()
	connections := make(chan *ws.WsConn, 1)
	upgrader := gws.NewUpgrader(&ws.Handler{}, nil)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r)
		if err != nil {
			t.Error(err)
			return
		}
		wsConn := ws.NewWsConnection(conn, semver.MustParse(agentVersion))
		conn.Session().Store("wsConn", wsConn)
		connections <- wsConn
		conn.ReadLoop()
	}))
	t.Cleanup(server.Close)

	conn, _, err := gws.NewClient(agent, &gws.ClientOption{Addr: "ws" + strings.TrimPrefix(server.URL, "http")})
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.NetConn().Close() })
	go conn.ReadLoop()

	select {
	case wsConn := <-connections:
		return wsConn
	case <-time.After(3 * time.Second):
		t.Fatal("websocket connection was not established")
		return nil
	}
}

func TestFetchDataFromAgentDecodesLegacyForkPayload(t *testing.T) {
	t.Setenv("BESZEL_HUB_DISABLE_SSH", "true")
	wsConn := newFakeWSAgentConn(t, &legacyForkWSAgent{}, "0.18.7")
	sys := &System{WsConn: wsConn}

	data, err := sys.fetchDataFromAgent(common.DataRequestOptions{})
	require.NoError(t, err)
	require.Len(t, data.Containers, 1)
	assert.Equal(t, "web", data.Containers[0].Name)
	assert.Equal(t, "running", data.Containers[0].State)
	assert.Equal(t, map[string]bool{"nginx": true}, data.Processes)
	assert.False(t, data.SystemdServicesUpdated)
}

func TestUpdateDoesNotMarkDownForLegacyForkPayload(t *testing.T) {
	t.Setenv("BESZEL_HUB_DISABLE_SSH", "true")
	sys, app := newTestSystemWithHub(t)
	sys.ctx = context.Background()
	sys.Status = up
	record, err := app.FindRecordById("systems", sys.Id)
	require.NoError(t, err)
	record.Set("status", up)
	require.NoError(t, app.SaveNoValidate(record))

	sys.WsConn = newFakeWSAgentConn(t, &legacyForkWSAgent{}, "0.18.7")

	err = sys.update()
	require.NoError(t, err)
	require.True(t, sys.setDownOnUpdateError(err))

	record, err = app.FindRecordById("systems", sys.Id)
	require.NoError(t, err)
	assert.Equal(t, up, record.GetString("status"))
}

// sshTestRequest captures a HubRequest received by the loopback SSH agent fixture.
type sshTestRequest struct {
	action common.WebSocketAction
	data   cbor.RawMessage
}

// sshTestHost is a loopback SSH server that imitates an agent for hub tests.
type sshTestHost struct {
	listener net.Listener
	requests chan sshTestRequest
}

func startSSHTestHost(t *testing.T, serverVersion string, respond func(common.HubRequest[cbor.RawMessage]) common.AgentResponse) *sshTestHost {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	signer, err := ssh.NewSignerFromKey(key)
	require.NoError(t, err)
	config := &ssh.ServerConfig{NoClientAuth: true, ServerVersion: serverVersion}
	config.AddHostKey(signer)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })

	host := &sshTestHost{listener: listener, requests: make(chan sshTestRequest, 32)}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				serverConn, channels, reqs, err := ssh.NewServerConn(conn, config)
				if err != nil {
					_ = conn.Close()
					return
				}
				defer serverConn.Close()
				go ssh.DiscardRequests(reqs)
				for channel := range channels {
					ch, chReqs, err := channel.Accept()
					if err != nil {
						return
					}
					go func() {
						defer ch.Close()
						for req := range chReqs {
							if req.Type != "shell" {
								_ = req.Reply(false, nil)
								continue
							}
							_ = req.Reply(true, nil)
							var request common.HubRequest[cbor.RawMessage]
							if cbor.NewDecoder(ch).Decode(&request) != nil {
								return
							}
							host.requests <- sshTestRequest{action: request.Action, data: bytes.Clone(request.Data)}
							response := respond(request)
							_ = cbor.NewEncoder(ch).Encode(response)
							_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{0}))
							return
						}
					}()
				}
			}()
		}
	}()
	return host
}

func TestDataRequestOptionsMarkerOnFetch(t *testing.T) {
	t.Run("websocket", func(t *testing.T) {
		agent := &legacyForkWSAgent{requests: make(chan common.DataRequestOptions, 1)}
		wsConn := newFakeWSAgentConn(t, agent, "0.22.0")
		sys := &System{WsConn: wsConn}

		_, err := sys.fetchDataFromAgent(common.DataRequestOptions{})
		require.NoError(t, err)
		options := <-agent.requests
		assert.Equal(t, common.CombinedDataVersionModern, options.CombinedDataVersion)
	})

	t.Run("ssh", func(t *testing.T) {
		sys, _ := newTestSystemWithHub(t)
		sys.manager.zfsFetchMap = expirymap.New[zfsFetchState](time.Hour)
		t.Cleanup(sys.manager.zfsFetchMap.StopCleaner)
		sys.ctx = context.Background()

		host := startSSHTestHost(t, "SSH-2.0-beszel_0.22.0", func(common.HubRequest[cbor.RawMessage]) common.AgentResponse {
			return common.AgentResponse{SystemData: &esystem.CombinedData{}}
		})
		var err error
		sys.Host, sys.Port, err = net.SplitHostPort(host.listener.Addr().String())
		require.NoError(t, err)
		sys.manager.sshConfig = &ssh.ClientConfig{User: "test", HostKeyCallback: ssh.InsecureIgnoreHostKey(), Timeout: time.Second}
		t.Cleanup(sys.closeSSHConnection)

		_, err = sys.fetchDataFromAgent(common.DataRequestOptions{})
		require.NoError(t, err)

		request := <-host.requests
		assert.Equal(t, common.GetData, request.action)
		var options common.DataRequestOptions
		require.NoError(t, cbor.Unmarshal(request.data, &options))
		assert.Equal(t, common.CombinedDataVersionModern, options.CombinedDataVersion)
	})
}

// nextSSHRequest returns the next request captured by the loopback SSH agent.
func nextSSHRequest(t *testing.T, host *sshTestHost) sshTestRequest {
	t.Helper()
	select {
	case request := <-host.requests:
		return request
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for SSH request")
		return sshTestRequest{}
	}
}

// newLoopbackSSHSystem wires a test system to a loopback SSH agent fixture.
func newLoopbackSSHSystem(t *testing.T, serverVersion string, respond func(common.HubRequest[cbor.RawMessage]) common.AgentResponse) (*System, *sshTestHost) {
	t.Helper()
	sys, _ := newTestSystemWithHub(t)
	sys.manager.zfsFetchMap = expirymap.New[zfsFetchState](time.Hour)
	t.Cleanup(sys.manager.zfsFetchMap.StopCleaner)
	sys.ctx = context.Background()

	host := startSSHTestHost(t, serverVersion, respond)
	var err error
	sys.Host, sys.Port, err = net.SplitHostPort(host.listener.Addr().String())
	require.NoError(t, err)
	sys.manager.sshConfig = &ssh.ClientConfig{
		User:            "test",
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         time.Second,
	}
	t.Cleanup(sys.closeSSHConnection)
	return sys, host
}

type recordedLog struct {
	level   slog.Level
	message string
	attrs   map[string]string
}

type captureLogHandler struct {
	mu      sync.Mutex
	records []recordedLog
}

func (h *captureLogHandler) Enabled(context.Context, slog.Level) bool { return true }

func (h *captureLogHandler) Handle(_ context.Context, record slog.Record) error {
	attrs := make(map[string]string, record.NumAttrs())
	record.Attrs(func(attr slog.Attr) bool {
		if attr.Value.Kind() == slog.KindAny {
			attrs[attr.Key] = fmt.Sprint(attr.Value.Any())
		} else {
			attrs[attr.Key] = attr.Value.String()
		}
		return true
	})
	h.mu.Lock()
	h.records = append(h.records, recordedLog{level: record.Level, message: record.Message, attrs: attrs})
	h.mu.Unlock()
	return nil
}

func (h *captureLogHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *captureLogHandler) WithGroup(string) slog.Handler      { return h }

func (h *captureLogHandler) hasWarnContaining(parts ...string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, record := range h.records {
		if record.level != slog.LevelWarn {
			continue
		}
		text := record.message
		for _, value := range record.attrs {
			text += " " + value
		}
		matched := true
		for _, part := range parts {
			if !strings.Contains(text, part) {
				matched = false
				break
			}
		}
		if matched {
			return true
		}
	}
	return false
}

func (h *captureLogHandler) text() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	var builder strings.Builder
	for _, record := range h.records {
		builder.WriteString(record.message)
		for key, value := range record.attrs {
			builder.WriteString(" " + key + "=" + value)
		}
		builder.WriteString("\n")
	}
	return builder.String()
}

type loggingStubHub struct {
	stubHub
	logger *slog.Logger
}

func (h loggingStubHub) Logger() *slog.Logger { return h.logger }

type sshKeyStubHub struct {
	stubHub
	signer ssh.Signer
}

func (h sshKeyStubHub) GetSSHKey(string) (ssh.Signer, error) { return h.signer, nil }

func TestSyncAgentConfigActionSelection(t *testing.T) {
	cases := []struct {
		name    string
		version string
		want    common.WebSocketAction
	}{
		{name: "0.18.7 legacy", version: "0.18.7", want: common.SyncAgentConfigLegacy},
		{name: "0.18.8 boundary", version: "0.18.8", want: common.SyncAgentConfigLegacy},
		{name: "0.18.9 boundary", version: "0.18.9", want: common.SyncAgentConfig},
		{name: "0.22.0 modern", version: "0.22.0", want: common.SyncAgentConfig},
		{name: "zero version fake", want: common.SyncAgentConfig},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sys, _ := newTestSystemWithHub(t)
			sys.ctx = context.Background()
			store := hubconfig.NewStore(sys.manager.hub)
			require.NoError(t, store.SaveOverride(sys.Id, &shared.Policy{Version: 3}))
			if tc.version != "" {
				sys.setAgentVersion(semver.MustParse(tc.version))
			}
			var actions []common.WebSocketAction
			sys.SetRequestFuncForTest(func(_ context.Context, action common.WebSocketAction, _ any, dest any) error {
				actions = append(actions, action)
				*(dest.(*shared.Status)) = shared.Status{AppliedVersion: 3}
				return nil
			})

			require.NoError(t, sys.SyncAgentConfig(context.Background()))
			assert.Equal(t, []common.WebSocketAction{tc.want}, actions)
		})
	}
}

func TestSyncAgentConfigRetriesLegacyActionOnZeroVersionSSH(t *testing.T) {
	appliedStatus := shared.Status{
		AppliedVersion: 5,
		Collectors:     []shared.CollectorStatus{{Name: shared.CollectorDocker, State: shared.StateApplied}},
	}
	statusData, err := cbor.Marshal(appliedStatus)
	require.NoError(t, err)

	sys, host := newLoopbackSSHSystem(t, "SSH-2.0-beszel_0.18.7", func(req common.HubRequest[cbor.RawMessage]) common.AgentResponse {
		switch req.Action {
		case common.SyncAgentConfig:
			return common.AgentResponse{Error: "unknown action: 11"}
		case common.SyncAgentConfigLegacy:
			return common.AgentResponse{Data: statusData}
		default:
			return common.AgentResponse{Error: "unexpected action"}
		}
	})
	store := hubconfig.NewStore(sys.manager.hub)
	policy := shared.Policy{Version: 5, Collectors: []shared.CollectorPolicy{{Name: shared.CollectorDocker, Enabled: true, IntervalSeconds: 60}}}
	require.NoError(t, store.SaveOverride(sys.Id, &policy))
	require.True(t, sys.getAgentVersion().EQ(semver.Version{}))
	sys.MarkAgentConfigPending()

	require.NoError(t, sys.SyncAgentConfig(context.Background()))

	first := nextSSHRequest(t, host)
	assert.Equal(t, common.SyncAgentConfig, first.action)
	var sent shared.Policy
	require.NoError(t, cbor.Unmarshal(first.data, &sent))
	assert.Equal(t, policy.Version, sent.Version)

	second := nextSSHRequest(t, host)
	assert.Equal(t, common.SyncAgentConfigLegacy, second.action)
	require.NoError(t, cbor.Unmarshal(second.data, &sent))
	assert.Equal(t, policy.Version, sent.Version)

	select {
	case extra := <-host.requests:
		t.Fatalf("unexpected extra request: action %d", extra.action)
	default:
	}

	status, err := store.GetStatus(sys.Id)
	require.NoError(t, err)
	assert.Equal(t, uint64(5), status.AppliedVersion)
	require.NotEmpty(t, status.Collectors)
	assert.NotEqual(t, shared.StateUnsupported, status.Collectors[0].State)
	assert.False(t, sys.agentConfigPending.Load())
}

func TestSyncAgentConfigRetryFailureBranches(t *testing.T) {
	t.Run("retry unsupported is terminal", func(t *testing.T) {
		sys, host := newLoopbackSSHSystem(t, "SSH-2.0-beszel_0.18.7", func(req common.HubRequest[cbor.RawMessage]) common.AgentResponse {
			switch req.Action {
			case common.SyncAgentConfig:
				return common.AgentResponse{Error: "unknown action: 11"}
			case common.SyncAgentConfigLegacy:
				return common.AgentResponse{Error: "unsupported action"}
			default:
				return common.AgentResponse{Error: "unexpected action"}
			}
		})
		store := hubconfig.NewStore(sys.manager.hub)
		policy := shared.Policy{Version: 6, Collectors: []shared.CollectorPolicy{{Name: shared.CollectorDocker, Enabled: true, IntervalSeconds: 60}}}
		require.NoError(t, store.SaveOverride(sys.Id, &policy))
		sys.MarkAgentConfigPending()

		require.NoError(t, sys.SyncAgentConfig(context.Background()))

		first := nextSSHRequest(t, host)
		assert.Equal(t, common.SyncAgentConfig, first.action)
		second := nextSSHRequest(t, host)
		assert.Equal(t, common.SyncAgentConfigLegacy, second.action)
		select {
		case extra := <-host.requests:
			t.Fatalf("expected a single action-6 retry, got extra action %d", extra.action)
		default:
		}

		status, err := store.GetStatus(sys.Id)
		require.NoError(t, err)
		assert.Equal(t, uint64(6), status.AppliedVersion)
		require.NotEmpty(t, status.Collectors)
		assert.Equal(t, shared.StateUnsupported, status.Collectors[0].State)
		assert.False(t, sys.agentConfigPending.Load())
	})

	t.Run("retry non-unsupported error keeps pending", func(t *testing.T) {
		sys, host := newLoopbackSSHSystem(t, "SSH-2.0-beszel_0.18.7", func(req common.HubRequest[cbor.RawMessage]) common.AgentResponse {
			switch req.Action {
			case common.SyncAgentConfig:
				return common.AgentResponse{Error: "unknown action: 11"}
			case common.SyncAgentConfigLegacy:
				return common.AgentResponse{Error: "i/o timeout"}
			default:
				return common.AgentResponse{Error: "unexpected action"}
			}
		})
		store := hubconfig.NewStore(sys.manager.hub)
		policy := shared.Policy{Version: 7, Collectors: []shared.CollectorPolicy{{Name: shared.CollectorDocker, Enabled: true, IntervalSeconds: 60}}}
		require.NoError(t, store.SaveOverride(sys.Id, &policy))
		sys.MarkAgentConfigPending()

		err := sys.SyncAgentConfig(context.Background())
		require.Error(t, err)
		assert.Contains(t, err.Error(), "i/o timeout")

		first := nextSSHRequest(t, host)
		assert.Equal(t, common.SyncAgentConfig, first.action)
		second := nextSSHRequest(t, host)
		assert.Equal(t, common.SyncAgentConfigLegacy, second.action)

		status, err := store.GetStatus(sys.Id)
		require.NoError(t, err)
		assert.Empty(t, status.Collectors, "no terminal unsupported status may be saved")
		assert.True(t, sys.agentConfigPending.Load(), "pending policy must be retained for retry")
	})
}

func TestFetchAndSaveZfsPoolsRejectsKnownLegacyAgent(t *testing.T) {
	for _, version := range []string{"0.18.7", "0.18.8"} {
		t.Run(version, func(t *testing.T) {
			sys, app := newTestSystemWithHub(t)
			sys.manager.zfsFetchMap = expirymap.New[zfsFetchState](time.Hour)
			t.Cleanup(sys.manager.zfsFetchMap.StopCleaner)
			sys.ctx = context.Background()
			capture := &captureLogHandler{}
			sys.manager.hub = loggingStubHub{stubHub: stubHub{app}, logger: slog.New(capture)}
			sys.setAgentVersion(semver.MustParse(version))
			requests := 0
			sys.SetRequestFuncForTest(func(context.Context, common.WebSocketAction, any, any) error {
				requests++
				return nil
			})

			err := sys.FetchAndSaveZfsPools(false)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "unsupported")
			assert.Contains(t, err.Error(), "before 0.18.9")
			assert.Equal(t, 0, requests)
			assert.True(t, capture.hasWarnContaining(sys.Id, "unsupported", "before 0.18.9"),
				"expected Warn record with system id and unsupported reason, got: %s", capture.text())
		})
	}
}

func TestFetchAndSaveZfsPoolsResolvesVersionBeforeLegacySSH(t *testing.T) {
	emptyZfsData, err := cbor.Marshal(zfs.ZfsData{})
	require.NoError(t, err)

	sys, host := newLoopbackSSHSystem(t, "SSH-2.0-beszel_0.18.7", func(common.HubRequest[cbor.RawMessage]) common.AgentResponse {
		return common.AgentResponse{Data: emptyZfsData}
	})
	require.True(t, sys.getAgentVersion().EQ(semver.Version{}))

	err = sys.FetchAndSaveZfsPools(false)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unsupported")
	assert.Contains(t, err.Error(), "before 0.18.9")
	assert.True(t, sys.getAgentVersion().EQ(semver.MustParse("0.18.7")))
	select {
	case request := <-host.requests:
		t.Fatalf("known old agent must not receive an action request, got action %d", request.action)
	default:
	}
}

func TestFetchAndSaveZfsPoolsResolvesSupportedVersionViaSSH(t *testing.T) {
	zfsData, err := cbor.Marshal(zfs.ZfsData{Complete: true, Pools: []*zfs.PoolDetail{{Name: "tank", Health: "ONLINE"}}})
	require.NoError(t, err)

	sys, host := newLoopbackSSHSystem(t, "SSH-2.0-beszel_0.22.0", func(common.HubRequest[cbor.RawMessage]) common.AgentResponse {
		return common.AgentResponse{Data: zfsData}
	})
	require.True(t, sys.getAgentVersion().EQ(semver.Version{}))

	require.NoError(t, sys.FetchAndSaveZfsPools(false))
	assert.True(t, sys.supportsZfsData())
	request := nextSSHRequest(t, host)
	assert.Equal(t, common.GetZfsData, request.action)
}

func TestFetchAndSaveZfsPoolsNilSSHConfigLazilyBuildsConfig(t *testing.T) {
	zfsData, err := cbor.Marshal(zfs.ZfsData{Complete: true, Pools: []*zfs.PoolDetail{{Name: "tank"}}})
	require.NoError(t, err)

	sys, app := newTestSystemWithHub(t)
	sys.manager.zfsFetchMap = expirymap.New[zfsFetchState](time.Hour)
	t.Cleanup(sys.manager.zfsFetchMap.StopCleaner)
	sys.ctx = context.Background()

	_, key, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	signer, err := ssh.NewSignerFromKey(key)
	require.NoError(t, err)
	sys.manager.hub = sshKeyStubHub{stubHub: stubHub{app}, signer: signer}

	host := startSSHTestHost(t, "SSH-2.0-beszel_0.22.0", func(common.HubRequest[cbor.RawMessage]) common.AgentResponse {
		return common.AgentResponse{Data: zfsData}
	})
	sys.Host, sys.Port, err = net.SplitHostPort(host.listener.Addr().String())
	require.NoError(t, err)
	require.Nil(t, sys.manager.sshConfig, "sshConfig must start nil to exercise lazy creation")
	t.Cleanup(sys.closeSSHConnection)

	require.NoError(t, sys.FetchAndSaveZfsPools(false))
	assert.NotNil(t, sys.manager.sshConfig, "nil sshConfig must not skip version resolution; it is lazily built")
	assert.True(t, sys.supportsZfsData())
	request := nextSSHRequest(t, host)
	assert.Equal(t, common.GetZfsData, request.action)
}

type sshKeyCountingHub struct {
	stubHub
	calls int
}

func (h *sshKeyCountingHub) GetSSHKey(string) (ssh.Signer, error) {
	h.calls++
	return nil, errors.New("unexpected SSH config build")
}

func TestFetchAndSaveZfsPoolsZeroVersionRequestFuncSkipsDial(t *testing.T) {
	sys, app := newTestSystemWithHub(t)
	sys.manager.zfsFetchMap = expirymap.New[zfsFetchState](time.Hour)
	t.Cleanup(sys.manager.zfsFetchMap.StopCleaner)
	sys.ctx = context.Background()
	hub := &sshKeyCountingHub{stubHub: stubHub{app}}
	sys.manager.hub = hub

	var actions []common.WebSocketAction
	sys.SetRequestFuncForTest(func(_ context.Context, action common.WebSocketAction, _ any, dest any) error {
		actions = append(actions, action)
		*(dest.(*zfs.ZfsData)) = zfs.ZfsData{}
		return nil
	})

	err := sys.FetchAndSaveZfsPools(false)
	require.ErrorIs(t, err, errIncompleteZfsData)
	assert.Equal(t, []common.WebSocketAction{common.GetZfsData}, actions)
	assert.Equal(t, 0, hub.calls, "requestFunc must skip SSH version resolution and dialing")
}

func TestFetchAndSaveZfsPoolsZeroVersionUnreachableSSHLeavesZeroVersion(t *testing.T) {
	sys, _ := newTestSystemWithHub(t)
	sys.manager.zfsFetchMap = expirymap.New[zfsFetchState](time.Hour)
	t.Cleanup(sys.manager.zfsFetchMap.StopCleaner)
	sys.ctx = context.Background()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := listener.Addr().String()
	require.NoError(t, listener.Close())
	sys.Host, sys.Port, err = net.SplitHostPort(addr)
	require.NoError(t, err)
	sys.manager.sshConfig = &ssh.ClientConfig{
		User:            "test",
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         time.Second,
	}
	t.Cleanup(sys.closeSSHConnection)

	err = sys.FetchAndSaveZfsPools(false)
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "unsupported")
	assert.True(t, sys.getAgentVersion().EQ(semver.Version{}))
}

func TestFetchAndSaveZfsPoolsAllowsKnownSupportedAgent(t *testing.T) {
	for _, version := range []string{"0.18.9", "0.22.0"} {
		t.Run(version, func(t *testing.T) {
			sys, _ := newTestSystemWithHub(t)
			sys.manager.zfsFetchMap = expirymap.New[zfsFetchState](time.Hour)
			t.Cleanup(sys.manager.zfsFetchMap.StopCleaner)
			sys.ctx = context.Background()
			sys.setAgentVersion(semver.MustParse(version))

			var actions []common.WebSocketAction
			sys.SetRequestFuncForTest(func(_ context.Context, action common.WebSocketAction, _ any, dest any) error {
				actions = append(actions, action)
				*(dest.(*zfs.ZfsData)) = zfs.ZfsData{Complete: true, Pools: []*zfs.PoolDetail{{Name: "tank"}}}
				return nil
			})

			require.NoError(t, sys.FetchAndSaveZfsPools(false))
			assert.Equal(t, []common.WebSocketAction{common.GetZfsData}, actions)
		})
	}
}

func TestFetchAndSaveZfsPoolsAllowsZeroVersionFake(t *testing.T) {
	sys := &System{}
	var actions []common.WebSocketAction
	sys.SetRequestFuncForTest(func(_ context.Context, action common.WebSocketAction, _ any, dest any) error {
		actions = append(actions, action)
		return nil
	})

	err := sys.FetchAndSaveZfsPools(false)
	require.ErrorIs(t, err, errIncompleteZfsData)
	assert.Equal(t, []common.WebSocketAction{common.GetZfsData}, actions)
}

func TestSyncAgentConfigKnownUpstreamAgentNoRetry(t *testing.T) {
	sys, _ := newTestSystemWithHub(t)
	sys.ctx = context.Background()
	store := hubconfig.NewStore(sys.manager.hub)
	require.NoError(t, store.SaveOverride(sys.Id, &shared.Policy{
		Version:    9,
		Collectors: []shared.CollectorPolicy{{Name: shared.CollectorDocker, Enabled: true, IntervalSeconds: 60}},
	}))
	sys.setAgentVersion(semver.MustParse("0.22.0"))
	var actions []common.WebSocketAction
	sys.SetRequestFuncForTest(func(_ context.Context, action common.WebSocketAction, _ any, _ any) error {
		actions = append(actions, action)
		return errors.New("unknown action: 11")
	})

	require.NoError(t, sys.SyncAgentConfig(context.Background()))
	assert.Equal(t, []common.WebSocketAction{common.SyncAgentConfig}, actions, "known upstream agent must not retry action 6")
	status, err := store.GetStatus(sys.Id)
	require.NoError(t, err)
	require.NotEmpty(t, status.Collectors)
	assert.Equal(t, shared.StateUnsupported, status.Collectors[0].State)
}
