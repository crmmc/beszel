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
