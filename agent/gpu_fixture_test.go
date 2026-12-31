//go:build testing

package agent

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const (
	gpuFixtureHoldDuration = 20 * time.Second
	gpuFixtureHoldInterval = 100 * time.Millisecond
)

// Run a copy of the test binary as a GPU command so fixtures do not need a shell.
func TestMain(m *testing.M) {
	executable, err := os.Executable()
	if err != nil {
		panic(err)
	}
	switch strings.TrimSuffix(filepath.Base(executable), ".exe") {
	case nvidiaSmiCmd, rocmSmiCmd, tegraStatsCmd, nvtopCmd, intelGpuStatsCmd, macmonCmd, powermetricsCmd:
		runGPUCommandFixture(executable)
	}
	os.Exit(m.Run())
}

func runGPUCommandFixture(executable string) {
	output, err := os.ReadFile(executable + ".stdout")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	// Only the parent creates files; a late collector must not undo cleanup.
	argsFile, err := os.OpenFile(executable+".args", os.O_WRONLY|os.O_TRUNC, 0)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	argsText := strings.Join(os.Args[1:], " ")
	_, err = io.WriteString(argsFile, argsText)
	closeErr := argsFile.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	if _, err := os.Stat(executable + ".hold"); err == nil {
		runHoldGPUCommandFixture(executable, argsText, output)
		os.Exit(0)
	}

	fmt.Print(string(output))
	// A .fail file makes the command exit non-zero after printing its output.
	if _, err := os.Stat(executable + ".fail"); err == nil {
		os.Exit(1)
	}
	os.Exit(0)
}

// runHoldGPUCommandFixture keeps a command running for 20 seconds, emitting its
// stdout content every 100ms as a new sample and recording process metadata.
func runHoldGPUCommandFixture(executable, argsText string, output []byte) {
	pidText := strconv.Itoa(os.Getpid())
	launch := gpuFixtureRecordLaunch(executable)
	if err := os.WriteFile(fmt.Sprintf("%s.args.%d", executable, launch), []byte(argsText), 0600); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := os.WriteFile(fmt.Sprintf("%s.pid.%d", executable, launch), []byte(pidText), 0600); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := os.WriteFile(executable+".pid", []byte(pidText), 0600); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if len(output) > 0 && output[len(output)-1] != '\n' {
		output = append(bytes.Clone(output), '\n')
	}

	deadline := time.Now().Add(gpuFixtureHoldDuration)
	sample := 1
	for {
		line := output
		if bytes.Contains(line, []byte("%d")) {
			line = bytes.ReplaceAll(line, []byte("%d"), []byte(strconv.Itoa(sample)))
		}
		if _, err := os.Stdout.Write(line); err != nil {
			return
		}
		sample++
		if time.Now().After(deadline) {
			return
		}
		time.Sleep(gpuFixtureHoldInterval)
	}
}

// gpuFixtureRecordLaunch atomically appends one byte per launch and returns the
// new launch count.
func gpuFixtureRecordLaunch(executable string) int {
	path := executable + ".count"
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return 1
	}
	_, writeErr := file.Write([]byte{'1'})
	closeErr := file.Close()
	if writeErr != nil || closeErr != nil {
		return 1
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return 1
	}
	return len(data)
}

func gpuCommandFixture(t *testing.T, dir, name, output string) string {
	t.Helper()
	executable, err := os.Executable()
	require.NoError(t, err)
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	path := filepath.Join(dir, name)
	if err := os.Link(executable, path); err != nil {
		src, err := os.Open(executable)
		require.NoError(t, err)
		defer src.Close()
		dst, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0755)
		require.NoError(t, err)
		_, err = io.Copy(dst, src)
		closeErr := dst.Close()
		require.NoError(t, err)
		require.NoError(t, closeErr)
	}
	require.NoError(t, os.WriteFile(path+".stdout", []byte(output), 0600))
	require.NoError(t, os.WriteFile(path+".args", nil, 0600))
	return path + ".args"
}

func gpuFixtureCommandPath(argsFile string) string {
	return strings.TrimSuffix(argsFile, ".args")
}

func enableGPUCommandHold(t *testing.T, argsFile string) {
	t.Helper()
	require.NoError(t, os.WriteFile(gpuFixtureCommandPath(argsFile)+".hold", nil, 0600))
}

func gpuFixturePID(t *testing.T, argsFile string) int {
	t.Helper()
	var pid int
	require.Eventually(t, func() bool {
		data, err := os.ReadFile(gpuFixtureCommandPath(argsFile) + ".pid")
		if err != nil {
			return false
		}
		p, err := strconv.Atoi(strings.TrimSpace(string(data)))
		if err != nil || p <= 0 {
			return false
		}
		pid = p
		return true
	}, 5*time.Second, 10*time.Millisecond, "fixture pid file was not written")
	return pid
}

func gpuFixtureLaunchCount(t *testing.T, argsFile string) int {
	t.Helper()
	data, err := os.ReadFile(gpuFixtureCommandPath(argsFile) + ".count")
	if os.IsNotExist(err) {
		return 0
	}
	require.NoError(t, err)
	return len(bytes.TrimSpace(data))
}

// killGPUCommandFixture stops every fixture process recorded for argsFile.
func killGPUCommandFixture(argsFile string) {
	paths, _ := filepath.Glob(gpuFixtureCommandPath(argsFile) + ".pid*")
	seen := make(map[int]bool)
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
		if err != nil || pid <= 0 || seen[pid] {
			continue
		}
		seen[pid] = true
		if process, err := os.FindProcess(pid); err == nil {
			_ = process.Kill()
		}
	}
}

func TestGPUFixtureDoesNotRecreateRemovedArgs(t *testing.T) {
	argsFile := gpuCommandFixture(t, t.TempDir(), nvidiaSmiCmd, "fixture output\n")
	require.NoError(t, os.WriteFile(argsFile, nil, 0600))
	require.NoError(t, os.Remove(argsFile))

	cmd := exec.Command(strings.TrimSuffix(argsFile, ".args"))
	err := cmd.Run()
	require.NoFileExists(t, argsFile, "a late fixture process must not recreate files removed by cleanup")
	require.Error(t, err, "the fixture must report a missing argument-capture file")
}
