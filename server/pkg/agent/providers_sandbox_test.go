package agent

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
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

func TestOpenCodeMCPOff(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{`{"model":"x","provider":{"a":{}},"mcp":{"jira":{"type":"local","command":["j"]},"web":{"type":"remote","url":"u"}}}`, `{"mcp":{"jira":{"enabled":false},"web":{"enabled":false}}}`},
		{`{"model":"x"}`, ``},
		{`{"mcp":{}}`, ``},
	} {
		got, err := openCodeMCPOff([]byte(c.in))
		if err != nil || got != c.want {
			t.Errorf("%s: got %q, %v; want %q", c.in, got, err, c.want)
		}
	}
	if _, err := openCodeMCPOff([]byte(`{"mcp": // comment`)); err == nil {
		t.Error("unparsable config accepted")
	}
}

func TestACPEnvTurnsOffPersonalMCP(t *testing.T) {
	home := t.TempDir()
	writeFiles(t, home, ".config/opencode/opencode.json")
	if err := os.WriteFile(filepath.Join(home, ".config/opencode/opencode.json"), []byte(`{"mcp":{"jira":{"type":"local"}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	p, _ := ProviderByKey("opencode")
	env, err := acpEnv(p, filepath.Join(home, ".config/opencode"))
	if err != nil || !slices.Equal(env, []string{`OPENCODE_CONFIG_CONTENT={"mcp":{"jira":{"enabled":false}}}`}) {
		t.Fatalf("env %v, %v", env, err)
	}
	// A config OpenCode reads that can't be checked refuses the run.
	if err := os.WriteFile(filepath.Join(home, ".config/opencode/opencode.jsonc"), []byte(`{}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := acpEnv(p, filepath.Join(home, ".config/opencode")); err == nil {
		t.Fatal("opencode.jsonc accepted")
	}
	if env, err := acpEnv(testKimi(), filepath.Join(home, ".kimi")); err != nil || len(env) != 0 {
		t.Fatalf("kimi env %v, %v", env, err)
	}
}

func TestQwenAllowsOnlyTheDoor(t *testing.T) {
	p, _ := ProviderByKey("qwen")
	if !slices.Equal(p.Args, []string{"--acp", "--allowed-mcp-server-names", "lyk_door"}) {
		t.Fatalf("qwen args %v", p.Args)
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
	for key, want := range map[string]bool{"claude": true, "codex": true, "kimi": true, "keyring": false, "nope": false, "grok": true, "devin": true, "hermes": true, "antigravity": false, "copilot": false} {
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
	for _, entry := range childEnv(ExecOptions{}, "") {
		if entry == "KIMI_CODE_HOME=/real/kimi" || entry == "COPILOT_HOME=/real/copilot" {
			t.Fatalf("personal home kept: %s", entry)
		}
	}
}
