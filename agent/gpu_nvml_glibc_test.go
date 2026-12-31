//go:build amd64 && linux && glibc && testing

package agent

import (
	"testing"
	"time"

	"github.com/henrygd/beszel/internal/entities/system"
)

func TestNVMLCollectDisabledSkipsDeviceAccess(t *testing.T) {
	originalDeviceGetName := nvmlDeviceGetName
	calls := 0
	nvmlDeviceGetName = func(nvmlDevice, *byte, uint32) nvmlReturn {
		calls++
		return nvmlReturn(nvmlSuccess)
	}
	defer func() { nvmlDeviceGetName = originalDeviceGetName }()

	t.Run("disabled at entry", func(t *testing.T) {
		gm := &GPUManager{GpuDataMap: make(map[string]*system.GPUData)}
		gm.disabled.Store(true)
		collector := &nvmlCollector{gm: gm, devices: []nvmlDevice{1}, bdfs: []string{""}}
		collector.collect()
		if calls != 0 {
			t.Fatalf("disabled collect called nvmlDeviceGetName %d times; want 0", calls)
		}
		if len(gm.GpuDataMap) != 0 {
			t.Fatalf("disabled collect wrote GPU data: %v", gm.GpuDataMap)
		}
	})

	t.Run("disabled while waiting for lock", func(t *testing.T) {
		gm := &GPUManager{GpuDataMap: make(map[string]*system.GPUData)}
		collector := &nvmlCollector{gm: gm, devices: []nvmlDevice{1}, bdfs: []string{""}}
		gm.Lock()
		done := make(chan struct{})
		go func() {
			defer close(done)
			collector.collect()
		}()
		// Let collect pass the unlocked check and block on gm.Lock, then disable:
		// the recheck under the lock must prevent device access.
		time.Sleep(20 * time.Millisecond)
		gm.disabled.Store(true)
		gm.Unlock()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatal("collect did not return")
		}
		if calls != 0 {
			t.Fatalf("disabled collect called nvmlDeviceGetName %d times; want 0", calls)
		}
		if len(gm.GpuDataMap) != 0 {
			t.Fatalf("disabled collect wrote GPU data: %v", gm.GpuDataMap)
		}
	})
}
