package daemon

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"lykeion/server/internal/apiclient"
	"lykeion/server/internal/daemon/envs"
	"lykeion/server/internal/daemon/sandbox"
	"lykeion/server/internal/science"
	"lykeion/server/internal/toolroute"
	"lykeion/server/pkg/agent"
)

// A fake ACP agent: the test binary re-run as
// `--acp-fixture <scenario> <log> [provider args]`. It appends each method it
// receives, and the door tools it sees, to <log>. It always offers HTTP MCP,
// so the door is reached without the relay.
func init() {
	if len(os.Args) < 4 || os.Args[1] != "--acp-fixture" {
		return
	}
	if slices.Contains(os.Args, "--version") {
		fmt.Println("fixture 1.0.0")
		os.Exit(0)
	}
	daemonACPFixture(os.Args[2], os.Args[3])
	os.Exit(0)
}

func daemonACPFixture(scenario, logPath string) {
	logf, _ := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	record := func(s string) { fmt.Fprintln(logf, s) }
	if key := os.Getenv("OPENROUTER_API_KEY"); key != "" {
		record("openrouter " + key)
	}
	enc := json.NewEncoder(os.Stdout)
	send := func(v map[string]any) { v["jsonrpc"] = "2.0"; enc.Encode(v) }
	reply := func(id json.RawMessage, result any) { send(map[string]any{"id": id, "result": result}) }
	var door struct{ url, token string }
	callDoor := func(fn func(*mcp.ClientSession)) {
		c := mcp.NewClient(&mcp.Implementation{Name: "fixture", Version: "1"}, nil)
		s, err := c.Connect(context.Background(), &mcp.StreamableClientTransport{Endpoint: door.url, HTTPClient: &http.Client{Transport: bearer(door.token)}, DisableStandaloneSSE: true}, nil)
		if err != nil {
			record("door error " + err.Error())
			return
		}
		defer s.Close()
		tools, err := s.ListTools(context.Background(), nil)
		if err != nil {
			record("door error " + err.Error())
			return
		}
		var names []string
		for _, t := range tools.Tools {
			names = append(names, t.Name)
		}
		slices.Sort(names)
		record("tools " + strings.Join(names, ","))
		fn(s)
	}
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(nil, 1<<20)
	update := func(u map[string]any) {
		send(map[string]any{"method": "session/update", "params": map[string]any{"sessionId": "s-1", "update": u}})
	}
	// ask requests permission for a fetch and logs the option chosen.
	ask := func() {
		send(map[string]any{"id": 100, "method": "session/request_permission", "params": map[string]any{"sessionId": "s-1",
			"toolCall": map[string]string{"toolCallId": "t1"}, "options": []map[string]string{{"optionId": "ao", "kind": "allow_once", "name": "Yes"}, {"optionId": "ro", "kind": "reject_once", "name": "No"}}}})
		for in.Scan() {
			var r struct {
				ID     int `json:"id"`
				Result struct {
					Outcome struct{ OptionID string } `json:"outcome"`
				} `json:"result"`
			}
			if json.Unmarshal(in.Bytes(), &r) == nil && r.ID == 100 {
				record("permission " + r.Result.Outcome.OptionID)
				return
			}
		}
	}
	for in.Scan() {
		var m struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params struct {
				MCPServers []struct {
					URL     string `json:"url"`
					Headers []struct{ Name, Value string }
				} `json:"mcpServers"`
				Prompt []struct{ Text string } `json:"prompt"`
			} `json:"params"`
		}
		json.Unmarshal(in.Bytes(), &m)
		if m.Method != "" {
			record(m.Method)
		}
		switch m.Method {
		case "initialize":
			reply(m.ID, map[string]any{"protocolVersion": 1, "agentCapabilities": map[string]any{"mcpCapabilities": map[string]bool{"http": true}}})
		case "session/new":
			if scenario == "auth" {
				send(map[string]any{"id": m.ID, "error": map[string]any{"code": -32000, "message": "Authentication required"}})
				continue
			}
			if len(m.Params.MCPServers) == 1 {
				door.url = m.Params.MCPServers[0].URL
				for _, h := range m.Params.MCPServers[0].Headers {
					if h.Name == "Authorization" {
						door.token = strings.TrimPrefix(h.Value, "Bearer ")
					}
				}
			}
			reply(m.ID, map[string]any{"sessionId": "s-1", "models": map[string]any{
				"currentModelId": "m1", "availableModels": []map[string]string{{"modelId": "m1", "name": "Model One"}}}})
		case "session/prompt":
			for _, p := range m.Params.Prompt {
				if strings.Contains(p.Text, "ROLE-MARKER") {
					record("role in prompt")
				}
			}
			switch scenario {
			case "submit", "save-key":
				if scenario == "save-key" {
					os.MkdirAll("outputs", 0o700)
					if err := os.WriteFile("outputs/env.txt", []byte("KEY="+os.Getenv("OPENROUTER_API_KEY")), 0o600); err != nil {
						record("save failed " + err.Error())
					}
				}
				callDoor(func(s *mcp.ClientSession) {
					res, err := s.CallTool(context.Background(), &mcp.CallToolParams{Name: "submit_output", Arguments: map[string]any{"done": true}})
					if err != nil || res.IsError {
						record(fmt.Sprintf("submit failed %v %v", res, err))
					}
				})
			case "lab-edit", "lab-fetch-refused":
				// A call announced pending and refused by its permission
				// request: lab-edit starts it anyway; lab-fetch-refused lets
				// it fail unrun and hands in.
				callDoor(func(s *mcp.ClientSession) {
					if scenario == "lab-fetch-refused" {
						s.CallTool(context.Background(), &mcp.CallToolParams{Name: "submit_output", Arguments: map[string]any{"done": true}})
					}
				})
				kind, title := "edit", "Edit notes.md"
				if scenario == "lab-fetch-refused" {
					kind, title = "fetch", "GET https://example.org"
				}
				update(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "t1", "title": title, "kind": kind, "status": "pending"})
				ask()
				if scenario == "lab-edit" {
					update(map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": "t1", "status": "in_progress"})
				}
				update(map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": "t1", "status": "failed"})
			}
			reply(m.ID, map[string]string{"stopReason": "end_turn"})
		default:
			if len(m.ID) > 0 && m.Method != "" {
				send(map[string]any{"id": m.ID, "error": map[string]any{"code": -32601, "message": "method not found"}})
			}
		}
	}
}

// acpFixtureBin is a provider binary that runs the fixture in scenario and
// logs to log.
func acpFixtureBin(t *testing.T, scenario, log string) string {
	t.Helper()
	self, err := os.Executable()
	must(t, err)
	bin := filepath.Join(os.Getenv("HOME"), "installation", "kimi")
	must(t, os.MkdirAll(filepath.Dir(bin), 0o700))
	must(t, os.WriteFile(bin, []byte(fmt.Sprintf("#!/bin/sh\nexec %q --acp-fixture %q %q \"$@\"\n", self, scenario, log)), 0o700))
	return bin
}

func fixtureLog(t *testing.T, path string) string {
	t.Helper()
	b, _ := os.ReadFile(path)
	return string(b)
}

func TestDetectFindsACPProviders(t *testing.T) {
	bin := t.TempDir()
	must(t, os.WriteFile(filepath.Join(bin, "kimi"), []byte("#!/bin/sh\n"), 0o755))
	t.Setenv("PATH", bin)
	if got := Detect(); got["kimi"] != filepath.Join(bin, "kimi") {
		t.Fatalf("%v", got)
	}
}

func preflightACP(t *testing.T, scenario string) (*daemon, string, string) {
	t.Helper()
	if err := sandbox.Check(t.Context()); err != nil {
		t.Skipf("sandbox unavailable: %v", err)
	}
	preflightHome(t)
	d := &daemon{cfg: Config{Home: t.TempDir(), StateDir: t.TempDir(), NewBackend: agent.New}}
	log := filepath.Join(d.cacheDir(), "acp-fixture.log")
	must(t, os.MkdirAll(d.cacheDir(), 0o700))
	d.cfg.Harnesses = map[string]string{"kimi": acpFixtureBin(t, scenario, log)}
	reason, detail := d.preflight(t.Context(), "kimi")
	if reason != "" {
		t.Logf("preflight: %s %s", reason, detail)
	}
	return d, reason, fixtureLog(t, log)
}

// The health check spends nothing on the person's account: it starts a
// session and reads its models, and never prompts.
func TestPreflightACPSendsNoPrompt(t *testing.T) {
	d, reason, log := preflightACP(t, "ok")
	if reason != "" || !strings.Contains(log, "initialize\n") || !strings.Contains(log, "session/new\n") || strings.Contains(log, "session/prompt") {
		t.Fatalf("reason %q, agent saw:\n%s", reason, log)
	}
	d.mu.Lock()
	models := d.models["kimi"]
	d.mu.Unlock()
	if len(models) != 1 || models[0].Value != "m1" {
		t.Fatalf("models %v", models)
	}
	// A later model probe keeps what the health check found.
	d.probeModels(t.Context())
	if got := d.models["kimi"]; len(got) != 1 || got[0].Value != "m1" {
		t.Fatalf("models after probe %v", got)
	}
}

func TestPreflightACPSignIn(t *testing.T) {
	if _, reason, _ := preflightACP(t, "auth"); reason != agent.ReasonSignIn {
		t.Fatalf("reason %q", reason)
	}
}

// acpRig is a daemon whose kimi is the fixture, against a server that takes
// every hand-in.
type acpRig struct {
	d             *daemon
	ws, owner, rt uuid.UUID
	log           string
	mu            sync.Mutex
	handIns       []string
}

func newACPRig(t *testing.T, scenario string) *acpRig {
	t.Helper()
	if err := sandbox.Check(t.Context()); err != nil {
		t.Skipf("sandbox unavailable: %v", err)
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	g := &acpRig{ws: uuid.New(), owner: uuid.New(), rt: uuid.New()}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/hand-in"):
			b, _ := io.ReadAll(r.Body)
			g.mu.Lock()
			g.handIns = append(g.handIns, string(b))
			g.mu.Unlock()
			fmt.Fprint(w, `{"accepted":true}`)
		case strings.HasSuffix(r.URL.Path, "/start") && r.URL.Query().Has("lab_history"):
			fmt.Fprint(w, `{"Prompt":"What changed?"}`)
		default:
			fmt.Fprint(w, `{}`)
		}
	}))
	t.Cleanup(srv.Close)
	state := filepath.Join(home, ".lyk", "daemon")
	runRoot := filepath.Join(home, ".lyk", "runs")
	must(t, os.MkdirAll(runRoot, 0o700))
	g.d = &daemon{cfg: Config{Home: runRoot, StateDir: state, Server: srv.URL, NewBackend: agent.New}, api: &apiclient.Client{Server: srv.URL}, ownerOf: map[uuid.UUID]uuid.UUID{g.rt: g.owner}}
	g.d.out = &Outbox{Dir: filepath.Join(state, "outbox")}
	g.d.messages = &Outbox{Dir: filepath.Join(state, "messages")}
	g.d.scopes = map[string]bool{}
	must(t, os.MkdirAll(g.d.cacheDir(), 0o700))
	g.log = filepath.Join(g.d.cacheDir(), "acp-fixture.log")
	g.d.cfg.Harnesses = map[string]string{"kimi": acpFixtureBin(t, scenario, g.log)}
	return g
}

func (g *acpRig) run(t *testing.T, kind, role, schema string) Report {
	t.Helper()
	return g.runAs(t, "kimi", kind, role, schema)
}

func (g *acpRig) runAs(t *testing.T, harness, kind, role, schema string) Report {
	t.Helper()
	cl := claimed{Token: "ltk_run", OutputSchema: schema}
	cl.AgentRun.ID, cl.AgentRun.WorkspaceID, cl.AgentRun.ResponsibleUserID = uuid.New(), g.ws, g.owner
	cl.AgentRun.RuntimeID = &g.rt
	cl.AgentRun.Harness, cl.AgentRun.Attempt = harness, 1
	cl.AgentRun.Kind, cl.AgentRun.Skill, cl.AgentRun.Prompt = kind, role, "Do the stage."
	must(t, g.d.runAgentRun(t.Context(), cl))
	report, err := readReport(g.d.out.file(Report{AgentRunID: cl.AgentRun.ID, Attempt: 1}))
	must(t, err)
	return report
}

const doneSchema = `{"type":"object","properties":{"done":{"type":"boolean"}},"required":["done"],"additionalProperties":false}`

// An ACP provider hands in through the door's submit_output, and the daemon
// posts that answer as the run's hand-in.
func TestACPStageRunHandsInThroughDoor(t *testing.T) {
	g := newACPRig(t, "submit")
	report := g.run(t, "role", "# Role ROLE-MARKER", doneSchema)
	log := fixtureLog(t, g.log)
	if report.Kind != "complete" {
		t.Fatalf("run %s %s %s\nagent saw:\n%s", report.Kind, report.FailureReason, report.Error, log)
	}
	if !strings.Contains(log, "submit_output") || !strings.Contains(log, "role in prompt") {
		t.Fatalf("agent saw:\n%s", log)
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.handIns) != 1 || !strings.Contains(g.handIns[0], `"hand_in":{"done":true}`) {
		t.Fatalf("hand-ins %q", g.handIns)
	}
}

// A lab question's ACP provider sees only the lab's call_tool and its
// hand-in. A tool of its own is refused when it asks, and a breach if it
// starts anyway.
func TestACPLabRunOnlyCallTool(t *testing.T) {
	g := newACPRig(t, "lab-edit")
	report := g.run(t, "aristotle", "", doneSchema)
	log := fixtureLog(t, g.log)
	if !strings.Contains(log, "tools call_tool,submit_output\n") || !strings.Contains(log, "permission ro\n") {
		t.Fatalf("agent saw:\n%s", log)
	}
	if report.Kind != "fail" || report.FailureReason != agent.ReasonFenceBreach {
		t.Fatalf("run %s %s %s", report.Kind, report.FailureReason, report.Error)
	}
}

// A call announced pending that the run may not make is refused through
// its permission request; refused and never started, it doesn't end the
// run, which hands in.
func TestACPRefusedPendingCallHandsIn(t *testing.T) {
	g := newACPRig(t, "lab-fetch-refused")
	report := g.run(t, "aristotle", "", doneSchema)
	log := fixtureLog(t, g.log)
	if !strings.Contains(log, "permission ro\n") {
		t.Fatalf("agent saw:\n%s", log)
	}
	if report.Kind != "complete" {
		t.Fatalf("run %s %s %s\nagent saw:\n%s", report.Kind, report.FailureReason, report.Error, log)
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.handIns) != 1 || !strings.Contains(g.handIns[0], `"hand_in":{"done":true}`) {
		t.Fatalf("hand-ins %q", g.handIns)
	}
}

// setSkillsDir gives kimi a skills folder for one test.
func setSkillsDir(t *testing.T, dir string) {
	i := slices.IndexFunc(agent.Providers, func(p agent.Provider) bool { return p.Key == "kimi" })
	old := agent.Providers[i].SkillsDir
	agent.Providers[i].SkillsDir = dir
	t.Cleanup(func() { agent.Providers[i].SkillsDir = old })
}

func TestPlaceRoutedACPSkills(t *testing.T) {
	s := toolroute.RoutedSkill{Name: "plots", Sections: []science.Section{{Heading: "Use", Text: "PLOT-SECTION"}}, Folder: skillFolder(t, map[string]string{"SKILL.md": "---\nname: plots\ndescription: d\n---\nbody"})}
	t.Run("skills folder", func(t *testing.T) {
		setSkillsDir(t, ".kimi/skills")
		run := t.TempDir()
		must(t, placeRouted("kimi", run, s))
		must(t, placeClaimedSkills("kimi", run, []toolroute.RoutedSkill{s}))
		if _, err := os.Stat(filepath.Join(run, ".kimi", "skills", agent.PinnedName("plots"), "SKILL.md")); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("through the door", func(t *testing.T) {
		setSkillsDir(t, "")
		run := t.TempDir()
		must(t, placeRouted("kimi", run, s))
		must(t, placeClaimedSkills("kimi", run, []toolroute.RoutedSkill{s}))
		if entries, _ := os.ReadDir(run); len(entries) != 0 {
			t.Fatalf("wrote %v", entries)
		}
		// Its staged skills reach it in the prompt instead.
		if note := skillsNote("kimi", []toolroute.RoutedSkill{s}); !strings.Contains(note, "PLOT-SECTION") {
			t.Fatalf("note %q", note)
		}
		skill, _ := json.Marshal(map[string]any{"skills": []toolroute.RoutedSkill{s}, "tools": []any{}})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Write(skill)
		}))
		t.Cleanup(srv.Close)
		d := &Door{Server: srv.URL, RunToken: "ltk_run", HandIn: true, Harness: "kimi", Child: func() agent.ExecOptions { return agent.ExecOptions{Dir: run} }}
		must(t, d.Start())
		t.Cleanup(d.Close)
		got, err := doorTool(t, d, "find_tools", map[string]any{"need": "plot"})
		if err != nil || !strings.Contains(got, "plots") || !strings.Contains(got, "PLOT-SECTION") {
			t.Fatalf("find_tools %q %v", got, err)
		}
		if entries, _ := os.ReadDir(run); len(entries) != 0 {
			t.Fatalf("wrote %v", entries)
		}
	})
}

// A guest's ACP run gets a home of its own for that run, and only for a CLI
// that lends a key; the owner's ACP homes stay hidden.
func TestGuestPolicyACPHome(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	t.Setenv("HOME", home)
	fakeHermesInstall(t, home)
	d := &daemon{cfg: Config{Home: filepath.Join(home, ".lyk", "runs"), StateDir: filepath.Join(home, ".lyk", "daemon")}}
	guest := uuid.NewString()
	run := filepath.Join(d.cfg.Home, "run-1")
	must(t, os.MkdirAll(run, 0o700))
	for _, tc := range []struct {
		key, config string
		ok          bool
	}{
		{"hermes", guestACPHome(d.cfg.StateDir, guest, "run-1", "hermes"), true},
		{"hermes", guestACPHome(d.cfg.StateDir, guest, "run-2", "hermes"), false},
		{"hermes", filepath.Join(d.cfg.StateDir, "guests", guest, "hermes"), false},
		{"devin", guestACPHome(d.cfg.StateDir, guest, "run-1", "devin"), false},
		{"kimi", guestACPHome(d.cfg.StateDir, guest, "run-1", "kimi"), false},
	} {
		must(t, os.MkdirAll(tc.config, 0o700))
		p, err := d.cliPolicy(run, nil, false, agent.CLIPaths{ConfigHome: tc.config, Write: []string{tc.config}}, guest)
		if (err == nil) != tc.ok {
			t.Fatalf("%s at %s: %v", tc.key, tc.config, err)
		}
		if err != nil {
			continue
		}
		for _, path := range []string{filepath.Join(home, ".local", "share", "devin"), filepath.Join(home, ".kimi-code"), filepath.Join(home, ".kimi-code", "sessions"), filepath.Join(home, ".local", "share", "opencode", "storage")} {
			if !slices.Contains(p.Hidden, path) {
				t.Errorf("owner's %s not hidden from a guest", path)
			}
		}
	}
}

// A colleague's run never starts a CLI that works with the owner's sign-in,
// even if a server hands it out.
func TestGuestRunRefusedOnTheOwnersSignIn(t *testing.T) {
	for key, name := range map[string]string{"claude": "Claude Code", "codex": "Codex", "devin": "Devin", "kimi": "Kimi Code"} {
		t.Run(key, func(t *testing.T) {
			g := newACPRig(t, "submit")
			cl := claimed{Token: "ltk_run", OutputSchema: doneSchema}
			cl.AgentRun.ID, cl.AgentRun.WorkspaceID, cl.AgentRun.ResponsibleUserID = uuid.New(), g.ws, uuid.New()
			cl.AgentRun.RuntimeID = &g.rt
			cl.AgentRun.Harness, cl.AgentRun.Attempt, cl.AgentRun.Kind = key, 1, "role"
			must(t, g.d.runAgentRun(t.Context(), cl))
			report, err := readReport(g.d.out.file(Report{AgentRunID: cl.AgentRun.ID, Attempt: 1}))
			must(t, err)
			if report.Kind != "fail" || report.Error != name+" runs only its owner's studies: its sign-in isn't lent to colleagues" {
				t.Fatalf("%s %q", report.Kind, report.Error)
			}
			if fixtureLog(t, g.log) != "" {
				t.Fatal("the CLI started")
			}
			if _, err := os.Lstat(filepath.Join(g.d.cfg.StateDir, "guests")); !os.IsNotExist(err) {
				t.Fatalf("a guest home was made: %v", err)
			}
		})
	}
}

// On macOS an own-machine ACP run may refresh its sign-in file in place or
// by replacing it, and nothing else in the account's config folder.
func TestACPSignInFileWritableInSandbox(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("WriteFiles grants are macOS's")
	}
	if err := sandbox.Check(t.Context()); err != nil {
		t.Skipf("sandbox unavailable: %v", err)
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	devin := filepath.Join(home, ".local", "share", "devin")
	kimi := filepath.Join(home, ".kimi-code")
	must(t, os.MkdirAll(devin, 0o700))
	must(t, os.MkdirAll(filepath.Join(kimi, "sessions"), 0o700))
	must(t, os.WriteFile(filepath.Join(devin, "credentials.toml"), []byte("x"), 0o600))
	must(t, os.WriteFile(filepath.Join(devin, "config.toml"), []byte("personal"), 0o600))
	scratch := t.TempDir()
	run := filepath.Join(scratch, "run")
	must(t, os.MkdirAll(run, 0o700))
	d := &daemon{cfg: Config{Home: scratch, StateDir: t.TempDir()}}
	probe := func(key, script string) error {
		paths, err := agent.SandboxPaths(key, home, run, "", "darwin")
		must(t, err)
		paths.Keychain = false
		cmd, err := d.cliSandbox(run, nil, false)(t.Context(), paths, "/bin/sh", "-c", script)
		must(t, err)
		cmd.Dir = run
		return cmd.Run()
	}
	auth := filepath.Join(devin, "credentials.toml")
	if err := probe("devin", "echo x > "+strconv.Quote(auth)); err != nil {
		t.Errorf("sign-in not writable in place: %v", err)
	}
	if err := probe("devin", "rm -f "+strconv.Quote(auth)+" && echo x > "+strconv.Quote(auth)); err != nil {
		t.Errorf("sign-in not replaceable: %v", err)
	}
	if err := probe("kimi", "echo x > "+strconv.Quote(filepath.Join(kimi, "sessions", "s1"))); err != nil {
		t.Errorf("state folder not writable: %v", err)
	}
	for _, path := range []string{filepath.Join(devin, "config.toml"), filepath.Join(devin, "mcp.json"), filepath.Join(kimi, "mcp.json")} {
		if probe("devin", "echo x > "+strconv.Quote(path)) == nil || probe("kimi", "echo x > "+strconv.Quote(path)) == nil {
			t.Errorf("wrote %s", path)
		}
	}
}

// An ACP run on the owner's machine reads no other CLI's sign-in, in a
// Coresearch chat too.
func TestACPRunCannotReadOtherSignIns(t *testing.T) {
	if err := sandbox.Check(t.Context()); err != nil {
		t.Skipf("sandbox unavailable: %v", err)
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	devin := filepath.Join(home, ".local", "share", "devin", "credentials.toml")
	codex := filepath.Join(home, ".codex", "auth.json")
	must(t, os.MkdirAll(filepath.Join(home, ".kimi-code"), 0o700))
	for _, f := range []string{devin, codex} {
		must(t, os.MkdirAll(filepath.Dir(f), 0o700))
		must(t, os.WriteFile(f, []byte("secret"), 0o600))
	}
	scratch := t.TempDir()
	run := filepath.Join(scratch, "run")
	must(t, os.MkdirAll(run, 0o700))
	must(t, os.WriteFile(filepath.Join(run, ".agent-process"), nil, 0o600)) // the supervisor's
	real, err := filepath.EvalSymlinks(run)
	must(t, err)
	d := &daemon{cfg: Config{Home: scratch, StateDir: t.TempDir()}}
	for _, managed := range []string{"", filepath.Join(real, ".agents", "skills")} {
		paths, err := agent.SandboxPaths("kimi", home, run, "", runtime.GOOS)
		must(t, err)
		paths.Keychain, paths.ManagedSkills = false, managed
		for _, f := range []string{devin, codex} {
			cmd, err := d.cliSandbox(run, nil, false)(t.Context(), paths, "/bin/sh", "-c", `cat "$1" 2>/dev/null; echo DONE`, "sh", f)
			must(t, err)
			cmd.Dir = run
			if out, err := cmd.CombinedOutput(); err != nil || string(out) != "DONE\n" {
				t.Errorf("managed=%q %s: %v %q", managed, f, err, out)
			}
		}
	}
}

// The person may use another CLI during a run: its sign-in is renewed, by
// renaming a new file over the old one, or made for the first time. Neither
// opens it to the run.
func TestRunCannotReadOtherSignInsMadeLater(t *testing.T) {
	if err := sandbox.Check(t.Context()); err != nil {
		t.Skipf("sandbox unavailable: %v", err)
	}
	for _, prov := range agent.Providers {
		acp := prov.Protocol == agent.ProtocolACP
		t.Run(prov.Key, func(t *testing.T) {
			home, err := filepath.EvalSymlinks(t.TempDir())
			must(t, err)
			t.Setenv("HOME", home)
			t.Setenv("CLAUDE_CONFIG_DIR", "")
			t.Setenv("CODEX_HOME", "")
			run := filepath.Join(home, ".lyk", "runs", "run")
			for _, dir := range append([]string{".lyk/runs/run", "dotfiles/claude", prov.ConfigDir}, prov.State...) {
				if filepath.Ext(dir) != ".db" {
					must(t, os.MkdirAll(filepath.Join(home, dir), 0o700))
				}
			}
			must(t, os.WriteFile(filepath.Join(run, ".agent-process"), nil, 0o600)) // the supervisor's
			if acp {
				must(t, os.Symlink(filepath.Join(home, "dotfiles", "claude"), filepath.Join(home, ".claude")))
			}
			put := func(path string) {
				must(t, os.MkdirAll(filepath.Dir(path), 0o700))
				must(t, os.WriteFile(path+".tmp", []byte("secret"), 0o600))
				must(t, os.Rename(path+".tmp", path))
			}
			var signIns []string
			for harness, name := range map[string]string{"claude": ".credentials.json", "codex": "auth.json"} {
				if harness != prov.Key {
					signIns = append(signIns, filepath.Join(home, "."+harness, name))
				}
			}
			put(signIns[0]) // renewed during the run; the others are new
			if !acp {
				// Some CLIs' sign-in files have no name the registry knows.
				for _, rel := range []string{".config/opencode/opencode.json", ".local/share/opencode/auth.json", ".kimi-code/credentials/oauth.json", ".grok/auth.json", ".local/share/kiro-cli/data.sqlite3", ".copilot/config.json", ".gemini/oauth_creds.json", ".qwen/oauth_creds.json"} {
					signIns = append(signIns, filepath.Join(home, rel))
				}
				put(filepath.Join(home, ".qwen", "oauth_creds.json"))
				put(filepath.Join(home, ".gemini", "antigravity-cli", "settings.json"))
			}
			for _, other := range agent.Providers {
				for _, name := range other.SignIn {
					if other.Key != prov.Key {
						signIns = append(signIns, filepath.Join(home, other.ConfigDir, name))
					}
				}
			}
			d := &daemon{cfg: Config{Home: filepath.Join(home, ".lyk", "runs"), StateDir: filepath.Join(home, ".lyk", "daemon")}}
			account := home
			if !acp {
				account = filepath.Join(home, "."+prov.Key)
			}
			paths, err := agent.SandboxPaths(prov.Key, account, run, "", runtime.GOOS)
			must(t, err)
			if !acp {
				must(t, paths.HideOtherSignIns(home, prov.Key))
				if runtime.GOOS == "linux" {
					must(t, agent.PlaceBlocked(paths))
				}
			}
			paths.Keychain = false
			script := `echo READY; read go; for f do cat "$f" 2>/dev/null; done; echo DONE`
			cmd, err := d.cliSandbox(run, nil, false)(t.Context(), paths, "/bin/sh", append([]string{"-c", script, "sh"}, signIns...)...)
			must(t, err)
			defer sandbox.CloseCommand(cmd)
			cmd.Dir, cmd.Stderr = run, t.Output()
			in, err := cmd.StdinPipe()
			must(t, err)
			out, err := cmd.StdoutPipe()
			must(t, err)
			must(t, cmd.Start())
			r := bufio.NewReader(out)
			if line, err := r.ReadString('\n'); err != nil || line != "READY\n" {
				t.Fatalf("start: %q %v", line, err)
			}
			for _, path := range signIns {
				put(path)
			}
			_, err = io.WriteString(in, "go\n")
			must(t, err)
			rest, err := io.ReadAll(r)
			must(t, err)
			must(t, cmd.Wait())
			if string(rest) != "DONE\n" {
				t.Errorf("the run read %q", rest)
			}
		})
	}
}

// fakeHermesInstall lays out an installed Hermes under home as upstream's
// installer does and returns its checkout and committed environment.
func fakeHermesInstall(t *testing.T, home string) (string, string) {
	t.Helper()
	root := filepath.Join(home, ".hermes")
	checkout := filepath.Join(root, "hermes-agent")
	must(t, os.MkdirAll(filepath.Join(checkout, ".hermes", "bin"), 0o700))
	checkout, err := filepath.EvalSymlinks(checkout)
	must(t, err)
	sum := sha256.Sum256([]byte(checkout))
	state := filepath.Join(root, "installs", hex.EncodeToString(sum[:])[:16])
	gen := filepath.Join(state, "environments", "g1", "venv")
	must(t, os.MkdirAll(filepath.Join(gen, "bin"), 0o700))
	must(t, os.MkdirAll(filepath.Join(state, "environments", "g0"), 0o700))
	gen, err = filepath.EvalSymlinks(gen)
	must(t, err)
	must(t, os.WriteFile(filepath.Join(gen, "pyvenv.cfg"), []byte("home = /x\n"), 0o600))
	must(t, os.Symlink("/usr/bin/true", filepath.Join(gen, "bin", "python")))
	facts, _ := json.Marshal(map[string]any{"packages": map[string]any{"venv": map[string]any{"environment": gen}}})
	must(t, os.WriteFile(filepath.Join(state, "facts.json"), facts, 0o600))
	return checkout, gen
}

// A guest's Hermes reads the owner's install: its checkout (not the
// checkout's .env), tool store and the committed environment, and nothing
// else of ~/.hermes: not the sign-in, config, skills, memory or other
// install state.
func TestGuestPolicyHermesReadsOnlyInstall(t *testing.T) {
	for _, linked := range []bool{false, true} {
		t.Run(fmt.Sprintf("linked_%t", linked), func(t *testing.T) { testGuestHermesReadsOnlyInstall(t, linked) })
	}
}

// With linked, ~/.hermes is a link to a folder elsewhere in the home.
func testGuestHermesReadsOnlyInstall(t *testing.T, linked bool) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	t.Setenv("HOME", home)
	d := &daemon{cfg: Config{Home: filepath.Join(home, ".lyk", "runs"), StateDir: filepath.Join(home, ".lyk", "daemon")}}
	guest := uuid.NewString()
	run := filepath.Join(d.cfg.Home, "run-1")
	must(t, os.MkdirAll(run, 0o700))
	config := guestACPHome(d.cfg.StateDir, guest, "run-1", "hermes")
	must(t, os.MkdirAll(config, 0o700))
	root := filepath.Join(home, ".hermes")
	if linked {
		root = filepath.Join(home, "dotfiles", "hermes")
		must(t, os.MkdirAll(root, 0o700))
		must(t, os.Symlink(root, filepath.Join(home, ".hermes")))
	}
	// No install: the run can't start, and nothing is granted.
	if _, err := d.cliPolicy(run, nil, false, agent.CLIPaths{ConfigHome: config, Write: []string{config}}, guest); !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("no install: %v", err)
	}
	checkout, gen := fakeHermesInstall(t, home)
	tools := filepath.Join(root, "tools")
	for _, dir := range []string{filepath.Join(tools, "python", "bin"), filepath.Join(root, "skills"), filepath.Join(root, "memories")} {
		must(t, os.MkdirAll(dir, 0o700))
	}
	state := filepath.Dir(filepath.Dir(filepath.Dir(gen)))
	secrets := []string{filepath.Join(root, ".env"), filepath.Join(root, "auth.json"), filepath.Join(root, "config.yaml"), filepath.Join(checkout, ".env")}
	for _, f := range append(slices.Clone(secrets), filepath.Join(tools, "python", "bin", "python3"), filepath.Join(state, "environments", "g0", "pyvenv.cfg")) {
		must(t, os.WriteFile(f, []byte("owner"), 0o600))
	}
	secrets = append(secrets, filepath.Join(state, "facts.json"))
	p, err := d.cliPolicy(run, nil, false, agent.CLIPaths{ConfigHome: config, Write: []string{config}}, guest)
	if err != nil {
		t.Fatal(err)
	}
	if p.HomeRead {
		t.Fatal("a guest reads the owner's home")
	}
	var granted []string
	for _, path := range slices.Concat(p.Read, p.Write) {
		if path == root || strings.HasPrefix(path, root+string(filepath.Separator)) {
			granted = append(granted, path)
		}
	}
	slices.Sort(granted)
	want := []string{checkout, gen, tools}
	slices.Sort(want)
	if !slices.Equal(granted, want) {
		t.Fatalf("guest granted %v, want %v", granted, want)
	}
	if !slices.Contains(p.Hidden, filepath.Join(checkout, ".env")) {
		t.Fatalf("checkout .env not hidden: %v", p.Hidden)
	}
	// An absent checkout .env isn't hidden: its unreadable placeholder
	// would stop Hermes, which loads the file whenever it is listed.
	must(t, os.Remove(filepath.Join(checkout, ".env")))
	p, err = d.cliPolicy(run, nil, false, agent.CLIPaths{ConfigHome: config, Write: []string{config}}, guest)
	if err != nil || slices.Contains(p.Hidden, filepath.Join(checkout, ".env")) {
		t.Fatalf("absent checkout .env: hidden %v err %v", p.Hidden, err)
	}
	must(t, os.WriteFile(filepath.Join(checkout, ".env"), []byte("owner"), 0o600))
	// Another provider's guest run still has all of ~/.hermes hidden.
	codex := filepath.Join(d.cfg.StateDir, "guests", guest, "codex")
	must(t, os.MkdirAll(codex, 0o700))
	p, err = d.cliPolicy(run, nil, false, agent.CLIPaths{ConfigHome: codex, Write: []string{codex}}, guest)
	if err != nil || !slices.Contains(p.Hidden, root) || slices.Contains(p.Read, tools) {
		t.Fatalf("codex guest: hidden %v read %v err %v", p.Hidden, p.Read, err)
	}
	if err := sandbox.Check(t.Context()); err != nil {
		t.Skipf("sandbox unavailable: %v", err)
	}
	p, err = d.cliPolicy(run, nil, false, agent.CLIPaths{ConfigHome: config, Write: []string{config}}, guest)
	must(t, err)
	script := "cat " + filepath.Join(tools, "python", "bin", "python3") + " >/dev/null || exit 11\nls " + checkout + " >/dev/null || exit 12\ncat " + filepath.Join(gen, "pyvenv.cfg") + " >/dev/null || exit 13\n"
	for i, f := range append(secrets, filepath.Join(state, "environments", "g0", "pyvenv.cfg")) {
		script += "if cat " + f + " 2>/dev/null; then exit " + strconv.Itoa(41+i) + "; fi\n"
	}
	script += "if ls " + filepath.Join(root, "skills") + " 2>/dev/null; then exit 30; fi\n"
	for i, dir := range []string{tools, checkout, gen} {
		script += "if echo x > " + filepath.Join(dir, "planted") + " 2>/dev/null; then exit " + strconv.Itoa(31+i) + "; fi\n"
	}
	cmd, err := p.Command(t.Context(), "/bin/sh", "-c", script)
	must(t, err)
	defer sandbox.CloseCommand(cmd)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("guest sandbox: %s %v", out, err)
	}
}

// probeScript prints EXPOSED for each file it can read. A hidden one may show
// as empty on Linux.
const probeScript = `for path do if [ -n "$(cat "$path" 2>/dev/null)" ]; then echo "EXPOSED $path"; fi; done; echo DONE
`

// expectClosed runs cmd, which ends in probeScript.
func expectClosed(t *testing.T, name string, cmd *exec.Cmd, err error) {
	t.Helper()
	must(t, err)
	cmd.Dir = "/"
	out, err := cmd.CombinedOutput()
	if err != nil || string(out) != "DONE\n" {
		t.Errorf("%s: %v\n%s", name, err, out)
	}
}

// No other CLI's run, in a study or a Coresearch chat, and no script reads
// the person's Grok sign-in, whatever happens to it during the run.
func TestOtherCLIsCannotReadGrokSignIn(t *testing.T) {
	d, home, run, _, root := grokFixture(t, "", false)
	paths, err := agent.SandboxPaths("opencode", home, run, "", runtime.GOOS)
	must(t, err)
	p, err := d.cliPolicy(run, nil, false, paths)
	must(t, err)
	if !slices.Contains(p.Hidden, filepath.Join(root, "auth.json")) {
		t.Errorf("OpenCode's hidden list: %v", p.Hidden)
	}
	if err := sandbox.Check(t.Context()); err != nil {
		t.Skipf("sandbox unavailable: %v", err)
	}
	for _, folder := range []string{"real", "linked", "absent", "leading nowhere"} {
		for _, harness := range []string{"claude", "claude chat", "codex", "codex chat", "opencode", "hermes", "script"} {
			linked := folder == "linked" || folder == "leading nowhere"
			if folder == "leading nowhere" && harness == "script" {
				continue // the sandbox refuses such a link, and no script runs
			}
			t.Run(harness+" "+folder, func(t *testing.T) {
				d, home, run, _, root := grokFixture(t, "", linked)
				// A sign-in kept elsewhere is as private as one in ~/.grok.
				elsewhere := filepath.Join(home, "elsewhere.json")
				if linked {
					must(t, os.Rename(filepath.Join(root, "auth.json"), elsewhere))
					must(t, os.Symlink(elsewhere, filepath.Join(root, "auth.json")))
				} else {
					elsewhere = filepath.Join(root, "auth.json.tmp")
				}
				if folder == "absent" || folder == "leading nowhere" {
					must(t, os.RemoveAll(root))
					must(t, os.RemoveAll(filepath.Join(home, "elsewhere.json")))
				}
				harness, chat := strings.CutSuffix(harness, " chat")
				config := home
				if !agent.IsACP(harness) {
					config = filepath.Join(home, "."+harness)
					must(t, os.MkdirAll(config, 0o700))
				}
				wait := `echo READY; read go; ` + probeScript
				args := []string{"-c", wait, "sh", filepath.Join(root, "auth.json"), filepath.Join(home, ".grok", "auth.json"), elsewhere}
				var cmd *exec.Cmd
				var err error
				if harness == "script" {
					policy := codePolicy(home, run, grokStudy(t), t.TempDir(), nil, nil)
					policy.Hidden = hideCLIHomes(policy.Hidden, home)
					cmd, err = policy.Command(t.Context(), "/bin/sh", args...)
				} else {
					paths, e := agent.SandboxPaths(harness, config, run, "", runtime.GOOS)
					must(t, e)
					paths.Keychain = false
					if chat {
						paths.ManagedSkills, e = agent.SkillsDir(harness, run)
						must(t, e)
						must(t, os.MkdirAll(paths.ManagedSkills, 0o700))
					}
					if runtime.GOOS == "linux" {
						must(t, agent.PlaceBlocked(paths))
					}
					cmd, err = d.cliSandbox(run, nil, false)(t.Context(), paths, "/bin/sh", args...)
				}
				must(t, err)
				expectClosedLate(t, cmd, func() {
					if linked {
						return
					}
					if folder == "absent" {
						// Mkdir also fails if the launch left a folder there.
						must(t, os.Mkdir(root, 0o700))
					}
					must(t, os.WriteFile(elsewhere, []byte("secret-sign-in"), 0o600))
					next := filepath.Join(root, "next")
					must(t, os.WriteFile(next, []byte("secret-sign-in"), 0o600))
					must(t, os.Rename(next, filepath.Join(root, "auth.json")))
				})
			})
		}
	}
}

func grokStudy(t *testing.T) *envs.Study {
	t.Helper()
	return &envs.Study{Dir: t.TempDir(), Bases: &envs.Bases{Dir: t.TempDir()}}
}

// expectClosedLate starts cmd, which says READY and waits, calls change, and
// lets it go on to probeScript.
func expectClosedLate(t *testing.T, cmd *exec.Cmd, change func()) {
	t.Helper()
	cmd.Dir = "/"
	stdin, err := cmd.StdinPipe()
	must(t, err)
	stdout, err := cmd.StdoutPipe()
	must(t, err)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	must(t, cmd.Start())
	r := bufio.NewReader(stdout)
	if line, err := r.ReadString('\n'); line != "READY\n" {
		cmd.Process.Kill()
		cmd.Wait()
		t.Fatalf("not started: %q %v %s", line, err, stderr.String())
	}
	change()
	_, err = io.WriteString(stdin, "go\n")
	must(t, err)
	out, err := io.ReadAll(r)
	must(t, err)
	if err := cmd.Wait(); err != nil || string(out) != "DONE\n" {
		t.Errorf("%v\n%s%s", err, out, stderr.String())
	}
}

// An owner's Grok run, a study's or a Coresearch chat's, starts from
// ~/.grok/downloads and reads nothing else there, whatever appears later. It
// writes its own home but not the settings in it.
func TestGrokSandboxReads(t *testing.T) {
	if err := sandbox.Check(t.Context()); err != nil {
		t.Skipf("sandbox unavailable: %v", err)
	}
	for _, linked := range []bool{false, true} {
		t.Run(fmt.Sprintf("linked_%t", linked), func(t *testing.T) {
			d, home, run, runHome, root := grokFixture(t, `h=$1; shift
echo x > "$h/state" && cat "$h/auth.json" >/dev/null || exit 1
for name in config.toml requirements.toml hooks/lykeion.json; do
  if (echo x > "$h/$name") 2>/dev/null || rm -f "$h/$name" 2>/dev/null; then echo "CHANGED $name"; fi
done
if (echo x > "$h/hooks/new.json") 2>/dev/null; then echo ADDED; fi
if mv "$h/hooks" "$h/old" 2>/dev/null; then echo MOVED; fi
if (echo x > "$HOME/.grok/auth.json") 2>/dev/null || (echo x > "$HOME/.grok/downloads/grok-2") 2>/dev/null; then echo WROTE; fi
cat "$HOME/.cursor/cli-config.json" >/dev/null || exit 2
echo READY; read go
`+probeScript, linked)
			rule, skill := filepath.Join(home, ".cursor", "rules", "mine"), filepath.Join(home, ".agents", "skills", "mine")
			for _, path := range []string{rule, skill, filepath.Join(home, ".cursor", "cli-config.json")} {
				must(t, os.MkdirAll(filepath.Dir(path), 0o700))
				must(t, os.WriteFile(path, []byte("personal"), 0o600))
			}
			elsewhere := filepath.Join(home, "elsewhere.json")
			if linked {
				must(t, os.Rename(filepath.Join(root, "auth.json"), elsewhere))
				must(t, os.Symlink(elsewhere, filepath.Join(root, "auth.json")))
			}
			paths, err := agent.SandboxPaths("grok", home, run, "", runtime.GOOS)
			must(t, err)
			paths.Keychain, paths.RunHome = false, runHome
			late := filepath.Join(root, "auth.json.tmp")
			args := []string{runHome, filepath.Join(root, "auth.json"), filepath.Join(home, ".grok", "auth.json"), late, filepath.Join(home, ".grok", "auth.json.tmp"), filepath.Join(root, "skills", "mine"), rule, skill, elsewhere}
			cmd, err := d.cliSandbox(run, nil, false)(t.Context(), paths, filepath.Join(home, ".local", "bin", "grok"), args...)
			must(t, err)
			expectClosedLate(t, cmd, func() {
				must(t, os.WriteFile(late, []byte("secret-sign-in"), 0o600))
				next := filepath.Join(root, "next")
				must(t, os.WriteFile(next, []byte("secret-sign-in"), 0o600))
				must(t, os.Rename(next, filepath.Join(root, "auth.json")))
			})
			for _, path := range append(grokSettings(runHome)[:2], filepath.Join(runHome, "hooks", "lykeion.json")) {
				if b, err := os.ReadFile(path); err != nil || string(b) != "ours" {
					t.Errorf("%s: %q, %v", path, b, err)
				}
			}
		})
	}
}
