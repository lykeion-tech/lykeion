package agent

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
)

// Some CLIs get a private home for each run, in /tmp, and keep only their
// sessions from it, in a store the run can't read.

// runTmp holds the runs' homes: the platform's /tmp, resolved. A variable so
// a test can watch a private folder.
var runTmp = func() string {
	if runtime.GOOS == "darwin" {
		return "/private/tmp"
	}
	return "/tmp"
}

// newRunHome makes a fresh home, 0700.
func newRunHome(prefix string) (string, error) { return os.MkdirTemp(runTmp(), prefix) }

// removeRunHome removes a run's home through its parent as a root: the run
// can write the home, so a link it planted there must not lead the daemon's
// removal out of it. The home may hold a sign-in, and the run may have tried
// to make it undeletable, so that is undone first.
func removeRunHome(home string) {
	r, err := os.OpenRoot(filepath.Dir(home))
	if err == nil {
		defer r.Close()
		unlockRunHome(r, filepath.Base(home))
		err = r.RemoveAll(filepath.Base(home))
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		slog.Warn("remove run home", "path", home, "err", err)
	}
}

// unlockRunHome clears the file flags and ACLs in the home and makes its
// folders 0700.
// What it can't change, the removal reports.
func unlockRunHome(parent *os.Root, name string) {
	dir, err := parent.Open(".")
	if err != nil {
		return
	}
	unlockEntry(dir, name)
	dir.Close()
	if fi, err := parent.Lstat(name); err != nil || !fi.IsDir() {
		return
	}
	_ = parent.Chmod(name, 0o700)
	// From here the root is the home itself, so nothing swapped in under us
	// leads outside it.
	home, err := openDirRoot(parent, name)
	if err != nil {
		return
	}
	defer home.Close()
	unlockDir(home, 1)
}

// unlockMaxDepth bounds unlockDir: each level holds a file open and a name as
// long as the whole path to it. RemoveAll needs no unlock for an ordinary
// deeper chain; something locked below this leaves the home, which is logged.
const unlockMaxDepth = 256

// openDirRoot opens the folder name in r as a root. The "/." makes anything
// else fail at once: opening a pipe swapped in for the folder would hang.
func openDirRoot(r *os.Root, name string) (*os.Root, error) { return r.OpenRoot(name + "/.") }

// unlockDir goes down one root per level, so that each step costs one name
// however deep the run nested its folders. depth is r's, the home being 1.
func unlockDir(r *os.Root, depth int) {
	dir, err := r.Open(".")
	if err != nil {
		return
	}
	entries, _ := dir.ReadDir(-1)
	for _, e := range entries {
		unlockEntry(dir, e.Name())
	}
	dir.Close()
	for _, e := range entries {
		if !e.IsDir() || depth == unlockMaxDepth {
			continue
		}
		_ = r.Chmod(e.Name(), 0o700)
		sub, err := openDirRoot(r, e.Name())
		if err != nil {
			continue
		}
		unlockDir(sub, depth+1)
		sub.Close()
	}
}

func sessionDir(store, id string) string {
	sum := sha256.Sum256([]byte(id))
	return filepath.Join(store, hex.EncodeToString(sum[:8]))
}

// saveSession keeps what take copies out of a run's home as session id. The
// home is read through a root, so nothing in it leads the copy out of it.
func saveSession(home, store, id string, take func(src *os.Root, to string) error) error {
	if store == "" || id == "" {
		return nil
	}
	src, err := os.OpenRoot(home)
	if err != nil {
		return err
	}
	defer src.Close()
	if err := os.MkdirAll(store, 0o700); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(store, ".save-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if err := take(src, tmp); err != nil {
		return err
	}
	dir := sessionDir(store, id)
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	return os.Rename(tmp, dir)
}

// restoreSession copies session id back into a fresh home. A session never
// saved leaves the home as it is, and the CLI then refuses to load it.
func restoreSession(store, id, home string, take func(src *os.Root, to string) error) error {
	if store == "" || id == "" {
		return nil
	}
	src, err := os.OpenRoot(sessionDir(store, id))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer src.Close()
	return take(src, home)
}

func copyFromRoot(r *os.Root, name, to string) error {
	// A process the run left behind can swap the entry at any time: a pipe
	// must not hold the open, and a link must not be followed.
	in, err := r.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer in.Close()
	opened, err := in.Stat()
	if err != nil {
		return err
	}
	named, err := r.Lstat(name)
	if err != nil {
		return err
	}
	if !opened.Mode().IsRegular() || !os.SameFile(opened, named) {
		return fmt.Errorf("%s is not a regular file", name)
	}
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
