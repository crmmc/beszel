package alerts

import (
	"fmt"
	"math"
	"regexp"

	"github.com/henrygd/beszel/internal/entities/systemd"

	"ganigeorgiev.com/pocketbase/ozzo-validation/v4"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

// alertEnumMax holds the largest valid value of each alert whose value is an
// enum rather than a threshold.
var alertEnumMax = map[string]uint8{
	"ServiceStatus": uint8(systemd.StatusFailed),
	"DockerState":   ExpectUnhealthy,
	"ProcessStatus": 1,
}

// alertEnumValue converts a status alert's value to its enum. It rejects NaN,
// infinities, fractions and out-of-range integers instead of truncating them.
func alertEnumValue(name string, value float64) (uint8, error) {
	max, ok := alertEnumMax[name]
	if !ok {
		return 0, nil
	}
	// NaN fails the truncation comparison; ±Inf fail the range checks.
	if value != math.Trunc(value) || value < 0 || value > float64(max) {
		return 0, fmt.Errorf("invalid %s alert value: %v", name, value)
	}
	return uint8(value), nil
}

// validateAlertRecord runs on every alerts record save, including SaveNoValidate,
// so the collection API and internal writes follow the same rules as the
// user-alerts API.
func validateAlertRecord(e *core.RecordEvent) error {
	record := e.Record
	if err := validateAlertFields(record.GetString("name"), record.GetFloat("value"), record.GetString("target")); err != nil {
		return err
	}
	return e.Next()
}

func validateAlertFields(name string, value float64, target string) error {
	if _, err := alertEnumValue(name, value); err != nil {
		return validation.Errors{"value": validation.NewError("validation_alert_value", err.Error())}
	}
	if name != "ProcessStatus" {
		return nil
	}
	if target == "" {
		return validation.Errors{"target": validation.NewError("validation_required", "target (regex pattern) is required for ProcessStatus")}
	}
	// The agent matches with Go's regexp (RE2), so the same compiler decides what is valid.
	if _, err := regexp.Compile(target); err != nil {
		return validation.Errors{"target": validation.NewError("validation_invalid_regex", "invalid regex pattern: "+err.Error())}
	}
	return nil
}
