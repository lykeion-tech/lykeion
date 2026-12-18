//go:build linux

package sandbox

import (
	"os"
	"strings"
)

// InWSL reports whether this Linux kernel is the WSL2 one.
func InWSL() bool {
	b, _ := os.ReadFile("/proc/sys/kernel/osrelease")
	return inWSL(string(b))
}

// CheckWSL returns nil outside WSL; inside, it refuses a distro where Windows
// interop or drive mounts would let an agent leave the sandbox.
func CheckWSL() error {
	b, _ := os.ReadFile("/proc/sys/kernel/osrelease")
	if !inWSL(string(b)) {
		return nil
	}
	interop := ""
	for _, name := range []string{"WSLInterop", "WSLInterop-late"} {
		s, _ := os.ReadFile("/proc/sys/fs/binfmt_misc/" + name)
		interop += string(s) + "\n"
	}
	mounts, _ := os.ReadFile("/proc/mounts")
	return checkWSL(string(b), interop, string(mounts))
}

func inWSL(osrelease string) bool {
	return strings.Contains(strings.ToLower(osrelease), "microsoft")
}

// checkWSL takes file contents; interop is the WSLInterop files joined.
func checkWSL(osrelease, interop, mounts string) error {
	if !inWSL(osrelease) {
		return nil
	}
	for _, f := range strings.Split(interop, "\n\n") {
		if strings.TrimSpace(strings.SplitN(strings.TrimSpace(f), "\n", 2)[0]) == "enabled" {
			return ErrWSLInterop
		}
	}
	for _, line := range strings.Split(mounts, "\n") {
		f := strings.Fields(line)
		if len(f) >= 3 && (f[2] == "9p" || f[2] == "drvfs") && strings.HasPrefix(f[1], "/mnt/") {
			return ErrWSLAutomount
		}
	}
	return nil
}
