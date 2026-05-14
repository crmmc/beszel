package agent

import (
	"os/exec"
	"strings"
)

func getProcessCmdlines() []string {
	out, err := exec.Command("ps", "-eo", "args").Output()
	if err != nil {
		return nil
	}
	lines := strings.Split(string(out), "\n")
	if len(lines) > 1 {
		lines = lines[1:]
	}
	cmdlines := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line != "" {
			cmdlines = append(cmdlines, line)
		}
	}
	return cmdlines
}
