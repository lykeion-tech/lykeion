//go:build !linux

package testutil

import "testing"

// ObeyPermissions does nothing here: only Linux containers run the tests as root.
func ObeyPermissions(testing.TB) {}
