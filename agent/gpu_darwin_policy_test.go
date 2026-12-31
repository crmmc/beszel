//go:build darwin && testing

package agent

import (
	"runtime"
	"testing"
	"time"

	"github.com/henrygd/beszel/internal/entities/system"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGPUManagerDarwinParsersIgnoreDataWhenDisabled(t *testing.T) {
	gm := &GPUManager{GpuDataMap: make(map[string]*system.GPUData)}
	gm.disabled.Store(true)

	assert.False(t, gm.parsePowermetricsData([]byte(fixturePowermetricsOut)))
	assert.False(t, gm.parseMacmonLine([]byte(fixtureMacmonLine)))
	gm.Lock()
	assert.Empty(t, gm.GpuDataMap)
	gm.Unlock()
}

func TestGPUManagerMacmonAndPowermetricsStopOnDisable(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	macmonArgs := gpuCommandFixture(t, dir, macmonCmd, fixtureMacmonLine)
	enableGPUCommandHold(t, macmonArgs)
	powermetricsArgs := gpuCommandFixture(t, dir, powermetricsCmd, fixturePowermetricsOut)
	enableGPUCommandHold(t, powermetricsArgs)

	gm := &GPUManager{GpuDataMap: make(map[string]*system.GPUData)}
	gm.startOnce.Do(func() {})
	t.Cleanup(func() {
		gm.ApplyPolicy(false)
		killGPUCommandFixture(macmonArgs)
		killGPUCommandFixture(powermetricsArgs)
	})

	macmonDone := make(chan error, 1)
	go func() { macmonDone <- gm.collectMacmonPipe() }()
	macmonPID := gpuFixturePID(t, macmonArgs)
	require.Eventually(t, func() bool {
		gm.Lock()
		defer gm.Unlock()
		return gm.GpuDataMap["0"] != nil && gm.GpuDataMap["0"].Count > 0
	}, 5*time.Second, 10*time.Millisecond)

	powermetricsDone := make(chan error, 1)
	go func() { powermetricsDone <- gm.collectPowermetrics() }()
	gpuFixturePID(t, powermetricsArgs)

	gm.ApplyPolicy(false)

	require.Eventually(t, func() bool { return !gpuProcessAlive(macmonPID) }, 5*time.Second, 20*time.Millisecond,
		"macmon child must exit within 5s after disable")
	select {
	case <-macmonDone:
	case <-time.After(5 * time.Second):
		t.Fatal("collectMacmonPipe did not return within 5s after disable")
	}
	select {
	case <-powermetricsDone:
	case <-time.After(5 * time.Second):
		t.Fatal("collectPowermetrics did not return within 5s after disable")
	}

	gm.Lock()
	assert.Empty(t, gm.GpuDataMap)
	gm.Unlock()
	assert.Nil(t, gm.GetCurrentData(defaultDataCacheTimeMs))
	assert.False(t, gm.parsePowermetricsData([]byte(fixturePowermetricsOut)))
	assert.False(t, gm.parseMacmonLine([]byte(fixtureMacmonLine)))
	gm.Lock()
	assert.Empty(t, gm.GpuDataMap)
	gm.Unlock()

	killGPUCommandFixture(macmonArgs)
	killGPUCommandFixture(powermetricsArgs)
}

func TestGPUManagerMacmonLoopPausesWhileDisabled(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	argsFile := gpuCommandFixture(t, dir, macmonCmd, fixtureMacmonLine)
	enableGPUCommandHold(t, argsFile)
	t.Cleanup(func() { killGPUCommandFixture(argsFile) })

	gm := &GPUManager{GpuDataMap: make(map[string]*system.GPUData)}
	gm.startOnce.Do(func() {})
	gm.ApplyPolicy(false)
	t.Cleanup(func() { gm.ApplyPolicy(false) })

	oldSleep := macmonSleep
	t.Cleanup(func() { macmonSleep = oldSleep })
	sleeps := make(chan time.Duration, 4)
	macmonSleep = func(delay time.Duration) {
		select {
		case sleeps <- delay:
		default:
		}
		runtime.Goexit()
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		gm.startMacmonCollector()
	}()
	select {
	case delay := <-sleeps:
		assert.Equal(t, time.Second, delay, "disabled macmon loop must use the 1s idle cadence")
	case <-time.After(5 * time.Second):
		t.Fatal("macmon loop did not sleep while disabled")
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("macmon loop did not stop")
	}
	assert.Zero(t, gpuFixtureLaunchCount(t, argsFile), "disabled macmon loop must not launch a child")
}

func TestGPUManagerPowermetricsLoopPausesWhileDisabled(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	argsFile := gpuCommandFixture(t, dir, powermetricsCmd, fixturePowermetricsOut)
	enableGPUCommandHold(t, argsFile)
	t.Cleanup(func() { killGPUCommandFixture(argsFile) })

	gm := &GPUManager{GpuDataMap: make(map[string]*system.GPUData)}
	gm.startOnce.Do(func() {})
	gm.ApplyPolicy(false)
	t.Cleanup(func() { gm.ApplyPolicy(false) })

	oldSleep := powermetricsSleep
	t.Cleanup(func() { powermetricsSleep = oldSleep })
	sleeps := make(chan time.Duration, 4)
	powermetricsSleep = func(delay time.Duration) {
		select {
		case sleeps <- delay:
		default:
		}
		runtime.Goexit()
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		gm.startPowermetricsCollector()
	}()
	select {
	case delay := <-sleeps:
		assert.Equal(t, time.Second, delay, "disabled powermetrics loop must use the 1s idle cadence")
	case <-time.After(5 * time.Second):
		t.Fatal("powermetrics loop did not sleep while disabled")
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("powermetrics loop did not stop")
	}
	assert.Zero(t, gpuFixtureLaunchCount(t, argsFile), "disabled powermetrics loop must not launch a child")
}
