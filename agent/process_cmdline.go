package agent

import (
	"strings"

	"github.com/shirou/gopsutil/v4/process"
)

func getProcessCmdlines() []string {
	processes, err := process.Processes()
	if err != nil {
		return nil
	}

	cmdlines := make([]string, 0, len(processes))
	for _, p := range processes {
		cmdline, err := p.Cmdline()
		if err != nil {
			continue
		}
		cmdline = strings.TrimSpace(cmdline)
		if cmdline == "" {
			continue
		}
		cmdlines = append(cmdlines, cmdline)
	}
	return cmdlines
}
