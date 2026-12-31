package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/henrygd/beszel/agent/utils"
	shared "github.com/henrygd/beszel/internal/entities/agentconfig"
	"github.com/henrygd/beszel/internal/entities/system"

	"github.com/shirou/gopsutil/v4/common"
	"github.com/shirou/gopsutil/v4/sensors"
)

var (
	errTemperatureFetchTimeout = errors.New("temperature collection timed out")
	errSensorReadInFlight      = errors.New("previous sensor read still in progress")
)

const defaultSensorsTimeout = 2 * time.Second

// Matches sensors.TemperaturesWithContext to allow for panic recovery (gopsutil/issues/1832)
type getTempsFn func(ctx context.Context) ([]sensors.TemperatureStat, error)

type SensorConfig struct {
	context        context.Context
	baseContext    context.Context
	sensors        sensorFilter
	primarySensor  string
	timeout        time.Duration
	skipCollection bool
	skipFans       bool
	fanSensors     sensorFilter
	firstRun       bool

	mu             sync.RWMutex
	skipGPU        bool
	sensorShadow   string
	retiredShadows []string
	tempsInflight  *atomic.Bool
}

func (a *Agent) newSensorConfig() *SensorConfig {
	primarySensor, _ := utils.GetEnv("PRIMARY_SENSOR")
	sysSensors, _ := utils.GetEnv("SYS_SENSORS")
	sensorsEnvVal, sensorsSet := utils.GetEnv("SENSORS")
	skipCollection := sensorsSet && sensorsEnvVal == ""
	sensorsTimeout, _ := utils.GetEnv("SENSORS_TIMEOUT")

	config := a.newSensorConfigWithEnv(primarySensor, sysSensors, sensorsEnvVal, sensorsTimeout, skipCollection, !a.collectorEnabled(shared.CollectorGPU))
	config.tempsInflight = &a.tempsReading

	// FAN_SENSORS uses the same syntax as SENSORS, matched against fan keys
	fanSensorsEnvVal, fanSensorsSet := utils.GetEnv("FAN_SENSORS")
	config.skipFans = fanSensorsSet && fanSensorsEnvVal == ""
	config.fanSensors = parseSensorFilter(fanSensorsEnvVal)

	return config
}

// newSensorConfigWithEnv creates a SensorConfig with the provided environment variables
// sensorsSet indicates if the SENSORS environment variable was explicitly set (even to empty string)
func (a *Agent) newSensorConfigWithEnv(primarySensor, sysSensors, sensorsEnvVal, sensorsTimeout string, skipCollection, skipGPU bool) *SensorConfig {
	timeout := defaultSensorsTimeout
	if sensorsTimeout != "" {
		if d, err := time.ParseDuration(sensorsTimeout); err == nil {
			timeout = d
		} else {
			slog.Warn("Invalid SENSORS_TIMEOUT", "value", sensorsTimeout)
		}
	}

	config := &SensorConfig{
		context:        context.Background(),
		primarySensor:  primarySensor,
		timeout:        timeout,
		skipCollection: skipCollection,
		skipGPU:        skipGPU,
		firstRun:       true,
		sensors:        parseSensorFilter(sensorsEnvVal),
	}

	// Set sensors context (allows overriding sys location for sensors)
	if sysSensors != "" {
		slog.Info("SYS_SENSORS", "path", sysSensors)
		config.context = context.WithValue(config.context,
			common.EnvKey, common.EnvMap{common.HostSysEnvKey: sysSensors},
		)
	}
	config.baseContext = config.context
	if skipGPU && runtime.GOOS == "linux" {
		// gopsutil reads every temp*_input before results can be filtered, so
		// point it at a shadow tree built from the effective sysfs root instead.
		if shadow, err := buildNonGpuSysShadow(effectiveSysRoot(config.baseContext)); err == nil {
			slog.Info("GPU collection disabled, using non-GPU sensor sysfs shadow", "path", shadow)
			config.sensorShadow = shadow
			config.context = context.WithValue(config.baseContext,
				common.EnvKey, common.EnvMap{common.HostSysEnvKey: shadow},
			)
		} else {
			slog.Warn("GPU sensor shadow unavailable, falling back to post-read filtering", "err", err)
		}
	}

	return config
}

// setSkipGPU synchronizes the post-read GPU filter and, on Linux, the non-GPU
// sysfs shadow used to keep gopsutil from reading GPU device files.
func (sc *SensorConfig) setSkipGPU(skip bool) {
	if sc == nil {
		return
	}
	sc.mu.Lock()
	defer sc.mu.Unlock()
	if sc.skipGPU == skip {
		return
	}
	base := sc.baseContext
	if base == nil {
		base = context.Background()
	}
	if !skip {
		sc.context = base
		if sc.sensorShadow != "" {
			shadow := sc.sensorShadow
			sc.sensorShadow = ""
			if sc.tempsInflight != nil && sc.tempsInflight.Load() {
				sc.retiredShadows = append(sc.retiredShadows, shadow)
			} else {
				sc.removeShadowLocked(shadow)
			}
		}
		sc.skipGPU = false
		sc.cleanupRetiredShadowsLocked()
		return
	}

	sc.skipGPU = true
	if runtime.GOOS != "linux" {
		return
	}
	if sc.sensorShadow != "" {
		sc.context = context.WithValue(base, common.EnvKey, common.EnvMap{common.HostSysEnvKey: sc.sensorShadow})
		return
	}
	shadow, err := buildNonGpuSysShadow(effectiveSysRoot(base))
	if err != nil {
		slog.Warn("GPU sensor shadow unavailable, falling back to post-read filtering", "err", err)
		sc.context = base
		return
	}
	slog.Info("GPU collection disabled, using non-GPU sensor sysfs shadow", "path", shadow)
	sc.sensorShadow = shadow
	sc.context = context.WithValue(base, common.EnvKey, common.EnvMap{common.HostSysEnvKey: shadow})
}

func (sc *SensorConfig) removeShadowLocked(shadow string) {
	if shadow == "" {
		return
	}
	if err := os.RemoveAll(shadow); err != nil {
		slog.Warn("Error removing sensor sysfs shadow", "path", shadow, "err", err)
	}
}

func (sc *SensorConfig) cleanupRetiredShadows() {
	if sc == nil {
		return
	}
	sc.mu.Lock()
	defer sc.mu.Unlock()
	sc.cleanupRetiredShadowsLocked()
}

func (sc *SensorConfig) cleanupRetiredShadowsLocked() {
	if len(sc.retiredShadows) == 0 {
		return
	}
	if sc.tempsInflight != nil && sc.tempsInflight.Load() {
		return
	}
	for _, shadow := range sc.retiredShadows {
		sc.removeShadowLocked(shadow)
	}
	sc.retiredShadows = nil
}

// sensorFilter is a parsed SENSORS-style list of sensor names
type sensorFilter struct {
	sensors      map[string]struct{}
	isBlacklist  bool
	hasWildcards bool
}

// parseSensorFilter parses a comma separated list of sensor names, which may
// contain wildcards. A leading "-" turns the list into a blacklist.
func parseSensorFilter(val string) sensorFilter {
	filter := sensorFilter{sensors: make(map[string]struct{})}

	// handle blacklist
	if strings.HasPrefix(val, "-") {
		filter.isBlacklist = true
		val = val[1:]
	}

	for sensor := range strings.SplitSeq(val, ",") {
		sensor = strings.TrimSpace(sensor)
		if sensor != "" {
			filter.sensors[sensor] = struct{}{}
			if strings.Contains(sensor, "*") {
				filter.hasWildcards = true
			}
		}
	}

	return filter
}

// sensorTempsGetter is indirected for tests that need to inject raw sensor
// readings while still exercising updateTemperatures' post-read filtering.
var sensorTempsGetter getTempsFn = func(ctx context.Context) ([]sensors.TemperatureStat, error) {
	return getSensorTemps(ctx)
}

// updateTemperatures updates the agent with the latest sensor temperatures
func (a *Agent) updateTemperatures(systemStats *system.Stats) {
	// reset high temp (GPU temperatures can still set it when sensors are skipped)
	a.systemInfo.DashboardTemp = 0

	// skip if sensors whitelist is set to empty string
	if a.sensorConfig.skipCollection {
		slog.Debug("Skipping temperature collection")
		return
	}

	skipGPU := false
	if a.sensorConfig != nil {
		a.sensorConfig.mu.RLock()
		skipGPU = a.sensorConfig.skipGPU
		a.sensorConfig.mu.RUnlock()
	}

	temps, err := a.getTempsWithTimeout(sensorTempsGetter)
	if err != nil {
		// retry once on panic (gopsutil/issues/1832)
		if !errors.Is(err, errTemperatureFetchTimeout) && !errors.Is(err, errSensorReadInFlight) {
			temps, err = a.getTempsWithTimeout(sensorTempsGetter)
		}
		if err != nil {
			slog.Warn("Error updating temperatures", "err", err)
			if len(systemStats.Temperatures) > 0 {
				systemStats.Temperatures = make(map[string]float64)
			}
			return
		}
	}
	slog.Debug("Temperature", "sensors", temps)

	// return if no sensors
	if len(temps) == 0 {
		return
	}

	systemStats.Temperatures = make(map[string]float64, len(temps))
	// claimed tracks every name handed out, including names of sensors that are
	// dropped below, so a sensor's key never depends on which sensors were filtered
	claimed := make(map[string]struct{}, len(temps))
	for i, sensor := range temps {
		// check for malformed strings on darwin (gopsutil/issues/1832)
		if runtime.GOOS == "darwin" && !utf8.ValidString(sensor.SensorKey) {
			continue
		}

		// claim a name before any filtering, so excluding a sensor does not
		// rename the sensors after it
		sensorName := sensor.SensorKey
		if _, ok := claimed[sensorName]; ok {
			// if key already claimed, append int to key
			sensorName = sensorName + "_" + strconv.Itoa(i)
		}
		claimed[sensorName] = struct{}{}

		// scale temperature
		if sensor.Temperature != 0 && sensor.Temperature < 1 {
			sensor.Temperature = scaleTemperature(sensor.Temperature)
		}
		// skip if temperature is unreasonable
		if sensor.Temperature <= 0 || sensor.Temperature >= 200 {
			continue
		}
		// skip if not in whitelist or blacklist
		if !isValidSensor(sensorName, a.sensorConfig) {
			continue
		}
		if skipGPU && isGpuSensorKey(sensorName) {
			continue
		}
		// set dashboard temperature
		switch a.sensorConfig.primarySensor {
		case "":
			a.systemInfo.DashboardTemp = max(a.systemInfo.DashboardTemp, sensor.Temperature)
		case sensorName:
			a.systemInfo.DashboardTemp = sensor.Temperature
		}
		systemStats.Temperatures[sensorName] = utils.TwoDecimals(sensor.Temperature)
	}
}

func (a *Agent) sensorContext() context.Context {
	if a.sensorConfig == nil {
		return context.Background()
	}
	a.sensorConfig.mu.RLock()
	defer a.sensorConfig.mu.RUnlock()
	if a.sensorConfig.context == nil {
		return context.Background()
	}
	return a.sensorConfig.context
}

// getTempsWithPanicRecovery wraps sensors.TemperaturesWithContext to recover from panics (gopsutil/issues/1832)
func (a *Agent) getTempsWithPanicRecovery(getTemps getTempsFn) (temps []sensors.TemperatureStat, err error) {
	return a.getTempsWithPanicRecoveryWithContext(a.sensorContext(), getTemps)
}

func (a *Agent) getTempsWithPanicRecoveryWithContext(ctx context.Context, getTemps getTempsFn) (temps []sensors.TemperatureStat, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic: %v", r)
		}
	}()
	if ctx == nil {
		ctx = context.Background()
	}
	// get sensor data (error ignored intentionally as it may be only with one sensor)
	temps, _ = getTemps(ctx)
	return
}

func (a *Agent) getTempsWithTimeout(getTemps getTempsFn) ([]sensors.TemperatureStat, error) {
	sc := a.sensorConfig
	// Use a longer timeout on the first run to allow for initialization
	// (e.g. Windows LHM subprocess startup)
	sc.mu.Lock()
	timeout := sc.timeout
	if sc.firstRun {
		sc.firstRun = false
		timeout = 10 * time.Second
	}
	sc.mu.Unlock()
	ctx := a.sensorContext()

	return readWithTimeout(&a.tempsReading, timeout, errTemperatureFetchTimeout, func() ([]sensors.TemperatureStat, error) {
		return a.getTempsWithPanicRecoveryWithContext(ctx, getTemps)
	}, func() {
		sc.cleanupRetiredShadows()
	})
}

// readWithTimeout runs read in a goroutine and returns timeoutErr if it doesn't
// finish within timeout. A sysfs read blocked in the kernel can't be cancelled,
// so inflight stays set until it returns and later calls get errSensorReadInFlight
// instead of stacking up another blocked goroutine on every poll.
func readWithTimeout[T any](inflight *atomic.Bool, timeout time.Duration, timeoutErr error, read func() (T, error), onComplete func()) (T, error) {
	var zero T
	if !inflight.CompareAndSwap(false, true) {
		return zero, errSensorReadInFlight
	}

	type result struct {
		value T
		err   error
	}
	resultCh := make(chan result, 1)
	go func() {
		value, err := read()
		inflight.Store(false)
		if onComplete != nil {
			onComplete()
		}
		resultCh <- result{value, err}
	}()

	select {
	case res := <-resultCh:
		return res.value, res.err
	case <-time.After(timeout):
		return zero, timeoutErr
	}
}

// isValidSensor checks if a sensor is valid based on the sensor name and the sensor config
func isValidSensor(sensorName string, config *SensorConfig) bool {
	return config.sensors.allows(sensorName)
}

// allows checks if a sensor name passes the filter
func (f sensorFilter) allows(sensorName string) bool {
	// if no sensors configured, everything is valid
	if len(f.sensors) == 0 {
		return true
	}

	// Exact match - return true if whitelist, false if blacklist
	if _, exactMatch := f.sensors[sensorName]; exactMatch {
		return !f.isBlacklist
	}

	// If no wildcards, return true if blacklist, false if whitelist
	if !f.hasWildcards {
		return f.isBlacklist
	}

	// Check for wildcard patterns
	for pattern := range f.sensors {
		if !strings.Contains(pattern, "*") {
			continue
		}
		if match, _ := path.Match(pattern, sensorName); match {
			return !f.isBlacklist
		}
	}

	return f.isBlacklist
}

// scaleTemperature scales temperatures in fractional values to reasonable Celsius values
func scaleTemperature(temp float64) float64 {
	if temp > 1 {
		return temp
	}
	scaled100 := temp * 100
	scaled1000 := temp * 1000

	if scaled100 >= 15 && scaled100 <= 95 {
		return scaled100
	} else if scaled1000 >= 15 && scaled1000 <= 95 {
		return scaled1000
	}
	return scaled100
}

// effectiveSysRoot mirrors gopsutil's HostSys lookup, which lives in its
// internal package: context override, then HOST_SYS env, then /sys.
func effectiveSysRoot(ctx context.Context) string {
	if envMap, ok := ctx.Value(common.EnvKey).(common.EnvMap); ok {
		if v := envMap[common.HostSysEnvKey]; v != "" {
			return v
		}
	}
	if v := os.Getenv("HOST_SYS"); v != "" {
		return v
	}
	return "/sys"
}

func (config *SensorConfig) cleanupSensorShadow() {
	if config == nil {
		return
	}
	config.mu.Lock()
	defer config.mu.Unlock()
	if config.sensorShadow != "" {
		if err := os.RemoveAll(config.sensorShadow); err != nil {
			slog.Warn("Error removing sensor sysfs shadow", "path", config.sensorShadow, "err", err)
		} else {
			config.sensorShadow = ""
		}
	}
	for _, shadow := range config.retiredShadows {
		config.removeShadowLocked(shadow)
	}
	config.retiredShadows = nil
}

func (a *Agent) cleanupSensorShadow() {
	if a.sensorConfig != nil {
		a.sensorConfig.cleanupSensorShadow()
	}
}

func isGpuThermalZone(zoneType string) bool {
	zoneType = strings.ToLower(strings.TrimSpace(zoneType))
	return isGpuChipName(zoneType) || strings.Contains(zoneType, "gpu")
}

// buildNonGpuSysShadow links non-GPU sensor directories into a temp dir. Only
// static chip names and thermal-zone types are read; no sensor values are touched.
func buildNonGpuSysShadow(sysRoot string) (string, error) {
	shadow, err := os.MkdirTemp("", "beszel-sensors-*")
	if err != nil {
		return "", err
	}
	shadowHwmon := filepath.Join(shadow, "class", "hwmon")
	if err := os.MkdirAll(shadowHwmon, 0o755); err != nil {
		os.RemoveAll(shadow)
		return "", err
	}
	entries, err := os.ReadDir(filepath.Join(sysRoot, "class", "hwmon"))
	if err != nil && !os.IsNotExist(err) {
		os.RemoveAll(shadow)
		return "", err
	}
	for _, entry := range entries {
		chipDir := filepath.Join(sysRoot, "class", "hwmon", entry.Name())
		// Some hwmon devices expose name under device/ (gopsutil's CentOS fallback).
		name, ok := utils.ReadStringFileOK(filepath.Join(chipDir, "name"))
		if !ok {
			name, ok = utils.ReadStringFileOK(filepath.Join(chipDir, "device", "name"))
		}
		if !ok || isGpuChipName(name) {
			continue
		}
		if err := os.Symlink(chipDir, filepath.Join(shadowHwmon, entry.Name())); err != nil {
			os.RemoveAll(shadow)
			return "", err
		}
	}

	thermalEntries, err := os.ReadDir(filepath.Join(sysRoot, "class", "thermal"))
	if err != nil {
		if os.IsNotExist(err) {
			return shadow, nil
		}
		os.RemoveAll(shadow)
		return "", err
	}
	shadowThermal := filepath.Join(shadow, "class", "thermal")
	if err := os.MkdirAll(shadowThermal, 0o755); err != nil {
		os.RemoveAll(shadow)
		return "", err
	}
	for _, entry := range thermalEntries {
		if !strings.HasPrefix(entry.Name(), "thermal_zone") {
			continue
		}
		zoneDir := filepath.Join(sysRoot, "class", "thermal", entry.Name())
		zoneType, ok := utils.ReadStringFileOK(filepath.Join(zoneDir, "type"))
		if !ok || isGpuThermalZone(zoneType) {
			continue
		}
		if err := os.Symlink(zoneDir, filepath.Join(shadowThermal, entry.Name())); err != nil {
			os.RemoveAll(shadow)
			return "", err
		}
	}
	return shadow, nil
}
