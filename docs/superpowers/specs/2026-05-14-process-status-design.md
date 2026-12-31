# ProcessStatus 进程监控设计文档

## 概述

为 beszel 新增 `ProcessStatus` 告警类型，监控指定进程（正则匹配 cmdline）是否存在，支持持续时间设置。

## 设计决策

| 决策点 | 结论 |
|--------|------|
| 监控方向 | 双向：期望存在（Exists）/ 期望不存在（Not Exists） |
| 匹配机制 | 正则表达式（Go RE2 语法） |
| 匹配目标 | `/proc/[pid]/cmdline` 完整命令行 |
| 数据采集 | Agent 侧匹配，只返回布尔结果 |
| 返回方式 | `CombinedData` 新增 `Processes map[string]bool` |
| Duration 模式 | 首次观测时间戳（同 ServiceStatus） |
| 配置下发 | 复用 `SyncAgentConfig`，保存后立即推送 |
| 类型命名 | `ProcessStatus` |
| 处理入口 | 独立 `HandleProcessAlerts` + `alerts_process.go` |
| 期望状态 UI | 下拉框：Exists / Not Exists |
| 持续时间 UI | 滑条（分钟） |
| 平台支持 | Linux + macOS + Windows |
| 进程发现 | 纯手动输入正则 |
| UI 展示 | 仅告警，不加系统详情页面板 |
| 正则校验 | 前后端都校验，Go RE2 天然防 ReDoS |
| 版本兼容 | 静默兼容（Processes == nil 则跳过） |
| 数量限制 | 不限制 |

## 架构

### 数据流

```
用户配置告警 → Hub 保存 DB → Hub 聚合正则去重 → SyncAgentConfig 推送到 Agent
                                                          ↓
Hub 评估告警 ← CombinedData.Processes ← Agent 遍历进程匹配正则 ← Hub pull 数据
```

### Agent 侧组件

| 文件 | 职责 |
|------|------|
| `agent/process_linux.go` | 遍历 `/proc/[pid]/cmdline`，正则匹配 |
| `agent/process_darwin.go` | macOS 进程列表获取与匹配 |
| `agent/process_windows.go` | Windows 进程列表获取与匹配 |

Agent config 结构新增 `ProcessPatterns []string` 字段，存储需要监控的正则列表。

Agent 在 `gatherStats` 时调用平台特定的进程匹配函数，结果写入 `CombinedData.Processes`。

### Hub 侧组件

| 文件 | 职责 |
|------|------|
| `internal/alerts/alerts_process.go` | `HandleProcessAlerts` 告警评估 |
| `internal/entities/system/system.go` | `CombinedData` 新增 `Processes` 字段 |
| SyncAgentConfig 逻辑 | 聚合所有用户对该 system 的正则并去重后下发 |

### 前端组件

| 文件 | 职责 |
|------|------|
| `internal/site/src/lib/alerts.ts` | 新增 `ProcessStatus` 类型定义 |
| 告警配置 UI | 正则输入框 + 期望状态下拉框 + 持续时间滑条 |
| 前端校验 | RE2 语法子集校验，拒绝非法正则 |

## 数据模型

### Alert 规则（DB `alerts` collection）

| 字段 | 含义 | 示例 |
|------|------|------|
| `Name` | `"ProcessStatus"` | — |
| `Target` | 正则表达式 | `"python3.*server\\.py"` |
| `Value` | 期望状态：1=Exists, 0=Not Exists | `1` |
| `Min` | 持续时间（分钟） | `5` |
| `Triggered` | 0=未触发, 1=触发 | `0` |

### Agent Config 新增字段

```go
type AgentConfig struct {
    // ... 现有字段
    ProcessPatterns []string // 需要监控的正则列表（所有用户规则去重合并）
}
```

### CombinedData 新增字段

```go
type CombinedData struct {
    // ... 现有字段
    Processes map[string]bool `json:"processes,omitempty"`
}
```

Key 为正则字符串，Value 为是否匹配到至少一个进程。

## 告警评估逻辑

```
HandleProcessAlerts(systemRecord, combinedData):
  if combinedData.Processes == nil:
    return  // Agent 不支持或未配置

  alerts = GetAlertsByName(systemID, "ProcessStatus")
  for each alert in alerts:
    actual = combinedData.Processes[alert.Target]  // true=存在
    expected = alert.Value == 1                    // 1=Exists
    if actual != expected:
      记录或检查 firstObserved
      if now - firstObserved >= alert.Min * minute:
        触发告警通知
    else:
      清除 firstObserved
      if alert.Triggered: 发送恢复通知
```

使用 `sync.Map` 存储 `processPendingAlerts`（同 ServiceStatus 模式）。

## 平台实现

### Linux (`process_linux.go`)

遍历 `/proc/[pid]/cmdline`，对每个进程的 cmdline 用已编译的正则匹配。

### macOS (`process_darwin.go`)

使用 `ps -eo args` 或 `libproc` 获取进程命令行列表，正则匹配。

### Windows (`process_windows.go`)

使用 `CreateToolhelp32Snapshot` + `Process32First/Next` 获取进程列表，
结合 `QueryFullProcessImageName` 或 WMI 获取完整命令行，正则匹配。

## 正则校验

- **后端**：使用 `regexp.Compile()` 校验，编译失败则拒绝保存（返回 400）
- **前端**：使用 RE2 兼容的校验逻辑，输入时实时反馈
- Go RE2 引擎保证线性时间复杂度，天然免疫 ReDoS

## 版本兼容

- 老 Agent 收到含 `ProcessPatterns` 的 config，CBOR 解码忽略未知字段
- Hub 检测 `CombinedData.Processes == nil` 时跳过告警评估
- 无需版本协商，零成本向后兼容

## 涉及文件清单

### 新增文件

| 文件路径 | 职责 |
|----------|------|
| `agent/process_linux.go` | Linux 进程匹配实现 |
| `agent/process_darwin.go` | macOS 进程匹配实现 |
| `agent/process_windows.go` | Windows 进程匹配实现 |
| `internal/alerts/alerts_process.go` | HandleProcessAlerts 告警评估 |

### 修改文件

| 文件路径 | 修改内容 |
|----------|----------|
| `internal/entities/system/system.go` | CombinedData 新增 Processes 字段 |
| `agent/agent.go` | gatherStats 中调用进程匹配 |
| `agent/config` 相关 | AgentConfig 新增 ProcessPatterns |
| SyncAgentConfig 逻辑 | 聚合正则并下发 |
| `internal/hub/systems/system_manager.go` | 调用 HandleProcessAlerts |
| `internal/site/src/lib/alerts.ts` | 新增 ProcessStatus 类型 |
| 告警配置 UI 组件 | 正则输入 + 下拉框 + 滑条 |
