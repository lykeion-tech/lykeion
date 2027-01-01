package agent

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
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
// removal out of it.
func removeRunHome(home string) {
	r, err := os.OpenRoot(filepath.Dir(home))
	if err != nil {
		return
	}
	defer r.Close()
	r.RemoveAll(filepath.Base(home))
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
	in, err := r.Open(name)
	if err != nil {
		return err
	}
	defer in.Close()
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
