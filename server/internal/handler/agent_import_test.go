package handler

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"lykeion/server/internal/agentfile"
	db "lykeion/server/pkg/db/generated"
)

type localAgentJob struct {
	db.RuntimeSkillRequest
	Harness string `json:"harness"`
}

// asDaemon asks for work as a daemon that can list agents, or as an older one.
func (f runtimeSkillFixture) asDaemon(t *testing.T, agents bool) []localAgentJob {
	t.Helper()
	query := ""
	if agents {
		query = "?agents=1"
	}
	var jobs []localAgentJob
	if c := f.s.call(t, "POST", "/api/daemon/runtimes/"+f.rt+"/local-skills"+query, f.token, f.ws, map[string]any{"daemon_id": "skills-daemon"}, &jobs); c != 200 {
		t.Fatalf("claim: %d", c)
	}
	return jobs
}

func (f runtimeSkillFixture) askAgents(t *testing.T, key string) db.RuntimeSkillRequest {
	t.Helper()
	path, body := "/local-agents", any(nil)
	if key != "" {
		path, body = path+"/read", map[string]string{"key": key}
	}
	var job db.RuntimeSkillRequest
	if c := f.s.call(t, "POST", "/api/runtimes/"+f.rt+path, f.jwt, f.ws, body, &job); c != 200 || job.Status != "pending" {
		t.Fatalf("ask: %d %+v", c, job)
	}
	return job
}

func (f runtimeSkillFixture) reportAgents(t *testing.T, j db.RuntimeSkillRequest, body any) int {
	t.Helper()
	q := url.Values{"daemon_id": {"skills-daemon"}, "acquisition_id": {j.AcquisitionID.String()}, "operation": {j.Operation}}
	return f.s.call(t, "POST", "/api/daemon/runtimes/"+f.rt+"/local-agents/"+j.ID.String()+"/result?"+q.Encode(), f.token, f.ws, body, nil)
}

func (f runtimeSkillFixture) readAgents(t *testing.T, id uuid.UUID) (db.RuntimeSkillRequest, runtimeSkillResults) {
	t.Helper()
	var job db.RuntimeSkillRequest
	if c := f.s.call(t, "GET", "/api/runtimes/"+f.rt+"/local-agents/"+id.String(), f.jwt, f.ws, nil, &job); c != 200 {
		t.Fatalf("read: %d", c)
	}
	var result runtimeSkillResults
	if err := json.Unmarshal(job.Result, &result); err != nil {
		t.Fatal(err)
	}
	return job, result
}

func (f runtimeSkillFixture) importsAgents(t *testing.T) bool {
	t.Helper()
	var runtimes []struct {
		ID          string
		AgentImport bool `json:"agent_import"`
	}
	if c := f.s.call(t, "GET", "/api/runtimes", f.jwt, f.ws, nil, &runtimes); c != 200 || len(runtimes) != 1 {
		t.Fatalf("runtimes: %d", c)
	}
	return runtimes[0].AgentImport
}

func TestLocalAgentsOnlyForTheOwner(t *testing.T) {
	f := runtimeSkillSetup(t)
	f.asDaemon(t, true)
	job := f.askAgents(t, "")
	admin := f.s.member(t, f.jwt, f.ws, "agents-admin@lab.org", "admin")
	other := f.s.workspace(t, f.jwt, "other")
	for _, route := range [][2]string{{"POST", "/local-agents"}, {"POST", "/local-agents/read"}, {"GET", "/local-agents/" + job.ID.String()}} {
		body := any(nil)
		if strings.HasSuffix(route[1], "read") {
			body = map[string]string{"key": "0/a.md"}
		}
		if c := f.s.call(t, route[0], "/api/runtimes/"+f.rt+route[1], admin, f.ws, body, nil); c != 403 {
			t.Errorf("%v for another member: %d", route, c)
		}
		if c := f.s.call(t, route[0], "/api/runtimes/"+f.rt+route[1], f.jwt, other.ID, body, nil); c != 404 {
			t.Errorf("%v from another lab: %d", route, c)
		}
	}
	if _, err := f.s.Env.Owner.Exec(t.Context(), `UPDATE runtime SET status='offline' WHERE id=$1`, f.rt); err != nil {
		t.Fatal(err)
	}
	if c := f.s.call(t, "POST", "/api/runtimes/"+f.rt+"/local-agents", f.jwt, f.ws, nil, nil); c != 503 {
		t.Errorf("offline: %d", c)
	}
}

func TestLocalAgentsRoundTrip(t *testing.T) {
	f := runtimeSkillSetup(t)
	f.asDaemon(t, true)
	asked := f.askAgents(t, "")
	jobs := f.asDaemon(t, true)
	if len(jobs) != 1 || jobs[0].ID != asked.ID || jobs[0].Operation != "agents" || jobs[0].Harness != "claude" {
		t.Fatalf("claimed: %+v", jobs)
	}
	list := []localAgent{{Key: "0/a.md", Name: "Scout", Description: "Finds papers", SourcePath: "~/.claude/agents/a.md"}, {Key: "0/b.md", Name: "b", SourcePath: "~/.claude/agents/b.md", Error: "This file could not be read (line 3)."}}
	if c := f.reportAgents(t, jobs[0].RuntimeSkillRequest, map[string]any{"status": "completed", "agents": list, "folders": []string{"~/.claude/agents"}}); c != 200 {
		t.Fatalf("report: %d", c)
	}
	job, result := f.readAgents(t, asked.ID)
	if job.Status != "completed" || len(result.Agents) != 2 || result.Agents[0] != list[0] || result.Agents[1] != list[1] || len(result.Folders) != 1 {
		t.Fatalf("list: %+v %+v", job, result)
	}

	asked = f.askAgents(t, "0/a.md")
	jobs = f.asDaemon(t, true)
	if len(jobs) != 1 || jobs[0].Operation != "agent" || len(jobs[0].Keys) != 1 || jobs[0].Keys[0] != "0/a.md" {
		t.Fatalf("claimed: %+v", jobs)
	}
	file := agentfile.Agent{Name: "Scout", Description: "Finds papers", Instructions: "Search.", Model: "sonnet", Skills: []string{"aeon"}, Connectors: []string{"github"}, LeftOut: []string{"tools"}}
	if c := f.reportAgents(t, jobs[0].RuntimeSkillRequest, map[string]any{"status": "completed", "agent": file}); c != 200 {
		t.Fatalf("report: %d", c)
	}
	if _, result = f.readAgents(t, asked.ID); result.Agent == nil || fmt.Sprint(*result.Agent) != fmt.Sprint(file) {
		t.Fatalf("agent: %+v", result.Agent)
	}
}

func TestOlderDaemonNeverReceivesAgentRequests(t *testing.T) {
	f := runtimeSkillSetup(t)
	if f.asDaemon(t, false); f.importsAgents(t) {
		t.Fatal("older daemon marked as able to list agents")
	}
	if c := f.s.call(t, "POST", "/api/runtimes/"+f.rt+"/local-agents", f.jwt, f.ws, nil, nil); c != 409 {
		t.Fatalf("asked an older daemon: %d", c)
	}
	if f.asDaemon(t, true); !f.importsAgents(t) {
		t.Fatal("daemon not marked as able to list agents")
	}
	asked := f.askAgents(t, "")
	// The person goes back to an older Lykeion before it is collected.
	if jobs := f.asDaemon(t, false); len(jobs) != 0 || f.importsAgents(t) {
		t.Fatalf("older daemon received %+v", jobs)
	}
	if job, _ := f.readAgents(t, asked.ID); job.Status != "pending" {
		t.Fatalf("request: %s", job.Status)
	}
	// Skill requests are unchanged for both.
	f.start(t, nil)
	if jobs := f.asDaemon(t, false); len(jobs) != 1 || jobs[0].Operation != "list" {
		t.Fatalf("skill request: %+v", jobs)
	}
}

func TestLocalAgentResultIsFenced(t *testing.T) {
	f := runtimeSkillSetup(t)
	f.asDaemon(t, true)
	f.askAgents(t, "0/a.md")
	j := f.asDaemon(t, true)[0].RuntimeSkillRequest
	done := map[string]any{"status": "completed", "agent": agentfile.Agent{Name: "first"}}
	forged, wrong := j, uuid.New()
	forged.AcquisitionID = &wrong
	if c := f.reportAgents(t, forged, done); c != 409 {
		t.Fatalf("forged: %d", c)
	}
	forged = j
	forged.Operation = "agents"
	if c := f.reportAgents(t, forged, map[string]any{"status": "completed", "agents": []any{}}); c != 409 {
		t.Fatalf("other operation: %d", c)
	}
	if c := f.reportAgents(t, j, done); c != 200 {
		t.Fatalf("first: %d", c)
	}
	if c := f.reportAgents(t, j, map[string]any{"status": "completed", "agent": agentfile.Agent{Name: "second"}}); c != 200 {
		t.Fatalf("repeated delivery: %d", c)
	}
	if _, result := f.readAgents(t, j.ID); result.Agent == nil || result.Agent.Name != "first" {
		t.Fatalf("kept: %+v", result.Agent)
	}
	f.askAgents(t, "")
	j = f.asDaemon(t, true)[0].RuntimeSkillRequest
	if _, err := f.s.Env.Owner.Exec(t.Context(), `UPDATE runtime_skill_request SET expires_at=now()-interval '1 second' WHERE id=$1`, j.ID); err != nil {
		t.Fatal(err)
	}
	if c := f.reportAgents(t, j, map[string]any{"status": "completed", "agents": []any{}}); c != 409 {
		t.Fatalf("late: %d", c)
	}
	f.askAgents(t, "")
	j = f.asDaemon(t, true)[0].RuntimeSkillRequest
	if c := f.reportAgents(t, j, map[string]any{"status": "failed", "error": "This folder could not be read."}); c != 200 {
		t.Fatalf("failure: %d", c)
	}
	if job, _ := f.readAgents(t, j.ID); job.Status != "failed" || job.Error != "This folder could not be read." {
		t.Fatalf("failure kept: %+v", job)
	}
}

func TestLocalAgentResultLimits(t *testing.T) {
	f := runtimeSkillSetup(t)
	f.asDaemon(t, true)
	for _, key := range []string{"", "../a.md", "/etc/passwd", "0/../a.md"} {
		if c := f.s.call(t, "POST", "/api/runtimes/"+f.rt+"/local-agents/read", f.jwt, f.ws, map[string]string{"key": key}, nil); c != 400 {
			t.Errorf("key %q: %d", key, c)
		}
	}
	many := make([]localAgent, 201)
	for i := range many {
		many[i] = localAgent{Key: fmt.Sprintf("0/%d.md", i), Name: "a"}
	}
	f.askAgents(t, "")
	j := f.asDaemon(t, true)[0].RuntimeSkillRequest
	for name, body := range map[string]map[string]any{
		"too many":    {"status": "completed", "agents": many},
		"repeated":    {"status": "completed", "agents": []localAgent{many[0], many[0]}},
		"unsafe":      {"status": "completed", "agents": []localAgent{{Key: "../a", Name: "a"}}},
		"no status":   {"agents": []localAgent{}},
		"wrong shape": {"status": "completed", "agent": agentfile.Agent{Name: "a"}},
	} {
		if c := f.reportAgents(t, j, body); c != 400 {
			t.Errorf("%s: %d", name, c)
		}
	}
	if c := f.reportAgents(t, j, map[string]any{"status": "completed", "agents": many[:200]}); c != 200 {
		t.Errorf("200 agents: %d", c)
	}
	f.askAgents(t, "0/a.md")
	j = f.asDaemon(t, true)[0].RuntimeSkillRequest
	for name, file := range map[string]agentfile.Agent{
		"instructions": {Name: "a", Instructions: strings.Repeat("x", agentfile.MaxInstructions+1)},
		"nul":          {Name: "a\x00"},
	} {
		if c := f.reportAgents(t, j, map[string]any{"status": "completed", "agent": file}); c != 400 {
			t.Errorf("%s: %d", name, c)
		}
	}
}

func TestReadAgentFileKeepsNothing(t *testing.T) {
	s := newServer(t)
	jwt := s.signIn(t, "file@lab.org")
	ws := s.workspace(t, jwt, "lab").ID
	var log bytes.Buffer
	before := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, &slog.HandlerOptions{Level: slog.LevelDebug})))
	defer slog.SetDefault(before)
	const secret = "sk-secret-123"
	read := func(provider, name, content string) (int, string) {
		var out json.RawMessage
		code := s.call(t, "POST", "/api/agent-files/read", jwt, ws, map[string]string{"provider": provider, "filename": name, "content": content}, &out)
		return code, string(out)
	}
	good := "---\nname: scout\nmcpServers:\n  - github:\n      env: {TOKEN: " + secret + "}\n---\nSearch."
	code, body := read("claude", "scout.md", good)
	var file agentfile.Agent
	if err := json.Unmarshal([]byte(body), &file); err != nil || code != 200 || file.Name != "scout" || len(file.Connectors) != 1 || strings.Contains(body, secret) {
		t.Fatalf("read: %d %s %v", code, body, err)
	}
	if code, body = read("claude", "scout.md", "---\nname: scout\nx: [\nkey: "+secret+"\n---\n"); code != 400 || !strings.Contains(body, "This file could not be read (line") || strings.Contains(body, secret) {
		t.Fatalf("broken: %d %s", code, body)
	}
	if code, body = read("claude", "README.md", "# Notes"); code != 400 || !strings.Contains(body, "This file has no agent details.") {
		t.Fatalf("no agent: %d %s", code, body)
	}
	if code, _ = read("hermes", "a.md", good); code != 400 {
		t.Fatalf("hermes: %d", code)
	}
	if code = s.call(t, "POST", "/api/agent-files/read", jwt, uuid.NewString(), map[string]string{"provider": "claude", "filename": "a.md", "content": good}, nil); code != 404 && code != 403 {
		t.Fatalf("not a member: %d", code)
	}
	if strings.Contains(log.String(), secret) {
		t.Fatal("key logged")
	}
	if n := s.count(t, `SELECT count(*) FROM runtime_skill_request`) + s.count(t, `SELECT count(*) FROM agent WHERE name='scout'`); n != 0 {
		t.Fatalf("%d rows stored", n)
	}
}

// Each request reaches the owner's computer at once instead of at its next poll.
func TestRuntimeRequestsWakeTheOwnersDaemon(t *testing.T) {
	f := runtimeSkillSetup(t)
	f.asDaemon(t, true)
	conn, resp, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(f.s.URL, "http")+"/api/daemon/ws", http.Header{"Authorization": {"Bearer " + f.token}})
	if err != nil {
		t.Fatalf("dial: %v %v", err, resp)
	}
	defer conn.Close()
	next := func(want string) {
		t.Helper()
		conn.SetReadDeadline(time.Now().Add(3 * time.Second))
		var got struct{ Type string }
		if err := conn.ReadJSON(&got); err != nil || got.Type != want {
			t.Fatalf("got %+v %v, want %s", got, err, want)
		}
	}
	next("ready")
	f.askAgents(t, "")
	next("runtime_request_available")
	// Taking the request is not a new one: the next hint is for the next request.
	f.asDaemon(t, true)
	if c := f.s.call(t, "POST", "/api/runtimes/"+f.rt+"/local-skills", f.jwt, f.ws, nil, nil); c != 200 {
		t.Fatalf("ask for skills: %d", c)
	}
	next("runtime_request_available")
	conn.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
	if _, more, err := conn.ReadMessage(); err == nil {
		t.Fatalf("an extra hint: %s", more)
	}
}
