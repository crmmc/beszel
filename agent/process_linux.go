package agent

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
)

func getProcessCmdlines() []string {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	cmdlines := make([]string, 0, len(entries)/2)
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		if _, err := strconv.Atoi(entry.Name()); err != nil {
			continue
		}
		data, err := os.ReadFile(filepath.Join("/proc", entry.Name(), "cmdline"))
		if err != nil || len(data) == 0 {
			continue
		}
		cmdline := string(bytes.ReplaceAll(data, []byte{0}, []byte{' '}))
		cmdlines = append(cmdlines, cmdline)
	}
	return cmdlines
}
