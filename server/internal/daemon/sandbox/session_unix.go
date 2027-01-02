//go:build unix

package sandbox

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/unix"
)

// newSession detaches the command from the daemon's terminal, so code cannot
// push input into it (TIOCSTI), and makes it the leader of its own process
// group.
func newSession(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }

// canWrite says whether this account may change what is in dir.
func canWrite(dir string) bool { return unix.Access(dir, unix.W_OK) == nil }
