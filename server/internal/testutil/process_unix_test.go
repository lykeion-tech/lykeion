//go:build unix

package testutil

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestRunning(t *testing.T) {
	cmd := exec.Command("sleep", "30")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	if got, err := HostPID(pid); err != nil || got != pid {
		t.Errorf("HostPID(%d) = %d, %v", pid, got, err)
	}
	if got, err := HostPID(os.Getppid()); err == nil && runtime.GOOS == "linux" {
		t.Errorf("a process this test did not start resolved to %d", got)
	}
	if !Running(pid) {
		t.Error("a live process counts as stopped")
	}
	// Killed but not waited for, it stays in the process list.
	cmd.Process.Kill()
	for deadline := time.Now().Add(5 * time.Second); Running(pid); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("an exited process counts as running")
		}
	}
	cmd.Wait()
	if Running(pid) {
		t.Error("a process that is gone counts as running")
	}
}

func TestObeyPermissions(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, []byte("x"), 0); err != nil {
		t.Fatal(err)
	}
	ObeyPermissions(t)
	if _, err := os.ReadFile(file); !os.IsPermission(err) {
		t.Fatalf("read a file without permission: %v", err)
	}
}
