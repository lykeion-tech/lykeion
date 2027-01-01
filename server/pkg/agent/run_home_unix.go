//go:build unix

package agent

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"syscall"
)

// A Grok home names the daemon that made it: several can run on a machine.
var grokHomeName = regexp.MustCompile(`^lyk-grok-([0-9]+)-`)

// SweepRunHomes removes the Grok homes, which hold a sign-in, that daemons
// no longer running left behind.
func SweepRunHomes() {
	entries, err := os.ReadDir(runTmp())
	if err != nil {
		return
	}
	for _, e := range entries {
		m := grokHomeName.FindStringSubmatch(e.Name())
		if m == nil {
			continue
		}
		// Signal 0 only asks. Any answer but "no such process" means alive.
		if pid, err := strconv.Atoi(m[1]); err != nil || pid <= 0 || syscall.Kill(pid, 0) != syscall.ESRCH {
			continue
		}
		home := filepath.Join(runTmp(), e.Name())
		fi, err := os.Lstat(home)
		if err != nil || !fi.IsDir() {
			continue
		}
		if st, ok := fi.Sys().(*syscall.Stat_t); ok && int(st.Uid) == os.Getuid() {
			removeRunHome(home)
		}
	}
}
