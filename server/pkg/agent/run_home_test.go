//go:build unix

package agent

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
)

// Only the homes of daemons that are gone are swept.
func TestSweepRunHomes(t *testing.T) {
	tmp, outside := t.TempDir(), t.TempDir()
	defer func(f func() string) { runTmp = f }(runTmp)
	runTmp = func() string { return tmp }
	gone := exec.Command("true")
	if err := gone.Run(); err != nil {
		t.Fatal(err)
	}
	dead := gone.Process.Pid
	writeFiles(t, outside, "keep")
	writeFiles(t, tmp,
		fmt.Sprintf("lyk-grok-%d-x/config.toml", dead),
		fmt.Sprintf("lyk-grok-%d-live/config.toml", os.Getpid()),
		// Another user's process: signalling it is refused, and it is alive.
		"lyk-grok-1-other/config.toml",
		fmt.Sprintf("lyk-grok-%d-file", dead),
		"lyk-grok-nopid/config.toml",
		"lyk-grok-0-x/config.toml",
		"lyk-hermes-123/config.yaml",
	)
	if err := os.Symlink(outside, filepath.Join(tmp, fmt.Sprintf("lyk-grok-%d-link", dead))); err != nil {
		t.Fatal(err)
	}
	SweepRunHomes()
	entries, err := os.ReadDir(tmp)
	if err != nil {
		t.Fatal(err)
	}
	var left []string
	for _, e := range entries {
		left = append(left, e.Name())
	}
	want := []string{
		fmt.Sprintf("lyk-grok-%d-file", dead),
		fmt.Sprintf("lyk-grok-%d-link", dead),
		fmt.Sprintf("lyk-grok-%d-live", os.Getpid()),
		"lyk-grok-0-x", "lyk-grok-1-other", "lyk-grok-nopid", "lyk-hermes-123",
	}
	slices.Sort(want)
	if !slices.Equal(left, want) {
		t.Fatalf("left %v, want %v", left, want)
	}
	if _, err := os.Stat(filepath.Join(outside, "keep")); err != nil {
		t.Fatalf("outside touched: %v", err)
	}
}
