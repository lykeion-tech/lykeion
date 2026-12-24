package daemon

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"lykeion/server/pkg/agent"
)

// A fallback answer carries whole skills. A CLI that reads the skill from its
// skills folder gets only a pointer to the placed folder; a CLI without a
// skills folder, and any Jev-routed answer, keeps the sections.
func TestFallbackSkillsAreShortForSkillsFolderCLIs(t *testing.T) {
	folder := skillTar(t, map[string]string{"SKILL.md": "---\nname: rdkit\ndescription: d\n---\n## Usage\nFULL-SECTION-TEXT\n"})
	fallback := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"skills":   []any{map[string]any{"name": "rdkit", "sections": []any{map[string]string{"heading": "Usage", "text": "FULL-SECTION-TEXT"}}, "folder": folder}},
			"tools":    []any{},
			"fallback": fallback,
		})
	}))
	t.Cleanup(srv.Close)

	ask := func(t *testing.T, harness string) (string, string) {
		dir := t.TempDir()
		d := &Door{Server: srv.URL, RunToken: "ltk_run", CallToken: "ltk_call", Harness: harness,
			Child: func() agent.ExecOptions { return agent.ExecOptions{Dir: dir} }}
		must(t, d.Start())
		defer d.Close()
		req, _ := http.NewRequest("POST", strings.TrimSuffix(d.URL, "/mcp")+"/tools", strings.NewReader(`{"need":"draw a molecule"}`))
		req.Header.Set("Authorization", "Bearer "+d.Token)
		resp, err := http.DefaultClient.Do(req)
		must(t, err)
		var body bytes.Buffer
		body.ReadFrom(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Fatalf("%s: %d %s", harness, resp.StatusCode, body.String())
		}
		return body.String(), dir
	}

	fallback = true
	got, dir := ask(t, "claude")
	if strings.Contains(got, "FULL-SECTION-TEXT") || !strings.Contains(got, "lyk-rdkit") || strings.Contains(got, "folder\":") {
		t.Fatalf("claude fallback: want a pointer to lyk-rdkit instead of the sections, got %s", got)
	}
	if _, err := os.Stat(filepath.Join(dir, ".claude", "skills", "lyk-rdkit", "SKILL.md")); err != nil {
		t.Fatalf("claude fallback: the skill folder did not land: %v", err)
	}

	got, _ = ask(t, "no-such-harness")
	if !strings.Contains(got, "FULL-SECTION-TEXT") {
		t.Fatalf("a CLI without a skills folder must keep the sections, got %s", got)
	}

	fallback = false
	got, _ = ask(t, "claude")
	if !strings.Contains(got, "FULL-SECTION-TEXT") {
		t.Fatalf("a Jev-routed answer must keep its sections, got %s", got)
	}
}
