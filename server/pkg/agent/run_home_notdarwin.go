//go:build !darwin

package agent

import "os"

// unlockEntry does nothing: elsewhere only root can make a file immutable, and
// permissions are the folders' modes.
func unlockEntry(*os.File, string) {}
