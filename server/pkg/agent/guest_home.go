package agent

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// PrepareGuestHome makes dir, a guest run's home. It holds nothing of the
// owner's but, for Hermes, the model settings from ownerHome, the owner's
// ~/.hermes. modelURL is the run's address for model calls and modelKey its
// key there, which Hermes reads from its home.
func PrepareGuestHome(harness, ownerHome, dir, modelURL, modelKey string) error {
	if !TakesAPIKey(harness) {
		return errNotLendable
	}
	if harness == "hermes" {
		return stageHermesGuest(ownerHome, dir, modelURL, modelKey)
	}
	return makeGuestHome(dir)
}

func makeGuestHome(dir string) error {
	if err := os.MkdirAll(filepath.Dir(dir), 0700); err != nil {
		return err
	}
	return privateDir(dir)
}

// DropGuestSignIns removes the guests' homes under stateDir that Lykeion before
// 0.2.12 filled with copies of the owner's sign-ins, with the sessions made on
// them, and the homes of guest runs that never ended. No run is open.
func DropGuestSignIns(stateDir string) error {
	var errs []error
	for _, old := range []string{"*/claude", "*/codex", "*/runs"} {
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
