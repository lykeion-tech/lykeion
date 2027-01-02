//go:build unix

package agent

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Only the homes of daemons that are gone are swept, this process's pid
// counting as gone: it has made none yet.
func TestSweepRunHomes(t *testing.T) {
	tmp, outside := t.TempDir(), t.TempDir()
	defer func(f func() string) { runTmp = f }(runTmp)
	runTmp = func() string { return tmp }
	gone := exec.Command("true")
	if err := gone.Run(); err != nil {
		t.Fatal(err)
	}
	dead := gone.Process.Pid
	running := exec.Command("sleep", "30")
	if err := running.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { running.Process.Kill(); running.Wait() })
	writeFiles(t, outside, "keep")
	writeFiles(t, tmp,
		fmt.Sprintf("lyk-grok-%d-x/config.toml", dead),
		fmt.Sprintf("lyk-grok-%d-own/config.toml", os.Getpid()),
		fmt.Sprintf("lyk-grok-%d-live/config.toml", running.Process.Pid),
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
		fmt.Sprintf("lyk-grok-%d-live", running.Process.Pid),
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

// A run can't keep its home, which may hold a sign-in, by making it hard to
// delete, and the removal changes nothing outside.
func TestRemoveRunHomeUndeletable(t *testing.T) {
	outside := t.TempDir()
	writeFiles(t, outside, "keep")
	if err := os.Chmod(outside, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(outside, 0o700) })
	cases := map[string]func(home string) error{
		"home 0500":   func(home string) error { return os.Chmod(home, 0o500) },
		"home 0000":   func(home string) error { return os.Chmod(home, 0) },
		"folder 0500": func(home string) error { return os.Chmod(filepath.Join(home, "a"), 0o500) },
		"nested 0000": func(home string) error {
			if err := os.Chmod(filepath.Join(home, "a", "b"), 0); err != nil {
				return err
			}
			return os.Chmod(filepath.Join(home, "a"), 0)
		},
		"link out": func(home string) error {
			if err := os.Symlink(outside, filepath.Join(home, "a", "out")); err != nil {
				return err
			}
			return os.Chmod(filepath.Join(home, "a"), 0o500)
		},
	}
	if runtime.GOOS == "darwin" {
		// The immutable flag, set as a run would, on each kind of entry. A
		// 0000 one can't even be opened.
		for name, c := range map[string]struct {
			path string
			mode os.FileMode
		}{"home": {".", 0o700}, "folder": {"a/b", 0o700}, "file": {"a/b/f", 0o600}, "file 0000": {"a/b/f", 0}, "folder 0000": {"a/b", 0}, "pipe": {"a/p", 0o600}, "link": {"a/l", 0}} {
			cases["uchg "+name] = func(home string) error {
				path := filepath.Join(home, c.path)
				switch name {
				case "pipe":
					if err := syscall.Mkfifo(path, 0o600); err != nil {
						return err
					}
				case "link":
					if err := os.Symlink(filepath.Join(outside, "keep"), path); err != nil {
						return err
					}
					return exec.Command("chflags", "-h", "uchg", path).Run()
				}
				if err := os.Chmod(path, c.mode); err != nil {
					return err
				}
				return exec.Command("chflags", "uchg", path).Run()
			}
		}
		// An ACL can deny the deletion too.
		for name, path := range map[string]string{"home": ".", "folder": "a/b", "file": "a/b/f"} {
			cases["acl "+name] = func(home string) error {
				return exec.Command("chmod", "+a", "everyone deny delete,delete_child,list,search", filepath.Join(home, path)).Run()
			}
		}
	}
	for name, lock := range cases {
		t.Run(name, func(t *testing.T) {
			home, err := newRunHome("lyk-test-")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if runtime.GOOS == "darwin" {
					// Top down and one at a time: -R fails on a folder that an
					// ACL denies listing.
					for _, path := range []string{".", "a", "a/b", "a/b/f"} {
						exec.Command("chmod", "-N", filepath.Join(home, path)).Run()
					}
					exec.Command("chflags", "-R", "nouchg", home).Run()
				}
				exec.Command("chmod", "-R", "u+rwx", home).Run()
				os.RemoveAll(home)
			})
			writeFiles(t, home, "auth.json", "a/b/f")
			if err := lock(home); err != nil {
				t.Fatal(err)
			}
			removeRunHome(home)
			if _, err := os.Lstat(home); !os.IsNotExist(err) {
				t.Fatalf("home kept: %v", err)
			}
			if fi, err := os.Stat(outside); err != nil || fi.Mode().Perm() != 0o500 {
				t.Fatalf("outside changed: %v, %v", fi, err)
			}
			if b, err := os.ReadFile(filepath.Join(outside, "keep")); err != nil || string(b) != "fixture keep" {
				t.Fatalf("outside changed: %q, %v", b, err)
			}
		})
	}
}

// What is copied is what was checked: a pipe or a link in a file's place is
// an error, and neither is waited on or followed.
func TestCopyFromRootRefusesSwappedEntry(t *testing.T) {
	home := t.TempDir()
	writeFiles(t, home, "auth.json")
	if err := syscall.Mkfifo(filepath.Join(home, "pipe"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("auth.json", filepath.Join(home, "link")); err != nil {
		t.Fatal(err)
	}
	r, err := os.OpenRoot(home)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	for _, name := range []string{"pipe", "link"} {
		to := filepath.Join(t.TempDir(), "copy")
		done := make(chan error, 1)
		go func() { done <- copyFromRoot(r, name, to) }()
		select {
		case err := <-done:
			if err == nil || !strings.Contains(err.Error(), "not a regular file") {
				t.Errorf("%s: %v", name, err)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: the copy is stuck", name)
		}
		if _, err := os.Lstat(to); !os.IsNotExist(err) {
			t.Errorf("%s: copied: %v", name, err)
		}
	}
}

// A run can nest folders far past what a path may name. Removing them must
// not take so long that the run never ends.
func TestRemoveRunHomeDeep(t *testing.T) {
	home, err := newRunHome("lyk-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	level, err := os.OpenRoot(home)
	if err != nil {
		t.Fatal(err)
	}
	name := strings.Repeat("d", 200)
	for range 1000 {
		if err := level.Mkdir(name, 0o700); err != nil {
			t.Fatal(err)
		}
		next, err := level.OpenRoot(name)
		if err != nil {
			t.Fatal(err)
		}
		level.Close()
		level = next
	}
	level.Close()
	start := time.Now()
	removeRunHome(home)
	if took := time.Since(start); took > 20*time.Second {
		t.Errorf("removal took %v", took)
	}
	if _, err := os.Lstat(home); !os.IsNotExist(err) {
		t.Fatalf("home kept: %v", err)
	}
}

// within fails the test if f waits on something, as opening a pipe does.
func within(t *testing.T, what string, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); f() }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatalf("%s is stuck", what)
	}
}

// A run can put a pipe in the place of any folder of its cache, or of the
// cache itself. Neither the removal nor the next guest's Grok waits on it.
func TestRunCachePipe(t *testing.T) {
	t.Setenv("HOME", grokOwner(t, grokAuth("fake-key", time.Hour)))
	dir, err := filepath.EvalSymlinks(t.TempDir()) // as the run resolves it
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		at       string
		recovers bool
	}{{".", false}, {"xdg", false}, {"xdg/grok", false}, {acpRunCacheRel("grok", dir), true}} {
		t.Run(c.at, func(t *testing.T) {
			cache := filepath.Join(t.TempDir(), "guests", "g")
			pipe := filepath.Join(cache, c.at)
			plant := func() {
				t.Helper()
				if err := os.MkdirAll(filepath.Dir(pipe), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := syscall.Mkfifo(pipe, 0o600); err != nil && !os.IsExist(err) {
					t.Fatal(err)
				}
			}
			plant()
			within(t, "the removal", func() { removeRunCache(cache, "grok", dir) })
			plant()
			o, _ := acpOptions(t)
			o.Guest, o.ConfigHome, o.CacheDir, o.Dir = true, t.TempDir(), cache, dir
			var s *Session
			var err error
			within(t, "the launch", func() { s, err = acpFixtureProvider("grok", "ok").Execute(t.Context(), "p", o) })
			if (err == nil) != c.recovers {
				t.Errorf("launch: %v", err)
			}
			if err == nil {
				if _, res := collectWithin(t, s, 10*time.Second); res.Err != nil {
					t.Error(res.Err)
				}
			}
		})
	}
}

// A run can swap its home too: a pipe is not waited on, and a link doesn't
// bring another folder's sessions into the store.
func TestSaveSessionRefusesSwappedHome(t *testing.T) {
	theirs, store := t.TempDir(), t.TempDir()
	writeFiles(t, theirs, "sessions/private")
	for name, swap := range map[string]func(home string) error{
		"pipe": func(home string) error { return syscall.Mkfifo(home, 0o600) },
		"link": func(home string) error { return os.Symlink(theirs, home) },
	} {
		home := filepath.Join(t.TempDir(), "home")
		if err := swap(home); err != nil {
			t.Fatal(err)
		}
		within(t, name+": the save", func() {
			if err := saveGrokSession(home, store, "s"); err == nil {
				t.Errorf("%s: saved", name)
			}
		})
		if left := files(t, store); len(left) != 0 {
			t.Errorf("%s: the store holds %v", name, left)
		}
	}
}

// A pipe swapped in for a folder is refused, not waited on.
func TestRunHomeOpenDirRefusesPipe(t *testing.T) {
	dir := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(dir, "pipe"), 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	done := make(chan error, 1)
	go func() {
		sub, err := openDirRoot(r, "pipe")
		if err == nil {
			sub.Close()
		}
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("a pipe was opened as a folder")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the open is stuck")
	}
}
