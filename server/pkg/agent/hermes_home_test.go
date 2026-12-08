package agent

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// Only setup reaches a run's home: the person's gateway lock, socket and
// session store never do, or the run's gateway would attach to theirs.
func TestPrepareHermesHomeLinksOnlySetup(t *testing.T) {
	root, home := t.TempDir(), filepath.Join(t.TempDir(), "home")
	writeFiles(t, root, "config.yaml", ".env", "skills/s/SKILL.md", "gateway.lock", "gateway.sock", "state.db", "active_profile", "cron/jobs.json")
	if err := prepareHermesHome(root, home); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(home)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
		if target, err := os.Readlink(filepath.Join(home, e.Name())); err != nil || target != filepath.Join(root, e.Name()) {
			t.Errorf("%s links to %q, %v", e.Name(), target, err)
		}
	}
	if want := []string{".env", "config.yaml", "skills"}; !slices.Equal(names, want) {
		t.Fatalf("home holds %v, want %v", names, want)
	}
	if fi, err := os.Stat(home); err != nil || fi.Mode().Perm() != 0700 {
		t.Fatalf("home mode %v, %v", fi, err)
	}
	// A rerun in the same cache starts fresh, whatever the last run left.
	writeFiles(t, home, "gateway.lock")
	if err := prepareHermesHome(root, home); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(home, "gateway.lock")); !os.IsNotExist(err) {
		t.Fatalf("stale gateway.lock kept: %v", err)
	}
}

func TestPrepareHermesHomeRefusesLinkOutOfRoot(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	writeFiles(t, outside, "skills/s/SKILL.md")
	writeFiles(t, root, "config.yaml")
	// A link that stays inside the root is fine.
	if err := os.Symlink(filepath.Join(root, "config.yaml"), filepath.Join(root, "SOUL.md")); err != nil {
		t.Fatal(err)
	}
	if err := prepareHermesHome(root, filepath.Join(t.TempDir(), "home")); err != nil {
		t.Fatalf("inside link refused: %v", err)
	}
	if err := os.Symlink(filepath.Join(outside, "skills"), filepath.Join(root, "skills")); err != nil {
		t.Fatal(err)
	}
	if err := prepareHermesHome(root, filepath.Join(t.TempDir(), "home")); err == nil {
		t.Fatal("link out of the Hermes home accepted")
	}
}

func TestHermesProfileRootActiveProfile(t *testing.T) {
	owner := t.TempDir()
	root := filepath.Join(owner, ".hermes")
	if got, err := hermesProfileRoot(owner); err != nil || got != root {
		t.Fatalf("no record: %q, %v", got, err)
	}
	writeFiles(t, root, "config.yaml", "profiles/work/config.yaml")
	for record, want := range map[string]string{
		"work\n":         filepath.Join(root, "profiles", "work"),
		"\ufeff Work \n": filepath.Join(root, "profiles", "work"),
		"Default\n":      root,
		"":               root,
	} {
		if err := os.WriteFile(filepath.Join(root, "active_profile"), []byte(record), 0600); err != nil {
			t.Fatal(err)
		}
		if got, err := hermesProfileRoot(owner); err != nil || got != want {
			t.Errorf("record %q: %q, %v; want %q", record, got, err, want)
		}
	}
	// A recorded profile that is gone, or a name that would leave profiles/,
	// refuses the run rather than loading the top level.
	for _, record := range []string{"gone", "../work", "a/b"} {
		if err := os.WriteFile(filepath.Join(root, "active_profile"), []byte(record), 0600); err != nil {
			t.Fatal(err)
		}
		if got, err := hermesProfileRoot(owner); err == nil {
			t.Errorf("record %q: %q accepted", record, got)
		}
	}
}

func TestACPEnvHermes(t *testing.T) {
	owner, cache := t.TempDir(), t.TempDir()
	writeFiles(t, owner, ".hermes/config.yaml")
	p, _ := ProviderByKey("hermes")
	env, err := acpEnv(p, owner, cache)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"HERMES_HOME=" + filepath.Join(cache, "home"), "HERMES_RUNTIME_DIR=" + filepath.Join(owner, ".hermes", "tools")} {
		if !slices.Contains(env, want) {
			t.Errorf("missing %s in %v", want, env)
		}
	}
	if target, err := os.Readlink(filepath.Join(cache, "home", "config.yaml")); err != nil || target != filepath.Join(owner, ".hermes", "config.yaml") {
		t.Fatalf("config.yaml links to %q, %v", target, err)
	}
	if _, err := acpEnv(p, owner, ""); err == nil || err.Error() != "Hermes needs a run cache folder" {
		t.Fatalf("no cache: %v", err)
	}
}
