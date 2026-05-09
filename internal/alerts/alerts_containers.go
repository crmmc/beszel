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

	oldestTime := now
	for _, alert := range dockerAlerts {
		min := max(1, alert.Min)
		t := now.Add(-time.Duration(min) * time.Minute)
		if t.Before(oldestTime) {
			oldestTime = t
		}
	}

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

				if alertData.Target != "" {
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