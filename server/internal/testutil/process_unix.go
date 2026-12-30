//go:build unix

package testutil

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"syscall"
)

// Running reports whether a process is still running. One that has exited can
// stay in the process list until its parent collects it, which in a container
// may be never.
func Running(pid int) bool {
	if syscall.Kill(pid, 0) == syscall.ESRCH {
		return false
	}
	state, err := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
	if err != nil { // it has gone since, or ps can't tell
		return syscall.Kill(pid, 0) != syscall.ESRCH
	}
	return !strings.HasPrefix(strings.TrimSpace(string(state)), "Z")
}

// OwnedFixtureHostPID resolves a fixture's namespace PID only among processes
// in its known supervisor group. A namespace PID is never a host signal target.
func OwnedFixtureHostPID(group, reported int) (int, error) {
	if group <= 1 || reported <= 0 {
		return 0, fmt.Errorf("invalid owned fixture identity")
	}
	if runtime.GOOS != "linux" {
		actual, err := syscall.Getpgid(reported)
		if err != nil {
			return 0, err
		}
		if actual != group {
			return 0, fmt.Errorf("fixture left supervisor group")
		}
		return reported, nil
	}
	pid, err := fixturePID(reported, func(pid int) bool {
		actual, err := syscall.Getpgid(pid)
		return err == nil && actual == group
	})
	if err != nil {
		return 0, fmt.Errorf("fixture is not observable in its supervisor group: %w", err)
	}
	return pid, nil
}

// HostPID resolves the PID a process that this test started reports for
// itself. In a sandbox that is its number there, which on the host is some
// other process's. Call it while the process runs.
func HostPID(reported int) (int, error) {
	if runtime.GOOS != "linux" {
		return reported, nil
	}
	return fixturePID(reported, func(pid int) bool {
		for pid > 1 && pid != os.Getpid() {
			parent, err := strconv.Atoi(strings.TrimSpace(processStatus(pid, "PPid:")))
			if err != nil {
				return false
			}
			pid = parent
		}
		return pid == os.Getpid()
	})
}

// fixturePID is the one process among those that match whose innermost
// namespace knows it as reported.
func fixturePID(reported int, match func(pid int) bool) (int, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return 0, err
	}
	found := 0
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid <= 1 {
			continue
		}
		numbers := strings.Fields(processStatus(pid, "NSpid:"))
		if len(numbers) == 0 || numbers[0] != entry.Name() || numbers[len(numbers)-1] != strconv.Itoa(reported) || !match(pid) {
			continue
		}
		if found != 0 {
			return 0, fmt.Errorf("processes %d and %d both report PID %d", found, pid, reported)
		}
		found = pid
	}
	if found == 0 {
		return 0, fmt.Errorf("no process reports PID %d", reported)
	}
	return found, nil
}

// processStatus is one field of a process's /proc status, or "".
func processStatus(pid int, field string) string {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		if value, ok := strings.CutPrefix(line, field); ok {
			return value
		}
	}
	return ""
}
