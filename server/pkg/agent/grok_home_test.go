//go:build unix

package agent

import (
	"context"
	"errors"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const wantGrokConfig = `[cli]
auto_update = false
[managed_mcps]
enabled = false
gateway_tools_enabled = false
[memory]
enabled = false
[memory_v2]
enabled = false
[subagents]
enabled = false
[relay]
enabled = false
[workflows]
enabled = false
[goal]
enabled = false
[features]
ask_user_question = false
campaigns = false
feedback = false
image_gen = false
session_search = false
telemetry = false
video_gen = false
web_fetch = false
[compat.claude]
agents = false
hooks = false
mcps = false
rules = false
skills = false
[compat.cursor]
agents = false
hooks = false
mcps = false
rules = false
skills = false
[compat.codex]
hooks = false
skills = false
`

// homeFiles lists everything but folders under root, relative to it.
func homeFiles(t *testing.T, root string) []string {
	t.Helper()
	var names []string
	err := filepath.WalkDir(root, func(path string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !e.IsDir() {
			rel, _ := filepath.Rel(root, path)
			names = append(names, rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return names
}

func TestGrokHomeHoldsOnlyOurs(t *testing.T) {
	owner := t.TempDir()
	writeFiles(t, owner, ".grok/auth.json", ".grok/config.toml", ".grok/hooks/mine.json", ".grok/skills/s/SKILL.md", ".grok/sessions/s1")
	t.Setenv("HOME", owner)
	home, err := prepareGrokHome(true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { removeRunHome(home) })
	noWeb, err := prepareGrokHome(false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { removeRunHome(noWeb) })
	wantHook := `{"hooks":{"PreToolUse":[{"matcher":"x_search|XSearch|web_search|WebSearch","hooks":[{"type":"command","command":"echo Web and X search are off in this run >&2; exit 2"}]}]}}` + "\n"
	if b, err := os.ReadFile(filepath.Join(noWeb, "hooks", "no-web.json")); err != nil || string(b) != wantHook {
		t.Errorf("no-web hook: %q, %v", b, err)
	}
	if got := homeFiles(t, noWeb); !slices.Equal(got, []string{"config.toml", "hooks/lykeion.json", "hooks/no-web.json", "requirements.toml"}) {
		t.Errorf("home without web search holds %v", got)
	}
	if fi, err := os.Lstat(home); err != nil || fi.Mode().Perm() != 0700 || filepath.Dir(home) != runTmp() || !strings.HasPrefix(filepath.Base(home), "lyk-grok-") {
		t.Fatalf("home %s: %v, %v", home, fi, err)
	}
	want := map[string]string{
		"config.toml":        wantGrokConfig,
		"requirements.toml":  "[features]\nwriteback = false\n",
		"hooks/lykeion.json": `{"hooks":{"PreToolUse":[{"matcher":"enter_plan_mode|SwitchMode","hooks":[{"type":"command","command":"echo Plan mode is off in Lykeion >&2; exit 2"}]}]}}` + "\n",
	}
	if got := homeFiles(t, home); !slices.Equal(got, []string{"config.toml", "hooks/lykeion.json", "requirements.toml"}) {
		t.Fatalf("home holds %v", got)
	}
	for name, text := range want {
		if b, err := os.ReadFile(filepath.Join(home, name)); err != nil || string(b) != text {
			t.Errorf("%s: %q, %v", name, b, err)
		}
	}
}

// A run that may not search the web starts Grok without its web tools and
// without xAI's own, and so does the preflight. The flag is grok's own, so it comes before "agent".
func TestGrokWebSearchFlag(t *testing.T) {
	p, _ := ProviderByKey("grok")
	p.Args = append(slices.Clone(p.Args), "--acp-fixture", "ok")
	off := append([]string{"--disable-web-search"}, p.Args...)
	t.Setenv("GROK_BACKEND_SEARCH", "true") // the person's own, never passed on
	t.Setenv("HOME", grokOwner(t, grokAuth("fake-key", time.Hour)))
	for _, c := range []struct {
		name string
		o    ExecOptions
		want []string
	}{
		{"web search", ExecOptions{WebSearch: true}, p.Args},
		{"Coresearch chat", ExecOptions{WebSearch: true, Coresearch: true}, p.Args},
		{"no web search", ExecOptions{}, off},
		{"guest", ExecOptions{WebSearch: true, Guest: true, ConfigHome: t.TempDir()}, off},
		{"report", ExecOptions{WebSearch: true, ReadOnly: true, NoTools: true}, off},
		{"preflight", ExecOptions{}, off},
	} {
		t.Run(c.name, func(t *testing.T) {
			o, out := acpOptions(t)
			c.o.Sandbox, c.o.Dir, c.o.Env = o.Sandbox, o.Dir, append(o.Env, "GROK_BACKEND_SEARCH=true")
			if c.name == "preflight" {
				if _, _, err := ACPProbe(t.Context(), p, os.Args[0], c.o); err != nil {
					t.Fatal(err)
				}
			} else {
				s, err := (ACP{Provider: p, Bin: os.Args[0]}).Execute(t.Context(), "do the thing", c.o)
				if err != nil {
					t.Fatal(err)
				}
				if _, res := collectWithin(t, s, 15*time.Second); res.Err != nil {
					t.Fatal(res.Err)
				}
			}
			rs := acpRecords(t, out)
			if got := acpArgv(rs); len(got) == 0 || !slices.Equal(got[1:], c.want) {
				t.Errorf("started with %q, want %q", got, c.want)
			}
			want := ""
			if slices.Equal(c.want, off) {
				want = "false"
			}
			if got := rs[0].Grok["GROK_BACKEND_SEARCH"]; got != want {
				t.Errorf("GROK_BACKEND_SEARCH=%q, want %q", got, want)
			}
			if got := slices.Contains(rs[0].GrokFiles, "hooks/no-web.json"); got != (want == "false") {
				t.Errorf("hook that refuses X search there: %v, files %v", got, rs[0].GrokFiles)
			}
		})
	}
}

// Every Grok run, a guest's too, has a private home with every switch off,
// gone when the run ends however it ends. Its sessions are kept for a resume.
func TestGrokRunUsesPrivateHome(t *testing.T) {
	want := map[string]string{"GROK_DISABLE_AUTOUPDATER": "1", "GROK_STORAGE_MODE": "local", "GROK_WORKFLOWS": "0"}
	for _, name := range []string{"MANAGED_MCPS_ENABLED", "MANAGED_MCP_GATEWAY_TOOLS_ENABLED", "MEMORY", "SUBAGENTS", "GOAL", "ACTIVE_AGENT_MESSAGES", "TELEMETRY_ENABLED", "TELEMETRY_TRACE_UPLOAD"} {
		want["GROK_"+name] = "false"
	}
	for _, vendor := range []string{"CLAUDE", "CURSOR", "CODEX"} {
		for _, kind := range []string{"SKILLS", "RULES", "AGENTS", "MCPS", "HOOKS", "SESSIONS"} {
			want["GROK_"+vendor+"_"+kind+"_ENABLED"] = "false"
		}
	}
	for _, c := range []struct {
		name, scenario string
		guest          bool
	}{{"success", "ok", false}, {"guest", "ok", true}, {"failure", "auth", false}, {"cancel", "children", false}} {
		t.Run(c.name, func(t *testing.T) {
			owner := grokOwner(t, grokAuth("fake-key", time.Hour))
			t.Setenv("HOME", owner)
			t.Setenv("GROK_HOME", filepath.Join(owner, ".grok"))
			t.Setenv("GROK_MEMORY", "true")
			o, out := acpOptions(t)
			o.CacheDir, o.HomeSessions = t.TempDir(), t.TempDir()
			o.Env = append(o.Env, "GROK_SUBAGENTS=true")
			if c.guest {
				o.Guest, o.ConfigHome = true, t.TempDir()
			}
			inner := o.Sandbox
			o.Sandbox = func(ctx context.Context, cli CLIPaths, name string, args ...string) (*exec.Cmd, error) {
				if root := filepath.Join(owner, ".grok"); cli.ClosedRoot != root {
					t.Errorf("closed %q, want %q", cli.ClosedRoot, root)
				}
				return inner(ctx, cli, name, args...)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if c.name == "cancel" {
				go func() {
					for ctx.Err() == nil {
						if _, err := os.Stat(out + ".child"); err == nil {
							cancel()
						}
						time.Sleep(10 * time.Millisecond)
					}
				}()
			}
			s, err := acpFixtureProvider("grok", c.scenario).Execute(ctx, "do the thing", o)
			if err != nil {
				t.Fatal(err)
			}
			_, res := collectWithin(t, s, 15*time.Second)
			if (res.Err == nil) != (c.scenario == "ok") {
				t.Fatalf("result %+v", res)
			}
			rs := acpRecords(t, out)
			env := rs[0].Grok
			home := env["GROK_HOME"]
			if filepath.Dir(home) != runTmp() || !strings.HasPrefix(filepath.Base(home), "lyk-grok-") {
				t.Fatalf("GROK_HOME %q", home)
			}
			for name, v := range want {
				if env[name] != v {
					t.Errorf("%s=%q, want %q", name, env[name], v)
				}
			}
			if wantHome := map[bool]string{false: owner, true: o.ConfigHome}[c.guest]; env["HOME"] != wantHome {
				t.Errorf("HOME %q, want %q", env["HOME"], wantHome)
			}
			// A guest's Grok can't use the owner's unpacked runtime.
			if got := env["GROK_AGENT_HOST_RUNTIME_DIR"]; (got != "") != c.guest {
				t.Errorf("runtime folder %q", got)
			}
			if auth := rs[0].GrokAuth; !strings.Contains(auth, `"key":"fake-key"`) || strings.Contains(auth, "refresh_token") {
				t.Errorf("the run's sign-in: %q", auth)
			}
			if _, err := os.Lstat(home); !os.IsNotExist(err) {
				t.Errorf("the run's home outlived it: %v", err)
			}
			if c.scenario != "ok" {
				return
			}
			// The next run resumes from what this one left.
			next := t.TempDir()
			if err := restoreGrokSession(o.HomeSessions, res.SessionID, next); err != nil {
				t.Fatal(err)
			}
			if got := homeFiles(t, next); !slices.Equal(got, []string{"agent-host/sessions/a", "sessions/s"}) {
				t.Fatalf("saved %v", got)
			}
			o.Resume = res.SessionID
			_, res = runACPFixture(t, "grok", "ok", o)
			if res.Err != nil {
				t.Fatal(res.Err)
			}
			var starts []acpRecord
			for _, r := range acpRecords(t, out) {
				if r.Argv != nil {
					starts = append(starts, r)
				}
			}
			if got := starts[len(starts)-1].GrokFiles; !slices.Contains(got, "sessions/s") || !slices.Contains(got, "agent-host/sessions/a") {
				t.Fatalf("the resumed run started with %v", got)
			}
		})
	}
}

// A guest's Grok unpacks its runtime, which is code, in the run's own cache.
// Nothing a run leaves there reaches another run, not even one in the same
// folder after the daemon was killed.
func TestGuestGrokRuntimeIsTheRunsOwn(t *testing.T) {
	t.Setenv("HOME", grokOwner(t, grokAuth("fake-key", time.Hour)))
	cache, guest, seen := t.TempDir(), t.TempDir(), map[string]bool{}
	run := func(dir string) string {
		t.Helper()
		o, out := acpOptions(t)
		o.Guest, o.ConfigHome, o.CacheDir, o.Dir = true, guest, cache, dir
		if _, res := runACPFixture(t, "grok", "ok", o); res.Err != nil {
			t.Fatal(res.Err)
		}
		real, err := filepath.EvalSymlinks(dir) // as the run resolves it
		if err != nil {
			t.Fatal(err)
		}
		own, env := acpRunCache(cache, "grok", real), acpRecords(t, out)[0].Grok
		runtime := env["GROK_AGENT_HOST_RUNTIME_DIR"]
		if runtime != filepath.Join(own, "grok-runtime") || env["runtime"] != "0 entries" {
			t.Errorf("runtime folder %q held %s", runtime, env["runtime"])
		}
		if _, err := os.Lstat(own); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("the run's cache outlived it: %v", err)
		}
		return runtime
	}
	first := t.TempDir()
	for _, dir := range []string{first, t.TempDir()} {
		runtime := run(dir)
		if seen[runtime] {
			t.Errorf("two runs share %s", runtime)
		}
		seen[runtime] = true
		writeFiles(t, runtime, "left/node") // as a killed daemon leaves it
		if err := os.Chmod(filepath.Join(runtime, "left"), 0o500); err != nil {
			t.Fatal(err)
		}
		run(dir)
	}

	// One locked too deep to remove is never used.
	if os.Getuid() == 0 {
		t.Skip("root removes it anyway")
	}
	real, err := filepath.EvalSymlinks(first)
	if err != nil {
		t.Fatal(err)
	}
	bottom := filepath.Join(acpRunCache(cache, "grok", real), "grok-runtime", strings.Repeat("d/", unlockMaxDepth))
	writeFiles(t, bottom, "node")
	if err := os.Chmod(bottom, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(bottom, 0o700) })
	o, _ := acpOptions(t)
	o.Guest, o.ConfigHome, o.CacheDir, o.Dir = true, guest, cache, first
	if s, err := acpFixtureProvider("grok", "ok").Execute(t.Context(), "p", o); err == nil {
		collectWithin(t, s, 10*time.Second)
		t.Error("the run started with a runtime folder another run left")
	}
}

func TestGrokSessionRoundTrip(t *testing.T) {
	home, store := t.TempDir(), filepath.Join(t.TempDir(), "s")
	kept := []string{"agent-host/sessions/a/b", "sessions/c/d"}
	writeFiles(t, home, append(slices.Clone(kept), "auth.json", "hooks/lykeion.json", "agent-host/other", "config.toml")...)
	// A socket is not a file to keep, nor a reason to lose the session.
	short, err := os.MkdirTemp(runTmp(), "lyk-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(short) })
	l, err := net.Listen("unix", filepath.Join(short, "s"))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if err := os.Rename(filepath.Join(short, "s"), filepath.Join(home, "agent-host/sessions/sock")); err != nil {
		t.Fatal(err)
	}
	if err := saveGrokSession(home, store, "s1"); err != nil {
		t.Fatal(err)
	}
	next := t.TempDir()
	if err := restoreGrokSession(store, "s1", next); err != nil {
		t.Fatal(err)
	}
	if got := homeFiles(t, next); !slices.Equal(got, kept) {
		t.Fatalf("restored %v, want %v", got, kept)
	}
	for _, name := range kept {
		if b, err := os.ReadFile(filepath.Join(next, name)); err != nil || string(b) != "fixture "+name {
			t.Errorf("%s: %q, %v", name, b, err)
		}
		if fi, err := os.Stat(filepath.Join(next, name)); err != nil || fi.Mode().Perm() != 0600 {
			t.Errorf("%s: %v, %v", name, fi, err)
		}
		if fi, err := os.Stat(filepath.Dir(filepath.Join(next, name))); err != nil || fi.Mode().Perm() != 0700 {
			t.Errorf("%s's folder: %v, %v", name, fi, err)
		}
	}
	empty := t.TempDir()
	if err := restoreGrokSession(store, "never-saved", empty); err != nil || len(homeFiles(t, empty)) != 0 {
		t.Fatalf("a session never saved: %v, %v", err, homeFiles(t, empty))
	}

	outside := t.TempDir()
	writeFiles(t, outside, "sessions/key", "key")
	for _, link := range []struct{ at, to string }{
		{"sessions/x/link", filepath.Join(outside, "key")},
		{"sessions", filepath.Join(outside, "sessions")},
		{"agent-host", outside},
	} {
		planted := t.TempDir()
		if link.at != "sessions" {
			writeFiles(t, planted, "sessions/a")
		}
		if err := os.MkdirAll(filepath.Dir(filepath.Join(planted, link.at)), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(link.to, filepath.Join(planted, link.at)); err != nil {
			t.Fatal(err)
		}
		if err := saveGrokSession(planted, store, "s2"); err == nil {
			t.Errorf("%s: a planted link was saved", link.at)
		}
		if _, err := os.Stat(sessionDir(store, "s2")); !os.IsNotExist(err) {
			t.Errorf("%s: store for s2: %v", link.at, err)
		}
		if left, _ := os.ReadDir(store); len(left) != 1 {
			t.Errorf("%s: left behind %v", link.at, left)
		}
	}
	deep := t.TempDir()
	writeFiles(t, deep, "sessions/a", "sessions/"+strings.Repeat("d/", grokMaxDepth+1)+"f")
	if err := saveGrokSession(deep, store, "s3"); err == nil {
		t.Error("a tree too deep was saved")
	}
	if left, _ := os.ReadDir(store); len(left) != 1 {
		t.Errorf("too deep: left behind %v", left)
	}
}

// Grok's temporary files can vanish while a session is saved, and are left
// out. Anything else that vanishes, or can't be written, fails the save and
// keeps the session saved before.
func TestGrokSessionEntryGone(t *testing.T) {
	for _, c := range []struct {
		name, gone string // removed once the walk reaches it
		dest       bool   // the destination is removed then, not the source
		want       []string
	}{
		{"temporary file", "sessions/a/b.tmp", false, []string{"sessions/a/c", "sessions/d"}},
		{"temporary folder", "sessions/e.tmp", false, []string{"sessions/a/b.tmp", "sessions/a/c", "sessions/d"}},
		{"file", "sessions/a/c", false, nil},
		{"folder", "sessions/a", false, nil},
		{"destination", "sessions/a/b.tmp", true, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			home, store := t.TempDir(), t.TempDir()
			writeFiles(t, home, "sessions/old")
			if err := saveGrokSession(home, store, "s"); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(filepath.Join(home, "sessions/old")); err != nil {
				t.Fatal(err)
			}
			writeFiles(t, home, "sessions/a/b.tmp", "sessions/a/c", "sessions/d")
			if c.gone == "sessions/e.tmp" {
				writeFiles(t, home, "sessions/e.tmp/f")
			}
			err := saveSession(home, store, "s", func(src *os.Root, to string) error {
				take := grokSessionCopier(src, to)
				return fs.WalkDir(src.FS(), "sessions", func(name string, e fs.DirEntry, err error) error {
					if name == c.gone {
						remove := filepath.Join(home, name)
						if c.dest {
							remove = filepath.Dir(filepath.Join(to, name))
						}
						if err := os.RemoveAll(remove); err != nil {
							t.Fatal(err)
						}
					}
					return take(name, e, err)
				})
			})
			want := c.want
			if want == nil {
				want = []string{"sessions/old"}
				if !errors.Is(err, fs.ErrNotExist) {
					t.Errorf("the save ended with %v", err)
				}
			} else if err != nil {
				t.Error(err)
			}
			if got := homeFiles(t, sessionDir(store, "s")); !slices.Equal(got, want) {
				t.Errorf("the store holds %v, want %v", got, want)
			}
		})
	}
}
