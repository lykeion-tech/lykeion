//go:build linux

package sandbox

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
)

// InWSL reports whether this Linux kernel is the WSL2 one.
func InWSL() bool {
	b, _ := os.ReadFile("/proc/sys/kernel/osrelease")
	return inWSL(string(b))
}

// CheckWSL returns nil outside WSL; inside, it refuses a distro where Windows
// interop or drive mounts could let an agent leave the sandbox. A file that
// cannot be read for a reason other than absence refuses too.
func CheckWSL() error {
	rel, err := os.ReadFile("/proc/sys/kernel/osrelease")
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("%w: cannot tell whether this is WSL: %v", ErrWSLInterop, err)
	}
	if !inWSL(string(rel)) {
		return nil
	}
	mounts, err := os.ReadFile("/proc/mounts")
	if err != nil {
		return fmt.Errorf("%w: %v", ErrWSLAutomount, err)
	}
	conf, err := os.ReadFile("/etc/wsl.conf")
	if err != nil {
		return fmt.Errorf("%w: /etc/wsl.conf: %v", ErrWSLInterop, err)
	}
	return checkWSL(string(rel), string(mounts), string(conf))
}

func inWSL(osrelease string) bool {
	return strings.Contains(strings.ToLower(osrelease), "microsoft")
}

// checkWSL takes file contents. wsl.conf must switch interop and automount
// off. The binfmt WSLInterop entry is not consulted: WSL keeps it "enabled"
// even with interop off, and interop=false alone stops Windows programs from
// starting (checked on a real PC, WSL 2 with kernel 6.18).
func checkWSL(osrelease, mounts, wslConf string) error {
	if !inWSL(osrelease) {
		return nil
	}
	for _, line := range strings.Split(mounts, "\n") {
		f := strings.Fields(line)
		if len(f) >= 3 && (f[2] == "9p" || f[2] == "drvfs") && strings.HasPrefix(f[1], "/mnt/") {
			return ErrWSLAutomount
		}
	}
	conf := parseWSLConf(wslConf)
	if conf["interop"]["enabled"] != "false" {
		return ErrWSLInterop
	}
	if conf["automount"]["enabled"] != "false" {
		return ErrWSLAutomount
	}
	return nil
}

// parseWSLConf reads section -> key -> value, lowercased and trimmed.
func parseWSLConf(s string) map[string]map[string]string {
	out := map[string]map[string]string{}
	section := ""
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = strings.ToLower(strings.TrimSpace(line[1 : len(line)-1]))
			continue
		}
		if k, v, ok := strings.Cut(line, "="); ok {
			if out[section] == nil {
				out[section] = map[string]string{}
			}
			v, _, _ = strings.Cut(v, "#")
			out[section][strings.ToLower(strings.TrimSpace(k))] = strings.ToLower(strings.TrimSpace(v))
		}
	}
	return out
}
