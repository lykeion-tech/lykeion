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

	// Older releases imported "storage" only while there was no database, so
	// beside it none is made; the config folder is still ready.
	writeFiles(t, home, ".local/share/opencode/storage/s")
	if err := prepareOpenCodeState(p, home); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{db, db + "-wal", db + "-shm"} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Errorf("%s created beside storage: %v", path, err)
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
	if err := os.WriteFile(db, []byte("sessions"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(db+"-wal", []byte("pages"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := prepareOpenCodeState(p, home); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{db: "sessions", db + "-wal": "pages", db + "-shm": "", ignore: "mine"} {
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

// A run may not create the database, so an empty one is made for a freshly
// installed OpenCode, which sets it up itself.
func TestPrepareOpenCodeStateNewInstall(t *testing.T) {
	p, _ := ProviderByKey("opencode")
	home := t.TempDir()
	db := filepath.Join(home, ".local/share/opencode/opencode.db")
	if err := prepareOpenCodeState(p, home); err != nil {
		t.Fatal(err)
	}
	c, err := SandboxPaths("opencode", home, t.TempDir(), "", "linux")
	if err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(filepath.Dir(db)); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("data folder: %v, %v", fi, err)
	}
	// An empty database already in WAL mode (the header's 2, 2): setting up a
	// zero-byte file takes a rollback journal, which a run may not create.
	if b, err := os.ReadFile(db); err != nil || len(b) != 4096 || string(b[:20]) != "SQLite format 3\x00\x10\x00\x02\x02" {
		t.Errorf("database is %d bytes %q, %v", len(b), b[:min(len(b), 20)], err)
	}
	for path, size := range map[string]int64{db: 4096, db + "-wal": 0, db + "-shm": 0} {
		if fi, err := os.Lstat(path); err != nil || fi.Mode() != 0o600 || fi.Size() != size {
			t.Errorf("%s is not a private file of %d bytes: %v, %v", path, size, fi, err)
		}
		if !slices.Contains(c.WriteData, path) {
			t.Errorf("%s not writable in place", path)
		}
		replaceable := c
		replaceable.WriteData = nil // in place is all it may be written
		if writable(replaceable, path) {
			t.Errorf("%s may be replaced", path)
		}
	}

	// A link with nothing behind it is not followed.
	home = t.TempDir()
	db = filepath.Join(home, ".local/share/opencode/opencode.db")
	outside := filepath.Join(home, "outside.db")
	if err := os.MkdirAll(filepath.Dir(db), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, db); err != nil {
		t.Fatal(err)
	}
	if err := prepareOpenCodeState(p, home); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{outside, db + "-wal", db + "-shm"} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Errorf("%s made through or beside a dangling link: %v", path, err)
		}
	}

	// SQLite would replay a journal left by a removed database into the new
	// one, so none is made beside it. A linked journal counts too.
	for name, leave := range map[string]func(wal string) error{
		"journal": func(wal string) error { return os.WriteFile(wal, []byte("pages"), 0o600) },
		"link":    func(wal string) error { return os.Symlink("nowhere", wal) },
	} {
		home = t.TempDir()
		db = filepath.Join(home, ".local/share/opencode/opencode.db")
		if err := os.MkdirAll(filepath.Dir(db), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := leave(db + "-wal"); err != nil {
			t.Fatal(err)
		}
		if err := prepareOpenCodeState(p, home); err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{db, db + "-shm"} {
			if _, err := os.Lstat(path); !os.IsNotExist(err) {
				t.Errorf("%s: %s made: %v", name, path, err)
			}
		}
		if name == "journal" {
			if b, err := os.ReadFile(db + "-wal"); err != nil || string(b) != "pages" {
				t.Errorf("journal is now %q, %v", b, err)
			}
		}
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
		env, err := acpEnv(p, home, ExecOptions{CacheDir: "/cache", Dir: "/runs/a"}, nil)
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
