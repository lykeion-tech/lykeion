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
	dropSignIn(home)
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

// dropSignIn deletes the lent auth.json from a run's home by name, and any
// copy of it left half written, so that a home that can't be removed never
// keeps the sign-in.
func dropSignIn(home string) {
	parent, err := os.OpenRoot(filepath.Dir(home))
	if err == nil {
		defer parent.Close()
		var r *os.Root
		if r, err = openUnlocked(parent, filepath.Base(home)); err == nil {
			defer r.Close()
			names, _ := fs.Glob(r.FS(), signInTmp+"*")
			for _, name := range append(names, "auth.json") {
				unlockRunHome(r, name) // it may be a folder now
				err = errors.Join(err, r.RemoveAll(name))
			}
		}
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		slog.Warn("remove lent sign-in", "path", home, "err", err)
	}
}

// unlockRunHome clears the file flags and ACLs in the home, or in one entry of
// it, and makes the folders 0700.
// What it can't change, the removal reports.
func unlockRunHome(parent *os.Root, name string) {
	home, err := openUnlocked(parent, name)
	if err != nil {
		return
	}
	defer home.Close()
	unlockDir(home, 1)
}

// openUnlocked unlocks name itself and opens it, if it is a folder. The root
// is the folder itself, so nothing swapped in under us leads outside it.
func openUnlocked(parent *os.Root, name string) (*os.Root, error) {
	dir, err := parent.Open(".")
	if err != nil {
		return nil, err
	}
	unlockEntry(dir, name)
	dir.Close()
	fi, err := parent.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !fi.IsDir() {
		return nil, fmt.Errorf("%s is not a folder", name)
	}
	_ = parent.Chmod(name, 0o700)
	return openDirRoot(parent, name)
}

// unlockMaxDepth bounds unlockDir: each level holds a file open and a name as
// long as the whole path to it. RemoveAll needs no unlock for an ordinary
// deeper chain; something locked below this leaves the home, which is logged.
const unlockMaxDepth = 256

// openDirRoot opens the folder name in r as a root, never one a link leads to.
// The "/." makes anything else fail at once: opening a pipe swapped in for the
// folder would hang.
func openDirRoot(r *os.Root, name string) (*os.Root, error) {
	named, err := r.Lstat(name)
	if err != nil {
		return nil, err
	}
	sub, err := r.OpenRoot(name + "/.")
	if err != nil {
		return nil, err
	}
	opened, err := sub.Stat(".")
	if err == nil && !os.SameFile(named, opened) {
		err = fmt.Errorf("%s is not a folder", name)
	}
	if err != nil {
		sub.Close()
		return nil, err
	}
	return sub, nil
}

// openRealDir is openDirRoot for a path: a run can swap a folder it may write
// for a pipe or a link, and one that may write the parent can swap that too.
func openRealDir(path string) (*os.Root, error) {
	parent, err := os.OpenRoot(filepath.Dir(path) + "/.")
	if err != nil {
		return nil, err
	}
	defer parent.Close()
	return openDirRoot(parent, filepath.Base(path))
}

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
// home is read through a root, so nothing in it, nor a link in its own place,
// leads the copy out of it.
func saveSession(home, store, id string, take func(src *os.Root, to string) error) error {
	if store == "" || id == "" {
		return nil
	}
	src, err := openRealDir(home)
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
	return copyFromRootLimited(r, name, to, nil)
}

// copyFromRootLimited copies one file, within budget when one is given.
func copyFromRootLimited(r *os.Root, name, to string, budget *grokSessionBudget) error {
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
	if budget != nil && opened.Size() > budget.limit-budget.used {
		return budget.tooLarge()
	}
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	var reader io.Reader = in
	if budget != nil {
		// A process the run left behind can grow the file while it is copied.
		reader = io.LimitReader(in, budget.limit-budget.used+1)
	}
	n, err := io.Copy(out, reader)
	if err == nil && budget != nil {
		budget.used += n
		if budget.used > budget.limit {
			err = budget.tooLarge()
		}
	}
	if err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
