package agent

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// A Hermes run gets its own HERMES_HOME (/tmp/lyk-hermes-*) that links to
// the setup of the person's active Hermes profile and nothing else. It is
// short so the gateway's socket binds in it directly: a home past Hermes's
// 100-byte socket path limit (gateway/control_socket.py _MAX_UNIX_PATH), as
// any under the daemon's own folders is on macOS, would move the socket to a
// temp folder each sandboxed command has its own of. The
// run's own gateway then starts there with a fresh lock, socket and session
// store: a linked gateway.lock would make Hermes attach to the person's
// real gateway (hermes_cli/gateway_runtime.py), and a linked cron/ would
// fire their scheduled jobs. Upstream NousResearch/hermes-agent:
//   - hermes_cli/main.py _apply_profile_override: plain `hermes` loads
//     ~/.hermes/profiles/<name> when ~/.hermes/active_profile names one;
//     empty or "default" is ~/.hermes itself.
//   - hermes_cli/profiles.py normalize_profile_name, get_profile_dir and
//     hermes_constants.py PROFILE_ID_RE: how that name becomes a folder.
//   - hermes_constants.py get_default_hermes_root: a HERMES_HOME outside
//     ~/.hermes is its own root, so the run reads <home>/active_profile,
//     which is never linked, and stays on the home it was given.
//   - hermes_cli/profiles.py _CLONE_MATERIALIZE, _CLONE_SUBDIR_FILES and
//     the skills/plugins clone: what `hermes profile create --clone`
//     carries over as a profile's setup, the names below.

// hermesLinked are the setup entries a run's Hermes home links to. Never
// gateway.*, state.db*, cron, sessions or active_profile.
var hermesLinked = []string{"config.yaml", ".env", "auth.json", "SOUL.md", "skills", "memories", "plugins"}

var hermesProfileID = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// hermesProfileRoot is the home plain `hermes` would use for owner: the
// active profile's folder, or <owner>/.hermes when none is recorded. A
// recorded profile that is gone or malformed is an error, as it is for
// Hermes, rather than a silent fall back to the top level.
func hermesProfileRoot(owner string) (string, error) {
	root := filepath.Join(owner, ".hermes")
	b, err := os.ReadFile(filepath.Join(root, "active_profile"))
	if errors.Is(err, fs.ErrNotExist) {
		return root, nil
	}
	if err != nil {
		return "", err
	}
	name := strings.ToLower(strings.TrimSpace(string(bytes.TrimPrefix(b, []byte("\ufeff")))))
	if name == "" || name == "default" {
		return root, nil
	}
	if !hermesProfileID.MatchString(name) {
		return "", fmt.Errorf("Hermes's active profile %q is not a valid profile name", name)
	}
	dir := filepath.Join(root, "profiles", name)
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		return "", fmt.Errorf("Hermes's active profile %q no longer exists", name)
	}
	return dir, nil
}

// prepareHermesHome makes a fresh home, 0700, and links each hermesLinked
// entry root has into it. An entry of root that leads to root itself or out
// of it is refused: the run would load whatever it points at.
func prepareHermesHome(root string) (home string, err error) {
	realRoot, err := filepath.EvalSymlinks(root)
	if errors.Is(err, fs.ErrNotExist) {
		realRoot = ""
	} else if err != nil {
		return "", err
	}
	dir, err := newRunHome("lyk-hermes-")
	if err != nil {
		return "", err
	}
	defer func() {
		if err != nil {
			removeRunHome(dir)
		}
	}()
	for _, name := range hermesLinked {
		src := filepath.Join(root, name)
		fi, err := os.Lstat(src)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		if fi.Mode()&fs.ModeSymlink != 0 {
			real, err := filepath.EvalSymlinks(src)
			if err != nil {
				return "", fmt.Errorf("Hermes %s: %w", name, err)
			}
			if rel, err := filepath.Rel(realRoot, real); err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				return "", fmt.Errorf("Hermes %s links outside %s", name, root)
			}
		}
		if err := os.Symlink(src, filepath.Join(dir, name)); err != nil {
			return "", err
		}
	}
	return dir, nil
}

// hermesSessionFiles are a run home's session store: Hermes keeps every
// session in state.db (hermes_state.py), with SQLite's write-ahead log
// beside it.
var hermesSessionFiles = []string{"state.db", "state.db-wal"}

// copyHermesSession copies the session store files there are. Only regular
// files are taken, so a link the run planted can't carry another file along.
func copyHermesSession(src *os.Root, to string) error {
	for _, name := range hermesSessionFiles {
		fi, err := src.Lstat(name)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if !fi.Mode().IsRegular() {
			return fmt.Errorf("Hermes's %s is not a regular file", name)
		}
		if err := copyFromRoot(src, name, filepath.Join(to, name)); err != nil {
			return err
		}
	}
	return nil
}

// saveHermesSession keeps the session store of a run's home, after its
// gateway stopped, so a later run can resume session id from it. Only this
// run's own sessions are in it: the home never links the person's.
func saveHermesSession(home, store, id string) error {
	return saveSession(home, store, id, copyHermesSession)
}

// restoreHermesSession puts session id's saved store into a fresh home
// before its gateway starts.
func restoreHermesSession(store, id, home string) error {
	return restoreSession(store, id, home, copyHermesSession)
}
