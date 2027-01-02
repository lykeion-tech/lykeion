package agent

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// withProvider swaps p into the registry for one test.
func withProvider(t *testing.T, p Provider) {
	t.Helper()
	old := Providers
	Providers = append(slices.DeleteFunc(slices.Clone(old), func(q Provider) bool { return q.Key == p.Key }), p)
	t.Cleanup(func() { Providers = old })
}

func testKimi(signIn ...string) Provider {
	return Provider{Key: "kimi", Name: "Kimi Code", Bin: "kimi", Protocol: ProtocolACP, Args: []string{"acp"}, ConfigDir: ".kimi", SignIn: signIn, Hidden: []string{".kimi/history", ".kimi/mcp.json"}, State: []string{".kimi/sessions", ".local/share/kimi", ".cache/kimi"}, SkillsDir: ".kimi/skills"}
}

func writeFiles(t *testing.T, root string, names ...string) {
	t.Helper()
	for _, name := range names {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("fixture "+name), 0644); err != nil {
			t.Fatal(err)
		}
	}
}

// files lists the regular files under root, relative to it.
func files(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			rel, _ := filepath.Rel(root, p)
			out = append(out, rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// writable says whether a run with p could create or change path.
func writable(p CLIPaths, path string) bool {
	for _, dir := range slices.Concat(p.Write, p.WriteSQLite) {
		if path == dir || strings.HasPrefix(path, dir+string(filepath.Separator)) {
			return true
		}
	}
	return slices.Contains(p.WriteFiles, path) || slices.Contains(p.WriteData, path) || slices.Contains(p.LockDirs, path)
}

func TestSandboxPathsACP(t *testing.T) {
	withProvider(t, testKimi("credentials.json"))
	for _, goos := range []string{"darwin", "linux"} {
		t.Run(goos, func(t *testing.T) {
			home, run := t.TempDir(), t.TempDir()
			writeFiles(t, home, ".kimi/history/a.jsonl", ".kimi/mcp.json", ".kimi/config.toml", ".kimi/credentials.json", ".kimi/sessions/s1", ".local/share/kimi/db")
			p, err := SandboxPaths("kimi", home, run, "", goos)
			if err != nil {
				t.Fatal(err)
			}
			config := filepath.Join(home, ".kimi")
			if p.ConfigHome != config {
				t.Fatalf("config home %q", p.ConfigHome)
			}
			// Only the declared state folders that exist are writable;
			// .cache/kimi doesn't exist.
			if !slices.Equal(p.Write, []string{filepath.Join(config, "sessions"), filepath.Join(home, ".local/share/kimi")}) {
				t.Fatalf("write %v", p.Write)
			}
			if !writable(p, filepath.Join(config, "credentials.json")) {
				t.Errorf("sign-in refresh can't persist: %+v", p)
			}
			// No creation in the config folder, no change to settings or
			// MCP servers.
			for _, name := range []string{"mcp.json", "config.toml", "new.json", "AGENTS.md"} {
				if writable(p, filepath.Join(config, name)) {
					t.Errorf("%s writable", name)
				}
			}
			if writable(p, config) {
				t.Error("config folder writable")
			}
			for _, want := range []string{".kimi/history", ".kimi/mcp.json"} {
				if !slices.Contains(p.Hidden, filepath.Join(home, want)) {
					t.Errorf("%s not hidden: %v", want, p.Hidden)
				}
			}
			if slices.Contains(p.Hidden, filepath.Join(config, "credentials.json")) {
				t.Error("sign-in hidden")
			}
			if p.Keychain != (goos == "darwin") {
				t.Error("keychain grant wrong")
			}
		})
	}
}

// OpenCode's database is written in place only: a grant that could unlink
// or create it would let a run swap in a link, or plant a journal, that the
// person's own unsandboxed OpenCode then writes through.
func TestSandboxPathsOpenCodeDatabase(t *testing.T) {
	p, _ := ProviderByKey("opencode")
	withProvider(t, p)
	for _, goos := range []string{"darwin", "linux"} {
		t.Run(goos, func(t *testing.T) {
			home := t.TempDir()
			data := filepath.Join(home, ".local/share/opencode")
			db := filepath.Join(data, "opencode.db")
			// No database yet: nothing is granted, so none can be planted.
			writeFiles(t, home, ".local/share/opencode/storage/s")
			c, err := SandboxPaths("opencode", home, t.TempDir(), "", goos)
			if err != nil {
				t.Fatal(err)
			}
			if writable(c, db) || writable(c, db+"-wal") {
				t.Fatal("absent database granted")
			}
			writeFiles(t, home, ".local/share/opencode/opencode.db", ".local/share/opencode/opencode.db-wal", ".local/share/opencode/opencode.db-journal", "elsewhere")
			if err := os.Symlink(filepath.Join(home, "elsewhere"), db+"-shm"); err != nil {
				t.Fatal(err)
			}
			if c, err = SandboxPaths("opencode", home, t.TempDir(), "", goos); err != nil {
				t.Fatal(err)
			}
			if !slices.Contains(c.WriteData, db) || !slices.Contains(c.WriteData, db+"-wal") {
				t.Fatalf("database not writable in place: %+v", c)
			}
			for _, f := range c.WriteFiles {
				if strings.HasPrefix(f, db) {
					t.Errorf("lifecycle grant on %s", f)
				}
			}
			// A journal is never granted; a linked side file isn't either.
			for _, other := range []string{"opencode.db-journal", "opencode.db-shm", "other.db", "bin/opencode", "opencode.json", "snapshot/x/config"} {
				if writable(c, filepath.Join(data, other)) {
					t.Errorf("%s writable", other)
				}
			}
			if writable(c, data) || writable(c, filepath.Join(home, "elsewhere")) {
				t.Error("data folder or a link's target writable")
			}
		})
	}
	// A link where the database belongs is not followed.
	home := t.TempDir()
	writeFiles(t, home, "elsewhere.db", ".local/share/opencode/storage/s")
	if err := os.Symlink(filepath.Join(home, "elsewhere.db"), filepath.Join(home, ".local/share/opencode/opencode.db")); err != nil {
		t.Fatal(err)
	}
	c, err := SandboxPaths("opencode", home, t.TempDir(), "", "darwin")
	if err != nil {
		t.Fatal(err)
	}
	if writable(c, filepath.Join(home, ".local/share/opencode/opencode.db")) || writable(c, filepath.Join(home, "elsewhere.db")) {
		t.Fatal("linked database granted")
	}
}

func TestSandboxPathsACPSignedOutLinux(t *testing.T) {
	// Linux can only write an existing file in place: a signed-out person's
	// absent sign-in gets no grant, and the CLI reports the sign-out.
	withProvider(t, testKimi("credentials.json"))
	home := t.TempDir()
	writeFiles(t, home, ".kimi/config.toml")
	p, err := SandboxPaths("kimi", home, t.TempDir(), "", "linux")
	if err != nil {
		t.Fatal(err)
	}
	if len(p.WriteData) != 0 || len(p.WriteFiles) != 0 {
		t.Fatalf("grants %+v", p)
	}
}

// Shapes valid under https://opencode.ai/config.json: a legacy mcp.<name>
// entry may be just {"enabled":false}; an mcp.servers.<name> entry needs its
// type and command or url, and turns off with "disabled":true.
func TestOpenCodeMCPOff(t *testing.T) {
	for _, c := range []struct {
		in   []string
		want string
	}{
		{[]string{`{"model":"x","provider":{"a":{}},"mcp":{"jira":{"type":"local","command":["j"],"environment":{"T":"secret"}},"web":{"type":"remote","url":"u","headers":{"A":"secret"}}}}`},
			`{"mcp":{"jira":{"enabled":false},"web":{"enabled":false}}}`},
		{[]string{`{"mcp":{"timeout":{"startup":5},"servers":{"db":{"type":"local","command":["d"],"environment":{"T":"secret"}},"api":{"type":"remote","url":"https://x","headers":{"A":"secret"}}}}}`},
			`{"mcp":{"servers":{"api":{"disabled":true,"type":"remote","url":"https://x"},"db":{"command":["d"],"disabled":true,"type":"local"}}}}`},
		// config.json and opencode.json both load: their servers merge.
		{[]string{`{"mcp":{"a":{"type":"local","command":["a"]}}}`, `{"mcp":{"b":{"type":"local","command":["b"]}}}`},
			`{"mcp":{"a":{"enabled":false},"b":{"enabled":false}}}`},
		{[]string{`{"model":"x"}`}, ``},
		{[]string{`{"mcp":{}}`, `{}`}, ``},
	} {
		var in [][]byte
		for _, b := range c.in {
			in = append(in, []byte(b))
		}
		got, err := openCodeMCPOff(in, ExecOptions{Coresearch: true}, nil)
		if err != nil || got != c.want {
			t.Errorf("%s: got %q, %v; want %q", c.in, got, err, c.want)
		}
	}
	if _, err := openCodeMCPOff([][]byte{[]byte(`{"mcp": // comment`)}, ExecOptions{}, nil); err == nil {
		t.Error("unparsable config accepted")
	}
	if _, err := openCodeMCPOff([][]byte{[]byte(`{"mcp":{"servers":{"x":{"type":"local"}}}}`)}, ExecOptions{}, nil); err == nil {
		t.Error("server without a command accepted")
	}
}

func TestACPEnvTurnsOffPersonalMCP(t *testing.T) {
	home := t.TempDir()
	// The daemon's own XDG_CONFIG_HOME points elsewhere; the CLI is pinned
	// to the folder the sanitizer and the grants read.
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	config := filepath.Join(home, ".config/opencode")
	writeFiles(t, config, "opencode.json", "config.json")
	if err := os.WriteFile(filepath.Join(config, "opencode.json"), []byte(`{"mcp":{"jira":{"type":"local","command":["j"]}},"tools":{"todowrite":true},"permission":{"websearch":"allow"},"agent":{"build":{"tools":{"todowrite":true},"permission":{"task":"allow"}}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(config, "config.json"), []byte(`{"mcp":{"old":{"type":"local","command":["o"]}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	p, _ := ProviderByKey("opencode")
	o := ExecOptions{CacheDir: "/cache", Dir: "/runs/a"}
	env, err := acpEnv(p, home, o, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"OPENCODE_CONFIG_CONTENT=" + openCodeOff(`"mcp":{"jira":{"enabled":false},"old":{"enabled":false}},`, openCodeHidden...),
		"OPENCODE_DISABLE_PROJECT_CONFIG=1",
		"XDG_CONFIG_HOME=" + filepath.Join(home, ".config"),
		"XDG_DATA_HOME=" + filepath.Join(home, ".local/share"),
		"XDG_STATE_HOME=" + filepath.Join(home, ".local/state"),
		"XDG_CACHE_HOME=" + acpRunCache("/cache", "opencode", "/runs/a"),
	} {
		if !slices.Contains(env, want) {
			t.Errorf("missing %s in %v", want, env)
		}
	}
	// A config OpenCode reads that can't be checked refuses the run.
	if err := os.WriteFile(filepath.Join(config, "opencode.jsonc"), []byte(`{}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := acpEnv(p, home, o, nil); err == nil {
		t.Fatal("opencode.jsonc accepted")
	}
	env, err = acpEnv(testKimi(), home, ExecOptions{Dir: "/runs/a"}, nil)
	if err != nil || slices.ContainsFunc(env, func(e string) bool {
		return strings.HasPrefix(e, "OPENCODE_") || strings.HasPrefix(e, "XDG_CACHE_HOME=")
	}) {
		t.Fatalf("kimi env %v, %v", env, err)
	}
}

// openCodeOff is OPENCODE_CONFIG_CONTENT hiding names, after the mcp member
// (or "") which sorts between default_agent and permission.
func openCodeOff(mcp string, names ...string) string {
	var tools, deny []string
	for _, n := range names {
		tools = append(tools, `"`+n+`":false`)
		deny = append(deny, `"`+n+`":"deny"`)
	}
	off := `"permission":{` + strings.Join(deny, ",") + `},"tools":{` + strings.Join(tools, ",") + `}`
	return `{"agent":{"build":{"disable":false,` + off + `}},"default_agent":"build",` + mcp + off + `}`
}

var openCodeHidden = []string{"question", "skill", "task", "todowrite", "webfetch", "websearch"}

func TestOpenCodeToolsOff(t *testing.T) {
	p, _ := ProviderByKey("opencode")
	// The value of OPENCODE_CONFIG_CONTENT, "" when it isn't set.
	content := func(o ExecOptions) string {
		t.Helper()
		env, err := acpEnv(p, t.TempDir(), o, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range env {
			if v, ok := strings.CutPrefix(e, "OPENCODE_CONFIG_CONTENT="); ok {
				return v
			}
		}
		return ""
	}
	all := openCodeOff("", openCodeHidden...)
	web := openCodeOff("", openCodeHidden[:4]...)
	for name, c := range map[string]struct {
		o    ExecOptions
		want string
	}{
		"study run":         {ExecOptions{}, all},
		"web search":        {ExecOptions{WebSearch: true}, web},
		"read-only run":     {ExecOptions{WebSearch: true, ReadOnly: true}, all},
		"Coresearch chat":   {ExecOptions{Coresearch: true}, ""},
		"Coresearch on web": {ExecOptions{Coresearch: true, WebSearch: true}, ""},
	} {
		if got := content(c.o); got != c.want {
			t.Errorf("%s: got %q, want %q", name, got, c.want)
		}
	}
}

// A run is metered only when it is sure to use OpenRouter, and never when the
// person sends OpenRouter's requests elsewhere: OpenCode offers OpenRouter's
// models to whoever's config names the provider, key or not.
func TestOpenCodeMetered(t *testing.T) {
	const routed = `{"model":"openrouter/a/b"}`
	for name, c := range map[string]struct {
		model   string
		configs []string
		want    bool
	}{
		"an OpenRouter model":           {"openrouter/a/b", nil, true},
		"over the person's own model":   {"openrouter/a/b", []string{`{"model":"anthropic/c"}`}, true},
		"with the person's own options": {"openrouter/a/b", []string{`{"provider":{"openrouter":{"options":{"timeout":5,"baseURL":""},"models":{"a/b":{"provider":{"npm":"x"}}}},"local":{"api":"http://x"}}}`}, true},
		"another provider's model":      {"anthropic/c", []string{routed}, false},
		"no model, nor in the config":   {"", []string{`{}`}, false},
		"no model, one in config.json":  {"", []string{routed, `{}`}, true},
		"no model, opencode.json wins":  {"", []string{`{"model":"anthropic/c"}`, routed}, true},
		"no model, overridden":          {"", []string{routed, `{"model":"anthropic/c"}`}, false},
		"no model, unset again":         {"", []string{routed, `{"model":""}`}, false},
		"own options.baseURL":           {"openrouter/a/b", []string{`{"provider":{"openrouter":{"options":{"baseURL":"https://x"}}}}`, `{}`}, false},
		"own api":                       {"openrouter/a/b", []string{`{"provider":{"openrouter":{"api":"https://x"}}}`}, false},
		"a model's own api":             {"openrouter/a/b", []string{`{"provider":{"openrouter":{"models":{"c/d":{"provider":{"api":"https://x"}}}}}}`}, false},
		"own api, model in the config":  {"", []string{`{"provider":{"openrouter":{"api":"https://x"}}}`, routed}, false},
	} {
		var in [][]byte
		for _, b := range c.configs {
			in = append(in, []byte(b))
		}
		started, want := 0, ""
		if c.want {
			want = `{"provider":{"openrouter":{"options":{"baseURL":"http://127.0.0.1:9/api/v1"}}}}`
		}
		got, err := openCodeMCPOff(in, ExecOptions{Coresearch: true, Model: c.model}, func() (string, error) { started++; return "http://127.0.0.1:9/api/v1", nil })
		if err != nil || got != want || started > 1 || (started == 1) != c.want {
			t.Errorf("%s: got %q, %v, %d meters; want %q", name, got, err, started, want)
		}
	}
}

// A State folder is written by a run and later read by the person's own CLI
// outside any sandbox, so it may hold only what the CLI writes and never
// runs or obeys.
func TestACPRunCache(t *testing.T) {
	a, b := acpRunCache("/c", "opencode", "/runs/a"), acpRunCache("/c", "opencode", "/runs/b")
	if a == b || !strings.HasPrefix(a, "/c/") || acpRunCache("/c", "opencode", "/runs/a") != a {
		t.Fatalf("run caches %q %q", a, b)
	}
	if acpRunCache("", "opencode", "/runs/a") != "" {
		t.Fatal("cache without a cache folder")
	}
}

// A run's private cache goes when the run ends, so no later run loads what
// it left there.
func TestACPRunCacheRemoved(t *testing.T) {
	o, _ := acpOptions(t)
	o.CacheDir = t.TempDir()
	dir, err := filepath.EvalSymlinks(o.Dir) // as the run resolves it
	if err != nil {
		t.Fatal(err)
	}
	cache := acpRunCache(o.CacheDir, "opencode", dir)
	writeFiles(t, cache, "node_modules/plugin/index.js")
	if _, res := runACPFixture(t, "opencode", "http-mcp", o); res.Err != nil {
		t.Fatal(res.Err)
	}
	if _, err := os.Stat(cache); !os.IsNotExist(err) {
		t.Fatalf("run cache kept: %v", err)
	}
}

func TestRegistryStateIsInert(t *testing.T) {
	deny := []string{"snapshot", ".git", "objects", "config", "node_modules", "bin", "ide", "plugin", "plugins", "extensions", "skills", "agents", "hooks", "worktrees", "settings.json", "config.json", "config.toml", "config.yaml", "mcp.json"}
	for _, p := range Providers {
		for _, rel := range p.State {
			parts := strings.Split(rel, "/")
			for _, d := range deny {
				if slices.Contains(parts, d) {
					t.Errorf("%s: State %q holds %s", p.Key, rel, d)
				}
			}
			if parts[0] == ".cache" {
				t.Errorf("%s: State %q is a shared cache; the run gets a private one", p.Key, rel)
			}
			// Neither the config folder nor anything holding it.
			if rel == p.ConfigDir || strings.HasPrefix(p.ConfigDir+"/", rel+"/") {
				t.Errorf("%s: State %q is its config folder", p.Key, rel)
			}
			for _, h := range p.Hidden {
				if strings.HasPrefix(h+"/", rel+"/") {
					t.Errorf("%s: State %q holds hidden %s", p.Key, rel, h)
				}
			}
		}
	}
}

func TestQwenAllowsOnlyTheDoor(t *testing.T) {
	p, _ := ProviderByKey("qwen")
	if !slices.Equal(p.Args, []string{"--acp", "--allowed-mcp-server-names", "lyk_door"}) {
		t.Fatalf("qwen args %v", p.Args)
	}
}

// An ACP run reads no other CLI's sign-in: the registry's, Claude's and
// Codex's. Its own stays writable.
func TestSandboxPathsACPHidesOtherSignIns(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, "elsewhere"))
	t.Setenv("CODEX_HOME", "")
	t.Setenv("HOME", home)
	writeFiles(t, home, ".local/share/devin/credentials.toml", ".claude/.credentials.json", ".codex/auth.json", ".kimi-code/config.toml")
	p, err := SandboxPaths("kimi", home, t.TempDir(), "", "linux")
	if err != nil {
		t.Fatal(err)
	}
	// Grok and Hermes aren't signed in: their files are hidden where they would
	// be made.
	want := []string{filepath.Join(home, "elsewhere/.credentials.json"), filepath.Join(home, ".claude/.credentials.json"), filepath.Join(home, ".codex/auth.json"), filepath.Join(home, ".grok/auth.json"), filepath.Join(home, ".local/share/devin/credentials.toml"), filepath.Join(home, ".hermes/.env"), filepath.Join(home, ".hermes/auth.json")}
	slices.Sort(want)
	if got := slices.Sorted(slices.Values(p.OtherSignIn)); !slices.Equal(got, want) {
		t.Fatalf("other sign-ins %v", p.OtherSignIn)
	}
	p, err = SandboxPaths("devin", home, t.TempDir(), "", "linux")
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(p.OtherSignIn, filepath.Join(home, ".local/share/devin/credentials.toml")) || len(p.OtherSignIn) != 6 {
		t.Fatalf("devin's own sign-in hidden: %v", p.OtherSignIn)
	}
}

// A Grok run gets nothing of the person's ~/.grok but the program folders to
// read. Everything else personal Grok would load is hidden where it exists.
func TestGrokSandboxPaths(t *testing.T) {
	grok, _ := ProviderByKey("grok")
	for _, goos := range []string{"darwin", "linux"} {
		t.Run(goos, func(t *testing.T) {
			home := t.TempDir()
			writeFiles(t, home, ".grok/auth.json", ".grok/config.toml", ".grok/bin/grok", ".grok/downloads/grok-2", ".grok/skills/s", ".cursor/cli-config.json")
			p, err := SandboxPaths("grok", home, t.TempDir(), "", goos)
			if err != nil {
				t.Fatal(err)
			}
			root := filepath.Join(home, ".grok")
			for _, grant := range slices.Concat(p.Write, p.WriteData, p.WriteFiles, p.WriteSQLite, p.LockDirs) {
				if strings.HasPrefix(grant, home) {
					t.Errorf("%s is writable", grant)
				}
			}
			if want := []string{filepath.Join(root, "bin"), filepath.Join(root, "downloads")}; p.ClosedRoot != root || !slices.Equal(p.Programs, want) {
				t.Errorf("closed %q, programs %v, want %q, %v", p.ClosedRoot, p.Programs, root, want)
			}
			if len(p.Hidden) != 0 {
				t.Errorf("absent entries hidden: %v", p.Hidden)
			}
			for _, rel := range grok.Hidden {
				if _, err := os.Lstat(filepath.Join(home, rel)); !os.IsNotExist(err) {
					t.Errorf("%s was created", rel)
				}
				if filepath.Ext(filepath.Base(rel)[1:]) == "" {
					rel += "/x"
				}
				writeFiles(t, home, rel)
			}
			if p, err = SandboxPaths("grok", home, t.TempDir(), "", goos); err != nil {
				t.Fatal(err)
			}
			for _, rel := range grok.Hidden {
				if !slices.Contains(p.Hidden, filepath.Join(home, rel)) {
					t.Errorf("%s not hidden: %v", rel, p.Hidden)
				}
			}
			if slices.Contains(p.Hidden, filepath.Join(home, ".cursor")) {
				t.Error("~/.cursor is hidden whole, and Grok would refuse every write")
			}
		})
	}
}

// Only real folders in ~/.grok hold the program: one that is a link could
// lead to anything of the person's.
func TestGrokPrograms(t *testing.T) {
	home := t.TempDir()
	if got := GrokPrograms(home); len(got) != 0 {
		t.Fatalf("no install: %v", got)
	}
	writeFiles(t, home, "private/key", "dotfiles/grok/bin/grok", "dotfiles/grok/downloads")
	root := filepath.Join(home, "dotfiles/grok")
	for link, to := range map[string]string{filepath.Join(home, ".grok"): root, filepath.Join(root, "runtime"): filepath.Join(home, "private")} {
		if err := os.Symlink(to, link); err != nil {
			t.Fatal(err)
		}
	}
	real, err := filepath.EvalSymlinks(filepath.Join(root, "bin"))
	if err != nil {
		t.Fatal(err)
	}
	if got := GrokPrograms(home); !slices.Equal(got, []string{real}) {
		t.Fatalf("programs %v, want only %s", got, real)
	}
}

// Claude's and Codex's own runs are kept from the other CLIs' sign-ins too.
func TestScratchHidesOtherSignIns(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CODEX_HOME", "")
	files := map[string]string{"claude": ".claude/.credentials.json", "codex": ".codex/auth.json"}
	writeFiles(t, home, files["claude"], files["codex"])
	for key, own := range files {
		o := ExecOptions{Dir: t.TempDir(), Sandbox: testSandbox}
		_, cleanup, err := prepareScratch(&o, key)
		if err != nil {
			t.Fatal(err)
		}
		cleanup(true)
		for other, rel := range files {
			if got := slices.Contains(o.CLIPaths.OtherSignIn, filepath.Join(home, rel)); got != (other != key) {
				t.Errorf("%s: %s hidden = %v (own %s)", key, rel, got, own)
			}
		}
		if !slices.Contains(o.CLIPaths.OtherSignIn, filepath.Join(home, ".qwen")) {
			t.Errorf("%s: Qwen's folder is readable: %v", key, o.CLIPaths.OtherSignIn)
		}
	}
}

// A sign-in that isn't there yet is hidden where it would be made, through a
// link above it too.
func TestHideSignInNotMadeYet(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeFiles(t, home, "dotfiles/claude/x")
	for link, target := range map[string]string{".claude": "dotfiles/claude", ".broken": "gone"} {
		if err := os.Symlink(filepath.Join(home, target), filepath.Join(home, link)); err != nil {
			t.Fatal(err)
		}
	}
	for rel, want := range map[string]string{
		".codex/auth.json":          ".codex/auth.json",
		".a/b/c/auth.json":          ".a/b/c/auth.json",
		".claude/.credentials.json": "dotfiles/claude/.credentials.json",
		".claude/new/auth.json":     "dotfiles/claude/new/auth.json",
		".broken/auth.json":         "",
	} {
		var got, wanted []string
		if want != "" {
			wanted = []string{filepath.Join(home, want)}
		}
		for range 2 { // listed once
			if err := hideSignIn(&got, home, rel); err != nil {
				t.Fatal(err)
			}
		}
		if !slices.Equal(got, wanted) {
			t.Errorf("%s: hidden %v, want %v", rel, got, wanted)
		}
	}
}

func TestSandboxPathsACPRefusesUnknown(t *testing.T) {
	if _, err := SandboxPaths("nope", t.TempDir(), t.TempDir(), "", "linux"); err == nil {
		t.Fatal("unknown CLI accepted")
	}
}

func TestPrepareGuestHomeACPCopiesOnlySignIn(t *testing.T) {
	withProvider(t, testKimi("credentials.json"))
	owner := filepath.Join(t.TempDir(), ".kimi")
	writeFiles(t, owner, "credentials.json", "mcp.json", "config.toml")
	guest := filepath.Join(t.TempDir(), "guest")
	if err := PrepareGuestHome("kimi", owner, guest); err != nil {
		t.Fatal(err)
	}
	if got := files(t, guest); !slices.Equal(got, []string{filepath.Join(".kimi", "credentials.json")}) {
		t.Fatalf("guest files %v", got)
	}
	for name, mode := range map[string]os.FileMode{"": 0700, ".kimi": 0700, ".kimi/credentials.json": 0600} {
		st, err := os.Stat(filepath.Join(guest, name))
		if err != nil {
			t.Fatal(err)
		}
		if st.Mode().Perm() != mode {
			t.Errorf("%q mode %o", name, st.Mode().Perm())
		}
	}
	// A link where the sign-in belongs is refused: it could lead anywhere.
	creds := filepath.Join(owner, "credentials.json")
	if err := os.Remove(creds); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(owner, "mcp.json"), creds); err != nil {
		t.Fatal(err)
	}
	if err := PrepareGuestHome("kimi", owner, filepath.Join(t.TempDir(), "guest")); err == nil {
		t.Fatal("linked sign-in lent")
	}
}

func TestPrepareGuestHomeRejectsKeychainProvider(t *testing.T) {
	withProvider(t, testKimi())
	owner := filepath.Join(t.TempDir(), ".kimi")
	writeFiles(t, owner, "credentials.json")
	err := PrepareGuestHome("kimi", owner, filepath.Join(t.TempDir(), "guest"))
	if err == nil || err.Error() != "CLI sign-in cannot be lent on a shared machine" {
		t.Fatalf("got %v", err)
	}
}

func TestGuestCapable(t *testing.T) {
	withProvider(t, testKimi("credentials.json"))
	withProvider(t, Provider{Key: "keyring", Protocol: ProtocolACP, ConfigDir: ".keyring"})
	for key, want := range map[string]bool{"claude": true, "codex": true, "kimi": true, "keyring": false, "nope": false, "devin": true, "hermes": true, "grok": false, "qwen": false, "antigravity": false, "copilot": false} {
		if GuestCapable(key) != want {
			t.Errorf("GuestCapable(%q) = %v", key, !want)
		}
	}
}

func TestScratchHasNoPersonalMCP(t *testing.T) {
	withProvider(t, testKimi("credentials.json"))
	home := t.TempDir()
	t.Setenv("HOME", home)
	writeFiles(t, home, ".kimi/credentials.json", ".kimi/mcp.json", ".kimi/config.toml")
	o := ExecOptions{Dir: t.TempDir(), Sandbox: testSandbox}
	_, cleanup, err := prepareScratch(&o, "kimi")
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup(true)
	// The CLI runs on the account's own folder, with its MCP servers hidden
	// and nothing copied.
	if o.CLIPaths.ConfigHome != filepath.Join(home, ".kimi") {
		t.Fatalf("config home %q", o.CLIPaths.ConfigHome)
	}
	if !slices.Contains(o.CLIPaths.Hidden, filepath.Join(home, ".kimi", "mcp.json")) {
		t.Fatalf("personal MCP config readable: %v", o.CLIPaths.Hidden)
	}
	if got := files(t, filepath.Join(o.Dir, ".cli-home")); len(got) != 0 {
		t.Fatalf("sign-in copied: %v", got)
	}
}

func TestScratchACPSignedOutStillStarts(t *testing.T) {
	withProvider(t, testKimi("credentials.json"))
	t.Setenv("HOME", t.TempDir())
	o := ExecOptions{Dir: t.TempDir(), Sandbox: testSandbox}
	_, cleanup, err := prepareScratch(&o, "kimi")
	if err != nil {
		t.Fatal(err)
	}
	cleanup(true)
}

func TestScratchACPGuestUsesGuestHome(t *testing.T) {
	withProvider(t, testKimi("credentials.json"))
	t.Setenv("HOME", t.TempDir())
	guest := t.TempDir()
	o := ExecOptions{Dir: t.TempDir(), Sandbox: testSandbox, Guest: true, ConfigHome: guest}
	_, cleanup, err := prepareScratch(&o, "kimi")
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup(true)
	if o.CLIPaths.ConfigHome != guest || !slices.Equal(o.CLIPaths.Write, []string{guest}) {
		t.Fatalf("config home %q, write %v", o.CLIPaths.ConfigHome, o.CLIPaths.Write)
	}
}

func TestACPSkillsGoToTheProviderFolder(t *testing.T) {
	withProvider(t, testKimi())
	t.Setenv("HOME", t.TempDir())
	staged := t.TempDir()
	writeFiles(t, staged, "lyk-a/SKILL.md")
	o := ExecOptions{Dir: t.TempDir(), Sandbox: testSandbox, SkillsFrom: staged}
	_, cleanup, err := prepareScratch(&o, "kimi")
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup(true)
	if _, err := os.Stat(filepath.Join(o.Dir, ".kimi", "skills", "lyk-a", "SKILL.md")); err != nil {
		t.Fatal(err)
	}
}

func TestACPSkillsWithoutFolderGoThroughTheDoor(t *testing.T) {
	p := testKimi()
	p.SkillsDir = ""
	withProvider(t, p)
	t.Setenv("HOME", t.TempDir())
	staged := t.TempDir()
	writeFiles(t, staged, "lyk-a/SKILL.md")
	o := ExecOptions{Dir: t.TempDir(), Sandbox: testSandbox, SkillsFrom: staged}
	_, cleanup, err := prepareScratch(&o, "kimi")
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup(true)
	for _, dir := range []string{".kimi", ".agents", ".claude"} {
		if _, err := os.Stat(filepath.Join(o.Dir, dir)); !os.IsNotExist(err) {
			t.Errorf("%s written: %v", dir, err)
		}
	}
}

func TestRegistryPathsStayInHome(t *testing.T) {
	for _, p := range Providers {
		for _, rel := range slices.Concat([]string{p.ConfigDir, p.SkillsDir}, p.SignIn, p.Hidden, p.State) {
			if filepath.IsAbs(rel) || rel != "" && rel != filepath.Clean(rel) || slices.Contains(strings.Split(rel, "/"), "..") {
				t.Errorf("%s: path %q leaves its folder", p.Key, rel)
			}
		}
		for _, name := range p.SignIn {
			if slices.Contains(p.Hidden, filepath.Join(p.ConfigDir, name)) {
				t.Errorf("%s: sign-in %s is hidden", p.Key, name)
			}
		}
	}
}

func TestPersonalACPHomeVariablesAreFiltered(t *testing.T) {
	t.Setenv("KIMI_CODE_HOME", "/real/kimi")
	t.Setenv("COPILOT_HOME", "/real/copilot")
	t.Setenv("HERMES_TUI_GATEWAY_URL", "http://real")
	t.Setenv("HERMES_RUNTIME_DIR", "/real/hermes")
	for _, entry := range childEnv(ExecOptions{}, "") {
		if entry == "KIMI_CODE_HOME=/real/kimi" || entry == "COPILOT_HOME=/real/copilot" || entry == "HERMES_TUI_GATEWAY_URL=http://real" || entry == "HERMES_RUNTIME_DIR=/real/hermes" {
			t.Fatalf("personal home kept: %s", entry)
		}
	}
}

const hermesOwnerConfig = "model:\n  provider: openrouter\n  default: x\n  base_url: https://openrouter.ai/api/v1\nmcp_servers:\n  gh:\n    command: gh-mcp\nplatform_toolsets:\n  telegram: [web]\n"

func writeHermesOwner(t *testing.T, root, config string) {
	t.Helper()
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "config.yaml"), []byte(config), 0644); err != nil {
		t.Fatal(err)
	}
	env := "# keys\nexport OPENROUTER_API_KEY=a\nGITHUB_TOKEN=b\n\nTELEGRAM_BOT_TOKEN=c\n"
	if err := os.WriteFile(filepath.Join(root, ".env"), []byte(env), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestStageHermesGuestTrims(t *testing.T) {
	owner := filepath.Join(t.TempDir(), ".hermes")
	writeHermesOwner(t, owner, hermesOwnerConfig)
	home := filepath.Join(t.TempDir(), "guest")
	if err := stageHermesGuest(owner, home); err != nil {
		t.Fatal(err)
	}
	if got := files(t, home); !slices.Equal(got, []string{filepath.Join(".hermes", ".env"), filepath.Join(".hermes", "config.yaml")}) {
		t.Fatalf("guest files %v", got)
	}
	var config map[string]map[string]any
	b, err := os.ReadFile(filepath.Join(home, ".hermes", "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := yaml.Unmarshal(b, &config); err != nil {
		t.Fatal(err)
	}
	want := map[string]map[string]any{"model": {"provider": "openrouter", "default": "x", "base_url": "https://openrouter.ai/api/v1"}}
	if !reflect.DeepEqual(config, want) {
		t.Fatalf("guest config %v", config)
	}
	if b, err := os.ReadFile(filepath.Join(home, ".hermes", ".env")); err != nil || string(b) != "OPENROUTER_API_KEY=a\n" {
		t.Fatalf("guest .env %q %v", b, err)
	}
	for _, name := range []string{".env", "config.yaml"} {
		if st, err := os.Stat(filepath.Join(home, ".hermes", name)); err != nil || st.Mode().Perm() != 0600 {
			t.Fatalf("%s: %v %v", name, st, err)
		}
	}
}

func TestStageHermesGuestRefusesOAuth(t *testing.T) {
	for _, provider := range []string{"nous", "openai-codex", "auto", "custom", "bedrock"} {
		owner := filepath.Join(t.TempDir(), ".hermes")
		writeHermesOwner(t, owner, "model:\n  provider: "+provider+"\n  default: x\n")
		home := filepath.Join(t.TempDir(), "guest")
		err := stageHermesGuest(owner, home)
		if err == nil || err.Error() != "CLI sign-in cannot be lent on a shared machine" {
			t.Fatalf("%s: got %v", provider, err)
		}
		if _, err := os.Lstat(home); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("%s: wrote the guest home: %v", provider, err)
		}
	}
	// A provider whose key is not in .env has nothing to lend either: a
	// subscription token and a base URL are not keys.
	owner := filepath.Join(t.TempDir(), ".hermes")
	writeHermesOwner(t, owner, "model:\n  provider: anthropic\n")
	if err := os.WriteFile(filepath.Join(owner, ".env"), []byte("CLAUDE_CODE_OAUTH_TOKEN=sk-ant-oat01-x\nANTHROPIC_BASE_URL=https://example.test\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(t.TempDir(), "guest")
	if err := stageHermesGuest(owner, home); err == nil || err.Error() != "CLI sign-in cannot be lent on a shared machine" {
		t.Fatalf("anthropic without a key: %v", err)
	}
	if _, err := os.Lstat(home); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("anthropic without a key wrote the guest home: %v", err)
	}
}

func TestPrepareGuestHomeHermesCopiesNoSkills(t *testing.T) {
	owner := t.TempDir()
	root := filepath.Join(owner, ".hermes")
	writeHermesOwner(t, root, hermesOwnerConfig)
	writeFiles(t, root, "auth.json", "SOUL.md", "skills/a/SKILL.md", "memories/MEMORY.md", "plugins/p/plugin.yaml")
	guest := filepath.Join(t.TempDir(), "guest")
	if err := PrepareGuestHome("hermes", root, guest); err != nil {
		t.Fatal(err)
	}
	if got := files(t, guest); !slices.Equal(got, []string{filepath.Join(".hermes", ".env"), filepath.Join(".hermes", "config.yaml")}) {
		t.Fatalf("guest files %v", got)
	}
	// The active profile is what gets lent.
	profile := filepath.Join(root, "profiles", "work")
	writeHermesOwner(t, profile, strings.Replace(hermesOwnerConfig, "default: x", "default: work-model", 1))
	if err := os.WriteFile(filepath.Join(root, "active_profile"), []byte("work\n"), 0600); err != nil {
		t.Fatal(err)
	}
	guest = filepath.Join(t.TempDir(), "guest")
	if err := PrepareGuestHome("hermes", root, guest); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(guest, ".hermes", "config.yaml")); err != nil || !strings.Contains(string(b), "default: work-model") {
		t.Fatalf("lent config %q %v", b, err)
	}
}

// fakeHermesInstall lays out an installed Hermes under owner as upstream's
// installer does, with python as the committed generation's interpreter.
// It returns the checkout and the generation, both resolved.
func fakeHermesInstall(t *testing.T, owner, python string) (string, string) {
	t.Helper()
	root := filepath.Join(owner, ".hermes")
	checkout := filepath.Join(root, "hermes-agent")
	if err := os.MkdirAll(checkout, 0o700); err != nil {
		t.Fatal(err)
	}
	checkout, _ = filepath.EvalSymlinks(checkout)
	sum := sha256.Sum256([]byte(checkout))
	state := filepath.Join(root, "installs", hex.EncodeToString(sum[:])[:16])
	gen := filepath.Join(state, "environments", "g1", "venv")
	if err := os.MkdirAll(filepath.Join(gen, "bin"), 0o700); err != nil {
		t.Fatal(err)
	}
	gen, _ = filepath.EvalSymlinks(gen)
	if err := os.WriteFile(filepath.Join(gen, "pyvenv.cfg"), []byte("home = /x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(python, filepath.Join(gen, "bin", "python")); err != nil {
		t.Fatal(err)
	}
	facts, _ := json.Marshal(map[string]any{"packages": map[string]any{"venv": map[string]any{"environment": gen}}})
	if err := os.WriteFile(filepath.Join(state, "facts.json"), facts, 0o600); err != nil {
		t.Fatal(err)
	}
	return checkout, gen
}
