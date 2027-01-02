package agent

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// PrepareGuestHome puts in dir, a guest run's home, the model settings and API
// key the run works with, and nothing else of the owner's. ownerHome is the
// owner's ~/.hermes: Hermes is the one CLI a colleague's run may use.
func PrepareGuestHome(harness, ownerHome, dir string) error {
	if !GuestCapable(harness) {
		return errNotLendable
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0700); err != nil {
		return err
	}
	if err := privateDir(dir); err != nil {
		return err
	}
	root, err := hermesProfileRoot(filepath.Dir(ownerHome))
	if err != nil {
		return err
	}
	return stageHermesGuest(root, dir)
}

// DropGuestSignIns removes the copies of the owner's Claude Code, Codex and
// Devin sign-ins that Lykeion before 0.2.12 left in the guests' homes under
// stateDir, and the homes of guest runs that never ended. No run is open.
func DropGuestSignIns(stateDir string) error {
	var errs []error
	for _, old := range []string{"*/claude/.credentials.json", "*/codex/auth.json", "*/runs"} {
		paths, err := fs.Glob(os.DirFS(stateDir), "guests/"+old)
		errs = append(errs, err)
		for _, path := range paths {
			errs = append(errs, os.RemoveAll(filepath.Join(stateDir, path)))
		}
	}
	return errors.Join(errs...)
}

// readRegular reads a regular file, never one a link leads to.
func readRegular(path string) ([]byte, error) {
	st, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("CLI sign-in is not a regular file")
	}
	return os.ReadFile(path)
}

// writePrivate replaces path with data in a private (0600) file.
func writePrivate(path string, data []byte) error {
	r, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer r.Close()
	return writePrivateIn(r, filepath.Base(path), data)
}

// signInTmp starts the name of a sign-in being written.
const signInTmp = ".signin-"

// writePrivateIn is writePrivate for the file name in r. It follows no link
// at name and never leaves r.
func writePrivateIn(r *os.Root, name string, data []byte) error {
	tmp := signInTmp + rand.Text()
	f, err := r.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer r.Remove(tmp)
	if _, err = f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return r.Rename(tmp, name)
}
