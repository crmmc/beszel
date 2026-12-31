//go:build testing

package agent

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	shared "github.com/henrygd/beszel/internal/entities/agentconfig"
	"github.com/henrygd/beszel/internal/entities/system"

	"github.com/shirou/gopsutil/v4/common"
	"github.com/shirou/gopsutil/v4/sensors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIsValidSensor(t *testing.T) {
	tests := []struct {
		name          string
		sensorName    string
		config        *SensorConfig
		expectedValid bool
	}{
		{
			name:       "Whitelist - sensor in list",
			sensorName: "cpu_temp",
			config: &SensorConfig{
				sensors: sensorFilter{
					sensors:     map[string]struct{}{"cpu_temp": {}},
					isBlacklist: false,
				},
			},
			expectedValid: true,
		},
		{
			name:       "Whitelist - sensor not in list",
			sensorName: "gpu_temp",
			config: &SensorConfig{
				sensors: sensorFilter{
					sensors:     map[string]struct{}{"cpu_temp": {}},
					isBlacklist: false,
				},
			},
			expectedValid: false,
		},
		{
			name:       "Blacklist - sensor in list",
			sensorName: "cpu_temp",
			config: &SensorConfig{
				sensors: sensorFilter{
					sensors:     map[string]struct{}{"cpu_temp": {}},
					isBlacklist: true,
				},
			},
			expectedValid: false,
		},
		{
			name:       "Blacklist - sensor not in list",
			sensorName: "gpu_temp",
			config: &SensorConfig{
				sensors: sensorFilter{
					sensors:     map[string]struct{}{"cpu_temp": {}},
					isBlacklist: true,
				},
			},
			expectedValid: true,
		},
		{
			name:       "Whitelist with wildcard - matching pattern",
			sensorName: "core_0_temp",
			config: &SensorConfig{
				sensors: sensorFilter{
					sensors:      map[string]struct{}{"core_*_temp": {}},
					isBlacklist:  false,
					hasWildcards: true,
				},
			},
			expectedValid: true,
		},
		{
			name:       "Whitelist with wildcard - non-matching pattern",
			sensorName: "gpu_temp",
			config: &SensorConfig{
				sensors: sensorFilter{
					sensors:      map[string]struct{}{"core_*_temp": {}},
					isBlacklist:  false,
					hasWildcards: true,
				},
			},
			expectedValid: false,
		},
		{
			name:       "Blacklist with wildcard - matching pattern",
			sensorName: "core_0_temp",
			config: &SensorConfig{
				sensors: sensorFilter{
					sensors:      map[string]struct{}{"core_*_temp": {}},
					isBlacklist:  true,
					hasWildcards: true,
				},
			},
			expectedValid: false,
		},
		{
			name:       "Blacklist with wildcard - non-matching pattern",
			sensorName: "gpu_temp",
			config: &SensorConfig{
				sensors: sensorFilter{
					sensors:      map[string]struct{}{"core_*_temp": {}},
					isBlacklist:  true,
					hasWildcards: true,
				},
			},
			expectedValid: true,
		},
		{
			name:       "No sensors configured",
			sensorName: "any_temp",
			config: &SensorConfig{
				sensors: sensorFilter{
					sensors:      map[string]struct{}{},
					isBlacklist:  false,
					hasWildcards: false,
				},
				skipCollection: false,
			},
			expectedValid: true,
		},
		{
			name:       "Mixed patterns in whitelist - exact match",
			sensorName: "cpu_temp",
			config: &SensorConfig{
				sensors: sensorFilter{
					sensors:      map[string]struct{}{"cpu_temp": {}, "core_*_temp": {}},
					isBlacklist:  false,
					hasWildcards: true,
				},
			},
			expectedValid: true,
		},
		{
			name:       "Mixed patterns in whitelist - wildcard match",
			sensorName: "core_1_temp",
			config: &SensorConfig{
				sensors: sensorFilter{
					sensors:      map[string]struct{}{"cpu_temp": {}, "core_*_temp": {}},
					isBlacklist:  false,
					hasWildcards: true,
				},
			},
			expectedValid: true,
		},
		{
			name:       "Mixed patterns in blacklist - exact match",
			sensorName: "cpu_temp",
			config: &SensorConfig{
				sensors: sensorFilter{
					sensors:      map[string]struct{}{"cpu_temp": {}, "core_*_temp": {}},
					isBlacklist:  true,
					hasWildcards: true,
				},
			},
			expectedValid: false,
		},
		{
			name:       "Mixed patterns in blacklist - wildcard match",
			sensorName: "core_1_temp",
			config: &SensorConfig{
				sensors: sensorFilter{
					sensors:      map[string]struct{}{"cpu_temp": {}, "core_*_temp": {}},
					isBlacklist:  true,
					hasWildcards: true,
				},
			},
			expectedValid: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := isValidSensor(tt.sensorName, tt.config)
			assert.Equal(t, tt.expectedValid, result, "isValidSensor(%q, config) returned unexpected result", tt.sensorName)
		})
	}
}

func TestNewSensorConfigWithEnv(t *testing.T) {
	agent := &Agent{}

	tests := []struct {
		name           string
		primarySensor  string
		sysSensors     string
		sensors        string
		sensorsTimeout string
		skipCollection bool
		expectedConfig *SensorConfig
	}{
		{
			name:          "Empty configuration",
			primarySensor: "",
			sysSensors:    "",
			sensors:       "",
			expectedConfig: &SensorConfig{
				context:       context.Background(),
				primarySensor: "",
				timeout:       2 * time.Second,
				sensors: sensorFilter{
					sensors:      map[string]struct{}{},
					isBlacklist:  false,
					hasWildcards: false,
				},
				skipCollection: false,
			},
		},
		{
			name:           "Custom timeout",
			primarySensor:  "",
			sysSensors:     "",
			sensors:        "",
			sensorsTimeout: "5s",
			expectedConfig: &SensorConfig{
				context: context.Background(),
				timeout: 5 * time.Second,
				sensors: sensorFilter{
					sensors: map[string]struct{}{},
				},
			},
		},
		{
			name:           "Invalid timeout falls back to default",
			primarySensor:  "",
			sysSensors:     "",
			sensors:        "",
			sensorsTimeout: "notaduration",
			expectedConfig: &SensorConfig{
				context: context.Background(),
				timeout: 2 * time.Second,
				sensors: sensorFilter{
					sensors: map[string]struct{}{},
				},
			},
		},
		{
			name:           "Explicitly set to empty string",
			primarySensor:  "",
			sysSensors:     "",
			sensors:        "",
			skipCollection: true,
			expectedConfig: &SensorConfig{
				context:       context.Background(),
				primarySensor: "",
				timeout:       2 * time.Second,
				sensors: sensorFilter{
					sensors:      map[string]struct{}{},
					isBlacklist:  false,
					hasWildcards: false,
				},
				skipCollection: true,
			},
		},
		{
			name:          "Primary sensor only - should create sensor map",
			primarySensor: "cpu_temp",
			sysSensors:    "",
			sensors:       "",
			expectedConfig: &SensorConfig{
				context:       context.Background(),
				primarySensor: "cpu_temp",
				timeout:       2 * time.Second,
				sensors: sensorFilter{
					sensors:      map[string]struct{}{},
					isBlacklist:  false,
					hasWildcards: false,
				},
			},
		},
		{
			name:          "Whitelist sensors",
			primarySensor: "cpu_temp",
			sysSensors:    "",
			sensors:       "cpu_temp,gpu_temp",
			expectedConfig: &SensorConfig{
				context:       context.Background(),
				primarySensor: "cpu_temp",
				timeout:       2 * time.Second,
				sensors: sensorFilter{
					sensors: map[string]struct{}{
						"cpu_temp": {},
						"gpu_temp": {},
					},
					isBlacklist:  false,
					hasWildcards: false,
				},
			},
		},
		{
			name:          "Blacklist sensors",
			primarySensor: "cpu_temp",
			sysSensors:    "",
			sensors:       "-cpu_temp,gpu_temp",
			expectedConfig: &SensorConfig{
				context:       context.Background(),
				primarySensor: "cpu_temp",
				timeout:       2 * time.Second,
				sensors: sensorFilter{
					sensors: map[string]struct{}{
						"cpu_temp": {},
						"gpu_temp": {},
					},
					isBlacklist:  true,
					hasWildcards: false,
				},
			},
		},
		{
			name:          "Sensors with wildcard",
			primarySensor: "cpu_temp",
			sysSensors:    "",
			sensors:       "cpu_*,gpu_temp",
			expectedConfig: &SensorConfig{
				context:       context.Background(),
				primarySensor: "cpu_temp",
				timeout:       2 * time.Second,
				sensors: sensorFilter{
					sensors: map[string]struct{}{
						"cpu_*":    {},
						"gpu_temp": {},
					},
					isBlacklist:  false,
					hasWildcards: true,
				},
			},
		},
		{
			name:          "Sensors with whitespace",
			primarySensor: "cpu_temp",
			sysSensors:    "",
			sensors:       "cpu_*, gpu_temp",
			expectedConfig: &SensorConfig{
				context:       context.Background(),
				primarySensor: "cpu_temp",
				timeout:       2 * time.Second,
				sensors: sensorFilter{
					sensors: map[string]struct{}{
						"cpu_*":    {},
						"gpu_temp": {},
					},
					isBlacklist:  false,
					hasWildcards: true,
				},
			},
		},
		{
			name:          "With SYS_SENSORS path",
			primarySensor: "cpu_temp",
			sysSensors:    "/custom/path",
			sensors:       "cpu_temp",
			expectedConfig: &SensorConfig{
				primarySensor: "cpu_temp",
				timeout:       2 * time.Second,
				sensors: sensorFilter{
					sensors: map[string]struct{}{
						"cpu_temp": {},
					},
					isBlacklist:  false,
					hasWildcards: false,
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := agent.newSensorConfigWithEnv(tt.primarySensor, tt.sysSensors, tt.sensors, tt.sensorsTimeout, tt.skipCollection, false)

			// Check primary sensor
			assert.Equal(t, tt.expectedConfig.primarySensor, result.primarySensor)

			// Check sensor map
			if tt.expectedConfig.sensors.sensors == nil {
				assert.Nil(t, result.sensors.sensors)
			} else {
				assert.Equal(t, len(tt.expectedConfig.sensors.sensors), len(result.sensors.sensors))
				for sensor := range tt.expectedConfig.sensors.sensors {
					_, exists := result.sensors.sensors[sensor]
					assert.True(t, exists, "Sensor %s should exist in the result", sensor)
				}
			}

			// Check flags
			assert.Equal(t, tt.expectedConfig.sensors.isBlacklist, result.sensors.isBlacklist)
			assert.Equal(t, tt.expectedConfig.sensors.hasWildcards, result.sensors.hasWildcards)
			assert.Equal(t, tt.expectedConfig.timeout, result.timeout)

			// Check context
			if tt.sysSensors != "" {
				// Verify context contains correct values
				envMap, ok := result.context.Value(common.EnvKey).(common.EnvMap)
				require.True(t, ok, "Context should contain EnvMap")
				sysPath, ok := envMap[common.HostSysEnvKey]
				require.True(t, ok, "EnvMap should contain HostSysEnvKey")
				assert.Equal(t, tt.sysSensors, sysPath)
			}
		})
	}
}

func TestNewSensorConfig(t *testing.T) {
	// Set test environment variables
	t.Setenv("BESZEL_AGENT_PRIMARY_SENSOR", "test_primary")
	t.Setenv("BESZEL_AGENT_SYS_SENSORS", "/test/path")
	t.Setenv("BESZEL_AGENT_SENSORS", "test_sensor1,test_*,test_sensor3")
	t.Setenv("BESZEL_AGENT_SENSORS_TIMEOUT", "7s")

	agent := &Agent{}
	result := agent.newSensorConfig()

	// Verify results
	assert.Equal(t, "test_primary", result.primarySensor)
	assert.Equal(t, 7*time.Second, result.timeout)
	assert.NotNil(t, result.sensors.sensors)
	assert.Equal(t, 3, len(result.sensors.sensors))
	assert.True(t, result.sensors.hasWildcards)
	assert.False(t, result.sensors.isBlacklist)

	// Check that sys sensors path is in context
	envMap, ok := result.context.Value(common.EnvKey).(common.EnvMap)
	require.True(t, ok, "Context should contain EnvMap")
	sysPath, ok := envMap[common.HostSysEnvKey]
	require.True(t, ok, "EnvMap should contain HostSysEnvKey")
	assert.Equal(t, "/test/path", sysPath)
}

func TestParseSensorFilter(t *testing.T) {
	tests := []struct {
		name     string
		val      string
		expected sensorFilter
	}{
		{"empty", "", sensorFilter{sensors: map[string]struct{}{}}},
		{"blacklist prefix only", "-", sensorFilter{sensors: map[string]struct{}{}, isBlacklist: true}},
		{"whitelist", "nct6791_fan2, nct6791_fan4,", sensorFilter{sensors: map[string]struct{}{"nct6791_fan2": {}, "nct6791_fan4": {}}}},
		{"blacklist with wildcard", "-gpio_fan_*,nct6791_fan1", sensorFilter{sensors: map[string]struct{}{"gpio_fan_*": {}, "nct6791_fan1": {}}, isBlacklist: true, hasWildcards: true}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, parseSensorFilter(tt.val))
		})
	}
}

func TestSensorFilterAllows(t *testing.T) {
	tests := []struct {
		name       string
		filter     string
		sensorName string
		expected   bool
	}{
		{"empty list allows all", "", "nct6791_fan1", true},
		{"blacklist prefix only allows all", "-", "nct6791_fan1", true},
		{"whitelist exact match", "nct6791_fan2", "nct6791_fan2", true},
		{"whitelist no match", "nct6791_fan2", "nct6791_fan1", false},
		{"blacklist exact match", "-gpio_fan_fan1", "gpio_fan_fan1", false},
		{"blacklist no match", "-gpio_fan_fan1", "nct6791_fan1", true},
		{"whitelist wildcard match", "nct6791_*", "nct6791_chassis", true},
		{"whitelist wildcard no match", "nct6791_*", "gpio_fan_fan1", false},
		{"blacklist wildcard match", "-*_fan1", "nct6791_fan1", false},
		{"blacklist wildcard no match", "-*_fan1", "nct6791_fan2", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, parseSensorFilter(tt.filter).allows(tt.sensorName))
		})
	}
}

func TestNewSensorConfigFanSensors(t *testing.T) {
	t.Setenv("SENSORS", "")
	t.Setenv("BESZEL_AGENT_SENSORS", "")

	t.Setenv("BESZEL_AGENT_FAN_SENSORS", "-gpio_fan_*")
	config := (&Agent{}).newSensorConfig()
	assert.False(t, config.skipFans)
	assert.True(t, config.fanSensors.isBlacklist)
	assert.True(t, config.fanSensors.hasWildcards)
	assert.Contains(t, config.fanSensors.sensors, "gpio_fan_*")
	// SENSORS is unaffected
	assert.Empty(t, config.sensors.sensors)

	// set but empty skips fan collection, like SENSORS
	t.Setenv("BESZEL_AGENT_FAN_SENSORS", "")
	config = (&Agent{}).newSensorConfig()
	assert.True(t, config.skipFans)
}

func TestScaleTemperature(t *testing.T) {
	tests := []struct {
		name     string
		input    float64
		expected float64
		desc     string
	}{
		// Normal temperatures (no scaling needed)
		{"normal_cpu_temp", 45.0, 45.0, "Normal CPU temperature"},
		{"normal_room_temp", 25.0, 25.0, "Normal room temperature"},
		{"high_cpu_temp", 85.0, 85.0, "High CPU temperature"},
		// Zero temperature
		{"zero_temp", 0.0, 0.0, "Zero temperature"},
		// Fractional values that should use 100x scaling
		{"fractional_45c", 0.45, 45.0, "0.45 should become 45°C (100x)"},
		{"fractional_25c", 0.25, 25.0, "0.25 should become 25°C (100x)"},
		{"fractional_60c", 0.60, 60.0, "0.60 should become 60°C (100x)"},
		{"fractional_75c", 0.75, 75.0, "0.75 should become 75°C (100x)"},
		{"fractional_30c", 0.30, 30.0, "0.30 should become 30°C (100x)"},
		// Fractional values that should use 1000x scaling
		{"millifractional_45c", 0.045, 45.0, "0.045 should become 45°C (1000x)"},
		{"millifractional_25c", 0.025, 25.0, "0.025 should become 25°C (1000x)"},
		{"millifractional_60c", 0.060, 60.0, "0.060 should become 60°C (1000x)"},
		{"millifractional_75c", 0.075, 75.0, "0.075 should become 75°C (1000x)"},
		{"millifractional_35c", 0.035, 35.0, "0.035 should become 35°C (1000x)"},
		// Edge cases - values outside reasonable range
		{"very_low_fractional", 0.01, 1.0, "0.01 should default to 100x scaling (1°C)"},
		{"very_high_fractional", 0.99, 99.0, "0.99 should default to 100x scaling (99°C)"},
		{"extremely_low", 0.001, 0.1, "0.001 should default to 100x scaling (0.1°C)"},
		// Boundary cases around the reasonable range (15-95°C)
		{"boundary_low_100x", 0.15, 15.0, "0.15 should use 100x scaling (15°C)"},
		{"boundary_high_100x", 0.95, 95.0, "0.95 should use 100x scaling (95°C)"},
		{"boundary_low_1000x", 0.015, 15.0, "0.015 should use 1000x scaling (15°C)"},
		{"boundary_high_1000x", 0.095, 95.0, "0.095 should use 1000x scaling (95°C)"},
		// Values just outside reasonable range
		{"just_below_range_100x", 0.14, 14.0, "0.14 should default to 100x (14°C)"},
		{"just_above_range_100x", 0.96, 96.0, "0.96 should default to 100x (96°C)"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := scaleTemperature(tt.input)
			assert.InDelta(t, tt.expected, result, 0.001,
				"scaleTemperature(%v) = %v, expected %v (%s)",
				tt.input, result, tt.expected, tt.desc)
		})
	}
}

func TestScaleTemperatureLogic(t *testing.T) {
	// Test the logic flow for ambiguous cases
	t.Run("prefers_100x_when_both_valid", func(t *testing.T) {
		// 0.5 could be 50°C (100x) or 500°C (1000x)
		// Should prefer 100x since it's tried first and is in range
		result := scaleTemperature(0.5)
		expected := 50.0
		assert.InDelta(t, expected, result, 0.001,
			"scaleTemperature(0.5) = %v, expected %v (should prefer 100x scaling)",
			result, expected)
	})

	t.Run("uses_1000x_when_100x_too_low", func(t *testing.T) {
		// 0.05 -> 5°C (100x, too low) or 50°C (1000x, in range)
		// Should use 1000x since 100x is below reasonable range
		result := scaleTemperature(0.05)
		expected := 50.0
		assert.InDelta(t, expected, result, 0.001,
			"scaleTemperature(0.05) = %v, expected %v (should use 1000x scaling)",
			result, expected)
	})

	t.Run("defaults_to_100x_when_both_invalid", func(t *testing.T) {
		// 0.005 -> 0.5°C (100x, too low) or 5°C (1000x, too low)
		// Should default to 100x scaling
		result := scaleTemperature(0.005)
		expected := 0.5
		assert.InDelta(t, expected, result, 0.001,
			"scaleTemperature(0.005) = %v, expected %v (should default to 100x)",
			result, expected)
	})
}

func TestGetTempsWithPanicRecovery(t *testing.T) {
	agent := &Agent{
		systemInfo: system.Info{},
		sensorConfig: &SensorConfig{
			context: context.Background(),
		},
	}

	tests := []struct {
		name        string
		getTempsFn  getTempsFn
		expectError bool
		errorMsg    string
	}{
		{
			name: "successful_function_call",
			getTempsFn: func(ctx context.Context) ([]sensors.TemperatureStat, error) {
				return []sensors.TemperatureStat{
					{SensorKey: "test_sensor", Temperature: 45.0},
				}, nil
			},
			expectError: false,
		},
		{
			name: "function_returns_error",
			getTempsFn: func(ctx context.Context) ([]sensors.TemperatureStat, error) {
				return []sensors.TemperatureStat{
					{SensorKey: "test_sensor", Temperature: 45.0},
				}, fmt.Errorf("sensor error")
			},
			expectError: false, // getTempsWithPanicRecovery ignores errors from the function
		},
		{
			name: "function_panics_with_string",
			getTempsFn: func(ctx context.Context) ([]sensors.TemperatureStat, error) {
				panic("test panic")
			},
			expectError: true,
			errorMsg:    "panic: test panic",
		},
		{
			name: "function_panics_with_error",
			getTempsFn: func(ctx context.Context) ([]sensors.TemperatureStat, error) {
				panic(fmt.Errorf("panic error"))
			},
			expectError: true,
			errorMsg:    "panic:",
		},
		{
			name: "function_panics_with_index_out_of_bounds",
			getTempsFn: func(ctx context.Context) ([]sensors.TemperatureStat, error) {
				slice := []int{1, 2, 3}
				_ = slice[10] // out of bounds panic
				return nil, nil
			},
			expectError: true,
			errorMsg:    "panic:",
		},
		{
			name: "function_panics_with_any_conversion",
			getTempsFn: func(ctx context.Context) ([]sensors.TemperatureStat, error) {
				var i any = "string"
				_ = i.(int) // type assertion panic
				return nil, nil
			},
			expectError: true,
			errorMsg:    "panic:",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var temps []sensors.TemperatureStat
			var err error

			// The function should not panic, regardless of what the injected function does
			assert.NotPanics(t, func() {
				temps, err = agent.getTempsWithPanicRecovery(tt.getTempsFn)
			}, "getTempsWithPanicRecovery should not panic")

			if tt.expectError {
				assert.Error(t, err, "Expected an error to be returned")
				if tt.errorMsg != "" {
					assert.Contains(t, err.Error(), tt.errorMsg,
						"Error message should contain expected text")
				}
				assert.Nil(t, temps, "Temps should be nil when panic occurs")
			} else {
				assert.NoError(t, err, "Should not return error for successful calls")
			}
		})
	}
}

func TestGetTempsWithTimeout(t *testing.T) {
	agent := &Agent{
		sensorConfig: &SensorConfig{
			context: context.Background(),
			timeout: 10 * time.Millisecond,
		},
	}

	t.Run("returns temperatures before timeout", func(t *testing.T) {
		temps, err := agent.getTempsWithTimeout(func(ctx context.Context) ([]sensors.TemperatureStat, error) {
			return []sensors.TemperatureStat{{SensorKey: "cpu_temp", Temperature: 42}}, nil
		})

		require.NoError(t, err)
		require.Len(t, temps, 1)
		assert.Equal(t, "cpu_temp", temps[0].SensorKey)
	})

	t.Run("returns timeout error when collector hangs", func(t *testing.T) {
		temps, err := agent.getTempsWithTimeout(func(ctx context.Context) ([]sensors.TemperatureStat, error) {
			time.Sleep(50 * time.Millisecond)
			return []sensors.TemperatureStat{{SensorKey: "cpu_temp", Temperature: 42}}, nil
		})

		assert.Nil(t, temps)
		assert.ErrorIs(t, err, errTemperatureFetchTimeout)
	})

	t.Run("skips while a timed out read is still blocked", func(t *testing.T) {
		agent := &Agent{sensorConfig: &SensorConfig{context: context.Background(), timeout: 10 * time.Millisecond}}
		release := make(chan struct{})
		_, err := agent.getTempsWithTimeout(func(ctx context.Context) ([]sensors.TemperatureStat, error) {
			<-release
			return nil, nil
		})
		assert.ErrorIs(t, err, errTemperatureFetchTimeout)

		called := false
		_, err = agent.getTempsWithTimeout(func(ctx context.Context) ([]sensors.TemperatureStat, error) {
			called = true
			return nil, nil
		})
		assert.ErrorIs(t, err, errSensorReadInFlight)
		assert.False(t, called)

		close(release)
		require.Eventually(t, func() bool { return !agent.tempsReading.Load() }, time.Second, time.Millisecond)
		_, err = agent.getTempsWithTimeout(func(ctx context.Context) ([]sensors.TemperatureStat, error) {
			return nil, nil
		})
		assert.NoError(t, err)
	})
}

func TestUpdateTemperaturesSkipsOnTimeout(t *testing.T) {
	agent := &Agent{
		systemInfo: system.Info{DashboardTemp: 99},
		sensorConfig: &SensorConfig{
			context: context.Background(),
			timeout: 10 * time.Millisecond,
		},
	}

	originalGetSensorTemps := getSensorTemps
	t.Cleanup(func() {
		getSensorTemps = originalGetSensorTemps
	})
	getSensorTemps = func(ctx context.Context) ([]sensors.TemperatureStat, error) {
		time.Sleep(50 * time.Millisecond)
		return nil, nil
	}

	stats := &system.Stats{
		Temperatures: map[string]float64{"stale": 50},
	}

	agent.updateTemperatures(stats)

	assert.Equal(t, 0.0, agent.systemInfo.DashboardTemp)
	assert.Equal(t, map[string]float64{}, stats.Temperatures)
}

func TestIsGpuSensorKey(t *testing.T) {
	for _, key := range []string{"xe", "XE_temp1", "amdgpu_edge", "NVIDIA"} {
		assert.True(t, isGpuSensorKey(key), key)
	}
	for _, key := range []string{"coretemp_core_0", "acpitz", "xen_temp", "myxe", ""} {
		assert.False(t, isGpuSensorKey(key), key)
	}
}

func TestSkipGpuSensorShadow(t *testing.T) {
	sysRoot := t.TempDir()
	writeFile(t, filepath.Join(sysRoot, "class", "hwmon", "hwmon0", "name"), "coretemp\n")
	writeFile(t, filepath.Join(sysRoot, "class", "hwmon", "hwmon0", "temp1_input"), "55000\n")
	writeFile(t, filepath.Join(sysRoot, "class", "hwmon", "hwmon1", "name"), "xe\n")
	writeFile(t, filepath.Join(sysRoot, "class", "hwmon", "hwmon1", "temp1_input"), "48000\n")
	writeFile(t, filepath.Join(sysRoot, "class", "thermal", "thermal_zone0", "type"), "cpu-thermal\n")
	writeFile(t, filepath.Join(sysRoot, "class", "thermal", "thermal_zone0", "temp"), "55000\n")
	writeFile(t, filepath.Join(sysRoot, "class", "thermal", "thermal_zone1", "type"), "gpu\n")
	writeFile(t, filepath.Join(sysRoot, "class", "thermal", "thermal_zone1", "temp"), "48000\n")

	shadow, err := buildNonGpuSysShadow(sysRoot)
	require.NoError(t, err)
	t.Cleanup(func() { os.RemoveAll(shadow) })

	assert.FileExists(t, filepath.Join(shadow, "class", "hwmon", "hwmon0", "temp1_input"))
	assert.NoFileExists(t, filepath.Join(shadow, "class", "hwmon", "hwmon1"))
	assert.FileExists(t, filepath.Join(shadow, "class", "thermal", "thermal_zone0", "temp"))
	assert.NoFileExists(t, filepath.Join(shadow, "class", "thermal", "thermal_zone1"))
}

func TestSkipGpuSensorShadowDeviceName(t *testing.T) {
	sysRoot := t.TempDir()
	writeFile(t, filepath.Join(sysRoot, "class", "hwmon", "hwmon0", "device", "name"), "coretemp\n")
	writeFile(t, filepath.Join(sysRoot, "class", "hwmon", "hwmon0", "device", "temp1_input"), "55000\n")
	writeFile(t, filepath.Join(sysRoot, "class", "hwmon", "hwmon1", "device", "name"), "xe\n")
	writeFile(t, filepath.Join(sysRoot, "class", "hwmon", "hwmon1", "device", "temp1_input"), "48000\n")

	shadow, err := buildNonGpuSysShadow(sysRoot)
	require.NoError(t, err)
	t.Cleanup(func() { os.RemoveAll(shadow) })

	assert.FileExists(t, filepath.Join(shadow, "class", "hwmon", "hwmon0", "device", "temp1_input"))
	assert.NoFileExists(t, filepath.Join(shadow, "class", "hwmon", "hwmon1"))
}

func TestSkipGpuSensorShadowKeepsThermalZonesWithoutNonGpuHwmon(t *testing.T) {
	sysRoot := t.TempDir()
	writeFile(t, filepath.Join(sysRoot, "class", "hwmon", "hwmon0", "name"), "xe\n")
	writeFile(t, filepath.Join(sysRoot, "class", "hwmon", "hwmon0", "temp1_input"), "48000\n")
	writeFile(t, filepath.Join(sysRoot, "class", "thermal", "thermal_zone0", "type"), "cpu-thermal\n")
	writeFile(t, filepath.Join(sysRoot, "class", "thermal", "thermal_zone0", "temp"), "55000\n")
	writeFile(t, filepath.Join(sysRoot, "class", "thermal", "thermal_zone1", "type"), "gpu\n")
	writeFile(t, filepath.Join(sysRoot, "class", "thermal", "thermal_zone1", "temp"), "48000\n")

	shadow, err := buildNonGpuSysShadow(sysRoot)
	require.NoError(t, err)
	t.Cleanup(func() { os.RemoveAll(shadow) })

	hwmonTemps, err := filepath.Glob(filepath.Join(shadow, "class", "hwmon", "hwmon*", "temp*_input"))
	require.NoError(t, err)
	assert.Empty(t, hwmonTemps)
	assert.FileExists(t, filepath.Join(shadow, "class", "thermal", "thermal_zone0", "temp"))
	assert.NoFileExists(t, filepath.Join(shadow, "class", "thermal", "thermal_zone1"))
}

func TestNewSensorConfigSkipGpuWiresShadow(t *testing.T) {
	agent := &Agent{}
	config := agent.newSensorConfigWithEnv("", "", "", "", false, true)

	assert.True(t, config.skipGPU)
	if runtime.GOOS != "linux" {
		assert.Empty(t, config.sensorShadow)
		assert.Nil(t, config.context.Value(common.EnvKey))
		return
	}
	envMap, ok := config.context.Value(common.EnvKey).(common.EnvMap)
	require.True(t, ok, "SKIP_GPU should point the sensor context at a sysfs shadow")
	shadow, ok := envMap[common.HostSysEnvKey]
	require.True(t, ok)
	assert.DirExists(t, filepath.Join(shadow, "class", "hwmon"))
	assert.Equal(t, shadow, config.sensorShadow)
	config.cleanupSensorShadow()
	assert.NoDirExists(t, shadow)
	assert.Empty(t, config.sensorShadow)
}

func TestSkipGpuShadowUsesSysSensorsRoot(t *testing.T) {
	sysRoot := t.TempDir()
	writeFile(t, filepath.Join(sysRoot, "class", "hwmon", "hwmon0", "name"), "coretemp\n")
	writeFile(t, filepath.Join(sysRoot, "class", "hwmon", "hwmon0", "temp1_input"), "55000\n")
	writeFile(t, filepath.Join(sysRoot, "class", "hwmon", "hwmon1", "name"), "xe\n")
	writeFile(t, filepath.Join(sysRoot, "class", "hwmon", "hwmon1", "temp1_input"), "48000\n")

	agent := &Agent{}
	config := agent.newSensorConfigWithEnv("", sysRoot, "", "", false, true)
	t.Cleanup(config.cleanupSensorShadow)

	envMap, ok := config.context.Value(common.EnvKey).(common.EnvMap)
	require.True(t, ok, "SKIP_GPU should point the sensor context at a sysfs shadow")
	shadow, ok := envMap[common.HostSysEnvKey]
	require.True(t, ok)
	if runtime.GOOS != "linux" {
		assert.Equal(t, sysRoot, shadow)
		assert.Empty(t, config.sensorShadow)
		return
	}
	require.NotEqual(t, sysRoot, shadow, "shadow must not be the SYS_SENSORS tree itself")

	target, err := os.Readlink(filepath.Join(shadow, "class", "hwmon", "hwmon0"))
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(sysRoot, "class", "hwmon", "hwmon0"), target)
	assert.NoFileExists(t, filepath.Join(shadow, "class", "hwmon", "hwmon1"))
}

func TestUpdateTemperaturesSkipCollectionResetsDashboardTemp(t *testing.T) {
	originalGetSensorTemps := getSensorTemps
	t.Cleanup(func() {
		getSensorTemps = originalGetSensorTemps
	})
	getSensorTemps = func(ctx context.Context) ([]sensors.TemperatureStat, error) {
		t.Fatal("sensors should not be read when collection is skipped")
		return nil, nil
	}

	// DashboardTemp holds the previous GPU reading. GPU temperatures only set it
	// when it is unset, so it must be reset even when sensors are skipped.
	agent := &Agent{
		systemInfo:   system.Info{DashboardTemp: 41},
		sensorConfig: &SensorConfig{skipCollection: true},
	}
	agent.updateTemperatures(&system.Stats{})

	assert.Equal(t, 0.0, agent.systemInfo.DashboardTemp)
}

func TestUpdateTemperaturesSkipGpu(t *testing.T) {
	originalGetSensorTemps := getSensorTemps
	t.Cleanup(func() {
		getSensorTemps = originalGetSensorTemps
	})
	getSensorTemps = func(ctx context.Context) ([]sensors.TemperatureStat, error) {
		return []sensors.TemperatureStat{
			{SensorKey: "coretemp_core_0", Temperature: 55},
			{SensorKey: "XE", Temperature: 48},
		}, nil
	}

	newAgent := func(skipGPU bool) *Agent {
		agent := &Agent{
			systemInfo: system.Info{},
			sensorConfig: &SensorConfig{
				context: context.Background(),
				timeout: 2 * time.Second,
				sensors: sensorFilter{
					sensors: map[string]struct{}{},
				},
				skipGPU: skipGPU,
			},
		}
		return agent
	}

	stats := &system.Stats{}
	newAgent(true).updateTemperatures(stats)
	assert.Equal(t, map[string]float64{"coretemp_core_0": 55}, stats.Temperatures)

	stats = &system.Stats{}
	newAgent(false).updateTemperatures(stats)
	assert.Len(t, stats.Temperatures, 2)
}

func TestUpdateTemperaturesExcludedSensorKeepsNames(t *testing.T) {
	originalGetSensorTemps := getSensorTemps
	t.Cleanup(func() {
		getSensorTemps = originalGetSensorTemps
	})
	// two drives that report the same SensorKey, plus an unrelated sensor
	getSensorTemps = func(ctx context.Context) ([]sensors.TemperatureStat, error) {
		return []sensors.TemperatureStat{
			{SensorKey: "nvme_sensor_2", Temperature: 74.85},
			{SensorKey: "nvme_sensor_2", Temperature: 41},
			{SensorKey: "coretemp_core_0", Temperature: 55},
		}, nil
	}

	newAgent := func(exclude string) *Agent {
		config := map[string]struct{}{}
		if exclude != "" {
			config[exclude] = struct{}{}
		}
		return &Agent{
			systemInfo: system.Info{},
			sensorConfig: &SensorConfig{
				context: context.Background(),
				timeout: 2 * time.Second,
				sensors: sensorFilter{
					sensors:     config,
					isBlacklist: exclude != "",
				},
			},
		}
	}

	// unfiltered: the second duplicate is suffixed with its index
	stats := &system.Stats{}
	newAgent("").updateTemperatures(stats)
	assert.Equal(t, map[string]float64{
		"nvme_sensor_2":   74.85,
		"nvme_sensor_2_1": 41,
		"coretemp_core_0": 55,
	}, stats.Temperatures)

	// excluding the first duplicate keeps the second one's name
	stats = &system.Stats{}
	newAgent("nvme_sensor_2").updateTemperatures(stats)
	assert.Equal(t, map[string]float64{
		"nvme_sensor_2_1": 41,
		"coretemp_core_0": 55,
	}, stats.Temperatures)
}

func applyTestGPUPolicy(t *testing.T, state *collectorPolicyState, enabled bool) {
	t.Helper()
	policy := shared.BuiltInDefault()
	for i := range policy.Collectors {
		if policy.Collectors[i].Name == shared.CollectorGPU {
			policy.Collectors[i].Enabled = enabled
		}
	}
	state.Apply(policy)
}

func newTestGPUPolicyState(t *testing.T, enabled bool) *collectorPolicyState {
	t.Helper()
	state := newCollectorPolicyState(t.TempDir())
	applyTestGPUPolicy(t, state, enabled)
	return state
}

func TestNewSensorConfigHonorsGPUDisabledPolicy(t *testing.T) {
	sysRoot := t.TempDir()
	writeFile(t, filepath.Join(sysRoot, "class", "hwmon", "hwmon0", "name"), "coretemp\n")
	t.Setenv("BESZEL_AGENT_SYS_SENSORS", sysRoot)

	agent := &Agent{collectorPolicy: newTestGPUPolicyState(t, false)}
	config := agent.newSensorConfig()
	t.Cleanup(config.cleanupSensorShadow)

	require.True(t, config.skipGPU, "newSensorConfig must honor the initial GPU collector policy")
	if runtime.GOOS != "linux" {
		assert.Empty(t, config.sensorShadow)
		return
	}
	require.NotEmpty(t, config.sensorShadow)
	assert.DirExists(t, config.sensorShadow)
	envMap, ok := config.context.Value(common.EnvKey).(common.EnvMap)
	require.True(t, ok)
	assert.Equal(t, config.sensorShadow, envMap[common.HostSysEnvKey])
}

func TestApplyCollectorPolicySyncsSensorSkipGPU(t *testing.T) {
	sysRoot := t.TempDir()
	writeFile(t, filepath.Join(sysRoot, "class", "hwmon", "hwmon0", "name"), "coretemp\n")
	writeFile(t, filepath.Join(sysRoot, "class", "hwmon", "hwmon1", "name"), "xe\n")

	state := newTestGPUPolicyState(t, true)
	agent := &Agent{collectorPolicy: state}
	agent.sensorConfig = agent.newSensorConfigWithEnv("", sysRoot, "", "2s", false, false)
	t.Cleanup(agent.cleanupSensorShadow)

	applyTestGPUPolicy(t, state, false)
	start := time.Now()
	agent.applyCollectorPolicy()
	assert.Less(t, time.Since(start), 5*time.Second, "policy sync must apply synchronously")
	require.True(t, agent.sensorConfig.skipGPU)
	shadow := ""
	if runtime.GOOS == "linux" {
		require.NotEmpty(t, agent.sensorConfig.sensorShadow)
		shadow = agent.sensorConfig.sensorShadow
		assert.DirExists(t, shadow)
		envMap, ok := agent.sensorConfig.context.Value(common.EnvKey).(common.EnvMap)
		require.True(t, ok)
		assert.Equal(t, shadow, envMap[common.HostSysEnvKey])

		// Repeated application must be a no-op.
		agent.applyCollectorPolicy()
		assert.Equal(t, shadow, agent.sensorConfig.sensorShadow)
	}

	applyTestGPUPolicy(t, state, true)
	agent.applyCollectorPolicy()
	assert.False(t, agent.sensorConfig.skipGPU)
	assert.Empty(t, agent.sensorConfig.sensorShadow)
	envMap, ok := agent.sensorConfig.context.Value(common.EnvKey).(common.EnvMap)
	require.True(t, ok)
	assert.Equal(t, sysRoot, envMap[common.HostSysEnvKey])
	if shadow != "" {
		assert.NoDirExists(t, shadow, "enable must remove the shadow")
	}
}

func TestSensorShadowLifecycle(t *testing.T) {
	if runtime.GOOS != "linux" {
		return
	}

	t.Run("disable creates shadow and enable restores base context", func(t *testing.T) {
		sysRoot := t.TempDir()
		writeFile(t, filepath.Join(sysRoot, "class", "hwmon", "hwmon0", "name"), "coretemp\n")
		writeFile(t, filepath.Join(sysRoot, "class", "hwmon", "hwmon1", "name"), "xe\n")
		t.Setenv("BESZEL_AGENT_SYS_SENSORS", sysRoot)

		state := newTestGPUPolicyState(t, true)
		agent := &Agent{collectorPolicy: state}
		agent.sensorConfig = agent.newSensorConfig()
		t.Cleanup(agent.cleanupSensorShadow)
		require.False(t, agent.sensorConfig.skipGPU)

		applyTestGPUPolicy(t, state, false)
		agent.applyCollectorPolicy()
		shadow := agent.sensorConfig.sensorShadow
		require.NotEmpty(t, shadow)
		assert.True(t, agent.sensorConfig.skipGPU)
		assert.DirExists(t, filepath.Join(shadow, "class", "hwmon"))
		assert.NoDirExists(t, filepath.Join(shadow, "class", "hwmon", "hwmon1"))
		envMap, ok := agent.sensorConfig.context.Value(common.EnvKey).(common.EnvMap)
		require.True(t, ok)
		assert.Equal(t, shadow, envMap[common.HostSysEnvKey])

		// Applying the same disabled policy again must not rebuild the shadow.
		agent.applyCollectorPolicy()
		assert.Equal(t, shadow, agent.sensorConfig.sensorShadow)

		applyTestGPUPolicy(t, state, true)
		agent.applyCollectorPolicy()
		assert.False(t, agent.sensorConfig.skipGPU)
		assert.Empty(t, agent.sensorConfig.sensorShadow)
		assert.NoDirExists(t, shadow, "enable must remove the shadow directory")
		envMap, ok = agent.sensorConfig.context.Value(common.EnvKey).(common.EnvMap)
		require.True(t, ok)
		assert.Equal(t, sysRoot, envMap[common.HostSysEnvKey], "enable must restore the base SYS_SENSORS root")
	})

	t.Run("in-flight read defers shadow removal", func(t *testing.T) {
		sysRoot := t.TempDir()
		writeFile(t, filepath.Join(sysRoot, "class", "hwmon", "hwmon0", "name"), "coretemp\n")
		t.Setenv("BESZEL_AGENT_SYS_SENSORS", sysRoot)

		state := newTestGPUPolicyState(t, true)
		agent := &Agent{collectorPolicy: state}
		agent.sensorConfig = agent.newSensorConfig()
		t.Cleanup(agent.cleanupSensorShadow)

		agent.tempsReading.Store(true)
		applyTestGPUPolicy(t, state, false)
		agent.applyCollectorPolicy()
		shadow := agent.sensorConfig.sensorShadow
		require.NotEmpty(t, shadow)
		require.DirExists(t, shadow)

		applyTestGPUPolicy(t, state, true)
		agent.applyCollectorPolicy()
		assert.False(t, agent.sensorConfig.skipGPU)
		assert.Empty(t, agent.sensorConfig.sensorShadow)
		assert.DirExists(t, shadow, "old shadow must stay while a sensor read is in flight")
		envMap, ok := agent.sensorConfig.context.Value(common.EnvKey).(common.EnvMap)
		require.True(t, ok)
		assert.Equal(t, sysRoot, envMap[common.HostSysEnvKey], "context must be restored immediately")

		agent.tempsReading.Store(false)
		temps, err := agent.getTempsWithTimeout(func(context.Context) ([]sensors.TemperatureStat, error) {
			return []sensors.TemperatureStat{{SensorKey: "coretemp", Temperature: 40}}, nil
		})
		require.NoError(t, err)
		require.Len(t, temps, 1)
		assert.NoDirExists(t, shadow, "retired shadow must be removed once in-flight reads finish")
	})
}

func TestApplyCollectorPolicySensorNilSafe(t *testing.T) {
	agent := &Agent{collectorPolicy: newTestGPUPolicyState(t, false)}
	require.NotPanics(t, func() { agent.applyCollectorPolicy() })
}

func TestSensorShadowBuildFailureFallsBackToPostFilter(t *testing.T) {
	brokenRoot := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(brokenRoot, "class"), []byte("not a directory"), 0o644))
	logs := captureWarnings(t)

	var config *SensorConfig
	require.NotPanics(t, func() {
		config = (&Agent{}).newSensorConfigWithEnv("", brokenRoot, "", "2s", false, true)
	})
	require.NotNil(t, config)
	assert.True(t, config.skipGPU, "post-read filtering must remain enabled after shadow build failure")
	assert.Empty(t, config.sensorShadow)
	envMap, ok := config.context.Value(common.EnvKey).(common.EnvMap)
	require.True(t, ok, "original SYS_SENSORS base context must be preserved")
	assert.Equal(t, brokenRoot, envMap[common.HostSysEnvKey])
	if runtime.GOOS == "linux" {
		assert.Contains(t, logs.String(), "GPU sensor shadow unavailable")
	}
}

func TestSensorShadowBuildFailureKeepsNonGpuTemperatures(t *testing.T) {
	originalGetter := sensorTempsGetter
	t.Cleanup(func() { sensorTempsGetter = originalGetter })
	sensorTempsGetter = func(context.Context) ([]sensors.TemperatureStat, error) {
		return []sensors.TemperatureStat{
			{SensorKey: "amdgpu", Temperature: 70},
			{SensorKey: "coretemp", Temperature: 40},
		}, nil
	}

	brokenRoot := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(brokenRoot, "class"), []byte("not a directory"), 0o644))
	agent := &Agent{systemInfo: system.Info{}}
	agent.sensorConfig = agent.newSensorConfigWithEnv("", brokenRoot, "", "2s", false, true)
	t.Cleanup(agent.cleanupSensorShadow)

	stats := &system.Stats{}
	agent.updateTemperatures(stats)
	require.Contains(t, stats.Temperatures, "coretemp")
	assert.Equal(t, 40.0, stats.Temperatures["coretemp"])
	assert.NotContains(t, stats.Temperatures, "amdgpu", "GPU temperatures must be filtered after shadow fallback")
}

func TestSensorShadowConcurrentToggleRace(t *testing.T) {
	sysRoot := t.TempDir()
	writeFile(t, filepath.Join(sysRoot, "class", "hwmon", "hwmon0", "name"), "coretemp\n")
	writeFile(t, filepath.Join(sysRoot, "class", "hwmon", "hwmon1", "name"), "xe\n")
	t.Setenv("BESZEL_AGENT_SYS_SENSORS", sysRoot)

	agent := &Agent{collectorPolicy: newTestGPUPolicyState(t, true)}
	agent.sensorConfig = agent.newSensorConfig()
	t.Cleanup(agent.cleanupSensorShadow)
	fans := []fanSensor{
		{key: "xe_fan1", path: "/x", chip: "xe"},
		{key: "nct6798_fan1", path: "/y", chip: "nct6798"},
	}

	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 20 {
				agent.sensorConfig.setSkipGPU(i%2 == 0)
			}
		}()
	}
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 20 {
				_, _ = agent.getTempsWithTimeout(func(context.Context) ([]sensors.TemperatureStat, error) {
					return []sensors.TemperatureStat{{SensorKey: "coretemp", Temperature: 40}}, nil
				})
				_ = agent.sensorConfig.filterFans(fans)
			}
		}()
	}
	wg.Wait()
}
