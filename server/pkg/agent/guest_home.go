package agent

import (
	"errors"
	"fmt"
	"io/fs"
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
	if p, ok := ProviderByKey(harness); ok && p.Protocol == ProtocolACP {
		return stageSignIn(p, ownerHome, dir, true)
	}
	if name == "" {
		return nil
	}
	return copySignIn(filepath.Join(ownerHome, name), filepath.Join(dir, name))
}

// stageSignIn copies p's sign-in files from the owner's config folder into
// p's ConfigDir under home. Unless required, a sign-in the owner doesn't have
// is left out, and any earlier copy of it removed: the CLI reports the
// sign-out itself.
func stageSignIn(p Provider, owner, home string, required bool) error {
	for _, name := range p.SignIn {
		dst := filepath.Join(home, p.ConfigDir, name)
		if err := PrepareCLIStateDir(home, filepath.Dir(dst)); err != nil {
			return err
		}
		err := copySignIn(filepath.Join(owner, name), dst)
		if !required && errors.Is(err, fs.ErrNotExist) {
			err = os.Remove(dst)
			if errors.Is(err, fs.ErrNotExist) {
				err = nil
			}
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// copySignIn replaces dst with a private copy of source, a regular file: a
// link could lead anywhere.
func copySignIn(source, dst string) error {
	st, err := os.Lstat(source)
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() {
		return fmt.Errorf("CLI sign-in is not a regular file")
	}
	data, err := os.ReadFile(source)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(dst), ".signin-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), dst)
}
