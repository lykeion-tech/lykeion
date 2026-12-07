package daemon

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDetectFindsOnlySupportedCLIs(t *testing.T) {
	bin := t.TempDir()
	for _, name := range []string{"claude", "codex", "cursor-agent", "agy"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	got := Detect()
	// Antigravity (agy) is an ACP provider again; Cursor stays removed.
	if len(got) != 3 || got["claude"] != filepath.Join(bin, "claude") || got["codex"] != filepath.Join(bin, "codex") || got["antigravity"] != filepath.Join(bin, "agy") {
		t.Fatalf("%v", got)
	}
}
