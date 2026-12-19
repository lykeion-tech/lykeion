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

const (
	lockfileExclusiveLock           = 2
	jobObjectExtendedLimitInfoClass = 9
	jobObjectLimitKillOnJobClose    = 0x2000
)

var (
	kernel32                 = syscall.NewLazyDLL("kernel32.dll")
	lockFileEx               = kernel32.NewProc("LockFileEx")
	createJobObject          = kernel32.NewProc("CreateJobObjectW")
	setInformationJobObject  = kernel32.NewProc("SetInformationJobObject")
	assignProcessToJobObject = kernel32.NewProc("AssignProcessToJobObject")
)

// JOBOBJECT_EXTENDED_LIMIT_INFORMATION, 144 bytes on amd64.
type extendedLimitInformation struct {
	PerProcessUserTimeLimit int64
	PerJobUserTimeLimit     int64
	LimitFlags              uint32
	MinimumWorkingSetSize   uintptr
	MaximumWorkingSetSize   uintptr
	ActiveProcessLimit      uint32
	Affinity                uintptr
	PriorityClass           uint32
	SchedulingClass         uint32
	IoInfo                  [6]uint64
	ProcessMemoryLimit      uintptr
	JobMemoryLimit          uintptr
	PeakProcessMemoryUsed   uintptr
	PeakJobMemoryUsed       uintptr
}

// Fails to compile unless the struct matches Windows' 144-byte layout.
var _ [144 - unsafe.Sizeof(extendedLimitInformation{})]byte
var _ [unsafe.Sizeof(extendedLimitInformation{}) - 144]byte

func fail(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}

// Puts this helper in a job that Windows terminates when its last handle closes. The
// build inherits the job, so killing the helper also kills the build and every tool it
// started: the lock is never released while a build still runs.
func killChildrenWithHelper() error {
	job, _, err := createJobObject.Call(0, 0)
	if job == 0 {
		return err
	}
	info := extendedLimitInformation{LimitFlags: jobObjectLimitKillOnJobClose}
	if r, _, err := setInformationJobObject.Call(job, jobObjectExtendedLimitInfoClass, uintptr(unsafe.Pointer(&info)), unsafe.Sizeof(info)); r == 0 {
		return err
	}
	process, err := syscall.GetCurrentProcess()
	if err != nil {
		return err
	}
	if r, _, err := assignProcessToJobObject.Call(job, uintptr(process)); r == 0 {
		return err
	}
	// The job handle stays open, and uninherited, until this process ends.
	return nil
}

func main() {
	if len(os.Args) < 3 {
		fmt.Fprintln(os.Stderr, "desktop packaging lock requires a lock file and command")
		os.Exit(2)
	}
	if err := killChildrenWithHelper(); err != nil {
		fail(err)
	}
	f, err := os.OpenFile(os.Args[1], os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		fail(err)
	}
	defer f.Close()
	// Waits for an exclusive lock on the whole file.
	var overlapped syscall.Overlapped
	if r, _, err := lockFileEx.Call(f.Fd(), lockfileExclusiveLock, 0, 0xffffffff, 0xffffffff, uintptr(unsafe.Pointer(&overlapped))); r == 0 {
		fail(err)
	}
	cmd := exec.Command(os.Args[2], os.Args[3:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err = cmd.Run(); err != nil {
		fail(err)
	}
}
