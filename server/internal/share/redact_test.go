package share

import (
	"encoding/json"
	"strings"
	"testing"
)

const skillDir = "/private/var/folders/m0/v4ppt1zx44lcjjqn2zbyjgrm0000gn/T/lykeion-501-desktop-packaged-app.lykeion.tech-31ff55dc7d12-d53697e1da5950a7-workspaces/6bde12c5-d3c7-475c-bc11-df8d35db1638-2/.claude/skills/lyk-evidence-brief"

func TestRedactHostPaths(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"Base directory for this skill: " + skillDir, "Base directory for this skill: .claude/skills/lyk-evidence-brief"},
		{"wrote /Users/diego/notes.md and /home/runner/work/out.csv", "wrote [local path] and [local path]"},
		{"see /tmp/lyk-run-123/results.json.", "see [local path]."},
		{"saved (" + skillDir + ")", "saved (.claude/skills/lyk-evidence-brief)"},
		{"see https://example.com/Users/paper and doi.org/home/x", "see https://example.com/Users/paper and doi.org/home/x"},
		{"relative results/out.csv and /api/cards stay", "relative results/out.csv and /api/cards stay"},
		{"Linux root /tmp/lykeion-1000-workspaces/6bde12c5-d3c7-475c-bc11-df8d35db1638-1/notes/a.md", "Linux root notes/a.md"},
	} {
		if got := RedactHostPaths(c.in); got != c.want {
			t.Errorf("RedactHostPaths(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestRedactSnapshotDropsSkillLoadsAndPaths(t *testing.T) {
	skill := "Base directory for this skill: " + skillDir + "\n\n# The evidence brief\n\nWrite the answer in this order"
	raw, _ := json.Marshal(map[string]any{
		"version": 1, "kind": "study", "title": "Drift study",
		"runs": []any{map[string]any{
			"stage": "grounding", "role": "leader",
			"entries": []any{
				map[string]any{"type": "text", "text": skill},
				map[string]any{"type": "steps", "titles": []string{"Read " + skillDir + "/SKILL.md", "Run a Python script"}},
				map[string]any{"type": "text", "text": "Saved to /Users/diego/out.md. The effect holds."},
			},
			"finding": "See /home/diego/finding.md",
		}},
		"messages": []any{map[string]any{"kind": "reply", "body": "in /tmp/x/y"}},
	})
	out, err := RedactSnapshot(raw)
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	for _, leak := range []string{"/private/var/folders", "var/folders", "/Users/diego", "/home/diego", "/tmp/x", "Base directory for this skill", "Write the answer in this order"} {
		if strings.Contains(s, leak) {
			t.Errorf("public snapshot holds %q: %s", leak, s)
		}
	}
	for _, keep := range []string{"The effect holds.", "Run a Python script", ".claude/skills/lyk-evidence-brief/SKILL.md", "Drift study"} {
		if !strings.Contains(s, keep) {
			t.Errorf("public snapshot lost %q: %s", keep, s)
		}
	}
	clean := []byte(`{"version":1,"kind":"study","title":"t","runs":[{"entries":[{"type":"text","text":"Fine."}]}]}`)
	if got, err := RedactSnapshot(clean); err != nil || string(got) != string(clean) {
		t.Errorf("clean snapshot changed: %s %v", got, err)
	}
}
