//go:build !unix

package sandbox

import "os/exec"

func newSession(*exec.Cmd) {}

func canWrite(string) bool { return true }
