//go:build unix

package agent

import (
	"errors"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"
)

func configureProcess(cmd *exec.Cmd) error {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var shutdown sync.Mutex
	cmd.Cancel = func() error {
		shutdown.Lock()
		defer shutdown.Unlock()
		return killProcessTree(cmd)
	}
	return nil
}
func killProcessTree(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return os.ErrProcessDone
	}
	owner, err := readProcess(cmd.Dir)
	if errors.Is(err, os.ErrNotExist) || (err == nil && owner.PID != cmd.Process.Pid) {
		// Before ownership is committed the launch gate is closed: only the
		// supervisor exists, and the exec-owned process handle can stop it.
		return cmd.Process.Kill()
	}
	if err != nil {
		return err
	}
	killed, err := signalOwned(owner)
	if err == nil && !killed {
		return os.ErrProcessDone
	}
	return err
}

// interruptProcessTree sends SIGINT to the run in dir, sparing the
// supervisor, which must outlive its child to record how it exited.
func interruptProcessTree(dir string) error {
	owner, err := readProcess(dir)
	if err != nil {
		return err
	}
	// A scan races every exiting process on the machine; retry it until it
	// completes, as the kill path does, or the kill fallback takes over.
	var members []groupMember
	for range int(processExitTimeout / processPollInterval) {
		if members, err = processGroupMembers(owner.PID); !errors.Is(err, errProcessObservationIncomplete) {
			break
		}
		time.Sleep(processPollInterval)
	}
	if err != nil {
		return err
	}
	for _, m := range members {
		if m.owner.PID == owner.PID || m.exited {
			continue
		}
		if same, _ := sameProcess(m.owner); same {
			_ = syscall.Kill(m.owner.PID, syscall.SIGINT)
		}
	}
	return nil
}

// stopProcessTree is killProcessTree for a run known by its folder.
func stopProcessTree(dir string) error {
	owner, err := readProcess(dir)
	if err != nil {
		return err
	}
	_, err = signalOwned(owner)
	return err
}

// configureGroup starts cmd in its own process group, which Cancel ends
// whole. A child forked as the signal is sent can miss it on macOS, so the
// kill repeats for a moment (as sandbox.KillGroup does).
func configureGroup(cmd *exec.Cmd) error {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		for i, again := 0, err; again == nil && i < 9; i++ {
			time.Sleep(5 * time.Millisecond)
			again = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		return err
	}
	return nil
}
