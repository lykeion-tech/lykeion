//go:build unix

package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeGrokFile(t *testing.T, home, name string, size int) {
	t.Helper()
	p := filepath.Join(home, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(int64(size)); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func grokExists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func TestGrokSessionSaveSizeLimit(t *testing.T) {
	home, store := t.TempDir(), t.TempDir()
	writeFiles(t, home, "sessions/old")
	if err := saveGrokSession(home, store, "s"); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(home, "sessions/old")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "sessions/a"), []byte("abcdef"), 0o600); err != nil {
		t.Fatal(err)
	}
	writeGrokFile(t, home, "agent-host/sessions/b", 4)
	if err := saveGrokSessionLimited(home, store, "s", 10); err != nil {
		t.Fatalf("a session exactly at the limit: %v", err)
	}

	writeGrokFile(t, home, "agent-host/sessions/b", 5)
	for _, id := range []string{"s", "new"} {
		err := saveGrokSessionLimited(home, store, id, 10)
		if err == nil || !strings.Contains(err.Error(), "exceeds the size limit of 10 bytes") {
			t.Fatalf("%s: save over the combined limit ended with %v", id, err)
		}
	}
	b, err := os.ReadFile(filepath.Join(sessionDir(store, "s"), "sessions/a"))
	if err != nil || string(b) != "abcdef" {
		t.Fatalf("previous session: %q, %v", b, err)
	}
	if fi, err := os.Stat(filepath.Join(sessionDir(store, "s"), "agent-host/sessions/b")); err != nil || fi.Size() != 4 {
		t.Fatalf("previous second tree: %v, %v", fi, err)
	}
	if left, _ := os.ReadDir(store); len(left) != 1 {
		t.Fatalf("failed save left %v", left)
	}

	// The default limit applies to saveGrokSession itself.
	writeGrokFile(t, home, "sessions/a", int(grokMaxSessionBytes)+1)
	if err := saveGrokSession(home, store, "s"); err == nil || !strings.Contains(err.Error(), "exceeds the size limit of 64 MiB") {
		t.Fatalf("save over the default limit ended with %v", err)
	}

	root, err := openRealDir(home)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	writeGrokFile(t, home, "small", 3)
	budget := &grokSessionBudget{limit: 3}
	if err := copyFromRootLimited(root, "small", filepath.Join(t.TempDir(), "f"), budget); err != nil || budget.used != 3 {
		t.Fatalf("copy at limit: used %d, %v", budget.used, err)
	}
}

func TestGrokSessionEntryLimit(t *testing.T) {
	home, store := t.TempDir(), t.TempDir()
	writeFiles(t, home, "sessions/a")
	budget := &grokSessionBudget{limit: grokMaxSessionBytes, entries: grokMaxSessionEntries - 1}
	err := saveSession(home, store, "s", func(src *os.Root, to string) error {
		return copyGrokSessionsLimited(src, to, budget)
	})
	if err == nil || !strings.Contains(err.Error(), "files and folders") {
		t.Fatalf("too many entries ended with %v", err)
	}
	if left, _ := os.ReadDir(store); len(left) != 0 {
		t.Fatalf("failed save left %v", left)
	}
}

func ageGrokSession(t *testing.T, store, id string, age time.Duration) {
	t.Helper()
	at := time.Now().Add(-age)
	if err := os.Chtimes(sessionDir(store, id), at, at); err != nil {
		t.Fatal(err)
	}
}

func TestGrokSessionsPruneOldAndUnused(t *testing.T) {
	home, store := t.TempDir(), t.TempDir()
	writeGrokFile(t, home, "sessions/a", 4)
	for _, id := range []string{"expired", "resumed", "recent"} {
		if err := saveGrokSession(home, store, id); err != nil {
			t.Fatal(err)
		}
	}
	ageGrokSession(t, store, "expired", 31*24*time.Hour)
	ageGrokSession(t, store, "resumed", 29*24*time.Hour)
	if err := restoreGrokSession(store, "resumed", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(sessionDir(store, "resumed"))
	if err != nil || time.Since(fi.ModTime()) > time.Hour {
		t.Fatalf("resume did not mark the session used: %v, %v", fi, err)
	}

	outside := t.TempDir()
	writeFiles(t, outside, "keep")
	link := sessionDir(store, "link")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-40 * 24 * time.Hour)
	if err := os.Mkdir(filepath.Join(store, "unrelated"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(store, ".save-active"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(store, ".save-abandoned"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"unrelated", ".save-abandoned"} {
		if err := os.Chtimes(filepath.Join(store, name), old, old); err != nil {
			t.Fatal(err)
		}
	}

	if err := saveGrokSession(home, store, "current"); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"resumed", "recent", "current"} {
		if !grokExists(sessionDir(store, id)) {
			t.Errorf("%s was removed", id)
		}
	}
	for _, p := range []string{sessionDir(store, "expired"), filepath.Join(store, ".save-abandoned")} {
		if grokExists(p) {
			t.Errorf("%s was kept", p)
		}
	}
	for _, p := range []string{link, filepath.Join(outside, "keep"), filepath.Join(store, "unrelated"), filepath.Join(store, ".save-active")} {
		if !grokExists(p) {
			t.Errorf("%s was removed", p)
		}
	}

	// Saving an expired session again replaces it and keeps the new copy.
	ageGrokSession(t, store, "current", 31*24*time.Hour)
	if err := saveGrokSession(home, store, "current"); err != nil {
		t.Fatal(err)
	}
	if !grokExists(sessionDir(store, "current")) {
		t.Error("the session just saved was removed")
	}

	ageGrokSession(t, store, "recent", 3*time.Hour)
	ageGrokSession(t, store, "resumed", 2*time.Hour)
	current := filepath.Base(sessionDir(store, "current"))
	if err := pruneGrokSessions(store, current, time.Now(), grokRetention{maxAge: grokSessionMaxAge, maxCount: 2, maxBytes: 1 << 20}); err != nil {
		t.Fatal(err)
	}
	if grokExists(sessionDir(store, "recent")) || !grokExists(sessionDir(store, "resumed")) || !grokExists(sessionDir(store, "current")) {
		t.Error("count limit did not remove the least recently used session")
	}
	if err := pruneGrokSessions(store, current, time.Now(), grokRetention{maxAge: grokSessionMaxAge, maxCount: 10, maxBytes: 7}); err != nil {
		t.Fatal(err)
	}
	if grokExists(sessionDir(store, "resumed")) || !grokExists(sessionDir(store, "current")) {
		t.Error("byte limit did not remove the least recently used session")
	}
}
