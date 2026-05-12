# Agent Collector Policy Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Let the hub store and push collector policy for agents, covering collector enablement and collection interval for Docker and systemd.

**Architecture:** The hub owns desired policy as a global default plus per-system override, resolves one policy per system, and sends it to the agent with an explicit WebSocket/SSH request. The agent persists the last accepted policy locally, applies local environment overrides first, runs Docker/systemd collectors against local caches, and returns an effective status payload for the hub/UI.

**Tech Stack:** Go, PocketBase collections/migrations, CBOR hub-agent protocol, React/TypeScript, Lingui.

---

## Confirmed Scope

- First version supports only `docker` and `systemd`.
- Each collector has `enabled` and `intervalSeconds`.
- Priority is `agent env > per-system override > global default > built-in default`.
- The hub polling interval for core system stats remains `60_000` ms.
- The agent reports env overrides as observed effective state; the UI must not expose this as a switch.
- Old agents that do not support the new action must surface `unsupported`, not silently appear configured.

## Non-Goals

- Do not add a general remote agent management platform.
- Do not make core 1-minute system polling configurable in this slice.
- Do not add collector scope controls beyond `enabled` and `intervalSeconds`.
- Do not change alert semantics in this feature.

## Files

- Create: `internal/entities/agentconfig/config.go`
- Modify: `internal/common/common-ws.go`
- Modify: `agent/handlers.go`
- Create: `agent/collector_policy.go`
- Modify: `agent/agent.go`
- Modify: `agent/docker.go`
- Modify: `agent/systemd.go`
- Create: `internal/hub/agentconfig/store.go`
- Create: `internal/hub/agentconfig/api.go`
- Create: `internal/hub/systems/agent_config_sync.go`
- Modify: `internal/hub/systems/system.go`
- Modify: `internal/hub/systems/system_manager.go`
- Modify: `internal/hub/api.go`
- Create: `internal/migrations/5_add_agent_collector_policy.go`
- Modify: `internal/site/src/types.d.ts`
- Create: `internal/site/src/lib/agent-config.ts`
- Modify: `internal/site/src/components/routes/settings/layout.tsx`
- Create: `internal/site/src/components/routes/settings/agent-collectors.tsx`
- Create: `internal/site/src/components/agent-config/collector-policy-form.tsx`
- Create: `internal/site/src/components/agent-config/system-collector-policy.tsx`
- Modify: `internal/site/src/components/add-system.tsx` or `internal/site/src/components/routes/system/info-bar.tsx`
- Tests: `agent/collector_policy_test.go`
- Tests: `internal/hub/agentconfig/store_test.go`
- Tests: `internal/hub/systems/agent_config_sync_test.go`
- Tests: `internal/hub/api_test.go`
- Tests: `internal/site/src/lib/agent-config.test.ts`

## Task 1: Shared Policy Types And Protocol Action

**Files:**
- Create: `internal/entities/agentconfig/config.go`
- Modify: `internal/common/common-ws.go`
- Test: `agent/collector_policy_test.go`

- [ ] **Step 1: Add the shared policy model**

Create `internal/entities/agentconfig/config.go`:

```go
package agentconfig

const (
	CollectorDocker  = "docker"
	CollectorSystemd = "systemd"

	StateApplied         = "applied"
	StateOverriddenByEnv = "overridden_by_env"
	StateUnsupported     = "unsupported"
	StateInvalid         = "invalid"

	DefaultVersion uint64 = 0
)

type Policy struct {
	Version    uint64            `json:"version" cbor:"0,keyasint"`
	Collectors []CollectorPolicy `json:"collectors" cbor:"1,keyasint"`
}

type CollectorPolicy struct {
	Name            string `json:"name" cbor:"0,keyasint"`
	Enabled         bool   `json:"enabled" cbor:"1,keyasint"`
	IntervalSeconds uint32 `json:"intervalSeconds" cbor:"2,keyasint"`
}

type Status struct {
	AppliedVersion uint64            `json:"appliedVersion" cbor:"0,keyasint"`
	Collectors     []CollectorStatus `json:"collectors" cbor:"1,keyasint"`
	Errors         []ConfigError     `json:"errors,omitempty" cbor:"2,keyasint,omitempty"`
}

type CollectorStatus struct {
	Name      string          `json:"name" cbor:"0,keyasint"`
	State     string          `json:"state" cbor:"1,keyasint"`
	Desired   CollectorPolicy `json:"desired" cbor:"2,keyasint"`
	Effective CollectorPolicy `json:"effective" cbor:"3,keyasint"`
	Reason    string          `json:"reason,omitempty" cbor:"4,keyasint,omitempty"`
}

type ConfigError struct {
	Collector string `json:"collector,omitempty" cbor:"0,keyasint,omitempty"`
	Message   string `json:"message" cbor:"1,keyasint"`
}

func BuiltInDefault() Policy {
	return Policy{
		Version: DefaultVersion,
		Collectors: []CollectorPolicy{
			{Name: CollectorDocker, Enabled: true, IntervalSeconds: 60},
			{Name: CollectorSystemd, Enabled: true, IntervalSeconds: 600},
		},
	}
}
```

- [ ] **Step 2: Add protocol action**

Modify `internal/common/common-ws.go`:

```go
const (
	GetData WebSocketAction = iota
	CheckFingerprint
	GetContainerLogs
	GetContainerInfo
	GetSmartData
	GetSystemdInfo
	SyncAgentConfig
)
```

- [ ] **Step 3: Ensure generic response works**

No legacy typed field is needed for `SyncAgentConfig`; `agent/response.go` should keep using `Data` for unknown types. Add a test in `agent/collector_policy_test.go` that calls `newAgentResponse(agentconfig.Status{}, &id)` and asserts `Data` is non-empty.

- [ ] **Step 4: Run focused tests**

Run:

```bash
perl -e 'alarm 60; exec @ARGV' go test ./agent -run TestAgentConfigResponseUsesGenericData
```

Expected: the new test passes.

## Task 2: Hub Persistence Model

**Files:**
- Create: `internal/migrations/5_add_agent_collector_policy.go`
- Create: `internal/hub/agentconfig/store.go`
- Test: `internal/hub/agentconfig/store_test.go`

- [ ] **Step 1: Add database schema**

Create `internal/migrations/5_add_agent_collector_policy.go`:

```go
package migrations

import (
	"github.com/pocketbase/pocketbase/core"
	m "github.com/pocketbase/pocketbase/migrations"
)

func init() {
	m.Register(func(app core.App) error {
		if err := addAgentConfigDefaults(app); err != nil {
			return err
		}
		return addSystemAgentConfigFields(app)
	}, func(app core.App) error {
		if collection, err := app.FindCollectionByNameOrId("systems"); err == nil {
			collection.Fields.RemoveByName("agent_config_override")
			collection.Fields.RemoveByName("agent_config_status")
			collection.Fields.RemoveByName("agent_config_version")
			if err := app.Save(collection); err != nil {
				return err
			}
		}
		collection, err := app.FindCollectionByNameOrId("agent_config_defaults")
		if err != nil {
			return nil
		}
		return app.Delete(collection)
	})
}
```

Implement helpers in the same file with PocketBase `core.Collection`, `core.JSONField`, `core.NumberField`, and `core.TextField`:

- collection `agent_config_defaults`
- fields: `name` required text, `config` json, `version` integer number, created/updated autodate
- unique index on `name`
- `systems` fields: `agent_config_override` json, `agent_config_status` json, `agent_config_version` integer number

- [ ] **Step 2: Add store helpers**

Create `internal/hub/agentconfig/store.go` with:

```go
package agentconfig

import (
	"time"

	shared "github.com/henrygd/beszel/internal/entities/agentconfig"
	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"
)

const defaultRecordName = "default"

type Store struct {
	app core.App
}

func NewStore(app core.App) Store {
	return Store{app: app}
}

func NewVersion() uint64 {
	return uint64(time.Now().UTC().UnixMilli())
}
```

Add methods:

- `GetDefaultPolicy() (shared.Policy, error)`
- `SaveDefaultPolicy(policy shared.Policy) (shared.Policy, error)`
- `GetOverride(systemID string) (*shared.Policy, error)`
- `SaveOverride(systemID string, policy *shared.Policy) error`
- `Resolve(systemID string) (shared.Policy, error)`
- `SaveStatus(systemID string, status shared.Status) error`

Behavior:

- Missing global default returns `shared.BuiltInDefault()`.
- `SaveDefaultPolicy` normalizes collector names and intervals before saving.
- `SaveOverride(systemID, nil)` clears `agent_config_override`.
- `Resolve` starts from built-in default, overlays global default, then overlays per-system override.
- `SaveStatus` writes only `systems.agent_config_status`.

- [ ] **Step 3: Add store tests**

Create `internal/hub/agentconfig/store_test.go`:

- default missing returns Docker 60s and systemd 600s
- global default save/read round trips
- per-system override overlays only the specified collector
- clearing override falls back to default
- saving status writes `agent_config_status`

- [ ] **Step 4: Run focused hub persistence tests**

Run:

```bash
perl -e 'alarm 60; exec @ARGV' go test -tags testing ./internal/hub/agentconfig
```

Expected: all tests pass.

## Task 3: Agent Apply And Env Override Semantics

**Files:**
- Create: `agent/collector_policy.go`
- Modify: `agent/handlers.go`
- Modify: `agent/agent.go`
- Test: `agent/collector_policy_test.go`

- [ ] **Step 1: Add agent policy state**

Modify `Agent` in `agent/agent.go`:

```go
collectorPolicy *collectorPolicyState
```

Initialize it in `NewAgent` after `dataDir` is known:

```go
agent.collectorPolicy = newCollectorPolicyState(agent.dataDir)
```

- [ ] **Step 2: Implement persisted policy state**

Create `agent/collector_policy.go` with:

```go
package agent

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"

	"github.com/henrygd/beszel/agent/utils"
	shared "github.com/henrygd/beszel/internal/entities/agentconfig"
)

const agentPolicyFile = "collector-policy.json"

type collectorPolicyState struct {
	sync.RWMutex
	dataDir string
	policy  shared.Policy
	status  shared.Status
}
```

Required methods:

- `newCollectorPolicyState(dataDir string) *collectorPolicyState`
- `Apply(policy shared.Policy) shared.Status`
- `Status() shared.Status`
- `DockerPolicy() shared.CollectorPolicy`
- `SystemdPolicy() shared.CollectorPolicy`
- `load()`
- `save() error`

Env override rules:

- `SKIP_SYSTEMD=true` forces systemd `enabled=false`.
- `SYSTEMD_INTERVAL` forces systemd interval when positive duration or integer seconds.
- `DOCKER_HOST=""` forces docker `enabled=false`.
- `DOCKER_INTERVAL` forces docker interval when positive duration or integer seconds.
- Existing `BESZEL_AGENT_` prefix support comes from `utils.GetEnv`.

If an env value is invalid, return a `StateInvalid` status entry and keep the previous effective value for that collector. Do not silently fall back.

- [ ] **Step 3: Add handler**

Modify `agent/handlers.go`:

```go
registry.Register(common.SyncAgentConfig, &SyncAgentConfigHandler{})
```

Add handler:

```go
type SyncAgentConfigHandler struct{}

func (h *SyncAgentConfigHandler) Handle(hctx *HandlerContext) error {
	var policy agentconfig.Policy
	if err := cbor.Unmarshal(hctx.Request.Data, &policy); err != nil {
		return err
	}
	status := hctx.Agent.collectorPolicy.Apply(policy)
	return hctx.SendResponse(status, hctx.RequestID)
}
```

Import `internal/entities/agentconfig` with an alias to avoid package name collision.

- [ ] **Step 4: Add agent policy tests**

Tests:

- applying a valid policy persists it to `collector-policy.json`
- a new state in the same temp dir reloads the persisted policy
- `SKIP_SYSTEMD=true` reports `overridden_by_env`
- `BESZEL_AGENT_DOCKER_INTERVAL=5m` reports effective interval `300`
- invalid interval returns a status error and `invalid`

- [ ] **Step 5: Run focused agent tests**

Run:

```bash
perl -e 'alarm 60; exec @ARGV' go test ./agent -run 'TestCollectorPolicy|TestSyncAgentConfig'
```

Expected: tests pass.

## Task 4: Agent Collector Caches

**Files:**
- Modify: `agent/docker.go`
- Modify: `agent/systemd.go`
- Modify: `agent/agent.go`
- Test: `agent/docker_test.go`
- Test: `agent/systemd_test.go`

- [ ] **Step 1: Docker cache behavior**

Add to `dockerManager`:

```go
lastStats []*container.Stats
lastStatsAt time.Time
lastErr error
statsMu sync.RWMutex
```

Add method:

```go
func (dm *dockerManager) getCachedDockerStats(policy shared.CollectorPolicy) ([]*container.Stats, error)
```

Behavior:

- If policy disabled, return `nil, nil`.
- If cached stats are younger than `policy.IntervalSeconds`, return cached stats.
- Otherwise call existing `getDockerStats(uint16(policy.IntervalSeconds * 1000))`, store the result, and return it.
- If refresh fails and no cached stats exist, return the error.
- If refresh fails and cached stats exist, return cached stats plus the error in logs only; do not invent success status.

- [ ] **Step 2: Systemd interval behavior**

Replace the hard-coded `time.Minute * 10` worker with interval state:

```go
intervalMu sync.RWMutex
refreshInterval time.Duration
refreshNow chan struct{}
```

Add method:

```go
func (sm *systemdManager) ApplyPolicy(policy shared.CollectorPolicy)
```

Behavior:

- disabled policy clears `hasFreshStats` and prevents refreshes
- interval changes wake the worker and use the new interval
- default interval remains 10 minutes

- [ ] **Step 3: Use policy in `gatherStats`**

Modify `agent/agent.go`:

- Docker calls `a.dockerManager.getCachedDockerStats(a.collectorPolicy.DockerPolicy())`.
- Systemd calls `a.systemdManager.ApplyPolicy(a.collectorPolicy.SystemdPolicy())` before reading stats.
- If systemd disabled, do not set `Info.Services` and do not return `SystemdServices`.

- [ ] **Step 4: Run collector tests**

Run:

```bash
perl -e 'alarm 60; exec @ARGV' go test ./agent -run 'TestDocker|TestSystemd|TestCollectorPolicy'
```

Expected: tests pass. Existing GPU tests may still fail in environments without GPU runtime support; that is not part of this feature.

## Task 5: Hub Config Sync

**Files:**
- Create: `internal/hub/systems/agent_config_sync.go`
- Modify: `internal/hub/systems/system.go`
- Modify: `internal/hub/systems/system_manager.go`
- Test: `internal/hub/systems/agent_config_sync_test.go`

- [ ] **Step 1: Add sync method**

Create `internal/hub/systems/agent_config_sync.go`:

```go
package systems

import (
	"context"
	"errors"
	"time"

	shared "github.com/henrygd/beszel/internal/entities/agentconfig"
	"github.com/henrygd/beszel/internal/common"
	hubconfig "github.com/henrygd/beszel/internal/hub/agentconfig"
)
```

Add:

```go
func (sys *System) SyncAgentConfig(ctx context.Context) error
```

Behavior:

- Resolve policy via `hubconfig.NewStore(sys.manager.hub).Resolve(sys.Id)`.
- Send `common.SyncAgentConfig`.
- Save returned `shared.Status`.
- If the agent returns unknown action/unsupported, save a status with both collectors `unsupported`.
- If offline, return the transport error and keep the last status.

- [ ] **Step 2: Sync before data fetch**

Modify `System.update()` so `SyncAgentConfig` runs before `fetchDataFromAgent` when the resolved version is newer than the last synced version tracked on `System`.

Add field:

```go
lastAgentConfigVersion uint64
```

- [ ] **Step 3: Sync on WebSocket connection**

In `AddWebSocketSystem`, after `AddRecord` succeeds, start a goroutine to call `system.SyncAgentConfig` if the system is still online.

- [ ] **Step 4: Add tests**

Use a fake system transport or direct method seams to assert:

- resolved policy is sent once when version changes
- old agent unsupported saves `unsupported`
- transport error does not clear previous status

- [ ] **Step 5: Run sync tests**

Run:

```bash
perl -e 'alarm 60; exec @ARGV' go test -tags testing ./internal/hub/systems -run TestAgentConfigSync
```

Expected: tests pass.

## Task 6: Hub API

**Files:**
- Create: `internal/hub/agentconfig/api.go`
- Modify: `internal/hub/api.go`
- Modify: `internal/hub/api_test.go`

- [ ] **Step 1: Register routes**

Modify `internal/hub/api.go`:

```go
apiAuth.GET("/agent-config", h.getAgentConfig).BindFunc(requireAdminRole)
apiAuth.PUT("/agent-config/default", h.updateDefaultAgentConfig).BindFunc(requireAdminRole)
apiAuth.GET("/agent-config/system/:id", h.getSystemAgentConfig).BindFunc(requireAdminRole)
apiAuth.PUT("/agent-config/system/:id", h.updateSystemAgentConfig).BindFunc(requireAdminRole)
apiAuth.POST("/agent-config/apply-all", h.applyAgentConfigToAll).BindFunc(requireAdminRole)
```

- [ ] **Step 2: Implement API handlers**

Create handlers in `internal/hub/agentconfig/api.go` or hub methods if current route style requires methods on `Hub`.

Responses:

- `GET /agent-config`: global default, system counts `inherited`, `overridden`, `envOverridden`, `unsupported`.
- `PUT /agent-config/default`: saves default policy, bumps version, triggers sync for online systems.
- `GET /agent-config/system/:id`: returns resolved, override, status, and inheritance flag.
- `PUT /agent-config/system/:id`: saves override or clears it when `inherit=true`, bumps system version, triggers sync.
- `POST /agent-config/apply-all`: writes the submitted policy as overrides or clears overrides according to request body, then triggers sync.

- [ ] **Step 3: Add auth and behavior tests**

Extend `internal/hub/api_test.go`:

- no auth returns 401
- normal user returns 403
- readonly returns 403
- admin can read default
- admin can update default
- admin can set and clear a per-system override
- apply-all updates the expected systems

- [ ] **Step 4: Run API tests**

Run:

```bash
perl -e 'alarm 60; exec @ARGV' go test -tags testing ./internal/hub -run 'TestApiRoutesAuthentication|TestAgentConfigApi'
```

Expected: tests pass.

## Task 7: Frontend API And Types

**Files:**
- Modify: `internal/site/src/types.d.ts`
- Create: `internal/site/src/lib/agent-config.ts`
- Test: `internal/site/src/lib/agent-config.test.ts`

- [ ] **Step 1: Add TypeScript types**

Add to `types.d.ts`:

```ts
export type AgentCollectorName = "docker" | "systemd"
export type AgentCollectorState = "applied" | "overridden_by_env" | "unsupported" | "invalid"

export interface AgentCollectorPolicy {
	name: AgentCollectorName
	enabled: boolean
	intervalSeconds: number
}

export interface AgentPolicy {
	version: number
	collectors: AgentCollectorPolicy[]
}

export interface AgentCollectorStatus {
	name: AgentCollectorName
	state: AgentCollectorState
	desired: AgentCollectorPolicy
	effective: AgentCollectorPolicy
	reason?: string
}

export interface AgentConfigStatus {
	appliedVersion: number
	collectors: AgentCollectorStatus[]
	errors?: { collector?: string; message: string }[]
}
```

Extend `SystemRecord` with optional:

```ts
agent_config_override?: AgentPolicy | null
agent_config_status?: AgentConfigStatus | null
agent_config_version?: number
```

- [ ] **Step 2: Add API helper**

Create `internal/site/src/lib/agent-config.ts` with `pb.send` helpers:

- `getAgentConfig()`
- `saveDefaultAgentConfig(policy)`
- `getSystemAgentConfig(systemId)`
- `saveSystemAgentConfig(systemId, body)`
- `applyAgentConfigToAll(body)`

Normalize interval inputs to integer seconds before sending.

- [ ] **Step 3: Add unit tests**

Test interval normalization and request body shapes.

- [ ] **Step 4: Run frontend unit tests**

Run:

```bash
npm run --prefix internal/site test -- agent-config
```

Expected: tests pass, or report if this repo has no matching test command.

## Task 8: Global Settings UI

**Files:**
- Modify: `internal/site/src/components/routes/settings/layout.tsx`
- Create: `internal/site/src/components/routes/settings/agent-collectors.tsx`
- Create: `internal/site/src/components/agent-config/collector-policy-form.tsx`

- [ ] **Step 1: Add settings nav item**

Add a new admin-only nav item:

```tsx
{
	title: t`Agent Collection`,
	href: getPagePath($router, "settings", { name: "agent-collection" }),
	icon: SlidersHorizontalIcon,
	admin: true,
	preload: agentCollectorsSettingsImport,
}
```

- [ ] **Step 2: Build reusable policy form**

Create `collector-policy-form.tsx`:

- Rows: Docker, systemd.
- Each row has a `Switch` for enabled and numeric `Input` for seconds.
- Keep labels short; avoid explanatory in-app text blocks.
- Show status badges only when status is provided.
- Use local draft state and explicit save button.

- [ ] **Step 3: Build settings page**

Create `agent-collectors.tsx`:

- Load `GET /agent-config`.
- Show global default form.
- Show counts for inherited, overridden, env overridden, unsupported.
- Buttons: `Save default policy`, `Apply to all agents`.
- `Apply to all agents` must use `AlertDialog` confirmation.
- Dirty edits must not send requests until save/apply.

- [ ] **Step 4: Run TypeScript**

Run:

```bash
npx --prefix internal/site tsc -b --pretty false
```

Expected: no TypeScript errors.

## Task 9: Per-System Policy UI

**Files:**
- Create: `internal/site/src/components/agent-config/system-collector-policy.tsx`
- Modify: `internal/site/src/components/routes/system/info-bar.tsx` or `internal/site/src/components/add-system.tsx`
- Modify: `internal/site/src/lib/systemsManager.ts`

- [ ] **Step 1: Include config fields in system subscriptions**

Update `FIELDS_DEFAULT` in `systemsManager.ts`:

```ts
const FIELDS_DEFAULT = "id,name,host,port,info,status,agent_config_override,agent_config_status,agent_config_version"
```

- [ ] **Step 2: Add entry point**

Add a compact icon button near the existing system settings controls:

- Icon: `SlidersHorizontalIcon`
- Label: `Agent Collection`
- Opens a sheet or dialog.

- [ ] **Step 3: Build per-system form**

Component behavior:

- Toggle: `Inherit global default`.
- When inheriting, fields are read-only and show resolved/effective status.
- When not inheriting, use the same row design as the global form.
- Footer button: `Save policy`.
- Dirty close prompts with `AlertDialog` before discarding.
- Save sends one request only.

- [ ] **Step 4: Unsupported/override display**

Status labels:

- `applied`: Applied
- `overridden_by_env`: Overridden by env
- `unsupported`: Agent unsupported
- `invalid`: Invalid

Do not expose `overridden_by_env` as a user-controlled switch.

- [ ] **Step 5: Run TypeScript**

Run:

```bash
npx --prefix internal/site tsc -b --pretty false
```

Expected: no TypeScript errors.

## Task 10: i18n, Build, And Verification

**Files:**
- Lingui catalogs generated by the existing site build/check workflow

- [ ] **Step 1: Run Go tests**

Run:

```bash
perl -e 'alarm 60; exec @ARGV' go test -tags testing ./internal/hub ./internal/hub/systems ./internal/hub/agentconfig
perl -e 'alarm 60; exec @ARGV' go test ./agent
```

Expected: hub tests pass. Agent tests should pass except known GPU runtime tests if this machine lacks GPU support; if any non-GPU tests fail, fix them.

- [ ] **Step 2: Run frontend checks**

Run:

```bash
npm run --prefix internal/site check
npx --prefix internal/site tsc -b --pretty false
npm run --prefix internal/site build
```

Expected: no check/build errors.

- [ ] **Step 3: Run diff hygiene**

Run:

```bash
git diff --check
git status --short
```

Expected: no whitespace errors. Status must not include temporary private keys, local binaries, `.DS_Store`, or test data in the staged set.

- [ ] **Step 4: Browser verification**

Start the existing Docker-based dev environment used for this repo. In Chrome:

- Settings has `Agent Collection`.
- Global page edits do not send requests until save.
- `Apply to all agents` prompts before applying.
- System-level sheet can switch inherit/custom.
- Dirty close prompts before discarding.
- Status badges distinguish applied, env override, unsupported, invalid.

## Implementation Order

1. Shared policy/protocol.
2. Hub persistence and resolver.
3. Agent apply/status without collector scheduling.
4. Docker/systemd collector cache integration.
5. Hub sync.
6. API.
7. Frontend global page.
8. Frontend per-system UI.
9. Full verification.

## Self-Review

- Spec coverage: global default, per-system override, apply-all, env override reporting, unsupported agent behavior, Docker/systemd scope, and explicit save UI are all mapped to tasks.
- Placeholder scan: no task relies on an unspecified "handle later" step; each task names files and behavior.
- Type consistency: Go shared package is `internal/entities/agentconfig`; hub package uses aliasing where needed to avoid conflicts.
- Scope check: this remains a single feature because protocol, persistence, agent apply, and UI must ship together to be useful, but core polling interval remains out of scope.
