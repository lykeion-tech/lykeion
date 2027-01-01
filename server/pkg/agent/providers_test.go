package agent

import (
	"errors"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestProvidersDeriveHarnesses(t *testing.T) {
	for _, p := range Providers {
		if Harnesses[p.Key] != p.Bin || !ReadOnlyHarnesses[p.Key] {
			t.Fatalf("%s: Harnesses=%q ReadOnly=%v, want %q true", p.Key, Harnesses[p.Key], ReadOnlyHarnesses[p.Key], p.Bin)
		}
	}
	if Harnesses["claude"] != "claude" || Harnesses["codex"] != "codex" || len(Harnesses) != len(Providers) {
		t.Fatalf("Harnesses = %v", Harnesses)
	}
}

func TestACPProvidersHaveLaunchArgs(t *testing.T) {
	needsAutoApprove := map[string]bool{}
	for _, p := range Providers {
		if p.Protocol != ProtocolACP {
			continue
		}
		if p.Bin == "" || len(p.Args) == 0 {
			t.Fatalf("%s: Bin=%q Args=%v", p.Key, p.Bin, p.Args)
		}
		for _, bad := range []string{"--yolo", "-y", "--trust-all-tools", "--always-approve"} {
			if slices.Contains(p.Args, bad) && !needsAutoApprove[p.Key] {
				t.Fatalf("%s passes %s", p.Key, bad)
			}
		}
	}
}

func TestNewACP(t *testing.T) {
	b, err := New("kimi", "/bin/kimi")
	if a, ok := b.(ACP); err != nil || !ok || a.Provider.Key != "kimi" || a.Bin != "/bin/kimi" {
		t.Fatalf("kimi: %#v %v", b, err)
	}
	b, err = New("antigravity", "/bin/agy")
	if a, ok := b.(ACP); err != nil || !ok || !reflect.DeepEqual(a.Provider.Args, []string{"acp"}) {
		t.Fatalf("antigravity: %#v %v", b, err)
	}
	if _, err := New("cursor", "x"); !errors.Is(err, ErrHarnessRemoved) || strings.Contains(err.Error(), "Antigravity") {
		t.Fatalf("cursor: %v", err)
	}
	if _, err := New("nope", "x"); err == nil || errors.Is(err, ErrHarnessRemoved) {
		t.Fatalf("nope: %v", err)
	}
	if !IsACP("kimi") || IsACP("claude") || IsACP("nope") {
		t.Fatal("IsACP")
	}
}

func TestAntigravityEntry(t *testing.T) {
	p, ok := ProviderByKey("antigravity")
	if !ok || p.Bin != "agy" || p.SkillsDir != ".agents/skills" || len(p.SignIn) != 0 {
		t.Fatalf("entry: %+v", p)
	}
	for _, bad := range []string{"--dangerously-skip-permissions", "--sandbox"} {
		if slices.Contains(p.Args, bad) {
			t.Fatalf("passes %s", bad)
		}
	}
	for _, want := range []string{".gemini/config/skills", ".gemini/config/plugins", ".gemini/antigravity-cli/skills", ".gemini/skills"} {
		if !slices.Contains(p.Hidden, want) {
			t.Fatalf("Hidden %v lacks %s", p.Hidden, want)
		}
	}
}

func TestProviderKeysMatchTS(t *testing.T) {
	src, err := os.ReadFile("../../../packages/providers.ts")
	if err != nil {
		t.Fatal(err)
	}
	var got, want []string
	for _, m := range regexp.MustCompile(`key:\s*'([^']+)'`).FindAllStringSubmatch(string(src), -1) {
		got = append(got, m[1])
	}
	for _, p := range Providers {
		want = append(want, p.Key)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("TS keys %v, Go keys %v", got, want)
	}
}

func TestGrokEntry(t *testing.T) {
	p, ok := ProviderByKey("grok")
	hidden := []string{".claude", ".claude.json", ".agents"}
	for _, name := range []string{"rules", "skills", "skills-cursor", "commands", "agents", "plugins", "projects", "chats", "mcp.json", "hooks.json", "AGENTS.md"} {
		hidden = append(hidden, ".cursor/"+name)
	}
	if !ok || p.Name != "Grok Build" || p.MinVersion != "2.0.0" || !slices.Equal(p.Hidden, hidden) || p.Bin != "grok" || !slices.Equal(p.Args, []string{"--no-plan", "--no-subagents", "--no-memory", "agent", "--no-leader", "stdio"}) ||
		p.ConfigDir != ".grok" || !slices.Equal(p.SignIn, []string{"auth.json"}) || !p.LateStatus || len(p.State) != 0 {
		t.Fatalf("grok entry: %+v", p)
	}
	if _, err := New("cursor", "x"); !errors.Is(err, ErrHarnessRemoved) {
		t.Fatalf("cursor: %v", err)
	}
	for _, k := range []string{"GROK_HOME", "GROK_AUTH_PATH", "GROK_AUTH", "GROK_CONFIG", "GROK_CONFIG_PATH", "GROK_AGENT"} {
		if !filteredEnvKey(k) {
			t.Errorf("%s is not filtered", k)
		}
	}
}

func TestHermesEntry(t *testing.T) {
	p, ok := ProviderByKey("hermes")
	if !ok || !slices.Equal(p.Args, []string{"acp"}) || p.ConfigDir != ".hermes" || !IsACP("hermes") {
		t.Fatalf("hermes entry: %+v", p)
	}
}
