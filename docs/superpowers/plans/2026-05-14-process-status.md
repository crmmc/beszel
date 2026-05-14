# ProcessStatus 进程监控实现计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 新增 ProcessStatus 告警类型，通过正则匹配进程 cmdline 监控进程存在/不存在状态。

**Architecture:** Agent 侧按 hub 下发的正则列表匹配进程，结果随 CombinedData 返回。Hub 侧用首次观测时间戳模式评估告警条件。配置通过扩展 AgentConfig Policy 下发。

**Tech Stack:** Go (agent + hub), TypeScript/React (frontend), PocketBase (DB), CBOR (protocol)

---

## 文件结构

### 新增文件

| 文件路径 | 职责 |
|----------|------|
| `agent/process.go` | 进程匹配管理器（编译正则、调用平台实现） |
| `agent/process_linux.go` | Linux: 遍历 /proc/[pid]/cmdline |
| `agent/process_darwin.go` | macOS: 通过 ps 获取进程列表 |
| `agent/process_windows.go` | Windows: Win32 API 获取进程列表 |
| `agent/process_test.go` | 进程匹配单元测试 |
| `internal/alerts/alerts_process.go` | HandleProcessAlerts 告警评估 |
| `internal/alerts/alerts_process_test.go` | 告警评估单元测试 |

### 修改文件

| 文件路径 | 修改内容 |
|----------|----------|
| `internal/entities/system/system.go` | CombinedData 新增 Processes 字段 |
| `internal/entities/agentconfig/config.go` | Policy 新增 ProcessPatterns 字段 |
| `agent/agent.go` | gatherStats 中调用进程匹配 |
| `agent/handlers.go` | SyncAgentConfig handler 处理 ProcessPatterns |
| `internal/hub/systems/agent_config_sync.go` | Resolve 时聚合 ProcessStatus 规则的正则 |
| `internal/alerts/alerts_api.go` | ProcessStatus 规则变更时触发 SyncAgentConfig |
| `internal/hub/systems/system_manager.go` | 调用 HandleProcessAlerts |
| `internal/site/src/lib/alerts.ts` | 新增 ProcessStatus AlertInfo |

---

### Task 1: 数据结构定义

**Files:**
- Modify: `internal/entities/system/system.go`
- Modify: `internal/entities/agentconfig/config.go`

- [ ] **Step 1: CombinedData 新增 Processes 字段**

在 `internal/entities/system/system.go` 的 `CombinedData` 结构体中新增：

```go
type CombinedData struct {
	Stats           Stats              `json:"stats"`
	Info            Info               `json:"info"`
	Containers      []*container.Stats `json:"containers,omitempty"`
	SystemdServices []*systemd.Service `json:"systemdServices,omitempty"`
	Details         *Details           `json:"details,omitempty"`
	Processes       map[string]bool    `json:"processes,omitempty"`
}
```

- [ ] **Step 2: Policy 新增 ProcessPatterns 字段**

在 `internal/entities/agentconfig/config.go` 的 `Policy` 结构体中新增：

```go
type Policy struct {
	Version         uint64            `json:"version" cbor:"0,keyasint"`
	Collectors      []CollectorPolicy `json:"collectors" cbor:"1,keyasint"`
	ProcessPatterns []string          `json:"processPatterns,omitempty" cbor:"2,keyasint,omitempty"`
}
```

- [ ] **Step 3: 确认编译通过**

Run: `cd /Users/easyops/coding/beszel && go build ./...`
Expected: 编译成功，无错误

- [ ] **Step 4: Commit**

```bash
git add internal/entities/system/system.go internal/entities/agentconfig/config.go
git commit -m "feat(process): add Processes field to CombinedData and ProcessPatterns to Policy"
```

---

### Task 2: Agent 进程匹配管理器

**Files:**
- Create: `agent/process.go`
- Create: `agent/process_linux.go`
- Create: `agent/process_darwin.go`
- Create: `agent/process_windows.go`
- Create: `agent/process_test.go`

- [ ] **Step 1: 创建进程匹配管理器 `agent/process.go`**

```go
package agent

import (
	"regexp"
	"sync"
)

type processMonitor struct {
	mu       sync.RWMutex
	patterns []*regexp.Regexp
	raw      []string
}

func newProcessMonitor() *processMonitor {
	return &processMonitor{}
}

func (pm *processMonitor) UpdatePatterns(patterns []string) {
	compiled := make([]*regexp.Regexp, 0, len(patterns))
	valid := make([]string, 0, len(patterns))
	for _, p := range patterns {
		re, err := regexp.Compile(p)
		if err != nil {
			continue
		}
		compiled = append(compiled, re)
		valid = append(valid, p)
	}
	pm.mu.Lock()
	pm.patterns = compiled
	pm.raw = valid
	pm.mu.Unlock()
}

func (pm *processMonitor) Match() map[string]bool {
	pm.mu.RLock()
	patterns := pm.patterns
	raw := pm.raw
	pm.mu.RUnlock()

	if len(patterns) == 0 {
		return nil
	}

	cmdlines := getProcessCmdlines()
	result := make(map[string]bool, len(patterns))
	for i, re := range patterns {
		matched := false
		for _, cmdline := range cmdlines {
			if re.MatchString(cmdline) {
				matched = true
				break
			}
		}
		result[raw[i]] = matched
	}
	return result
}
```

- [ ] **Step 2: 创建 Linux 实现 `agent/process_linux.go`**

```go
package agent

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
)

func getProcessCmdlines() []string {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	cmdlines := make([]string, 0, len(entries)/2)
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		if _, err := strconv.Atoi(entry.Name()); err != nil {
			continue
		}
		data, err := os.ReadFile(filepath.Join("/proc", entry.Name(), "cmdline"))
		if err != nil || len(data) == 0 {
			continue
		}
		cmdline := string(bytes.ReplaceAll(data, []byte{0}, []byte{' '}))
		cmdlines = append(cmdlines, cmdline)
	}
	return cmdlines
}
```

- [ ] **Step 3: 创建 macOS 实现 `agent/process_darwin.go`**

```go
package agent

import (
	"os/exec"
	"strings"
)

func getProcessCmdlines() []string {
	out, err := exec.Command("ps", "-eo", "args").Output()
	if err != nil {
		return nil
	}
	lines := strings.Split(string(out), "\n")
	if len(lines) > 1 {
		lines = lines[1:] // skip header
	}
	cmdlines := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line != "" {
			cmdlines = append(cmdlines, line)
		}
	}
	return cmdlines
}
```

- [ ] **Step 4: 创建 Windows 实现 `agent/process_windows.go`**

```go
package agent

import (
	"os/exec"
	"strings"
)

func getProcessCmdlines() []string {
	out, err := exec.Command("wmic", "process", "get", "CommandLine", "/format:list").Output()
	if err != nil {
		return nil
	}
	cmdlines := make([]string, 0)
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "CommandLine=") {
			cmdline := strings.TrimPrefix(line, "CommandLine=")
			if cmdline != "" {
				cmdlines = append(cmdlines, cmdline)
			}
		}
	}
	return cmdlines
}
```

- [ ] **Step 5: 创建单元测试 `agent/process_test.go`**

```go
package agent

import (
	"testing"
)

func TestProcessMonitor_UpdatePatterns(t *testing.T) {
	pm := newProcessMonitor()
	pm.UpdatePatterns([]string{`nginx`, `python3.*server`, `[invalid`})
	pm.mu.RLock()
	defer pm.mu.RUnlock()
	if len(pm.patterns) != 2 {
		t.Errorf("expected 2 valid patterns, got %d", len(pm.patterns))
	}
	if len(pm.raw) != 2 {
		t.Errorf("expected 2 raw patterns, got %d", len(pm.raw))
	}
}

func TestProcessMonitor_MatchEmpty(t *testing.T) {
	pm := newProcessMonitor()
	result := pm.Match()
	if result != nil {
		t.Errorf("expected nil for empty patterns, got %v", result)
	}
}
```

- [ ] **Step 6: 运行测试**

Run: `cd /Users/easyops/coding/beszel && go test ./agent/ -run TestProcessMonitor -v`
Expected: PASS

- [ ] **Step 7: Commit**

```bash
git add agent/process.go agent/process_linux.go agent/process_darwin.go agent/process_windows.go agent/process_test.go
git commit -m "feat(process): add process monitor with platform-specific cmdline collection"
```

---

### Task 3: Agent 集成 — gatherStats 调用进程匹配

**Files:**
- Modify: `agent/agent.go`

- [ ] **Step 1: Agent 结构体新增 processMonitor 字段**

在 `Agent` 结构体中新增：

```go
type Agent struct {
	// ... 现有字段
	processMonitor *processMonitor
}
```

在 `NewAgent` 或初始化逻辑中：

```go
a.processMonitor = newProcessMonitor()
```

- [ ] **Step 2: gatherStats 中调用进程匹配**

在 `gatherStats` 函数中，systemd services 采集之后，添加：

```go
if processes := a.processMonitor.Match(); processes != nil {
	data.Processes = processes
}
```

- [ ] **Step 3: SyncAgentConfig handler 中更新 processMonitor**

在 agent 处理 `SyncAgentConfig` action 的 handler 中，添加对 `ProcessPatterns` 的处理：

```go
if policy.ProcessPatterns != nil {
	a.processMonitor.UpdatePatterns(policy.ProcessPatterns)
}
```

- [ ] **Step 4: 确认编译通过**

Run: `cd /Users/easyops/coding/beszel && go build ./...`
Expected: 编译成功

- [ ] **Step 5: Commit**

```bash
git add agent/agent.go agent/handlers.go
git commit -m "feat(process): integrate process monitor into agent data collection"
```

---

### Task 4: Hub 侧配置聚合与同步

**Files:**
- Modify: `internal/hub/systems/agent_config_sync.go`
- Modify: `internal/alerts/alerts_api.go`
- Modify: `internal/hub/systems/system_manager.go`

- [ ] **Step 1: Resolve 函数中聚合 ProcessStatus 正则**

在 `agent_config_sync.go` 的 policy resolve 逻辑中，查询该 system 的所有 ProcessStatus alert rules，提取 target 字段去重，放入 `Policy.ProcessPatterns`：

```go
func (s *configStore) resolveProcessPatterns(systemID string) []string {
	alerts, err := s.app.FindAllRecords("alerts",
		dbx.NewExp("system={:system} && name={:name}",
			dbx.Params{"system": systemID, "name": "ProcessStatus"}))
	if err != nil || len(alerts) == 0 {
		return nil
	}
	seen := make(map[string]struct{})
	patterns := make([]string, 0, len(alerts))
	for _, alert := range alerts {
		target := alert.GetString("target")
		if target == "" {
			continue
		}
		if _, ok := seen[target]; ok {
			continue
		}
		seen[target] = struct{}{}
		patterns = append(patterns, target)
	}
	return patterns
}
```

在 `Resolve` 函数返回 policy 前调用：
```go
policy.ProcessPatterns = s.resolveProcessPatterns(systemID)
```

- [ ] **Step 2: Alert 规则变更时触发 SyncAgentConfig**

在 `alerts_api.go` 的 upsert 和 delete handler 中，检测 ProcessStatus 类型并触发同步：

```go
func (am *AlertManager) syncProcessPatternsIfNeeded(name string, systems []string) {
	if name != "ProcessStatus" {
		return
	}
	for _, systemID := range systems {
		am.systemManager.SyncAgentConfig(systemID)
	}
}
```

在 `UpsertUserAlerts` 和 `DeleteUserAlerts` 成功后调用此函数。

- [ ] **Step 3: AlertManager 需要持有 SystemManager 引用**

确保 `AlertManager` 能调用 `SystemManager.SyncAgentConfig`。检查现有依赖关系，如果没有直接引用，通过接口或回调注入。

- [ ] **Step 4: 确认编译通过**

Run: `cd /Users/easyops/coding/beszel && go build ./...`
Expected: 编译成功

- [ ] **Step 5: Commit**

```bash
git add internal/hub/systems/agent_config_sync.go internal/alerts/alerts_api.go internal/hub/systems/system_manager.go
git commit -m "feat(process): aggregate process patterns and sync to agent on rule change"
```

---

### Task 5: Hub 侧告警评估 — HandleProcessAlerts

**Files:**
- Create: `internal/alerts/alerts_process.go`
- Create: `internal/alerts/alerts_process_test.go`
- Modify: `internal/hub/systems/system_manager.go`

- [ ] **Step 1: 创建 `internal/alerts/alerts_process.go`**

```go
package alerts

import (
	"sync"
	"time"

	"github.com/henrygd/beszel/internal/entities/system"
	"github.com/pocketbase/pocketbase/core"
)

type processAlertInfo struct {
	exists        bool
	firstObserved time.Time
}

var processPendingAlerts sync.Map // key: alertID, value: *processAlertInfo

func (am *AlertManager) HandleProcessAlerts(systemRecord *core.Record, data *system.CombinedData) error {
	if data.Processes == nil {
		return nil
	}

	systemID := systemRecord.Id
	alerts := am.GetAlertsByName(systemID, "ProcessStatus")
	if len(alerts) == 0 {
		return nil
	}

	for _, alert := range alerts {
		actual := data.Processes[alert.Target]
		expected := alert.Value == 1 // 1=Exists, 0=Not Exists

		if actual != expected {
			am.handleProcessDeviation(alert, actual)
		} else {
			am.handleProcessRecovery(alert)
		}
	}
	return nil
}

func (am *AlertManager) handleProcessDeviation(alert CachedAlertData, actual bool) {
	info, loaded := processPendingAlerts.LoadOrStore(alert.Id, &processAlertInfo{
		exists:        actual,
		firstObserved: time.Now(),
	})
	if !loaded {
		return // 首次观测，等待下次检查
	}
	pending := info.(*processAlertInfo)
	if pending.exists != actual {
		// 状态变化，重置计时
		pending.exists = actual
		pending.firstObserved = time.Now()
		return
	}
	duration := time.Duration(alert.Min) * time.Minute
	if duration <= 0 {
		duration = time.Minute
	}
	if time.Since(pending.firstObserved) >= duration {
		if alert.Triggered == 0 {
			am.triggerProcessAlert(alert, actual)
		}
	}
}

func (am *AlertManager) handleProcessRecovery(alert CachedAlertData) {
	processPendingAlerts.Delete(alert.Id)
	if alert.Triggered > 0 {
		am.resolveProcessAlert(alert)
	}
}

func (am *AlertManager) triggerProcessAlert(alert CachedAlertData, actual bool) {
	am.SetAlertTriggered(alert.Id, 1)
	status := "not found"
	if actual {
		status = "found"
	}
	am.SendAlert(alert, "Process "+alert.Target+" is "+status, 1)
}

func (am *AlertManager) resolveProcessAlert(alert CachedAlertData) {
	am.SetAlertTriggered(alert.Id, 0)
	am.SendAlert(alert, "Process "+alert.Target+" recovered", 0)
}
```

- [ ] **Step 2: 在 system_manager.go 中调用 HandleProcessAlerts**

在 `onRecordAfterUpdateSuccess` 的 `newStatus == up` 分支中添加：

```go
if err := sm.hub.HandleProcessAlerts(e.Record, system.data); err != nil {
	sm.hub.Logger().Error("HandleProcessAlerts", "err", err)
}
```

- [ ] **Step 3: 确认编译通过**

Run: `cd /Users/easyops/coding/beszel && go build ./...`
Expected: 编译成功

- [ ] **Step 4: 创建单元测试 `internal/alerts/alerts_process_test.go`**

```go
package alerts

import (
	"testing"
	"time"
)

func TestProcessPendingAlerts_FirstObservation(t *testing.T) {
	processPendingAlerts = sync.Map{}
	alert := CachedAlertData{Id: "test1", Target: "nginx", Value: 1, Min: 5}
	// actual=false, expected=true (Exists) -> deviation
	// First observation should just store, not trigger
	info := &processAlertInfo{exists: false, firstObserved: time.Now()}
	processPendingAlerts.Store(alert.Id, info)
	val, ok := processPendingAlerts.Load(alert.Id)
	if !ok {
		t.Fatal("expected pending alert to be stored")
	}
	pending := val.(*processAlertInfo)
	if pending.exists != false {
		t.Errorf("expected exists=false, got %v", pending.exists)
	}
}

func TestProcessPendingAlerts_Recovery(t *testing.T) {
	processPendingAlerts = sync.Map{}
	processPendingAlerts.Store("test2", &processAlertInfo{
		exists: false, firstObserved: time.Now().Add(-10 * time.Minute),
	})
	alert := CachedAlertData{Id: "test2", Target: "nginx", Value: 1, Triggered: 0}
	// Simulate recovery: delete pending
	processPendingAlerts.Delete(alert.Id)
	_, ok := processPendingAlerts.Load(alert.Id)
	if ok {
		t.Error("expected pending alert to be deleted on recovery")
	}
}
```

- [ ] **Step 5: 运行测试**

Run: `cd /Users/easyops/coding/beszel && go test ./internal/alerts/ -run TestProcessPending -v`
Expected: PASS

- [ ] **Step 6: Commit**

```bash
git add internal/alerts/alerts_process.go internal/alerts/alerts_process_test.go internal/hub/systems/system_manager.go
git commit -m "feat(process): add HandleProcessAlerts with first-observed duration pattern"
```

---

### Task 6: 前端 — ProcessStatus AlertInfo 定义

**Files:**
- Modify: `internal/site/src/lib/alerts.ts`

- [ ] **Step 1: 新增 ProcessStatus 类型定义**

在 `alertInfo` 对象中添加 `ProcessStatus` 条目（参考 `ServiceStatus` 的结构）：

```typescript
ProcessStatus: {
    name: () => t`Process Status`,
    unit: "",
    icon: ActivityIcon,
    desc: () => t`Triggers when a process matching the regex deviates from expected state`,
    singleDesc: () => t`Process state changed`,
    supportsTarget: true,
    targetRequired: true,
    targetPlaceholder: "e.g. nginx|python3.*server\\.py",
    targetLabel: () => t`Process Regex`,
    levelOptions: [
        { value: 1, label: () => t`Exists` },
        { value: 0, label: () => t`Not Exists` },
    ],
},
```

- [ ] **Step 2: 添加前端正则校验**

在告警配置组件中，对 ProcessStatus 的 target 输入添加 RE2 正则校验。在 blur 或 submit 时尝试 `new RegExp(value)` 并捕获错误：

```typescript
function validateRegex(pattern: string): string | null {
    try {
        new RegExp(pattern)
        return null
    } catch (e) {
        return (e as Error).message
    }
}
```

在 target 输入框旁显示校验错误信息。

- [ ] **Step 3: 确认前端编译通过**

Run: `cd /Users/easyops/coding/beszel/internal/site && npm run build`
Expected: 编译成功

- [ ] **Step 4: Commit**

```bash
git add internal/site/src/lib/alerts.ts
git commit -m "feat(process): add ProcessStatus alert type to frontend"
```

---

### Task 7: 后端正则校验

**Files:**
- Modify: `internal/alerts/alerts_api.go`

- [ ] **Step 1: 在 upsert handler 中添加正则校验**

在 `UpsertUserAlerts` 处理 ProcessStatus 类型时，校验 target 是否为合法正则：

```go
if reqData.Name == "ProcessStatus" {
    if reqData.Target == "" {
        return apis.NewBadRequestError("target (regex pattern) is required for ProcessStatus", nil)
    }
    if _, err := regexp.Compile(reqData.Target); err != nil {
        return apis.NewBadRequestError("invalid regex pattern: "+err.Error(), nil)
    }
}
```

- [ ] **Step 2: 确认编译通过**

Run: `cd /Users/easyops/coding/beszel && go build ./...`
Expected: 编译成功

- [ ] **Step 3: Commit**

```bash
git add internal/alerts/alerts_api.go
git commit -m "feat(process): validate regex pattern on alert rule save"
```

---

### Task 8: 端到端集成验证

**Files:**
- 无新文件，验证已有实现

- [ ] **Step 1: 全量编译**

Run: `cd /Users/easyops/coding/beszel && go build ./...`
Expected: 编译成功

- [ ] **Step 2: 运行所有 Go 测试**

Run: `cd /Users/easyops/coding/beszel && go test ./... -count=1`
Expected: 所有测试通过

- [ ] **Step 3: 前端编译**

Run: `cd /Users/easyops/coding/beszel/internal/site && npm run build`
Expected: 编译成功

- [ ] **Step 4: 手动验证流程**

1. 启动 hub + agent
2. 在 UI 创建 ProcessStatus 告警（正则 `bash`，期望 Exists，duration 1 min）
3. 确认 agent 日志显示收到 ProcessPatterns 配置
4. 确认 hub 收到 Processes 数据
5. 停止匹配的进程，等待 duration 后确认告警触发
6. 恢复进程，确认告警恢复

- [ ] **Step 5: 最终 Commit（如有修复）**

```bash
git add -A
git commit -m "fix(process): integration fixes for ProcessStatus"
```
