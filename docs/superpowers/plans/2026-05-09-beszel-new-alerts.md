# Beszel 新增 9 个告警指标 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 为 Beszel 新增 9 个告警指标（5 个系统级 + 4 个 Docker 容器级），全部支持 `min`（分钟数）时间窗口聚合。

**Architecture:** 阶段 1 扩展现有 `SystemAlertStats` 结构体和 `HandleSystemAlerts` switch，复用 `system_stats` 历史聚合。阶段 2 新增 `alerts_containers.go`，查询 `container_stats` 表实现 Docker 告警，通过 `CachedAlertData.Target` 字段支持按容器名称过滤。

**Tech Stack:** Go (PocketBase framework), TypeScript/React (前端 alerts UI), PocketBase migrations

---

## File Structure

| 文件 | 职责 |
|------|------|
| `internal/entities/system/system.go` | `Stats` 加 `Services` 字段（供 system_stats 历史聚合） |
| `internal/entities/container/container.go` | `Stats` 加 Health/Status JSON 标签（供 container_stats 历史聚合） |
| `internal/hub/systems/system.go` | `createRecords` 复制 `Info.Services` → `Stats.Services` |
| `internal/alerts/alerts.go` | `SystemAlertStats` / `SystemAlertGPUData` 结构体扩展 |
| `internal/alerts/alerts_system.go` | 5 个新 system alert case |
| `internal/alerts/alerts_containers.go` | **新增** — Docker 容器告警处理 |
| `internal/alerts/alerts_cache.go` | `CachedAlertData` 加 `Target` 字段 |
| `internal/alerts/alerts_api.go` | API 支持 `target` 参数 |
| `internal/hub/systems/system_manager.go` | 调用 `HandleContainerAlerts` |
| `internal/migrations/1_add_alert_target_and_types.go` | **新增** — DB schema 迁移 |
| `internal/site/src/lib/alerts.ts` | 9 条新 alertInfo 配置 |
| `internal/site/src/types.d.ts` | `AlertInfo` 加 `supportsTarget`；`AlertRecord` 加 `target` |
| `internal/site/src/components/alerts/alerts-sheet.tsx` | Docker 告警 target 输入框 |

---

## Task 1: DB Migration — 新增 target 字段和告警类型

**Files:**
- Create: `internal/migrations/1_add_alert_target_and_types.go`

- [ ] **Step 1: 创建 migration 文件**

```go
package migrations

import (
	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tools/migrate"
)

func init() {
	migrate.Register(func(app core.App) error {
		collection, err := app.FindCollectionByNameOrId("alerts")
		if err != nil {
			return err
		}

		// Add target text field
		collection.Fields.Add(&core.TextField{
			Name: "target",
		})

		// Extend name select field with new values
		nameField := collection.Fields.GetByName("name")
		if selectField, ok := nameField.(*core.SelectField); ok {
			selectField.Values = append(selectField.Values,
				"Swap", "Services", "DiskIO", "CPUIOwait", "GPUMemory",
				"DockerStatus", "DockerHealth", "DockerCPU", "DockerMemory",
			)
		}

		if err := app.Save(collection); err != nil {
			return err
		}

		// Drop old unique index and create new one with target
		_, err = app.DB().NewQuery(`
			DROP INDEX IF EXISTS idx_MnhEt21L5r;
			CREATE UNIQUE INDEX idx_alerts_user_system_name_target ON alerts (user, system, name, target);
		`).Execute()
		return err
	}, func(app core.App) error {
		// Rollback: remove target field and restore old index
		collection, err := app.FindCollectionByNameOrId("alerts")
		if err != nil {
			return err
		}
		collection.Fields.RemoveByName("target")
		if err := app.Save(collection); err != nil {
			return err
		}
		_, err = app.DB().NewQuery(`
			DROP INDEX IF EXISTS idx_alerts_user_system_name_target;
			CREATE UNIQUE INDEX idx_MnhEt21L5r ON alerts (user, system, name);
		`).Execute()
		return err
	})
}
```

- [ ] **Step 2: 验证编译通过**

Run: `cd /Users/easyops/coding/beszel && go build ./...`
Expected: 编译成功，无错误

- [ ] **Step 3: Commit**

```bash
git add internal/migrations/1_add_alert_target_and_types.go
git commit -m "feat(alerts): add migration for target field and new alert types"
```

---

## Task 2: 扩展 SystemAlertStats 和 CachedAlertData

**Files:**
- Modify: `internal/alerts/alerts.go:49-63`
- Modify: `internal/alerts/alerts_cache.go:10-29`

- [ ] **Step 1: 扩展 SystemAlertStats 结构体**

在 `internal/alerts/alerts.go` 的 `SystemAlertStats` 中新增字段：

```go
type SystemAlertStats struct {
	Cpu          float64                       `json:"cpu"`
	Mem          float64                       `json:"mp"`
	Disk         float64                       `json:"dp"`
	Bandwidth    [2]uint64                     `json:"b"`
	GPU          map[string]SystemAlertGPUData `json:"g"`
	Temperatures map[string]float32            `json:"t"`
	LoadAvg      [3]float64                    `json:"la"`
	Battery      [2]uint8                      `json:"bat"`
	ExtraFs      map[string]SystemAlertFsStats `json:"efs"`
	Swap         float64                       `json:"s"`
	SwapUsed     float64                       `json:"su"`
	DiskIoStats  [6]float64                    `json:"dios"`
	CpuBreakdown []float64                     `json:"cpub"`
	Services     []uint16                      `json:"sv"`
}
```

- [ ] **Step 2: 扩展 SystemAlertGPUData**

```go
type SystemAlertGPUData struct {
	Usage       float64 `json:"u"`
	MemoryUsed  float64 `json:"mu"`
	MemoryTotal float64 `json:"mt"`
}
```

- [ ] **Step 3: 扩展 CachedAlertData**

在 `internal/alerts/alerts_cache.go` 中：

```go
type CachedAlertData struct {
	Id        string
	SystemID  string
	UserID    string
	Name      string
	Value     float64
	Triggered bool
	Min       uint8
	Target    string
}

func (a *CachedAlertData) PopulateFromRecord(record *core.Record) {
	a.Id = record.Id
	a.SystemID = record.GetString("system")
	a.UserID = record.GetString("user")
	a.Name = record.GetString("name")
	a.Value = record.GetFloat("value")
	a.Triggered = record.GetBool("triggered")
	a.Min = uint8(record.GetInt("min"))
	a.Target = record.GetString("target")
}
```

- [ ] **Step 4: 验证编译通过**

Run: `cd /Users/easyops/coding/beszel && go build ./...`
Expected: 编译成功

- [ ] **Step 5: Commit**

```bash
git add internal/alerts/alerts.go internal/alerts/alerts_cache.go
git commit -m "feat(alerts): extend SystemAlertStats and CachedAlertData for new alert types"
```

---

## Task 3: Entity 层变更 — Stats.Services 和 container JSON 标签

**Files:**
- Modify: `internal/entities/system/system.go:13-53` (Stats struct)
- Modify: `internal/entities/container/container.go:148-149` (Health/Status JSON tags)
- Modify: `internal/hub/systems/system.go:186-225` (createRecords)

- [ ] **Step 1: 在 system.Stats 结构体末尾添加 Services 字段**

在 `internal/entities/system/system.go` 的 `Stats` struct 中，`MaxDiskIoStats` 之后添加：

```go
	Services       [2]uint16            `json:"sv,omitzero" cbor:"36,keyasint,omitzero"` // [totalServices, numFailedServices]
```

- [ ] **Step 2: 为 container.Stats 的 Health 和 Status 添加 JSON 标签**

在 `internal/entities/container/container.go` 中，修改 `Health` 和 `Status` 字段：

```go
	Health DockerHealth `json:"h,omitzero" cbor:"5,keyasint"`
	Status string       `json:"s,omitempty" cbor:"6,keyasint"`
```

注意：这会使新写入的 `container_stats` 记录包含 health/status 数据。旧记录不受影响（反序列化时为零值）。

- [ ] **Step 3: 在 createRecords 中复制 Info.Services 到 Stats.Services**

在 `internal/hub/systems/system.go` 的 `createRecords` 函数中，`systemStatsRecord.Set("stats", data.Stats)` 之前添加：

```go
		// Copy services data from Info to Stats for historical aggregation
		if len(data.Info.Services) >= 2 {
			data.Stats.Services = [2]uint16{data.Info.Services[0], data.Info.Services[1]}
		}
```

- [ ] **Step 4: 验证编译通过**

Run: `cd /Users/easyops/coding/beszel && go build ./...`
Expected: 编译成功

- [ ] **Step 5: 运行现有测试**

Run: `cd /Users/easyops/coding/beszel && go test ./internal/... -count=1 2>&1 | tail -20`
Expected: 所有测试通过

- [ ] **Step 6: Commit**

```bash
git add internal/entities/system/system.go internal/entities/container/container.go internal/hub/systems/system.go
git commit -m "feat(alerts): add Stats.Services field and container Health/Status JSON tags"
```

---

## Task 4: 实现 5 个系统级告警 case

**Files:**
- Modify: `internal/alerts/alerts_system.go:31-70` (switch block)
- Modify: `internal/alerts/alerts_system.go:185-238` (aggregation switch block)

- [ ] **Step 1: 在 HandleSystemAlerts 的第一个 switch 中新增 5 个 case**

在 `alerts_system.go` 的 switch（约 line 31-70）中，`case "Battery":` 之后添加：

```go
		case "Swap":
			if data.Stats.Swap == 0 {
				continue
			}
			val = data.Stats.SwapUsed / data.Stats.Swap * 100
		case "Services":
			if len(data.Info.Services) < 2 {
				continue
			}
			val = float64(data.Info.Services[1])
			unit = ""
		case "DiskIO":
			val = data.Stats.DiskIoStats[2]
		case "CPUIOwait":
			if len(data.Stats.CpuBreakdown) < 3 {
				continue
			}
			val = data.Stats.CpuBreakdown[2]
		case "GPUMemory":
			maxMemPct := 0.0
			for _, gpu := range data.Stats.GPUData {
				if gpu.MemoryTotal > 0 {
					pct := gpu.MemoryUsed / gpu.MemoryTotal * 100
					if pct > maxMemPct {
						maxMemPct = pct
					}
				}
			}
			val = maxMemPct
```

- [ ] **Step 2: 在历史聚合 switch 中新增 5 个 case**

在 `alerts_system.go` 的第二个 switch（约 line 185-238，`case "Battery":` 之后）添加：

```go
			case "Swap":
				if stats.Swap > 0 {
					alert.val += stats.SwapUsed / stats.Swap * 100
				}
			case "Services":
				if len(stats.Services) >= 2 {
					alert.val += float64(stats.Services[1])
				}
			case "DiskIO":
				alert.val += stats.DiskIoStats[2]
			case "CPUIOwait":
				if len(stats.CpuBreakdown) >= 3 {
					alert.val += stats.CpuBreakdown[2]
				}
			case "GPUMemory":
				maxMemPct := 0.0
				for _, gpu := range stats.GPU {
					if gpu.MemoryTotal > 0 {
						pct := gpu.MemoryUsed / gpu.MemoryTotal * 100
						if pct > maxMemPct {
							maxMemPct = pct
						}
					}
				}
				alert.val += maxMemPct
```

- [ ] **Step 3: 更新 GetAlertsExcludingNames 调用**

在 `HandleSystemAlerts` 的第一行（line 17），确认 Docker 告警名称也被排除：

```go
alerts := am.alertsCache.GetAlertsExcludingNames(systemRecord.Id, "Status", "DockerStatus", "DockerHealth", "DockerCPU", "DockerMemory")
```

- [ ] **Step 4: 验证编译通过**

Run: `cd /Users/easyops/coding/beszel && go build ./...`
Expected: 编译成功

- [ ] **Step 5: 运行现有测试确认无回归**

Run: `cd /Users/easyops/coding/beszel && go test ./internal/alerts/... -v -count=1`
Expected: 所有现有测试通过

- [ ] **Step 6: Commit**

```bash
git add internal/alerts/alerts_system.go
git commit -m "feat(alerts): add Swap, Services, DiskIO, CPUIOwait, GPUMemory system alerts"
```

---

## Task 5: Docker 容器告警处理

**Files:**
- Create: `internal/alerts/alerts_containers.go`

- [ ] **Step 1: 创建 alerts_containers.go**

```go
package alerts

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/henrygd/beszel/internal/entities/container"

	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tools/types"
)

var dockerAlertNames = map[string]struct{}{
	"DockerStatus": {},
	"DockerHealth": {},
	"DockerCPU":    {},
	"DockerMemory": {},
}

func IsDockerAlert(name string) bool {
	_, ok := dockerAlertNames[name]
	return ok
}

func (am *AlertManager) HandleContainerAlerts(systemRecord *core.Record) error {
	allAlerts := am.alertsCache.GetSystemAlerts(systemRecord.Id)
	var dockerAlerts []CachedAlertData
	for _, a := range allAlerts {
		if IsDockerAlert(a.Name) {
			dockerAlerts = append(dockerAlerts, a)
		}
	}
	if len(dockerAlerts) == 0 {
		return nil
	}

	now := systemRecord.GetDateTime("updated").Time().UTC()

	// Determine oldest time window needed
	oldestTime := now
	for _, alert := range dockerAlerts {
		min := max(1, alert.Min)
		t := now.Add(-time.Duration(min) * time.Minute)
		if t.Before(oldestTime) {
			oldestTime = t
		}
	}

	// Query container_stats records
	containerStats := []struct {
		Stats   []byte         `db:"stats"`
		Created types.DateTime `db:"created"`
	}{}

	err := am.hub.DB().
		Select("stats", "created").
		From("container_stats").
		Where(dbx.NewExp(
			"system={:system} AND type='1m' AND created > {:created}",
			dbx.Params{
				"system":  systemRecord.Id,
				"created": oldestTime.Add(-time.Second * 90),
			},
		)).
		OrderBy("created").
		All(&containerStats)
	if err != nil || len(containerStats) == 0 {
		return err
	}

	for _, alertData := range dockerAlerts {
		min := max(1, alertData.Min)
		alertTime := now.Add(-time.Duration(min) * time.Minute)

		var matchCount uint8
		var valSum float64
		var abnormalCount uint8

		for _, stat := range containerStats {
			statTime := stat.Created.Time().Add(-time.Second * 10)
			if statTime.Before(alertTime) {
				continue
			}

			var containers []container.Stats
			if err := json.Unmarshal(stat.Stats, &containers); err != nil {
				continue
			}

			for i := range containers {
				c := &containers[i]
				if alertData.Target != "" && c.Name != alertData.Target {
					continue
				}

				switch alertData.Name {
				case "DockerStatus":
					matchCount++
					if c.Status != "running" {
						abnormalCount++
					}
				case "DockerHealth":
					if c.Health == container.DockerHealthNone {
						continue
					}
					matchCount++
					if c.Health != container.DockerHealthHealthy {
						abnormalCount++
					}
				case "DockerCPU":
					matchCount++
					valSum += c.Cpu
				case "DockerMemory":
					matchCount++
					valSum += c.Mem
				}

				// For target="" (global), only need one container match per record
				if alertData.Target == "" && alertData.Name != "DockerCPU" && alertData.Name != "DockerMemory" {
					break
				}
			}
		}

		if matchCount == 0 {
			continue
		}

		minCount := float32(min) / 1.2
		if float32(matchCount) < minCount && min > 1 {
			continue
		}

		triggered := alertData.Triggered
		switch alertData.Name {
		case "DockerStatus", "DockerHealth":
			allAbnormal := abnormalCount == matchCount
			if !triggered && allAbnormal {
				go am.sendContainerAlert(alertData, systemRecord, true)
			} else if triggered && !allAbnormal {
				go am.sendContainerAlert(alertData, systemRecord, false)
			}
		case "DockerCPU", "DockerMemory":
			avg := valSum / float64(matchCount)
			threshold := alertData.Value
			if !triggered && avg > threshold {
				go am.sendContainerAlert(alertData, systemRecord, true)
			} else if triggered && avg <= threshold {
				go am.sendContainerAlert(alertData, systemRecord, false)
			}
		}
	}
	return nil
}

func (am *AlertManager) sendContainerAlert(alertData CachedAlertData, systemRecord *core.Record, triggered bool) {
	systemName := systemRecord.GetString("name")
	target := alertData.Target
	if target == "" {
		target = "any container"
	}

	var subject string
	switch alertData.Name {
	case "DockerStatus":
		if triggered {
			subject = fmt.Sprintf("%s: container %s not running", systemName, target)
		} else {
			subject = fmt.Sprintf("%s: container %s recovered", systemName, target)
		}
	case "DockerHealth":
		if triggered {
			subject = fmt.Sprintf("%s: container %s unhealthy", systemName, target)
		} else {
			subject = fmt.Sprintf("%s: container %s healthy", systemName, target)
		}
	case "DockerCPU":
		if triggered {
			subject = fmt.Sprintf("%s: container %s CPU above threshold", systemName, target)
		} else {
			subject = fmt.Sprintf("%s: container %s CPU below threshold", systemName, target)
		}
	case "DockerMemory":
		if triggered {
			subject = fmt.Sprintf("%s: container %s memory above threshold", systemName, target)
		} else {
			subject = fmt.Sprintf("%s: container %s memory below threshold", systemName, target)
		}
	}

	if err := am.setAlertTriggered(alertData, triggered); err != nil {
		return
	}
	am.SendAlert(AlertMessageData{
		UserID:   alertData.UserID,
		SystemID: systemRecord.Id,
		Title:    subject,
		Message:  subject,
		Link:     am.hub.MakeLink("system", systemRecord.Id),
		LinkText: "View " + systemName,
	})
}
```

- [ ] **Step 2: 验证编译通过**

Run: `cd /Users/easyops/coding/beszel && go build ./...`
Expected: 编译成功

- [ ] **Step 3: Commit**

```bash
git add internal/alerts/alerts_containers.go
git commit -m "feat(alerts): add Docker container alerts handler"
```

---

## Task 6: 集成 HandleContainerAlerts 到 SystemManager

**Files:**
- Modify: `internal/hub/systems/system_manager.go:52-57` (hubLike interface)
- Modify: `internal/hub/systems/system_manager.go:214-219` (alert trigger)

- [ ] **Step 1: 在 hubLike 接口中添加 HandleContainerAlerts**

在 `internal/hub/systems/system_manager.go` 的 `hubLike` interface 中添加：

```go
type hubLike interface {
	core.App
	GetSSHKey(dataDir string) (ssh.Signer, error)
	HandleSystemAlerts(systemRecord *core.Record, data *system.CombinedData) error
	HandleContainerAlerts(systemRecord *core.Record) error
	HandleStatusAlerts(status string, systemRecord *core.Record) error
	CancelPendingStatusAlerts(systemID string)
}
```

- [ ] **Step 2: 在 onRecordAfterUpdateSuccess 中调用 HandleContainerAlerts**

在 `system_manager.go` 的 `HandleSystemAlerts` 调用之后（约 line 218）添加：

```go
		if err := sm.hub.HandleContainerAlerts(e.Record); err != nil {
			e.App.Logger().Error("Error handling container alerts", "err", err)
		}
```

- [ ] **Step 3: 验证编译通过**

Run: `cd /Users/easyops/coding/beszel && go build ./...`
Expected: 编译成功

- [ ] **Step 4: Commit**

```bash
git add internal/hub/systems/system_manager.go
git commit -m "feat(alerts): integrate HandleContainerAlerts into system manager"
```

---

## Task 7: API 支持 target 参数

**Files:**
- Modify: `internal/alerts/alerts_api.go:18-77` (UpsertUserAlerts)
- Modify: `internal/alerts/alerts_api.go:81-123` (DeleteUserAlerts)

- [ ] **Step 1: UpsertUserAlerts 支持 target**

修改 `UpsertUserAlerts` 的 reqData 和查询逻辑：

```go
func UpsertUserAlerts(e *core.RequestEvent) error {
	userID := e.Auth.Id

	reqData := struct {
		Min       uint8    `json:"min"`
		Value     float64  `json:"value"`
		Name      string   `json:"name"`
		Target    string   `json:"target"`
		Systems   []string `json:"systems"`
		Overwrite bool     `json:"overwrite"`
	}{}
	err := e.BindBody(&reqData)
	if err != nil || userID == "" || reqData.Name == "" || len(reqData.Systems) == 0 {
		return e.BadRequestError("Bad data", err)
	}

	alertsCollection, err := e.App.FindCachedCollectionByNameOrId("alerts")
	if err != nil {
		return err
	}

	err = e.App.RunInTransaction(func(txApp core.App) error {
		for _, systemId := range reqData.Systems {
			alertRecord, err := txApp.FindFirstRecordByFilter(alertsCollection,
				"system={:system} && name={:name} && user={:user} && target={:target}",
				dbx.Params{"system": systemId, "name": reqData.Name, "user": userID, "target": reqData.Target})

			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}

			if !reqData.Overwrite && alertRecord != nil {
				continue
			}

			if alertRecord == nil {
				alertRecord = core.NewRecord(alertsCollection)
				alertRecord.Set("user", userID)
				alertRecord.Set("system", systemId)
				alertRecord.Set("name", reqData.Name)
				alertRecord.Set("target", reqData.Target)
			}

			alertRecord.Set("value", reqData.Value)
			alertRecord.Set("min", reqData.Min)

			if err := txApp.SaveNoValidate(alertRecord); err != nil {
				return err
			}
		}
		return nil
	})

	if err != nil {
		return err
	}

	return e.JSON(http.StatusOK, map[string]any{"success": true})
}
```

- [ ] **Step 2: DeleteUserAlerts 支持 target**

修改 `DeleteUserAlerts`：

```go
func DeleteUserAlerts(e *core.RequestEvent) error {
	userID := e.Auth.Id

	reqData := struct {
		AlertName string   `json:"name"`
		Target    string   `json:"target"`
		Systems   []string `json:"systems"`
	}{}
	err := e.BindBody(&reqData)
	if err != nil || userID == "" || reqData.AlertName == "" || len(reqData.Systems) == 0 {
		return e.BadRequestError("Bad data", err)
	}

	var numDeleted uint16

	err = e.App.RunInTransaction(func(txApp core.App) error {
		for _, systemId := range reqData.Systems {
			alertRecord, err := txApp.FindFirstRecordByFilter("alerts",
				"system={:system} && name={:name} && user={:user} && target={:target}",
				dbx.Params{"system": systemId, "name": reqData.AlertName, "user": userID, "target": reqData.Target})

			if err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					continue
				}
				return err
			}

			if err := txApp.Delete(alertRecord); err != nil {
				return err
			}
			numDeleted++
		}
		return nil
	})

	if err != nil {
		return err
	}

	return e.JSON(http.StatusOK, map[string]any{"success": true, "count": numDeleted})
}
```

- [ ] **Step 3: 验证编译通过**

Run: `cd /Users/easyops/coding/beszel && go build ./...`
Expected: 编译成功

- [ ] **Step 4: 运行 API 测试**

Run: `cd /Users/easyops/coding/beszel && go test ./internal/alerts/ -run TestUserAlerts -v -count=1`
Expected: 测试通过（现有测试不传 target，默认空字符串，行为不变）

- [ ] **Step 5: Commit**

```bash
git add internal/alerts/alerts_api.go
git commit -m "feat(alerts): add target parameter support to alerts API"
```

---

## Task 8: 前端 — 新增 alertInfo 配置和类型

**Files:**
- Modify: `internal/site/src/lib/alerts.ts`
- Modify: `internal/site/src/types.d.ts:227-235` (AlertRecord)
- Modify: `internal/site/src/types.d.ts:324-336` (AlertInfo)

- [ ] **Step 1: 扩展 AlertInfo 接口**

在 `internal/site/src/types.d.ts` 的 `AlertInfo` 接口中添加：

```typescript
export interface AlertInfo {
	name: () => string
	unit: string
	icon: any
	desc: () => string
	max?: number
	min?: number
	step?: number
	start?: number
	singleDesc?: () => string
	invert?: boolean
	supportsTarget?: boolean
}
```

- [ ] **Step 2: 扩展 AlertRecord**

```typescript
export interface AlertRecord extends RecordModel {
	id: string
	system: string
	name: string
	triggered: boolean
	value: number
	min: number
	target?: string
}
```

- [ ] **Step 3: 在 alerts.ts 中新增 9 条 alertInfo**

在 `alertInfo` 对象的 `Battery` 之后添加（需要导入新图标）：

```typescript
import { t } from "@lingui/core/macro"
import { CpuIcon, HardDriveIcon, MemoryStickIcon, ServerIcon, ContainerIcon } from "lucide-react"
// ... existing imports ...
import { SwapIcon, ServiceIcon, DiskIOIcon, DockerIcon } from "@/components/ui/icons"
```

新增条目（使用现有可用图标，具体图标名称需确认项目中已有的）：

```typescript
	Swap: {
		name: () => t`Swap Usage`,
		unit: "%",
		icon: MemoryStickIcon,
		desc: () => t`Triggers when swap usage exceeds a threshold`,
	},
	Services: {
		name: () => t`Failed Services`,
		unit: "",
		icon: ServerIcon,
		desc: () => t`Triggers when number of failed services exceeds a threshold`,
		max: 50,
		start: 1,
	},
	DiskIO: {
		name: () => t`Disk IO Utilization`,
		unit: "%",
		icon: HardDriveIcon,
		desc: () => t`Triggers when disk IO utilization exceeds a threshold`,
	},
	CPUIOwait: {
		name: () => t`CPU IOwait`,
		unit: "%",
		icon: CpuIcon,
		desc: () => t`Triggers when CPU iowait exceeds a threshold`,
	},
	GPUMemory: {
		name: () => t`GPU Memory`,
		unit: "%",
		icon: GpuIcon,
		desc: () => t`Triggers when GPU memory usage exceeds a threshold`,
	},
	DockerStatus: {
		name: () => t`Container Status`,
		unit: "",
		icon: ServerIcon,
		desc: () => t`Triggers when a container stops running`,
		singleDesc: () => t`Container not running`,
		supportsTarget: true,
	},
	DockerHealth: {
		name: () => t`Container Health`,
		unit: "",
		icon: ServerIcon,
		desc: () => t`Triggers when a container health check fails`,
		singleDesc: () => t`Container unhealthy`,
		supportsTarget: true,
	},
	DockerCPU: {
		name: () => t`Container CPU`,
		unit: "%",
		icon: CpuIcon,
		desc: () => t`Triggers when container CPU usage exceeds a threshold`,
		supportsTarget: true,
	},
	DockerMemory: {
		name: () => t`Container Memory`,
		unit: " MB",
		icon: MemoryStickIcon,
		desc: () => t`Triggers when container memory usage exceeds a threshold`,
		max: 16384,
		start: 512,
		supportsTarget: true,
	},
```

- [ ] **Step 4: 更新 alertManager.fields**

在 `alerts.ts` 的 `fields` 常量中添加 `target`：

```typescript
const fields = "id,name,system,value,min,triggered,target"
```

- [ ] **Step 5: 验证前端编译**

Run: `cd /Users/easyops/coding/beszel/internal/site && npm run build`
Expected: 编译成功（可能有图标导入需要调整）

- [ ] **Step 6: Commit**

```bash
git add internal/site/src/lib/alerts.ts internal/site/src/types.d.ts
git commit -m "feat(alerts): add frontend alertInfo for 9 new alert types"
```

---

## Task 9: 前端 — alerts-sheet 支持 target 输入

**Files:**
- Modify: `internal/site/src/components/alerts/alerts-sheet.tsx`

- [ ] **Step 1: 在 AlertContent 组件中添加 target 输入框**

在 `AlertContent` 组件中，当 `alertData.supportsTarget` 为 true 时，显示一个容器名称输入框。在 `checked && (` 块内、slider 区域之前添加：

```tsx
{checked && alertData.supportsTarget && (
	<div className="px-4 pb-2">
		<label className="text-sm text-muted-foreground block mb-1">
			<Trans>Container name (empty = all containers)</Trans>
		</label>
		<Input
			type="text"
			placeholder="e.g. nginx"
			value={target}
			onChange={(e) => {
				const newTarget = e.target.value.trim()
				setTarget(newTarget)
				sendUpsert(min, value)
			}}
			className="h-8"
		/>
	</div>
)}
```

- [ ] **Step 2: 扩展 upsertAlerts 和 deleteAlerts 支持 target**

修改 `upsertAlerts` 函数签名和调用：

```typescript
const upsertAlerts = debounce(
	async ({ name, value, min, systems, target }: { name: string; value: number; min: number; systems: string[]; target?: string }) => {
		try {
			await pb.send<{ success: boolean }>(endpoint, {
				method: "POST",
				body: { name, value, min, systems, overwrite: true, target: target || "" },
			})
		} catch (error) {
			failedUpdateToast(error)
		}
	},
	alertDebounce
)

const deleteAlerts = debounce(async ({ name, systems, target }: { name: string; systems: string[]; target?: string }) => {
	try {
		await pb.send<{ success: boolean }>(endpoint, {
			method: "DELETE",
			body: { name, systems, target: target || "" },
		})
	} catch (error) {
		failedUpdateToast(error)
	}
}, alertDebounce)
```

- [ ] **Step 3: AlertContent 组件添加 target state 并传递给 upsert/delete**

在 `AlertContent` 中添加 target state：

```typescript
const [target, setTarget] = useState(alert?.target || "")
```

修改 `sendUpsert` 函数：

```typescript
function sendUpsert(min: number, value: number) {
	const systems = getSystemIds()
	systems.length &&
		upsertAlerts({
			name: alertKey,
			value,
			min,
			systems,
			target,
		})
}
```

修改 `onCheckedChange` 中的 `deleteAlerts` 调用：

```typescript
deleteAlerts({ name: alertKey, systems: getSystemIds(), target })
```

- [ ] **Step 4: 验证前端编译**

Run: `cd /Users/easyops/coding/beszel/internal/site && npm run build`
Expected: 编译成功

- [ ] **Step 5: Commit**

```bash
git add internal/site/src/components/alerts/alerts-sheet.tsx
git commit -m "feat(alerts): add target input for Docker container alerts in UI"
```

---

## Task 10: 运行完整测试套件并验证

**Files:** (无新文件)

- [ ] **Step 1: 运行 Go 测试**

Run: `cd /Users/easyops/coding/beszel && go test ./internal/alerts/... -v -count=1`
Expected: 所有测试通过

- [ ] **Step 2: 运行前端构建**

Run: `cd /Users/easyops/coding/beszel/internal/site && npm run build`
Expected: 构建成功

- [ ] **Step 3: 运行完整 Go 构建**

Run: `cd /Users/easyops/coding/beszel && go build ./...`
Expected: 编译成功

- [ ] **Step 4: 最终 Commit（如有遗漏修复）**

```bash
git add -A
git commit -m "fix(alerts): address build issues from new alert types"
```
