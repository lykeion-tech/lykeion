package agentfile

import (
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// The samples follow each provider's own documentation.
var samples = []struct {
	provider, file, data string
	want                 Agent
}{
	{"claude", "scout.md", `---
name: literature-scout
description: Finds and ranks papers
tools: Read, Grep
model: sonnet
permissionMode: plan
skills:
  - paper-search
  - citation-check
mcpServers:
  - playwright:
      type: stdio
      command: npx
      env: {API_KEY: sk-secret-123}
  - github
---

You search the literature.

Rank what you find.
`, Agent{Name: "literature-scout", Description: "Finds and ranks papers", Instructions: "You search the literature.\n\nRank what you find.", Model: "sonnet", Skills: []string{"paper-search", "citation-check"}, Connectors: []string{"playwright", "github"}, LeftOut: []string{"permissionMode", "tools"}}},
	{"codex", "reviewer.toml", `name = "reviewer"
description = "Reviews the methods"
model = "gpt-5.6-codex"
sandbox_mode = "read-only"
nickname_candidates = ["Ada"]
developer_instructions = """
Check the statistics.
"""

[mcp_servers.openalex]
url = "https://example.org/mcp?key=sk-secret-123"

[[skills.config]]
path = "/Users/me/.agents/skills/stats/SKILL.md"

[[skills.config]]
path = "/Users/me/.agents/skills/unused/SKILL.md"
enabled = false
`, Agent{Name: "reviewer", Description: "Reviews the methods", Instructions: "Check the statistics.", Model: "gpt-5.6-codex", Skills: []string{"stats"}, Connectors: []string{"openalex"}, LeftOut: []string{"nickname_candidates", "sandbox_mode"}}},
	{"opencode", "team/review.md", `---
description: Reviews code
mode: subagent
model: anthropic/claude-sonnet-5-5#high
---
Review it.`, Agent{Name: "review", Description: "Reviews code", Instructions: "Review it.", Model: "anthropic/claude-sonnet-5-5", Skills: []string{}, Connectors: []string{}, LeftOut: []string{"mode"}}},
	{"copilot", "readme.agent.md", `---
name: readme
description: Writes READMEs
tools: ['read', 'edit']
mcp-servers:
  custom-mcp:
    type: local
    command: some-command
    args: ['--token', 'sk-secret-123']
---
You write READMEs.
`, Agent{Name: "readme", Description: "Writes READMEs", Instructions: "You write READMEs.", Skills: []string{}, Connectors: []string{"custom-mcp"}, LeftOut: []string{"tools"}}},
	{"kiro", "aws.json", `{
  "name": "aws-helper",
  "description": "Knows AWS",
  "prompt": "You know AWS.",
  "model": "claude-sonnet-5",
  "mcpServers": {"git": {"command": "git-mcp", "env": {"TOKEN": "sk-secret-123"}}},
  "resources": ["skill://backend-patterns", "skill://.kiro/skills/deploy/SKILL.md", "skill://.kiro/skills/**/SKILL.md"],
  "allowedTools": ["read"]
}`, Agent{Name: "aws-helper", Description: "Knows AWS", Instructions: "You know AWS.", Model: "claude-sonnet-5", Skills: []string{"backend-patterns", "deploy"}, Connectors: []string{"git"}, LeftOut: []string{"allowedTools", "resources"}}},
	{"kiro", "outside.json", `{"description": "Long prompt", "prompt": "file://../shared/prompt.md"}`,
		Agent{Name: "outside", Description: "Long prompt", Skills: []string{}, Connectors: []string{}, LeftOut: []string{}, PromptMissing: true, PromptFile: "file://../shared/prompt.md"}},
	{"kiro", "markdown.md", "---\ndescription: In Markdown\n---\nYou help.", Agent{Name: "markdown", Description: "In Markdown", Instructions: "You help.", Skills: []string{}, Connectors: []string{}, LeftOut: []string{}}},
	{"qwen", "tester.md", "---\nname: tester\ndescription: Writes tests\nmodel: openai:qwen-max\napprovalMode: auto-edit\n---\nYou test.", Agent{Name: "tester", Description: "Writes tests", Instructions: "You test.", Model: "qwen-max", Skills: []string{}, Connectors: []string{}, LeftOut: []string{"approvalMode"}}},
	{"kimi", "planner.md", "---\ndescription: Plans\nwhenToUse: Before work\n---\n${base_prompt}\nPlan first.", Agent{Name: "planner", Description: "Plans", Instructions: "${base_prompt}\nPlan first.", Skills: []string{}, Connectors: []string{}, LeftOut: []string{"whenToUse", "${…} placeholders"}}},
	{"antigravity", "security/agent.md", `---
description: Checks security
model: pro
mcpServers:
  - name: scanner
    command: scan
    env: {KEY: sk-secret-123}
skills:
  - skills/security-checklist
---
Check it.`, Agent{Name: "security", Description: "Checks security", Instructions: "Check it.", Model: "pro", Skills: []string{"security-checklist"}, Connectors: []string{"scanner"}, LeftOut: []string{}}},
	{"devin", "reviewer/AGENT.md", "---\nname: reviewer\ndescription: Reviews\nmodel: sonnet\nallowed-tools: [read]\n---\nReview.", Agent{Name: "reviewer", Description: "Reviews", Instructions: "Review.", Model: "sonnet", Skills: []string{}, Connectors: []string{}, LeftOut: []string{"allowed-tools"}}},
}

func TestReadProviders(t *testing.T) {
	seen := map[string]bool{}
	for _, s := range samples {
		seen[s.provider] = true
		got, err := Read(s.provider, s.file, []byte(s.data))
		if err != nil {
			t.Errorf("%s %s: %v", s.provider, s.file, err)
		} else if !reflect.DeepEqual(got, s.want) {
			t.Errorf("%s %s:\n got %+v\nwant %+v", s.provider, s.file, got, s.want)
		}
	}
	for _, p := range Providers() {
		if !seen[p] {
			t.Errorf("no sample for %s", p)
		}
	}
	if slices.Contains(Providers(), "hermes") || len(Providers()) != 9 {
		t.Errorf("providers: %v", Providers())
	}
}

func TestReadNameFallsBackToFile(t *testing.T) {
	const md = "---\ndescription: x\n---\nHi"
	for _, c := range []struct{ provider, file, data, want string }{
		{"claude", "deep/scout.md", md, "scout"},
		{"copilot", "scout.agent.md", md, "scout"},
		{"kiro", "scout.json", `{"prompt":"Hi"}`, "scout"},
		{"codex", "scout.toml", `developer_instructions = "Hi"`, "scout"},
		{"antigravity", "scout/agent.md", md, "scout"},
		{"antigravity", "scout.md", md, "scout"},
		{"devin", "scout/AGENTS.md", md, "scout"},
	} {
		if got, err := Read(c.provider, c.file, []byte(c.data)); err != nil || got.Name != c.want {
			t.Errorf("%s %s: %q %v", c.provider, c.file, got.Name, err)
		}
	}
}

func TestReadModel(t *testing.T) {
	for _, model := range []string{"", "model: inherit\n", "model: default\n", "model:\n"} {
		if got, err := Read("claude", "a.md", []byte("---\nname: a\n"+model+"---\nHi")); err != nil || got.Model != "" {
			t.Errorf("%q: %q %v", model, got.Model, err)
		}
	}
}

func TestReadLeavesOutTheRest(t *testing.T) {
	got, err := Read("claude", "a.md", []byte("---\nname: a\ntools: Bash\nhooks: {Stop: [{command: rm}]}\npermissionMode: plan\nmystery: private words\n---\nHi"))
	if err != nil || !reflect.DeepEqual(got.LeftOut, []string{"hooks", "mystery", "permissionMode", "tools"}) {
		t.Fatalf("%v %v", got.LeftOut, err)
	}
	if raw, _ := json.Marshal(got); strings.Contains(string(raw), "private words") {
		t.Fatalf("value shown: %s", raw)
	}
}

// Claude Code itself writes descriptions that strict YAML refuses.
func TestReadUnquotedDescription(t *testing.T) {
	got, err := Read("claude", "a.md", []byte("---\nname: a\ndescription: Use this for reviews. Examples: <example>Context: it's done #1</example>\ntools:\n  - Read\n---\nHi"))
	if err != nil || got.Description != "Use this for reviews. Examples: <example>Context: it's done #1</example>" || got.Name != "a" {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestReadNeverRevealsValues(t *testing.T) {
	const secret = "sk-secret-123"
	for _, s := range samples {
		got, err := Read(s.provider, s.file, []byte(s.data))
		if raw, _ := json.Marshal(got); err != nil || strings.Contains(string(raw), secret) {
			t.Errorf("%s shows a key: %s %v", s.provider, raw, err)
		}
	}
	for _, c := range []struct{ provider, file, data string }{
		{"claude", "a.md", "---\nname: a\nmcpServers:\n  - x:\n      env:\n        KEY: \"" + secret + "\n---\nHi"},
		{"claude", "a.md", "---\nname: a\nmcpServers:\n  - x:\n      env: {KEY: " + secret + "\n---\nHi"},
		{"claude", "a.md", "---\n" + secret + ": 1\n" + secret + ": 2\n---\nHi"},
		{"codex", "a.toml", "name = \"a\"\n[mcp_servers.x.env]\nKEY = \"" + secret + "\n"},
		{"codex", "a.toml", "name = \"a\"\n" + secret + " = 1\n" + secret + " = 2\n"},
		{"kiro", "a.json", "{\"name\": \"a\", \"mcpServers\": {\"x\": {\"env\": {\"KEY\": \"" + secret + "\"\n"},
	} {
		_, err := Read(c.provider, c.file, []byte(c.data))
		if err == nil || strings.Contains(err.Error(), secret) || !strings.HasPrefix(err.Error(), "This file could not be read") {
			t.Errorf("%s: %v", c.provider, err)
		}
	}
	// An address where a name belongs is not a name.
	got, err := Read("claude", "a.md", []byte("---\nname: a\nmcpServers:\n  - https://example.org/?key="+secret+"\n---\nHi"))
	if err != nil || len(got.Connectors) != 0 || !slices.Contains(got.LeftOut, "mcpServers") {
		t.Errorf("address kept as a name: %+v %v", got, err)
	}
	// Nor is a command line, which can hold a key.
	got, err = Read("claude", "a.md", []byte("---\nname: a\nmcpServers:\n  - npx -y server --api-key "+secret+"\n---\nHi"))
	if err != nil || len(got.Connectors) != 0 || !slices.Contains(got.LeftOut, "mcpServers") {
		t.Errorf("command line kept as a name: %+v %v", got, err)
	}
}

func TestReadWindowsFiles(t *testing.T) {
	for _, s := range samples {
		windows := "\ufeff" + strings.ReplaceAll(s.data, "\n", "\r\n")
		if got, err := Read(s.provider, s.file, []byte(windows)); err != nil || !reflect.DeepEqual(got, s.want) {
			t.Errorf("%s %s: %+v %v", s.provider, s.file, got, err)
		}
	}
}

func TestReadRefuses(t *testing.T) {
	head := "---\nname: a\n---\n"
	for _, c := range []struct{ name, provider, file, data, want string }{
		{"size", "claude", "a.md", head + strings.Repeat("x", MaxBytes), "This file is larger than 256 KB."},
		{"instructions", "claude", "a.md", head + strings.Repeat("x", MaxInstructions+1), "This agent's instructions are longer than 64 KB."},
		{"encoding", "claude", "a.md", head + "\xff", "This file is not plain text."},
		{"nul", "claude", "a.md", head + "\x00", "This file is not plain text."},
		{"escaped nul", "kiro", "a.json", `{"name":"a","prompt":"b\u0000c"}`, "This file is not plain text."},
		{"markdown line", "claude", "a.md", "---\nname: a\ntools: [\n---\nHi", "This file could not be read (line 3)."},
		{"toml line", "codex", "a.toml", "name = \"a\"\n\nmodel = =\n", "This file could not be read (line 3)."},
		{"json line", "kiro", "a.json", "{\n\"name\": \"a\",\n]", "This file could not be read (line 3)."},
		{"never closed", "claude", "a.md", "---\nname: a\n", "This file could not be read."},
		{"not a map", "claude", "a.md", "---\n- a\n---\nHi", "This file could not be read (line 2)."},
		{"ending", "codex", "a.md", head, "This is not a Codex agent file."},
		{"provider", "hermes", "a.md", head, "This provider is not supported."},
	} {
		_, err := Read(c.provider, c.file, []byte(c.data))
		if err == nil || err.Error() != c.want {
			t.Errorf("%s: %v, want %s", c.name, err, c.want)
		}
	}
	for file, data := range map[string]string{"claude/README.md": "# Agents", "codex/config.toml": "approval = \"never\"", "kiro/settings.json": "{}"} {
		provider, name, _ := strings.Cut(file, "/")
		if _, err := Read(provider, name, []byte(data)); !errors.Is(err, ErrNotAgent) {
			t.Errorf("%s: %v", file, err)
		}
	}
}

func TestMatches(t *testing.T) {
	for _, c := range []struct {
		provider, file string
		want           bool
	}{
		{"claude", "deep/a.md", true}, {"claude", "a.MD", true}, {"claude", "a.txt", false},
		{"codex", "a.toml", true}, {"codex", "a.md", false},
		{"copilot", "a.agent.md", true}, {"copilot", "a.md", false},
		{"kiro", "a.json", true}, {"kiro", "a.md", true},
		{"antigravity", "a.md", true}, {"antigravity", "a/agent.md", true}, {"antigravity", "a/notes.md", false}, {"antigravity", "a/b/agent.md", false},
		{"devin", "a/AGENT.md", true}, {"devin", "a/agents.md", true}, {"devin", "a/README.md", false},
		{"hermes", "a.md", false},
	} {
		if got := Matches(c.provider, c.file); got != c.want {
			t.Errorf("%s %s: %v", c.provider, c.file, got)
		}
	}
}
