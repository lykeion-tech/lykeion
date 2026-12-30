package daemon

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"
	"lykeion/server/internal/agentfile"
	"lykeion/server/internal/apiclient"
	"lykeion/server/internal/testutil"
)

func noEnv(string) string { return "" }

func putFile(t *testing.T, path, content string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func agentText(name string) string {
	return "---\nname: " + name + "\ndescription: Reads papers\n---\nRead closely.\n"
}

func TestLocalAgentRoots(t *testing.T) {
	env := map[string]string{}
	for _, c := range []struct {
		provider, set, value string
		want                 []string
	}{
		{"claude", "", "", []string{"/h/.claude/agents"}},
		{"codex", "", "", []string{"/h/.codex/agents"}},
		{"codex", "CODEX_HOME", " /elsewhere ", []string{"/elsewhere/agents"}},
		{"opencode", "", "", []string{"/h/.config/opencode/agents", "/h/.config/opencode/agent"}},
		{"copilot", "", "", []string{"/h/.copilot/agents"}},
		{"kiro", "", "", []string{"/h/.kiro/agents"}},
		{"qwen", "", "", []string{"/h/.qwen/agents"}},
		{"kimi", "", "", []string{"/h/.kimi-code/agents", "/h/.agents/agents"}},
		{"kimi", "KIMI_CODE_HOME", "/kimi", []string{"/kimi/agents", "/h/.agents/agents"}},
		{"antigravity", "", "", []string{"/h/.gemini/config/agents"}},
		{"devin", "", "", []string{"/h/.config/devin/agents"}},
	} {
		clear(env)
		env[c.set] = c.value
		got, err := localAgentRoots(c.provider, "/h", func(k string) string { return env[k] })
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s %s: %v %v", c.provider, c.set, got, err)
		}
	}
	for _, p := range agentfile.Providers() {
		if _, err := localAgentRoots(p, "/h", noEnv); err != nil {
			t.Errorf("%s has a reader and no folder: %v", p, err)
		}
	}
	if _, err := localAgentRoots("hermes", "/h", noEnv); err == nil {
		t.Error("hermes has no agent files")
	}
}

func TestListLocalAgents(t *testing.T) {
	home := t.TempDir()
	if got, err := listLocalAgents("claude", home, noEnv); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("missing folder: %v %v", got, err)
	}
	dir := filepath.Join(home, ".claude", "agents")
	putFile(t, filepath.Join(dir, "a.md"), agentText("scout"))
	putFile(t, filepath.Join(dir, "reviews", "deep", "z.md"), agentText("Referee"))
	putFile(t, filepath.Join(dir, "1", "2", "3", "4", "four.md"), agentText("Atlas"))
	putFile(t, filepath.Join(dir, "1", "2", "3", "4", "5", "five.md"), agentText("Too deep"))
	putFile(t, filepath.Join(dir, "README.md"), "# About these agents\n")
	putFile(t, filepath.Join(dir, "notes.txt"), agentText("Not an agent"))
	putFile(t, filepath.Join(dir, "broken.md"), "---\nname: [\n---\nx\n")
	got, err := listLocalAgents("claude", home, noEnv)
	if err != nil {
		t.Fatal(err)
	}
	want := []localAgentSummary{
		{Key: "0/1/2/3/4/four.md", Name: "Atlas", Description: "Reads papers", SourcePath: "~/.claude/agents/1/2/3/4/four.md"},
		{Key: "0/broken.md", Name: "broken.md", SourcePath: "~/.claude/agents/broken.md", Error: "This file could not be read (line 2)."},
		{Key: "0/reviews/deep/z.md", Name: "Referee", Description: "Reads papers", SourcePath: "~/.claude/agents/reviews/deep/z.md"},
		{Key: "0/a.md", Name: "scout", Description: "Reads papers", SourcePath: "~/.claude/agents/a.md"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}

	// Devin and Antigravity read a folder per agent, one deep.
	devin := filepath.Join(home, ".config", "devin", "agents")
	putFile(t, filepath.Join(devin, "helper", "AGENT.md"), "---\ndescription: Helps\n---\nHelp.\n")
	putFile(t, filepath.Join(devin, "helper", "notes.md"), agentText("Notes"))
	putFile(t, filepath.Join(devin, "a", "b", "AGENT.md"), agentText("Too deep"))
	if got, err := listLocalAgents("devin", home, noEnv); err != nil || len(got) != 1 || got[0].Key != "0/helper/AGENT.md" || got[0].Name != "helper" {
		t.Fatalf("devin: %+v %v", got, err)
	}

	for i := range 230 {
		putFile(t, filepath.Join(home, ".qwen", "agents", strconv.Itoa(i)+".md"), agentText("n"+strconv.Itoa(i)))
	}
	putFile(t, filepath.Join(home, ".qwen", "agents", "0long.md"), "---\nname: long\ndescription: "+strings.Repeat("é", 5000)+"\n---\nx\n")
	many, err := listLocalAgents("qwen", home, noEnv)
	if err != nil || len(many) != 200 {
		t.Fatalf("limit: %d %v", len(many), err)
	}
	for _, a := range many {
		if len([]rune(a.Description)) > 301 {
			t.Fatal("a long description must be cut in the list")
		}
	}
}

func TestLocalAgentStaysInItsFolder(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".claude", "agents")
	putFile(t, filepath.Join(dir, "ok.md"), agentText("ok"))
	secret := putFile(t, filepath.Join(home, "private", "secret.md"), agentText("secret"))
	putFile(t, filepath.Join(home, ".claude", "x.md"), agentText("above"))
	for link, to := range map[string]string{"link.md": secret, "folder": filepath.Dir(secret), "inside.md": "ok.md", "loop": "."} {
		if err := os.Symlink(to, filepath.Join(dir, link)); err != nil {
			t.Fatal(err)
		}
	}
	if err := syscall.Mkfifo(filepath.Join(dir, "pipe.md"), 0600); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		got, err := listLocalAgents("claude", home, noEnv)
		if err != nil || len(got) != 3 {
			t.Errorf("list: %+v %v", got, err)
		}
		for _, a := range got {
			if a.Name == "secret" || (a.Key == "0/link.md") != (a.Error == "This file is a link out of this folder.") {
				t.Errorf("listed %+v", a)
			}
		}
		for _, key := range []string{"0/link.md", "0/folder/secret.md", "0/pipe.md", "0/../x.md", "9/x.md", "-1/ok.md", "ok.md", "/etc/passwd", "0", "", "0/gone.md", "0/1/2/3/4/5/five.md"} {
			if a, err := loadLocalAgent("claude", home, noEnv, key); err == nil || err.Error() != "This agent is no longer there." {
				t.Errorf("%q: %+v %v", key, a, err)
			}
		}
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("a named pipe blocks reading")
	}
	if a, err := loadLocalAgent("claude", home, noEnv, "0/ok.md"); err != nil || a.Name != "ok" || a.Instructions != "Read closely." {
		t.Fatalf("load: %+v %v", a, err)
	}
	testutil.ObeyPermissions(t)
	if err := os.Chmod(dir, 0); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0700)
	if _, err := listLocalAgents("claude", home, noEnv); err == nil || err.Error() != "This folder could not be read." {
		t.Fatalf("unreadable folder: %v", err)
	}
}

func TestKiroPromptFile(t *testing.T) {
	home := t.TempDir()
	agents := filepath.Join(home, ".kiro", "agents")
	putFile(t, filepath.Join(home, ".kiro", "prompts", "referee.md"), "Judge fairly.\n")
	putFile(t, filepath.Join(home, ".kiro", "settings", "mcp.json"), `{"key":"private"}`)
	putFile(t, filepath.Join(home, ".kiro", "prompts", "long.md"), strings.Repeat("x", agentfile.MaxInstructions+1))
	putFile(t, filepath.Join(home, ".kiro", "prompts", "binary.md"), "a\x00b")
	outside := putFile(t, filepath.Join(home, "outside.md"), "Private.")
	if err := os.Symlink(outside, filepath.Join(home, ".kiro", "prompts", "link.md")); err != nil {
		t.Fatal(err)
	}
	for prompt, want := range map[string]string{
		"file://../prompts/referee.md":                                    "Judge fairly.",
		"file://" + filepath.Join(home, ".kiro", "prompts", "referee.md"): "Judge fairly.",
		"file://~/.kiro/prompts/referee.md":                               "Judge fairly.",
		"file://" + outside:                                               "",
		"file://../../outside.md":                                         "",
		"file://../prompts/link.md":                                       "",
		"file://../prompts/gone.md":                                       "",
		"file://../prompts/long.md":                                       "",
		"file://../prompts/binary.md":                                     "",
		"file://../settings/mcp.json":                                     "",
	} {
		raw, _ := json.Marshal(map[string]string{"name": "referee", "prompt": prompt})
		putFile(t, filepath.Join(agents, "referee.json"), string(raw))
		a, err := loadLocalAgent("kiro", home, noEnv, "0/referee.json")
		if err != nil || a.Instructions != want || a.PromptMissing != (want == "") {
			t.Errorf("%s: %+v %v", prompt, a, err)
		}
	}
}

// agentServer plays the server for one runtime: each claim hands out the next jobs.
func agentServer(t *testing.T, claims ...[]map[string]any) (*daemon, *[]*http.Request, *[]map[string]any) {
	t.Helper()
	ws, rt := uuid.New(), uuid.New()
	requests, results := []*http.Request{}, []map[string]any{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r)
		prefix := "/api/daemon/runtimes/" + rt.String()
		switch {
		case r.URL.Path == prefix+"/local-skills" && len(claims) > 0:
			for _, job := range claims[0] {
				job["id"], job["workspace_id"], job["runtime_id"], job["daemon_id"] = uuid.New(), ws, rt, "d"
				job["acquisition_id"], job["status"], job["expires_at"] = uuid.New(), "running", time.Now().Add(time.Minute)
			}
			json.NewEncoder(w).Encode(claims[0])
			claims = claims[1:]
		case strings.HasSuffix(r.URL.Path, "/result"):
			var in map[string]any
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
				t.Error(err)
			}
			results = append(results, in)
		default:
			json.NewEncoder(w).Encode([]any{})
		}
	}))
	t.Cleanup(srv.Close)
	return &daemon{id: "d", api: &apiclient.Client{Server: srv.URL, Token: "lyk_test"}, refs: []runtimeRef{{ws, rt}}}, &requests, &results
}

func TestDaemonAnswersAgentRequests(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	putFile(t, filepath.Join(home, ".claude", "agents", "scout.md"), agentText("scout"))
	d, requests, results := agentServer(t, []map[string]any{}, []map[string]any{
		{"operation": "agents", "harness": "claude"},
		{"operation": "agent", "harness": "claude", "keys": []string{"0/scout.md"}},
		{"operation": "agent", "harness": "claude", "keys": []string{"0/gone.md"}},
		{"operation": "agent", "harness": "claude", "keys": []string{}},
		{"operation": "agents", "harness": "hermes"},
	})
	d.runtimeSkills(context.Background())
	if len(*results) != 0 {
		t.Fatal("reported without a claim")
	}
	d.runtimeSkills(context.Background())
	for _, r := range *requests {
		if strings.HasSuffix(r.URL.Path, "/local-skills") && r.URL.Query().Get("agents") != "1" {
			t.Errorf("claim does not say it can list agents: %s", r.URL)
		}
		if strings.HasSuffix(r.URL.Path, "/local-skills/import") && r.URL.RawQuery != "" {
			t.Errorf("import claim changed: %s", r.URL)
		}
		if q := r.URL.Query(); strings.HasSuffix(r.URL.Path, "/result") && (!strings.Contains(r.URL.Path, "/local-agents/") || q.Get("daemon_id") != "d" || q.Get("acquisition_id") == "" || !strings.HasPrefix(q.Get("operation"), "agent")) {
			t.Errorf("result sent to %s", r.URL)
		}
	}
	got := *results
	if len(got) != 4 {
		t.Fatalf("%d results: %v", len(got), got)
	}
	if got[0]["status"] != "completed" || !reflect.DeepEqual(got[0]["folders"], []any{"~/.claude/agents"}) || len(got[0]["agents"].([]any)) != 1 {
		t.Errorf("list: %v", got[0])
	}
	if a, _ := got[1]["agent"].(map[string]any); got[1]["status"] != "completed" || a["instructions"] != "Read closely." {
		t.Errorf("agent: %v", got[1])
	}
	if got[2]["status"] != "failed" || got[2]["error"] != "This agent is no longer there." {
		t.Errorf("missing agent: %v", got[2])
	}
	if got[3]["status"] != "failed" || got[3]["error"] == "" {
		t.Errorf("unsupported provider: %v", got[3])
	}
}

func TestDaemonWithOlderServer(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	localSkillFixture(t, filepath.Join(home, ".claude", "skills", "method"), "claude-method")
	d, requests, results := agentServer(t, []map[string]any{{"operation": "list", "harness": "claude"}})
	d.runtimeSkills(context.Background())
	if len(*results) != 1 || (*results)[0]["status"] != "completed" {
		t.Fatalf("skills: %v", *results)
	}
	for _, r := range *requests {
		if strings.Contains(r.URL.Path, "agents") {
			t.Errorf("an older server was asked for %s", r.URL.Path)
		}
	}
}
