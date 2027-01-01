package agent

import (
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
)

// PrepareGuestHome refreshes only the account sign-in in a run's config home.
// For an ACP provider dir is the guest's home: the registry's sign-in files
// go into its ConfigDir there, and nothing else of the owner's.
func PrepareGuestHome(harness, ownerHome, dir string) error {
	var name string
	switch harness {
	case "codex":
		name = "auth.json"
	case "claude":
		if runtime.GOOS == "linux" {
			name = ".credentials.json"
		}
	default:
		p, ok := ProviderByKey(harness)
		if !ok || p.Protocol != ProtocolACP {
			return fmt.Errorf("unsupported CLI %q", harness)
		}
		if len(p.SignIn) == 0 {
			return errors.New("CLI sign-in cannot be lent on a shared machine")
		}
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0700); err != nil {
		return err
	}
	if err := privateDir(dir); err != nil {
		return err
	}
	if harness == "hermes" {
		// Only the active profile's model and its provider's key are lent
		// (hermes_guest.go); ownerHome is the owner's ~/.hermes.
		root, err := hermesProfileRoot(filepath.Dir(ownerHome))
		if err != nil {
			return err
		}
		return stageHermesGuest(root, dir)
	}
	if harness == "grok" {
		// launch lends it in the run's private home (grok_signin.go).
		return nil
	}
	if p, ok := ProviderByKey(harness); ok && p.Protocol == ProtocolACP {
		return stageSignIn(p, ownerHome, dir)
	}
	if name == "" {
		return nil
	}
	return copySignIn(filepath.Join(ownerHome, name), filepath.Join(dir, name))
}

// stageSignIn copies p's sign-in files from the owner's config folder into
// p's ConfigDir under home.
func stageSignIn(p Provider, owner, home string) error {
	for _, name := range p.SignIn {
		dst := filepath.Join(home, p.ConfigDir, name)
		if err := PrepareCLIStateDir(home, filepath.Dir(dst)); err != nil {
			return err
		}
		if err := copySignIn(filepath.Join(owner, name), dst); err != nil {
			return err
		}
	}
	return nil
}

// copySignIn replaces dst with a private copy of source, a regular file: a
// link could lead anywhere.
func copySignIn(source, dst string) error {
	data, err := readRegular(source)
	if err != nil {
		return err
	}
	return writePrivate(dst, data)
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
