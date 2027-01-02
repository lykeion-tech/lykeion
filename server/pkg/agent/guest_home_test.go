package agent

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestConfigHomeOverridesTheAccountHome(t *testing.T) {
	t.Setenv("CODEX_HOME", "/y")
	t.Setenv("CLAUDE_CONFIG_DIR", "/y")
	env := childEnv(ExecOptions{ConfigHome: "/x"}, "")
	for _, key := range []string{"CODEX_HOME", "CLAUDE_CONFIG_DIR"} {
		count := 0
		for _, entry := range env {
			if strings.HasPrefix(entry, key+"=") {
				count++
			}
		}
		if count != 1 {
			t.Errorf("%s has %d entries", key, count)
		}
		if !slices.Contains(env, key+"=/x") {
			t.Errorf("%s did not use run config home", key)
		}
	}
}
func TestConfigHomeDrivesSandboxPaths(t *testing.T) {
	home := t.TempDir()
	o := ExecOptions{ConfigHome: home, Dir: t.TempDir(), Sandbox: testSandbox}
	_, cleanup, err := prepareScratch(&o, "claude")
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup(true)
	if !slices.Equal(o.CLIPaths.Write, []string{ClaudeProjectDir(home, o.Dir)}) {
		t.Fatalf("write paths = %v", o.CLIPaths.Write)
	}
}
func TestNoConfigHomeKeepsTodaysBehaviour(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", home)
	if !slices.Contains(childEnv(ExecOptions{}, ""), "CLAUDE_CONFIG_DIR="+home) {
		t.Fatal("account config home lost")
	}
	o := ExecOptions{Dir: t.TempDir(), Sandbox: testSandbox}
	_, cleanup, err := prepareScratch(&o, "claude")
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup(true)
	if !slices.Equal(o.CLIPaths.Write, []string{ClaudeProjectDir(home, o.Dir)}) {
		t.Fatalf("write paths = %v", o.CLIPaths.Write)
	}
}

// No sign-in of the owner's reaches a guest.
func TestPrepareGuestHomeRefusesSignIns(t *testing.T) {
	owner := grokOwner(t, grokAuth("fake-key", time.Hour))
	t.Setenv("HOME", owner)
	writeFiles(t, owner, ".claude/.credentials.json", ".codex/auth.json", ".local/share/devin/credentials.toml")
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(owner, ".claude"))
	t.Setenv("CODEX_HOME", filepath.Join(owner, ".codex"))
	for _, key := range []string{"claude", "codex", "devin", "grok", "nope"} {
		guest := filepath.Join(t.TempDir(), "guest")
		if err := PrepareGuestHome(key, AccountHome(key), guest); err == nil {
			t.Errorf("%s was lent to a guest", key)
		}
		if _, err := os.Lstat(guest); !os.IsNotExist(err) {
			t.Errorf("%s: guest home: %v", key, err)
		}
	}
}

// Copies that earlier versions left go; a guest's own files stay.
func TestDropGuestSignIns(t *testing.T) {
	state := filepath.Join(t.TempDir(), "[state]")
	if err := DropGuestSignIns(state); err != nil {
		t.Fatalf("no guests: %v", err)
	}
	writeFiles(t, state, "guests/a/claude/.credentials.json", "guests/a/claude/projects/p/s.jsonl", "guests/b/codex/auth.json", "guests/b/codex/sessions/s",
		"guests/b/runs/r/devin/.local/share/devin/credentials.toml", "hermes-sessions/guests/b/s", "outbox/r.json")
	if err := DropGuestSignIns(state); err != nil {
		t.Fatal(err)
	}
	want := []string{"guests/a/claude/projects/p/s.jsonl", "guests/b/codex/sessions/s", "hermes-sessions/guests/b/s", "outbox/r.json"}
	if got := files(t, state); !slices.Equal(got, want) {
		t.Fatalf("left %v, want %v", got, want)
	}
}

func TestConfigHomeSessionLookup(t *testing.T) {
	owner, guest := t.TempDir(), t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", owner)
	p := filepath.Join(owner, "projects", "p")
	if err := os.MkdirAll(p, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p, "s.jsonl"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if !SessionReachable("claude", "s") {
		t.Fatal("owner transcript missing")
	}
	if SessionReachable("claude", "s", guest) {
		t.Fatal("guest saw owner transcript")
	}
	p = filepath.Join(guest, "projects", "p")
	if err := os.MkdirAll(p, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p, "s.jsonl"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if !SessionReachable("claude", "s", guest) {
		t.Fatal("guest transcript missing")
	}
}
