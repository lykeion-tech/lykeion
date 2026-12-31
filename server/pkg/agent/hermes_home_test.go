//go:build unix

package agent

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Only setup reaches a run's home: the person's gateway lock, socket and
// session store never do, or the run's gateway would attach to theirs.
func TestPrepareHermesHomeLinksOnlySetup(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, "config.yaml", ".env", "skills/s/SKILL.md", "gateway.lock", "gateway.sock", "state.db", "active_profile", "cron/jobs.json")
	home := hermesHome(t, root)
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
	// Short enough for the gateway's socket to bind in it directly.
	if n := len(filepath.Join(home, "gateway.sock")); filepath.Dir(home) != hermesTmp() || n > 100 {
		t.Fatalf("home %s, socket path %d bytes", home, n)
	}
}

// hermesHome is a prepared home, removed when the test ends.
func hermesHome(t *testing.T, root string) string {
	t.Helper()
	home, err := prepareHermesHome(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { removeHermesHome(home) })
	return home
}

func TestPrepareHermesHomeRefusesLinkOutOfRoot(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	writeFiles(t, outside, "skills/s/SKILL.md")
	writeFiles(t, root, "config.yaml")
	// A link that stays inside the root is fine.
	if err := os.Symlink(filepath.Join(root, "config.yaml"), filepath.Join(root, "SOUL.md")); err != nil {
		t.Fatal(err)
	}
	hermesHome(t, root)
	tmp := t.TempDir()
	defer func(f func() string) { hermesTmp = f }(hermesTmp)
	hermesTmp = func() string { return tmp }
	if err := os.Symlink(filepath.Join(outside, "skills"), filepath.Join(root, "skills")); err != nil {
		t.Fatal(err)
	}
	if _, err := prepareHermesHome(root); err == nil {
		t.Fatal("link out of the Hermes home accepted")
	}
	// Nor one leading to the home itself.
	if err := os.Remove(filepath.Join(root, "skills")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(".", filepath.Join(root, "skills")); err != nil {
		t.Fatal(err)
	}
	if _, err := prepareHermesHome(root); err == nil {
		t.Fatal("link to the Hermes home itself accepted")
	}
	if left, _ := os.ReadDir(tmp); len(left) > 0 {
		t.Fatalf("a refused home was left behind: %v", left)
	}
}

// The run can write its home; the daemon removes it outside the sandbox,
// so a link the run planted there must not lead the removal out of it.
func TestRemoveHermesHomeStaysInside(t *testing.T) {
	outside := t.TempDir()
	writeFiles(t, outside, "keep")
	home, err := prepareHermesHome(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(home, "planted")); err != nil {
		t.Fatal(err)
	}
	removeHermesHome(home)
	if _, err := os.Lstat(home); !os.IsNotExist(err) {
		t.Fatalf("home kept: %v", err)
	}
	if _, err := os.Stat(filepath.Join(outside, "keep")); err != nil {
		t.Fatalf("outside the home touched: %v", err)
	}
}

// Every run can write the cache folder; the daemon removes a run's cache
// outside the sandbox, so a link a run planted there must not lead the
// removal out of it.
func TestRemoveRunCacheStaysInCache(t *testing.T) {
	rel := acpRunCacheRel("hermes", "/runs/a")
	for _, planted := range []string{"xdg", "xdg/hermes"} {
		t.Run(planted, func(t *testing.T) {
			cache, outside := t.TempDir(), t.TempDir()
			there := filepath.Join(outside, strings.TrimPrefix(rel, planted+"/"))
			writeFiles(t, there, "keep")
			if err := os.MkdirAll(filepath.Dir(filepath.Join(cache, planted)), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(outside, filepath.Join(cache, planted)); err != nil {
				t.Fatal(err)
			}
			removeRunCache(cache, "hermes", "/runs/a")
			if _, err := os.Stat(filepath.Join(there, "keep")); err != nil {
				t.Fatalf("outside the cache touched: %v", err)
			}
		})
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
	owner := t.TempDir()
	p, _ := ProviderByKey("hermes")
	env, err := acpEnv(p, owner, ExecOptions{CacheDir: t.TempDir(), Dir: "/runs/a"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := "HERMES_RUNTIME_DIR=" + filepath.Join(owner, ".hermes", "tools"); !slices.Contains(env, want) {
		t.Errorf("missing %s in %v", want, env)
	}
}

// With an active profile, Hermes signs in and keeps its state there: the
// profile's sign-in stays refreshable and its state hidden, and other CLIs'
// runs read neither its sign-in nor the top level's.
func TestSandboxPathsHermesActiveProfile(t *testing.T) {
	withProvider(t, testKimi())
	for _, goos := range []string{"darwin", "linux"} {
		t.Run(goos, func(t *testing.T) {
			home := t.TempDir()
			writeFiles(t, home, ".hermes/.env", ".hermes/state.db", ".hermes/active_profile",
				".hermes/profiles/work/.env", ".hermes/profiles/work/auth.json", ".hermes/profiles/work/state.db", ".hermes/profiles/work/sessions/s1")
			if err := os.WriteFile(filepath.Join(home, ".hermes/active_profile"), []byte("work\n"), 0600); err != nil {
				t.Fatal(err)
			}
			work := filepath.Join(home, ".hermes/profiles/work")
			p, err := SandboxPaths("hermes", home, t.TempDir(), "", goos)
			if err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{".env", "auth.json"} {
				if !writable(p, filepath.Join(work, name)) {
					t.Errorf("profile %s refresh can't persist: %+v", name, p)
				}
			}
			for _, want := range []string{filepath.Join(work, "state.db"), filepath.Join(work, "sessions"), filepath.Join(home, ".hermes/state.db")} {
				if !slices.Contains(p.Hidden, want) {
					t.Errorf("%s not hidden: %v", want, p.Hidden)
				}
			}
			k, err := SandboxPaths("kimi", home, t.TempDir(), "", goos)
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{filepath.Join(work, ".env"), filepath.Join(work, "auth.json"), filepath.Join(home, ".hermes/.env")} {
				if !slices.Contains(k.OtherSignIn, want) {
					t.Errorf("%s readable to kimi: %v", want, k.OtherSignIn)
				}
			}
		})
	}
}

type hermesGatewayRecord struct {
	Argv []string `json:"argv"`
	PID  int      `json:"pid"`
	Home string   `json:"home"`

	InstallState string `json:"install_state"`
}

func TestHermesInstall(t *testing.T) {
	owner := t.TempDir()
	checkout, gen := fakeHermesInstall(t, owner, "/usr/bin/true")
	if c, g, err := HermesInstall(owner); err != nil || c != checkout || g != gen {
		t.Fatalf("got %q %q %v, want %q %q", c, g, err, checkout, gen)
	}
	state := filepath.Dir(filepath.Dir(filepath.Dir(gen)))
	facts := filepath.Join(state, "facts.json")
	incomplete := func(name string) {
		t.Helper()
		_, _, err := HermesInstall(owner)
		if err == nil || err.Error() != "Hermes isn't installed completely; run hermes once" || !errors.Is(err, exec.ErrNotFound) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	write := func(v string) {
		if err := os.WriteFile(facts, []byte(v), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	other := filepath.Join(t.TempDir(), "env")
	if err := os.MkdirAll(filepath.Join(other, "bin"), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, v := range map[string]string{
		"malformed":        "{",
		"no environment":   `{"packages": {}}`,
		"relative":         `{"packages": {"venv": {"environment": "environments/g1"}}}`,
		"outside install":  `{"packages": {"venv": {"environment": "` + other + `"}}}`,
		"missing":          `{"packages": {"venv": {"environment": "` + filepath.Join(state, "environments", "gone") + `"}}}`,
		"not a generation": `{"packages": {"venv": {"environment": "` + filepath.Join(state, "environments") + `"}}}`,
	} {
		write(v)
		incomplete(name)
	}
	if err := os.Remove(facts); err != nil {
		t.Fatal(err)
	}
	incomplete("no facts.json")
	// facts.json of another checkout's key: this one has no record.
	if err := os.Rename(state, filepath.Join(filepath.Dir(state), "0123456789abcdef")); err != nil {
		t.Fatal(err)
	}
	incomplete("key mismatch")
	if _, _, err := HermesInstall(t.TempDir()); !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("no checkout: %v", err)
	}
}

// hermesRun runs the fake Hermes with its gateway in mode, for an owner
// whose real gateway is up: the run must still start its own.
func hermesRun(t *testing.T, mode string, edit func(*ExecOptions)) (ExecOptions, string, Result) {
	t.Helper()
	owner := t.TempDir()
	writeFiles(t, owner, ".hermes/config.yaml", ".hermes/gateway.sock")
	fakeHermesInstall(t, owner, os.Args[0])
	t.Setenv("HOME", owner)
	o, out := acpOptions(t)
	o.CacheDir = t.TempDir()
	o.Env = append(o.Env, "ACP_FIXTURE_GATEWAY="+mode)
	if edit != nil {
		edit(&o)
	}
	s, err := acpFixtureProvider("hermes", "hermes-gateway").Execute(t.Context(), "do the thing", o)
	if err != nil {
		return o, out, Result{Err: err}
	}
	_, res := collectWithin(t, s, 10*time.Second)
	return o, out, res
}

func hermesGateway(t *testing.T, out string) hermesGatewayRecord {
	t.Helper()
	b, err := os.ReadFile(out + ".gateway")
	if err != nil {
		t.Fatalf("no gateway started: %v", err)
	}
	var g hermesGatewayRecord
	if err := json.Unmarshal(b, &g); err != nil {
		t.Fatal(err)
	}
	return g
}

// hermesRunEnded checks the gateway and the run's home are gone.
func hermesRunEnded(t *testing.T, g hermesGatewayRecord) {
	t.Helper()
	gone := false
	for deadline := time.Now().Add(5 * time.Second); !gone && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		gone = syscall.Kill(g.PID, 0) == syscall.ESRCH
	}
	if !gone {
		t.Error("the gateway outlived the run")
	}
	if _, err := os.Lstat(g.Home); !os.IsNotExist(err) {
		t.Errorf("the run's Hermes home %s outlived the run: %v", g.Home, err)
	}
}

func TestHermesLaunchStartsOwnGateway(t *testing.T) {
	_, out, res := hermesRun(t, "sock", nil)
	if res.Err != nil {
		t.Fatal(res.Err)
	}
	g := hermesGateway(t, out)
	owner, _ := os.UserHomeDir()
	checkout, gen, err := HermesInstall(owner)
	if err != nil {
		t.Fatal(err)
	}
	python, entry := hermesEntry(checkout, gen)
	if want := append(append([]string{python}, entry...), "gateway", "run", "--quiet", "--idle-exit", "--sessions-only"); !slices.Equal(g.Argv, want) {
		t.Fatalf("gateway argv %q, want %q", g.Argv, want)
	}
	if !strings.Contains(entry[2], "sys.path.insert(0, \""+checkout+"\")") || !strings.Contains(entry[2], "runpy.run_module('hermes_cli.main'") {
		t.Fatalf("entry %q", entry[2])
	}
	rs := acpRecords(t, out)
	if len(rs) == 0 || !slices.Equal(rs[0].Argv, append(append([]string{python}, entry...), "--acp-fixture", "hermes-gateway")) {
		t.Fatalf("acp argv %+v", rs[:min(len(rs), 1)])
	}
	if want := filepath.Join(g.Home, "install-state"); g.InstallState != want || rs[0].HermesInstallDir != want {
		t.Fatalf("install state: gateway %q, acp %q, want %q", g.InstallState, rs[0].HermesInstallDir, want)
	}
	if len(rs) == 0 || rs[0].HermesHome != g.Home || filepath.Dir(g.Home) != hermesTmp() || !strings.HasPrefix(filepath.Base(g.Home), "lyk-hermes-") {
		t.Fatalf("acp HERMES_HOME %+v, gateway's %q, want the run's own home", rs[:min(len(rs), 1)], g.Home)
	}
	if rs[0].HermesConfig != filepath.Join(owner, ".hermes", "config.yaml") {
		t.Fatalf("config.yaml links to %q", rs[0].HermesConfig)
	}
	hermesRunEnded(t, g)
}

// Hermes's token totals live in its gateway, and a run counts them from zero:
// a gateway that outlived its run would charge that run again to the next.
func TestHermesRunsShareNoGateway(t *testing.T) {
	o, out, first := hermesRun(t, "sock", nil)
	if first.Err != nil {
		t.Fatal(first.Err)
	}
	before := hermesGateway(t, out)
	hermesRunEnded(t, before)
	s, err := acpFixtureProvider("hermes", "hermes-gateway").Execute(t.Context(), "do the next thing", o)
	if err != nil {
		t.Fatal(err)
	}
	_, second := collectWithin(t, s, 10*time.Second)
	if second.Err != nil {
		t.Fatal(second.Err)
	}
	after := hermesGateway(t, out)
	if after.PID == before.PID || after.Home == before.Home {
		t.Fatalf("the next run used the gateway of the last: %+v, %+v", before, after)
	}
	hermesRunEnded(t, after)
}

func TestHermesGatewayNeverReady(t *testing.T) {
	_, out, res := hermesRun(t, "never", nil)
	if res.Err == nil || !strings.Contains(res.Err.Error(), "no socket for you") {
		t.Fatalf("got %v, want the gateway's complaint", res.Err)
	}
	hermesRunEnded(t, hermesGateway(t, out))
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatalf("acp started: %v", err)
	}
}

// Only a socket is a ready gateway; a plain file of its name is not.
func TestHermesGatewayNeedsASocket(t *testing.T) {
	wait := hermesGatewayWait
	hermesGatewayWait = 500 * time.Millisecond
	t.Cleanup(func() { hermesGatewayWait = wait })
	_, out, res := hermesRun(t, "file", nil)
	if res.Err == nil || !strings.Contains(res.Err.Error(), "not ready") {
		t.Fatalf("got %v, want not ready", res.Err)
	}
	hermesRunEnded(t, hermesGateway(t, out))
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatalf("acp started: %v", err)
	}
}

// A guest run's Hermes setup is the guest's, with the owner's tools.
func TestHermesGuestGatewayHome(t *testing.T) {
	guest := t.TempDir()
	writeFiles(t, guest, ".hermes/config.yaml")
	_, out, res := hermesRun(t, "sock", func(o *ExecOptions) {
		o.Guest, o.ConfigHome = true, guest
	})
	if res.Err != nil {
		t.Fatal(res.Err)
	}
	owner, _ := os.UserHomeDir()
	g := hermesGateway(t, out)
	rs := acpRecords(t, out)
	if len(rs) == 0 || rs[0].HermesHome != g.Home || rs[0].HermesConfig != filepath.Join(guest, ".hermes", "config.yaml") || rs[0].HermesRuntimeDir != filepath.Join(owner, ".hermes", "tools") {
		t.Fatalf("acp env %+v", rs[:min(len(rs), 1)])
	}
	hermesRunEnded(t, g)
}

// A run's own session store survives the run for a later resume, and a
// link the run planted in its home carries nothing into the store.
func TestHermesSessionSaveRestore(t *testing.T) {
	home, store, secret := t.TempDir(), filepath.Join(t.TempDir(), "s"), filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(filepath.Join(home, "state.db"), []byte("db"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := saveHermesSession(home, store, "s1"); err != nil {
		t.Fatal(err)
	}
	next := t.TempDir()
	if err := restoreHermesSession(store, "s1", next); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(next, "state.db")); err != nil || string(b) != "db" {
		t.Fatalf("restored %q, %v", b, err)
	}
	if err := restoreHermesSession(store, "never-saved", t.TempDir()); err != nil {
		t.Fatalf("a session never saved: %v", err)
	}

	if err := os.WriteFile(secret, []byte("key"), 0o600); err != nil {
		t.Fatal(err)
	}
	planted := t.TempDir()
	if err := os.Symlink(secret, filepath.Join(planted, "state.db")); err != nil {
		t.Fatal(err)
	}
	if err := saveHermesSession(planted, store, "s2"); err == nil {
		t.Fatal("a planted link was saved")
	}
	if _, err := os.Stat(hermesSessionDir(store, "s2")); !os.IsNotExist(err) {
		t.Fatalf("store for s2: %v", err)
	}
}
