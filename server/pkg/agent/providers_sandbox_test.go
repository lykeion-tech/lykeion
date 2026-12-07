package agent

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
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
	return Provider{Key: "kimi", Name: "Kimi Code", Bin: "kimi", Protocol: ProtocolACP, Args: []string{"acp"}, ConfigDir: ".kimi", SignIn: signIn, Hidden: []string{".kimi/history"}, SkillsDir: ".kimi/skills"}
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

func TestSandboxPathsACP(t *testing.T) {
	withProvider(t, testKimi("credentials.json"))
	home, run := t.TempDir(), t.TempDir()
	writeFiles(t, home, ".kimi/history/a.jsonl", ".kimi/mcp.json", ".kimi/credentials.json")
	p, err := SandboxPaths("kimi", home, run, "", "darwin")
	if err != nil {
		t.Fatal(err)
	}
	private := filepath.Join(run, ".cli-home")
	if p.ConfigHome != private || !slices.Equal(p.Write, []string{private}) {
		t.Fatalf("config home %q, write %v", p.ConfigHome, p.Write)
	}
	for _, want := range []string{".kimi/history", ".kimi/mcp.json", ".kimi/credentials.json"} {
		if !slices.Contains(p.Hidden, filepath.Join(home, want)) {
			t.Errorf("%s not hidden: %v", want, p.Hidden)
		}
	}
	if !p.Keychain {
		t.Error("macOS keychain sign-in refused")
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
	if o.CLIPaths.ConfigHome != filepath.Join(o.Dir, ".cli-home") {
		t.Fatalf("config home %q", o.CLIPaths.ConfigHome)
	}
	if got := files(t, o.CLIPaths.ConfigHome); !slices.Equal(got, []string{filepath.Join(".kimi", "credentials.json")}) {
		t.Fatalf("run config home holds %v", got)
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

func TestACPHomeEnvPointsAtTheRunHome(t *testing.T) {
	env := acpHomeEnv([]string{"HOME=/real", "XDG_CONFIG_HOME=/real/.config", "PATH=/bin"}, "/run/.cli-home")
	for _, want := range []string{"HOME=/run/.cli-home", "XDG_CONFIG_HOME=/run/.cli-home/.config", "XDG_DATA_HOME=/run/.cli-home/.local/share", "XDG_STATE_HOME=/run/.cli-home/.local/state", "PATH=/bin"} {
		if !slices.Contains(env, want) {
			t.Errorf("missing %s in %v", want, env)
		}
	}
	if slices.Contains(env, "HOME=/real") || slices.Contains(env, "XDG_CONFIG_HOME=/real/.config") {
		t.Fatalf("real home kept: %v", env)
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
