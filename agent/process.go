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
