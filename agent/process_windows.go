package agent

import (
	"os/exec"
	"strings"
)

func getProcessCmdlines() []string {
	out, err := exec.Command("wmic", "process", "get", "CommandLine", "/format:list").Output()
	if err != nil {
		return nil
	}
	cmdlines := make([]string, 0)
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "CommandLine=") {
			cmdline := strings.TrimPrefix(line, "CommandLine=")
			if cmdline != "" {
				cmdlines = append(cmdlines, cmdline)
			}
		}
	}
	return cmdlines
}
