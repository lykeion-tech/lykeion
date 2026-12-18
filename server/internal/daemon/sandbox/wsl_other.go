//go:build !linux

package sandbox

// InWSL is always false off Linux.
func InWSL() bool { return false }

// CheckWSL is always nil off Linux.
func CheckWSL() error { return nil }
