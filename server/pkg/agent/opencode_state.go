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

// emptyDatabase is a one-page SQLite database with nothing in it, already in
// WAL mode: SQLite sets up a zero-byte file through a rollback journal, which
// a run may not create. https://sqlite.org/fileformat.html
var emptyDatabase = func() string {
	page := make([]byte, 4096)
	copy(page, "SQLite format 3\x00"+
		"\x10\x00"+ // page size, 4096
		"\x02\x02"+ // write and read version: WAL
		"\x00\x40\x20\x20") // no reserved bytes, the fixed payload fractions
	copy(page[100:], "\x0d\x00\x00\x00\x00\x10\x00") // the schema table: a leaf, no cells
	return string(page)
}()

// prepareOpenCodeState creates, as the person and before the sandbox starts,
// the files OpenCode needs at every start and a run may not create: its
// database, which a freshly installed copy doesn't have yet and sets up from
// an empty one, that database's side files, which SQLite deletes whenever
// its last user closes it, and the .gitignore of its config folders: its own
// and ~/.opencode, where its installer puts the CLI. The run is granted
// nothing more: it still writes the existing files in place only. An existing
// file, or a link in its place, is left as it is. An absent database stays
// absent beside a "storage" folder, whose sessions older releases imported
// only while there was none, and beside a leftover journal, which SQLite
// would replay into a new one.
func prepareOpenCodeState(p Provider, home string) error {
	for _, rel := range p.State {
		db := filepath.Join(home, rel)
		if !strings.HasSuffix(rel, ".db") {
			continue
		}
		fi, err := os.Lstat(db)
		if errors.Is(err, fs.ErrNotExist) {
			data := filepath.Dir(db)
			if _, err := os.Lstat(filepath.Join(data, "storage")); err == nil {
				continue
			} else if !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			if wal, err := os.Lstat(db + "-wal"); err == nil && (!wal.Mode().IsRegular() || wal.Size() > 0) {
				continue
			} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			if err := os.MkdirAll(data, 0o700); err != nil {
				return err
			}
			if err := createAbsent(db, emptyDatabase); err != nil {
				return err
			}
		} else if err != nil {
			return err
		} else if !fi.Mode().IsRegular() {
			continue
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
