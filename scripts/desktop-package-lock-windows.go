//go:build windows

// The Windows build of desktop-package-lock.go, which uses flock.
package main

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"unsafe"
)

const lockfileExclusiveLock = 2

var lockFileEx = syscall.NewLazyDLL("kernel32.dll").NewProc("LockFileEx")

func main() {
	if len(os.Args) < 3 {
		fmt.Fprintln(os.Stderr, "desktop packaging lock requires a lock file and command")
		os.Exit(2)
	}
	f, err := os.OpenFile(os.Args[1], os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer f.Close()
	// Waits for an exclusive lock on the whole file.
	var overlapped syscall.Overlapped
	if r, _, err := lockFileEx.Call(f.Fd(), lockfileExclusiveLock, 0, 0xffffffff, 0xffffffff, uintptr(unsafe.Pointer(&overlapped))); r == 0 {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	// ponytail: Windows can't hand the lock to the build, so killing this
	// helper releases it while the build runs; a named mutex the build reopens
	// would close that gap if concurrent Windows builds matter.
	cmd := exec.Command(os.Args[2], os.Args[3:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err = cmd.Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
