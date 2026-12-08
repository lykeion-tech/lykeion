//go:build unix

package agent

import (
	"encoding/json"
	"os"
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
	root, cache := t.TempDir(), t.TempDir()
	home := filepath.Join(cache, "home")
	writeFiles(t, root, "config.yaml", ".env", "skills/s/SKILL.md", "gateway.lock", "gateway.sock", "state.db", "active_profile", "cron/jobs.json")
	if err := prepareHermesHome(root, cache, "home"); err != nil {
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
	if err := prepareHermesHome(root, cache, "home"); err != nil {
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
	if err := prepareHermesHome(root, t.TempDir(), "home"); err != nil {
		t.Fatalf("inside link refused: %v", err)
	}
	if err := os.Symlink(filepath.Join(outside, "skills"), filepath.Join(root, "skills")); err != nil {
		t.Fatal(err)
	}
	if err := prepareHermesHome(root, t.TempDir(), "home"); err == nil {
		t.Fatal("link out of the Hermes home accepted")
	}
	// Nor one leading to the home itself.
	if err := os.Remove(filepath.Join(root, "skills")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(".", filepath.Join(root, "skills")); err != nil {
		t.Fatal(err)
	}
	if err := prepareHermesHome(root, t.TempDir(), "home"); err == nil {
		t.Fatal("link to the Hermes home itself accepted")
	}
}

// Every run can write the cache folder; the daemon prepares a run's Hermes
// home and removes its run cache outside the sandbox, so a link a run
// planted there must not lead either out of the cache.
func TestHermesHomeStaysInCache(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, "config.yaml")
	rel := acpRunCacheRel("hermes", "/runs/a")
	for _, planted := range []string{"xdg", "xdg/hermes"} {
		t.Run(planted, func(t *testing.T) {
			cache, outside := t.TempDir(), t.TempDir()
			// What the planted link would make of the run's home.
			there := filepath.Join(outside, strings.TrimPrefix(rel, planted+"/"), "home")
			writeFiles(t, there, "keep")
			if err := os.MkdirAll(filepath.Dir(filepath.Join(cache, planted)), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(outside, filepath.Join(cache, planted)); err != nil {
				t.Fatal(err)
			}
			if err := prepareHermesHome(root, cache, filepath.Join(rel, "home")); err == nil {
				t.Fatal("planted link followed")
			}
			removeRunCache(cache, "hermes", "/runs/a")
			if _, err := os.Stat(filepath.Join(there, "keep")); err != nil {
				t.Fatalf("outside the cache touched: %v", err)
			}
			if _, err := os.Lstat(filepath.Join(there, "config.yaml")); !os.IsNotExist(err) {
				t.Fatalf("linked outside the cache: %v", err)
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
	owner, cache := t.TempDir(), t.TempDir()
	writeFiles(t, owner, ".hermes/config.yaml")
	p, _ := ProviderByKey("hermes")
	env, err := acpEnv(p, owner, cache, "/runs/a")
	run := acpRunCache(cache, "hermes", "/runs/a")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"HERMES_HOME=" + filepath.Join(run, "home"), "HERMES_RUNTIME_DIR=" + filepath.Join(owner, ".hermes", "tools")} {
		if !slices.Contains(env, want) {
			t.Errorf("missing %s in %v", want, env)
		}
	}
	if target, err := os.Readlink(filepath.Join(run, "home", "config.yaml")); err != nil || target != filepath.Join(owner, ".hermes", "config.yaml") {
		t.Fatalf("config.yaml links to %q, %v", target, err)
	}
	if _, err := acpEnv(p, owner, "", "/runs/a"); err == nil || err.Error() != "Hermes needs a run cache folder" {
		t.Fatalf("no cache: %v", err)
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
}

// hermesRun runs the fake Hermes with its gateway in mode, for an owner
// whose real gateway is up: the run must still start its own.
func hermesRun(t *testing.T, mode string, edit func(*ExecOptions)) (ExecOptions, string, Result) {
	t.Helper()
	owner := t.TempDir()
	writeFiles(t, owner, ".hermes/config.yaml", ".hermes/gateway.sock")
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

func processGone(pid int) bool {
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if syscall.Kill(pid, 0) == syscall.ESRCH {
			return true
		}
	}
	return false
}

func TestHermesLaunchStartsOwnGateway(t *testing.T) {
	o, out, res := hermesRun(t, "sock", nil)
	if res.Err != nil {
		t.Fatal(res.Err)
	}
	g := hermesGateway(t, out)
	if want := []string{"gateway", "run", "--quiet", "--idle-exit", "--sessions-only"}; !slices.Equal(g.Argv[1:], want) {
		t.Fatalf("gateway argv %q, want %q", g.Argv[1:], want)
	}
	dir, err := filepath.EvalSymlinks(o.Dir)
	if err != nil {
		t.Fatal(err)
	}
	rs := acpRecords(t, out)
	if len(rs) == 0 || rs[0].HermesHome != filepath.Join(acpRunCache(o.CacheDir, "hermes", dir), "home") {
		t.Fatalf("acp HERMES_HOME %+v, want the run's own home", rs[:min(len(rs), 1)])
	}
	if !processGone(g.PID) {
		t.Fatal("the gateway outlived the session")
	}
}

// A socket path too long for the platform: Hermes puts the socket in a temp
// folder and leaves a pointer to it in the home.
func TestHermesGatewaySocketPointer(t *testing.T) {
	_, out, res := hermesRun(t, "pointer", nil)
	if res.Err != nil {
		t.Fatal(res.Err)
	}
	if !processGone(hermesGateway(t, out).PID) {
		t.Fatal("the gateway outlived the session")
	}
}

func TestHermesGatewayNeverReady(t *testing.T) {
	_, out, res := hermesRun(t, "never", nil)
	if res.Err == nil || !strings.Contains(res.Err.Error(), "no socket for you") {
		t.Fatalf("got %v, want the gateway's complaint", res.Err)
	}
	hermesGateway(t, out)
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatalf("acp started: %v", err)
	}
}

// A guest run's Hermes lives in the guest's home, with the owner's tools.
func TestHermesGuestGatewayHome(t *testing.T) {
	var guest string
	_, out, res := hermesRun(t, "sock", func(o *ExecOptions) {
		guest = t.TempDir()
		o.Guest, o.ConfigHome = true, guest
	})
	if res.Err != nil {
		t.Fatal(res.Err)
	}
	owner, _ := os.UserHomeDir()
	rs := acpRecords(t, out)
	if len(rs) == 0 || rs[0].HermesHome != filepath.Join(guest, ".hermes") || rs[0].HermesRuntimeDir != filepath.Join(owner, ".hermes", "tools") {
		t.Fatalf("acp env %+v", rs[:min(len(rs), 1)])
	}
	if _, err := os.Stat(filepath.Join(guest, ".hermes", "gateway.sock")); err != nil {
		t.Fatalf("the gateway didn't start in the guest's home: %v", err)
	}
	if !processGone(hermesGateway(t, out).PID) {
		t.Fatal("the gateway outlived the session")
	}
}
