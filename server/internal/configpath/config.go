// Package configpath resolves Lykeion's personal token-bearing configuration.
package configpath

import (
	"errors"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"lykeion/server/internal/accountlookup"
)

// CredentialPaths lists the conventional personal credential locations that
// agent sandboxes must not expose through ambient home reads.
func CredentialPaths(home string) []string {
	names := []string{".ssh", ".aws", ".gnupg", ".config/gh", ".netrc", ".docker/config.json", ".kube", ".npmrc", ".pypirc", ".git-credentials"}
	paths := make([]string, 0, len(names))
	for _, name := range names {
		paths = append(paths, filepath.Join(home, name))
	}
	return paths
}

func Default() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "lyk", "config.json"), nil
}

func Actual() (string, error) {
	if path := os.Getenv("LYK_CONFIG"); path != "" {
		return path, nil
	}
	return Default()
}

// Keys is where the API keys for colleagues' runs are kept. LYK_CONFIG doesn't
// move it: every daemon of this account uses the same keys.
func Keys() (string, error) {
	def, err := Default()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(def), "keys.json"), nil
}

// inConfig lists what a run must never see in a lyk configuration folder.
func inConfig(dir string) []string {
	return []string{filepath.Join(dir, "config.json"), filepath.Join(dir, "profiles"), filepath.Join(dir, "keys.json")}
}

// Private includes absent names: a login can create a config during a run.
// XDG is also protected on macOS for configurations shared with Linux tooling.
func Private() ([]string, error) {
	return private(accountlookup.LookupId)
}

func private(lookup func(string) (*user.User, error)) ([]string, error) {
	def, err := Default()
	if err != nil {
		return nil, err
	}
	paths := inConfig(filepath.Dir(def))
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	if runtime.GOOS == "linux" || runtime.GOOS == "darwin" {
		paths = append(paths, inConfig(filepath.Join(home, ".config", "lyk"))...)
		uid := strconv.Itoa(os.Geteuid())
		account, err := lookup(uid)
		if err != nil || account == nil || account.Uid != uid || !filepath.IsAbs(account.HomeDir) || account.HomeDir == "/" || filepath.Clean(account.HomeDir) != account.HomeDir || strings.ContainsFunc(account.HomeDir, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
			return nil, errors.New("cannot safely identify the current account's home; ensure the operating system can resolve your user account")
		}
		actualHome, err := filepath.EvalSymlinks(account.HomeDir)
		if err != nil || !filepath.IsAbs(actualHome) || actualHome == "/" {
			return nil, errors.New("cannot safely resolve the operating system account home")
		}
		if info, err := os.Stat(actualHome); err != nil || !info.IsDir() {
			return nil, errors.New("cannot safely resolve the operating system account home")
		}
		if runtime.GOOS == "linux" {
			selectedHome, err := filepath.EvalSymlinks(home)
			if err != nil || !filepath.IsAbs(selectedHome) {
				return nil, errors.New("cannot safely resolve the selected HOME")
			}
			if info, err := os.Stat(selectedHome); err != nil || !info.IsDir() {
				return nil, errors.New("cannot safely resolve the selected HOME")
			}
			paths = append(paths, CredentialPaths(actualHome)...)
		}
		for _, accountRoot := range []string{account.HomeDir, actualHome} {
			paths = append(paths, inConfig(filepath.Join(accountRoot, ".config", "lyk"))...)
			if runtime.GOOS == "darwin" {
				paths = append(paths, inConfig(filepath.Join(accountRoot, "Library", "Application Support", "lyk"))...)
			}
		}
	}
	if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
		paths = append(paths, inConfig(filepath.Join(xdg, "lyk"))...)
	}
	if actual := os.Getenv("LYK_CONFIG"); actual != "" {
		paths = append(paths, actual)
		for parent := filepath.Dir(actual); parent != "." && parent != string(filepath.Separator); parent = filepath.Dir(parent) {
			if filepath.Base(parent) == "profiles" {
				paths = append(paths, parent)
				break
			}
		}
	}
	var absolute []string
	for _, path := range paths {
		resolved, err := filepath.Abs(path)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(absolute, resolved) {
			absolute = append(absolute, resolved)
		}
	}
	return absolute, nil
}
