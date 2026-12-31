package agent

import (
	"log/slog"
	"strings"

	"github.com/blang/semver"
	"github.com/fxamacker/cbor/v2"
	"github.com/henrygd/beszel"
	"github.com/henrygd/beszel/agent/utils"
	"github.com/henrygd/beszel/internal/common"
	shared "github.com/henrygd/beszel/internal/entities/agentconfig"
	"github.com/henrygd/beszel/internal/entities/container"
	"github.com/henrygd/beszel/internal/entities/system"
	"github.com/henrygd/beszel/internal/entities/systemd"
)

// hubDataFormat is the CombinedData wire layout selected for a connected hub.
type hubDataFormat uint8

const (
	// hubDataFormatUnknown emits the safe layout, omitting the colliding keys
	// 5 and 11 so both old and new peers decode successfully.
	hubDataFormatUnknown hubDataFormat = iota
	// hubDataFormatModern is the current merged/upstream layout.
	hubDataFormatModern
	// hubDataFormatLegacyFork is the pre-merge fork layout.
	hubDataFormatLegacyFork
)

func (f hubDataFormat) String() string {
	switch f {
	case hubDataFormatModern:
		return "modern"
	case hubDataFormatLegacyFork:
		return "legacy-fork"
	default:
		return "unknown"
	}
}

// hubFormatFromSSHVersion selects the CombinedData layout for an SSH hub.
func hubFormatFromSSHVersion(v semver.Version) hubDataFormat {
	if v.LT(beszel.MinVersionCombinedDataModern) {
		return hubDataFormatLegacyFork
	}
	return hubDataFormatModern
}

// hubFormatFromEnv returns an operator-forced WebSocket layout from HUB_FORMAT
// (or BESZEL_AGENT_HUB_FORMAT). Pre-merge fork hubs that never send a policy or
// CombinedDataVersion marker stay on the safe layout; setting legacy-fork keeps
// their container State and Processes fields populated.
func hubFormatFromEnv() (hubDataFormat, bool) {
	value, exists := utils.GetEnv("HUB_FORMAT")
	if !exists {
		return hubDataFormatUnknown, false
	}
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "auto", "unknown":
		return hubDataFormatUnknown, false
	case "legacy-fork", "legacy":
		return hubDataFormatLegacyFork, true
	case "modern":
		return hubDataFormatModern, true
	default:
		slog.Warn("Ignoring invalid HUB_FORMAT", "value", value, "expected", "legacy-fork or modern")
		return hubDataFormatUnknown, false
	}
}

func newWebSocketHubFormatTracker() hubFormatTracker {
	tracker := newHubFormatTracker("ws")
	if format, ok := hubFormatFromEnv(); ok {
		tracker.apply(format)
	}
	return tracker
}

// learnHubDataFormat returns the format implied by a verified hub request, or
// current when the request carries no format signal.
func learnHubDataFormat(current hubDataFormat, action common.WebSocketAction, data []byte, options common.DataRequestOptions) hubDataFormat {
	switch {
	case action == common.GetData:
		if options.CombinedDataVersion == common.CombinedDataVersionModern {
			return hubDataFormatModern
		}
	case action == common.GetZfsData:
		switch classifyAction6Payload(data) {
		case action6LegacyConfig:
			return hubDataFormatLegacyFork
		case action6ZFS:
			return hubDataFormatModern
		}
	case action >= common.SyncNetworkMonitors && action <= common.GetAgentCapabilities:
		return hubDataFormatModern
	}
	return current
}

type action6Kind uint8

const (
	action6LegacyConfig action6Kind = iota // legacy Policy payload
	action6ZFS                             // valid ZfsDataRequest payload
	action6Malformed                       // neither valid legacy nor valid ZFS payload
)

// classifyAction6Payload distinguishes the legacy SyncAgentConfig Policy from
// ZfsDataRequest payloads because action 6 is shared between them.
func classifyAction6Payload(data []byte) action6Kind {
	if len(data) == 0 || isCBORNull(data) {
		return action6ZFS
	}
	var request map[uint64]cbor.RawMessage
	if err := cbor.Unmarshal(data, &request); err != nil {
		return action6Malformed
	}
	if len(request) == 0 {
		return action6ZFS
	}
	rawKeyZero, ok := request[0]
	if !ok {
		return action6Malformed
	}
	var force bool
	if err := cbor.Unmarshal(rawKeyZero, &force); err == nil {
		return action6ZFS
	}
	var version uint64
	if err := cbor.Unmarshal(rawKeyZero, &version); err == nil {
		var policy shared.Policy
		if err := cbor.Unmarshal(data, &policy); err == nil {
			return action6LegacyConfig
		}
	}
	return action6Malformed
}

func isLegacySyncAgentConfigRequest(data []byte) bool {
	return classifyAction6Payload(data) == action6LegacyConfig
}

func isCBORNull(data []byte) bool {
	return len(data) == 1 && data[0] == 0xf6
}

// legacyForkContainerStats is the pre-merge fork container wire schema: State
// at key 11, without UpdateAvailable, Stack, or DiskIO.
type legacyForkContainerStats struct {
	Name        string                 `cbor:"0,keyasint"`
	Cpu         float64                `cbor:"1,keyasint"`
	Mem         float64                `cbor:"2,keyasint"`
	NetworkSent float64                `cbor:"3,keyasint,omitzero"`
	NetworkRecv float64                `cbor:"4,keyasint,omitzero"`
	Health      container.DockerHealth `cbor:"5,keyasint"`
	Status      string                 `cbor:"6,keyasint"`
	Id          string                 `cbor:"7,keyasint"`
	Image       string                 `cbor:"8,keyasint"`
	Bandwidth   [2]uint64              `cbor:"9,keyasint,omitzero"`
	Ports       string                 `cbor:"10,keyasint"`
	State       string                 `cbor:"11,keyasint,omitzero"`
}

// legacyForkCombinedData is the pre-merge fork CombinedData wire schema:
// Processes at key 5, without Monitors or Proxmox.
type legacyForkCombinedData struct {
	Stats           system.Stats                `cbor:"0,keyasint"`
	Info            system.Info                 `cbor:"1,keyasint"`
	Containers      []*legacyForkContainerStats `cbor:"2,keyasint"`
	SystemdServices []*systemd.Service          `cbor:"3,keyasint,omitempty"`
	Details         *system.Details             `cbor:"4,keyasint,omitempty"`
	Processes       map[string]bool             `cbor:"5,keyasint,omitempty"`
}

// legacyForkResponse is the AgentResponse envelope for legacy and safe
// CombinedData payloads (SystemData at key 1, no generic Data).
type legacyForkResponse struct {
	Id         *uint32                 `cbor:"0,keyasint,omitempty"`
	SystemData *legacyForkCombinedData `cbor:"1,keyasint,omitempty,omitzero"`
	Error      string                  `cbor:"3,keyasint,omitempty,omitzero"`
}

// safeResponse carries the safe CombinedData copy in the same envelope.
type safeResponse struct {
	Id         *uint32              `cbor:"0,keyasint,omitempty"`
	SystemData *system.CombinedData `cbor:"1,keyasint,omitempty,omitzero"`
	Error      string               `cbor:"3,keyasint,omitempty,omitzero"`
}

// newAgentResponseForHub encodes a handler response for the selected hub data
// format. Only *system.CombinedData depends on the format; every other payload
// keeps the existing newAgentResponse encoding.
func newAgentResponseForHub(data any, requestID *uint32, format hubDataFormat) any {
	combined, ok := data.(*system.CombinedData)
	if !ok {
		return newAgentResponse(data, requestID)
	}
	switch format {
	case hubDataFormatLegacyFork:
		return legacyForkResponse{Id: requestID, SystemData: newLegacyForkCombinedData(combined)}
	case hubDataFormatModern:
		return newAgentResponse(combined, requestID)
	default:
		return safeResponse{Id: requestID, SystemData: newSafeCombinedData(combined)}
	}
}

func newLegacyForkCombinedData(src *system.CombinedData) *legacyForkCombinedData {
	if src == nil {
		return nil
	}
	var containers []*legacyForkContainerStats
	if src.Containers != nil {
		containers = make([]*legacyForkContainerStats, 0, len(src.Containers))
		for _, stats := range src.Containers {
			if stats == nil {
				continue
			}
			containers = append(containers, &legacyForkContainerStats{
				Name:        stats.Name,
				Cpu:         stats.Cpu,
				Mem:         stats.Mem,
				NetworkSent: stats.NetworkSent,
				NetworkRecv: stats.NetworkRecv,
				Health:      stats.Health,
				Status:      stats.Status,
				Id:          stats.Id,
				Image:       stats.Image,
				Bandwidth:   stats.Bandwidth,
				Ports:       stats.Ports,
				State:       stats.State,
			})
		}
	}
	return &legacyForkCombinedData{
		Stats:           src.Stats,
		Info:            src.Info,
		Containers:      containers,
		SystemdServices: src.SystemdServices,
		Details:         src.Details,
		Processes:       src.Processes,
	}
}

func newSafeCombinedData(src *system.CombinedData) *system.CombinedData {
	if src == nil {
		return nil
	}
	dst := *src
	dst.SystemdServicesUpdated = false
	dst.Containers = safeContainers(src.Containers)
	return &dst
}

func safeContainers(src []*container.Stats) []*container.Stats {
	if src == nil {
		return nil
	}
	dst := make([]*container.Stats, 0, len(src))
	for _, stats := range src {
		if stats == nil {
			continue
		}
		copied := *stats
		copied.UpdateAvailable = false
		dst = append(dst, &copied)
	}
	return dst
}

// hubFormatTracker tracks the effective CombinedData format for one WebSocket
// connection or SSH session and logs changes once per logging unit.
type hubFormatTracker struct {
	connType   string
	format     hubDataFormat
	safeLogged bool
}

func newHubFormatTracker(connType string) hubFormatTracker {
	return hubFormatTracker{connType: connType}
}

func (t *hubFormatTracker) reset() {
	t.format = hubDataFormatUnknown
	t.safeLogged = false
}

// apply records a newly selected or learned format, logging one Debug record
// when the effective format changes.
func (t *hubFormatTracker) apply(format hubDataFormat) {
	if format == t.format {
		return
	}
	previous := t.format
	t.format = format
	t.safeLogged = false
	logHubFormatChange(t.connType, previous, format)
}

// noteResponse logs the safe fallback once when a response is sent while the
// effective format is still unknown.
func (t *hubFormatTracker) noteResponse() {
	if t.format != hubDataFormatUnknown || t.safeLogged {
		return
	}
	t.safeLogged = true
	slog.Debug("safe fallback", "connection", t.connType)
}

func logHubFormatChange(connType string, oldFormat, newFormat hubDataFormat) {
	slog.Debug("hub data format changed", "connection", connType, "old", oldFormat.String(), "new", newFormat.String())
}
