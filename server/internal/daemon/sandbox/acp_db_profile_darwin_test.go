package sandbox

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"lykeion/server/pkg/agent"
)

// OpenCode's database reaches the macOS profile as a write-data grant only:
// no rule lets a run create, unlink or replace it, and no journal is named.
func TestACPDatabaseProfileWritesInPlaceOnly(t *testing.T) {
	home := tempDir(t)
	run := mkdir(t, filepath.Join(home, "run"))
	data := mkdir(t, filepath.Join(home, ".local", "share", "opencode"))
	mkdir(t, filepath.Join(data, "storage"))
	db := filepath.Join(data, "opencode.db")
	for _, f := range []string{db, db + "-wal", db + "-journal"} {
		if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cli, err := agent.SandboxPaths("opencode", home, run, "", "darwin")
	if err != nil {
		t.Fatal(err)
	}
	p := Policy{Home: home, HomeRead: true, Write: append([]string{run}, cli.Write...), WriteData: cli.WriteData, WriteFiles: cli.WriteFiles, WriteSQLite: cli.WriteSQLite}
	profile, err := p.seatbeltProfile()
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(profile, "\n") {
		if strings.Contains(line, "opencode.db") && strings.Contains(line, "file-write*") {
			t.Errorf("lifecycle rule: %s", line)
		}
		if strings.Contains(line, "-journal") {
			t.Errorf("journal named: %s", line)
		}
	}
	for _, want := range []string{"allow file-write-data (literal " + sbplString(db) + ")", "deny file-write-unlink (literal " + sbplString(db) + ")"} {
		if !strings.Contains(profile, want) {
			t.Errorf("missing %s", want)
		}
	}
}
