package agent

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// openCodeGitignore is what OpenCode writes to its config folder's .gitignore.
const openCodeGitignore = "node_modules\npackage.json\npackage-lock.json\nbun.lock\n.gitignore"

// prepareOpenCodeState creates, as the person and before the sandbox starts,
// the files OpenCode needs at every start and a run may not create: the side
// files of its database, which SQLite deletes whenever its last user closes
// it, and the .gitignore of its config folders: its own and ~/.opencode,
// where its installer puts the CLI. The run is granted nothing more: it
// still writes the existing files in place only. An existing file, or a link
// in its place, is left as it is, and an absent database stays absent.
func prepareOpenCodeState(p Provider, home string) error {
	for _, rel := range p.State {
		db := filepath.Join(home, rel)
		if !strings.HasSuffix(rel, ".db") {
			continue
		}
		if fi, err := os.Lstat(db); errors.Is(err, fs.ErrNotExist) || err == nil && !fi.Mode().IsRegular() {
			continue
		} else if err != nil {
			return err
		}
		for _, side := range []string{"-wal", "-shm"} {
			if err := createAbsent(db+side, ""); err != nil {
				return err
			}
		}
	}
	config := filepath.Join(home, p.ConfigDir)
	if err := os.MkdirAll(config, 0o700); err != nil {
		return err
	}
	if err := createAbsent(filepath.Join(config, ".gitignore"), openCodeGitignore); err != nil {
		return err
	}
	installed := filepath.Join(home, ".opencode")
	if fi, err := os.Lstat(installed); err != nil || !fi.IsDir() {
		return nil // absent, or a link, which is left as it is
	}
	return createAbsent(filepath.Join(installed, ".gitignore"), openCodeGitignore)
}

// createAbsent writes a private file where nothing stands, never through a link.
func createAbsent(path, content string) error {
	if err := privateFile(path, []byte(content)); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	return nil
}
