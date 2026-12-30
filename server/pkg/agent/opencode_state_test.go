package agent

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestPrepareOpenCodeState(t *testing.T) {
	p, _ := ProviderByKey("opencode")
	home := t.TempDir()
	db := filepath.Join(home, ".local/share/opencode/opencode.db")
	ignore := filepath.Join(home, ".config/opencode/.gitignore")

	// Without a database none is made; the config folder is still ready.
	if err := prepareOpenCodeState(p, home); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{db, db + "-wal", db + "-shm"} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Errorf("%s created without a database: %v", path, err)
		}
	}
	if b, err := os.ReadFile(ignore); err != nil || string(b) != openCodeGitignore {
		t.Fatalf(".gitignore %q, %v", b, err)
	}
	installed := filepath.Join(home, ".opencode")
	if _, err := os.Lstat(installed); !os.IsNotExist(err) {
		t.Errorf("%s created: %v", installed, err)
	}
	// The installer's folder is one of its config folders once it exists.
	writeFiles(t, installed, "bin/opencode")

	// A cleanly closed database has no side files: both appear and a run may
	// write them in place. What exists keeps its content.
	if err := os.WriteFile(ignore, []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	writeFiles(t, home, ".local/share/opencode/opencode.db")
	if err := os.WriteFile(db+"-wal", []byte("pages"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := prepareOpenCodeState(p, home); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{db + "-wal": "pages", db + "-shm": "", ignore: "mine"} {
		if b, err := os.ReadFile(path); err != nil || string(b) != want {
			t.Errorf("%s = %q, %v; want %q", path, b, err, want)
		}
	}
	if b, err := os.ReadFile(filepath.Join(installed, ".gitignore")); err != nil || string(b) != openCodeGitignore {
		t.Errorf("installer folder's .gitignore %q, %v", b, err)
	}
	c, err := SandboxPaths("opencode", home, t.TempDir(), "", "linux")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{db, db + "-wal", db + "-shm"} {
		if !slices.Contains(c.WriteData, path) {
			t.Errorf("%s not writable in place", path)
		}
		replaceable := c
		replaceable.WriteData = nil // in place is all it may be written
		if writable(replaceable, path) {
			t.Errorf("%s may be replaced", path)
		}
	}
	if writable(c, ignore) {
		t.Error(".gitignore writable")
	}

	// A link where a side file belongs is neither followed nor granted.
	outside := filepath.Join(home, "outside")
	if err := os.Remove(db + "-shm"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, db+"-shm"); err != nil {
		t.Fatal(err)
	}
	if err := prepareOpenCodeState(p, home); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(outside); !os.IsNotExist(err) {
		t.Error("created through a link")
	}
	if c, err = SandboxPaths("opencode", home, t.TempDir(), "", "linux"); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(c.WriteData, db) || slices.Contains(c.WriteData, db+"-shm") || slices.Contains(c.WriteData, outside) || writable(c, db+"-shm") || writable(c, outside) {
		t.Errorf("a linked side file changed the grants: %+v", c)
	}

	// Nor is a linked installer folder written into.
	linked := t.TempDir()
	if err := os.RemoveAll(installed); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(linked, installed); err != nil {
		t.Fatal(err)
	}
	if err := prepareOpenCodeState(p, home); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(linked, ".gitignore")); !os.IsNotExist(err) {
		t.Error("wrote through a linked installer folder")
	}

	// Nor is anything made beside a database that is itself a link.
	home = t.TempDir()
	db = filepath.Join(home, ".local/share/opencode/opencode.db")
	writeFiles(t, home, "elsewhere.db", ".local/share/opencode/storage/s")
	if err := os.Symlink(filepath.Join(home, "elsewhere.db"), db); err != nil {
		t.Fatal(err)
	}
	if err := prepareOpenCodeState(p, home); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(db + "-wal"); !os.IsNotExist(err) {
		t.Error("side file beside a linked database")
	}
}

func TestPrepareOpenCodeStateFails(t *testing.T) {
	p, _ := ProviderByKey("opencode")
	home := t.TempDir()
	writeFiles(t, home, ".config")
	if prepareOpenCodeState(p, home) == nil {
		t.Error("a file in place of the config folder accepted")
	}
	home = t.TempDir()
	writeFiles(t, home, ".local/share/opencode")
	if prepareOpenCodeState(p, home) == nil {
		t.Error("a file in place of the data folder accepted")
	}
}

// A run's cache starts empty, so without the person's own model list OpenCode
// offers only the models it was built with.
func TestOpenCodeModelList(t *testing.T) {
	home := t.TempDir()
	p, _ := ProviderByKey("opencode")
	list := filepath.Join(home, ".cache", "opencode", "models.json")
	named := func() bool {
		env, err := acpEnv(p, home, ExecOptions{CacheDir: "/cache", Dir: "/runs/a"})
		if err != nil {
			t.Fatal(err)
		}
		return slices.Contains(env, "OPENCODE_MODELS_PATH="+list)
	}
	if named() {
		t.Error("an absent model list is named")
	}
	if err := os.MkdirAll(list, 0o700); err != nil {
		t.Fatal(err)
	}
	if named() {
		t.Error("a folder is named as the model list")
	}
	if err := os.Remove(list); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(list, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !named() {
		t.Error("the person's model list is not used")
	}
}
