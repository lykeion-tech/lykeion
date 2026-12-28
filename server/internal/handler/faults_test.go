package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"lykeion/server/internal/testutil"
)

// fault makes one of a request's queries fail: the at-th.
type fault struct {
	at int32
	n  atomic.Int32
	mu sync.Mutex
	q  string // the query that failed
}

func (f *fault) query() string { f.mu.Lock(); defer f.mu.Unlock(); return f.q }

type faultKey struct{}

// faults is a pgx tracer that breaks the query a request's fault names.
type faults struct{}

func (faults) TraceQueryStart(ctx context.Context, conn *pgx.Conn, q pgx.TraceQueryStartData) context.Context {
	f, _ := ctx.Value(faultKey{}).(*fault)
	if f == nil || f.n.Add(1) != f.at {
		return ctx
	}
	f.mu.Lock()
	f.q = strings.Join(strings.Fields(q.SQL), " ")
	f.mu.Unlock()
	if conn.PgConn().TxStatus() != 'I' {
		// As when a statement fails: the transaction can only roll back.
		_ = conn.PgConn().Exec(context.WithoutCancel(ctx), "SELECT 1/0").Close()
		return ctx
	}
	dead, cancel := context.WithCancel(ctx)
	cancel()
	return dead
}

func (faults) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// breakable is a server whose next request can lose a query.
type breakable struct {
	*server
	next   atomic.Pointer[fault]
	tables string
}

func newBreakable(t *testing.T) *breakable {
	t.Helper()
	env := *testutil.Setup(t)
	cfg := env.App.Config()
	cfg.ConnConfig.Tracer = faults{}
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	env.App = pool
	b := &breakable{server: newServerOn(t, &env)}
	router := b.Config.Handler
	b.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if f := b.next.Swap(nil); f != nil {
			r = r.WithContext(context.WithValue(r.Context(), faultKey{}, f))
		}
		router.ServeHTTP(w, r)
	})
	rows, err := env.Owner.Query(t.Context(), `SELECT format('SELECT %L, md5(coalesce(string_agg(t::text, E''\n'' ORDER BY t::text), '''')) FROM %I t', tablename, tablename) FROM pg_tables WHERE schemaname = 'public'`)
	if err != nil {
		t.Fatal(err)
	}
	parts, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	b.tables = strings.Join(parts, " UNION ALL ")
	return b
}

// saved is a fingerprint of every table.
func (b *breakable) saved(t *testing.T) map[string]string {
	t.Helper()
	rows, err := b.Env.Owner.Query(t.Context(), b.tables)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for rows.Next() {
		var table, sum string
		if err := rows.Scan(&table, &sum); err != nil {
			t.Fatal(err)
		}
		out[table] = sum
	}
	if rows.Err() != nil {
		t.Fatal(rows.Err())
	}
	return out
}

func changed(a, b map[string]string) []string {
	var out []string
	for table := range a {
		if a[table] != b[table] {
			out = append(out, table)
		}
	}
	slices.Sort(out)
	return out
}

// each repeats a request, failing its first query, then its second, and so on
// until it goes through. Every failure must be told to the caller and leave
// nothing behind: a request saves all of its changes or none.
func (b *breakable) each(t *testing.T, name string, do func() int) {
	t.Helper()
	before := b.saved(t)
	for at := int32(1); at < 400; at++ {
		f := &fault{at: at}
		b.next.Store(f)
		code := do()
		q := f.query()
		if q == "" {
			if code >= 400 {
				t.Errorf("%s: %d with nothing wrong", name, code)
			}
			return
		}
		diff := changed(before, b.saved(t))
		if code < 400 {
			if len(diff) == 0 && !strings.HasPrefix(name, "GET ") {
				t.Errorf("%s: answered %d but saved nothing when query %d failed: %.90s", name, code, at, q)
			}
			if len(diff) > 0 {
				return // it was saved; what failed comes after
			}
			continue
		}
		if len(diff) > 0 {
			t.Errorf("%s: answered %d but had changed %v when query %d failed: %.90s", name, code, diff, at, q)
			before = b.saved(t)
		}
		if code < 500 {
			t.Errorf("%s: blamed the caller (%d) when query %d failed: %.90s", name, code, at, q)
		}
	}
}

// request sends one JSON request through each, and reads the answer into out.
func (b *breakable) request(t *testing.T, method, path, tok, ws string, body, out any) {
	t.Helper()
	b.each(t, method+" "+path, func() int {
		t.Helper()
		data, _ := json.Marshal(body)
		req, err := http.NewRequestWithContext(t.Context(), method, b.URL+path, bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+tok)
		if ws != "" {
			req.Header.Set("X-Workspace-ID", ws)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		answer, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode < 400 && out != nil {
			if err := json.Unmarshal(answer, out); err != nil {
				t.Fatalf("%s %s: %v: %s", method, path, err, answer)
			}
		}
		if resp.StatusCode >= 400 && resp.StatusCode < 500 {
			t.Logf("%s %s: %s", method, path, answer)
		}
		return resp.StatusCode
	})
}

type idOnly struct{ ID string }

// faultyLab is a workspace with an owner and a member.
func faultyLab(t *testing.T) (b *breakable, owner, mate, ws string, do func(method, path string, body, out any)) {
	t.Helper()
	b = newBreakable(t)
	b.builtIns(t)
	owner = b.signIn(t, "a@lab.org")
	ws = b.workspace(t, owner, "lab").ID
	mate = b.member(t, owner, ws, "b@lab.org", "member")
	return b, owner, mate, ws, func(method, path string, body, out any) {
		t.Helper()
		b.request(t, method, path, owner, ws, body, out)
	}
}

func TestAFailedQuerySavesNothingAboutPeople(t *testing.T) {
	b, a, mate, ws, do := faultyLab(t)
	lab, them := "/api/workspaces/"+ws, b.userID(t, mate)
	do("POST", "/api/workspaces", map[string]string{"name": "Second lab", "slug": "second"}, nil)
	do("PATCH", "/api/me", map[string]string{"name": "Ada", "career_stage": "postdoc"}, nil)
	do("PATCH", lab, map[string]string{"name": "New lab"}, nil)
	do("PATCH", lab+"/settings", map[string]any{"settings": map[string]any{}}, nil)
	do("POST", lab+"/invitations", map[string]string{"email": "c@lab.org", "role": "member"}, nil)
	inv := b.invite(t, a, ws, "d@lab.org", "member")
	b.request(t, "POST", "/api/invitations/"+inv+"/accept", b.signIn(t, "d@lab.org"), "", nil, nil)
	do("PATCH", lab+"/members/"+them, map[string]string{"role": "admin"}, nil)
	var token struct{ ID, Token string }
	do("POST", "/api/tokens", map[string]string{"name": "laptop"}, &token)
	do("DELETE", "/api/tokens/"+token.ID, nil, nil)
	// They leave work behind in the lab: an agent, a paper and a study.
	b.newAgent(t, mate, ws, "Theirs", "claude")
	if code := b.call(t, "POST", csProjects, mate, ws, map[string]string{"name": "Their paper"}, nil); code != 201 {
		t.Fatal(code)
	}
	b.request(t, "DELETE", "/api/me", mate, "", nil, nil)
	b.request(t, "POST", lab+"/leave", b.member(t, a, ws, "e@lab.org", "member"), ws, nil, nil)
	do("DELETE", lab, nil, nil)
}

func TestAFailedQuerySavesNothingAboutAgents(t *testing.T) {
	b, a, _, ws, do := faultyLab(t)
	csRegister(t, b.server, a, ws, "laptop", "claude")
	var agent, copied, team, autoresearch, trigger idOnly
	do("POST", "/api/agents", map[string]string{"stage": "grounding", "name": "Reader", "harness": "claude"}, &agent)
	do("PATCH", "/api/agents/"+agent.ID, map[string]string{"name": "Close reader"}, nil)
	do("GET", "/api/agents/"+agent.ID, nil, nil)
	do("GET", "/api/agents/"+agent.ID+"/customize", nil, nil)
	do("PUT", "/api/agents/"+agent.ID+"/customize", map[string]any{"skills": []any{}, "connectors": []any{}}, nil)
	do("POST", "/api/agents/"+agent.ID+"/duplicate", map[string]string{"name": "Second reader"}, &copied)
	do("POST", "/api/agents/"+copied.ID+"/archive", nil, nil)
	lead, aud, mem := b.newAgent(t, a, ws, "lead", "claude"), b.newAgent(t, a, ws, "aud", "codex"), b.newAgent(t, a, ws, "mem", "claude")
	do("POST", "/api/teams", formFor(lead, aud, mem), &team)
	do("PATCH", "/api/teams/"+team.ID, map[string]string{"description": "Reads closely"}, nil)
	do("POST", "/api/teams/"+team.ID+"/duplicate", map[string]string{"name": "Second Team"}, nil)
	do("DELETE", "/api/teams/"+team.ID, nil, nil)
	do("POST", "/api/autoresearch", map[string]any{"title": "Digest", "description": "Read the news", "execution_mode": "run_only",
		"assignee": map[string]any{"type": "agent", "id": agent.ID}, "scope": b.stageScope(t, agent.ID)}, &autoresearch)
	path := "/api/autoresearch/" + autoresearch.ID
	do("PATCH", path, map[string]string{"title": "Weekly digest"}, nil)
	do("POST", path+"/triggers", map[string]any{"kind": "schedule", "cron": "@daily", "tz": "UTC"}, &trigger)
	do("POST", path+"/pause", map[string]string{"reason": "holiday"}, nil)
	do("POST", path+"/resume", nil, nil)
	do("POST", path+"/run", nil, nil)
	do("GET", path+"/runs", nil, nil)
	if _, err := b.Env.Owner.Exec(t.Context(), `UPDATE agent_run SET status = 'cancelled' WHERE workspace_id = $1`, ws); err != nil {
		t.Fatal(err)
	}
	do("DELETE", path, nil, nil)
}

func TestAFailedQuerySavesNothingAboutStudies(t *testing.T) {
	b, a, _, ws, do := faultyLab(t)
	csRegister(t, b.server, a, ws, "laptop", "claude")
	var project, note idOnly
	do("POST", "/api/researches", map[string]string{"name": "Sleep"}, &project)
	do("PATCH", "/api/researches/"+project.ID, map[string]string{"name": "Sleep and memory"}, nil)
	do("POST", "/api/cards", map[string]any{"question": "Do naps help?"}, nil)
	agent := b.stagedAgent(t, a, ws, "grounding")
	do("POST", "/api/study-drafts", draftBody(agent), nil)

	proposal := "/api/study-proposals/" + uuid.NewString()
	do("PUT", proposal, map[string]any{"revision": 0, "description": "Compare naps", "stage": "grounding", "assignee": map[string]any{"type": "agent", "agent_id": agent}}, nil)
	do("POST", proposal+"/start", map[string]any{"revision": 1, "operation_id": uuid.NewString()}, nil)

	c := b.idleCard(t, a, ws, "Does sleep consolidate memory?")
	card := "/api/cards/" + c.ID
	do("GET", card, nil, nil)
	do("PATCH", card+"/properties", map[string]any{"research_id": project.ID}, nil)
	do("POST", card+"/comments", map[string]string{"body": "Look at naps too."}, nil)
	do("PUT", card+"/reactions", map[string]string{"emoji": "👍"}, nil)
	do("DELETE", card+"/reactions", map[string]string{"emoji": "👍"}, nil)
	do("PUT", "/api/shares", map[string]string{"source_kind": "study", "source_id": c.ID}, nil)
	do("DELETE", "/api/shares?source_kind=study&source_id="+c.ID, nil, nil)
	do("POST", card+"/stop", map[string]string{"reason": "enough"}, nil)
	do("DELETE", card, nil, nil)

	do("POST", "/api/decisions/manual", map[string]string{"title": "Pick a dataset"}, &note)
	do("PATCH", "/api/decisions/"+note.ID+"/manual", map[string]string{"title": "Pick the dataset"}, nil)
	do("PUT", "/api/decisions/"+note.ID+"/triage", map[string]string{"decide_by": "today"}, nil)
	do("POST", "/api/decisions/"+note.ID+"/archive", nil, nil)
	do("POST", "/api/decisions/"+note.ID+"/revive", nil, nil)
	do("POST", "/api/decisions/"+note.ID+"/resolve", nil, nil)
	do("DELETE", "/api/researches/"+project.ID, nil, nil)
}

func TestAFailedQuerySavesNothingAboutPapersAndChats(t *testing.T) {
	b, a, mate, ws, do := faultyLab(t)
	csRegister(t, b.server, a, ws, "laptop", "claude")
	them := b.userID(t, mate)
	var paper, chat, cell idOnly
	do("POST", csProjects, map[string]string{"name": "Paper"}, &paper)
	path := csProjects + "/" + paper.ID
	do("PATCH", path, map[string]string{"name": "The paper"}, nil)
	do("POST", path+"/members", map[string]string{"user_id": them, "role": "member"}, nil)
	do("DELETE", path+"/members/"+them, nil, nil)
	do("POST", path+"/chats", map[string]string{"cli": "claude"}, &chat)
	do("POST", path+"/chats/"+chat.ID+"/cells", map[string]string{"kernel": "python3", "source": "1"}, &cell)
	do("POST", path+"/chats/"+chat.ID+"/kernel", map[string]string{"op": "interrupt"}, nil)
	do("POST", path+"/environment", map[string]any{"chat_id": chat.ID, "python": "3.12"}, nil)
	do("GET", path+"/environment", nil, nil)
	b.each(t, "upload a file", func() int {
		code, _ := csUpload(t, b.server, a, ws, paper.ID, "run.py", 0, false, []byte("print(1)"))
		return code
	})
	do("POST", path+"/runs", map[string]any{"chat_id": chat.ID, "script": "run.py"}, nil)
	b.mustUpdate(t, `UPDATE coresearch_project SET mode = 'cowrite' WHERE id = $1`, paper.ID)
	if code, _ := csUpload(t, b.server, a, ws, paper.ID, "main.tex", 0, false, []byte("text")); code != 201 {
		t.Fatal(code)
	}
	do("POST", path+"/builds", nil, nil)
	var idle idOnly
	do("POST", csProjects, map[string]string{"name": "Old paper"}, &idle)
	do("POST", csProjects+"/"+idle.ID+"/archive", nil, nil)

	var boot struct {
		Conversation struct{ ID string }
	}
	do("POST", "/api/coresearch/bootstrap", nil, &boot)
	turn := "/api/coresearch/conversations/" + boot.Conversation.ID
	do("POST", turn+"/turns", map[string]string{"body": "What is known about naps?", "request_id": uuid.NewString()}, nil)
	do("PATCH", turn, map[string]string{"title": "Naps"}, nil)
	b.mustUpdate(t, `UPDATE agent_run SET status = 'cancelled' WHERE kind = 'coresearch'`)
	do("DELETE", turn, nil, nil)

	var private, draft struct{ Chat idOnly }
	do("POST", labChats, nil, &private)
	do("POST", labChats+"/"+private.Chat.ID+"/questions", map[string]string{"text": "What is known?", "harness": "claude"}, nil)
	do("GET", labChats+"/"+private.Chat.ID+"/messages", nil, nil)
	do("DELETE", labChats+"/"+private.Chat.ID, nil, nil)
	do("POST", labChats, map[string]string{"purpose": "manual_decision_draft"}, &draft)
	empty := map[string]any{"title": "", "context": "", "deadline": nil, "card_id": nil}
	do("PUT", labChats+"/"+draft.Chat.ID+"/draft", map[string]any{"title": "Dataset", "context": "", "deadline": nil, "card_id": nil}, nil)
	do("POST", labChats+"/"+draft.Chat.ID+"/questions", map[string]any{"user_request": "Draft", "current_draft": empty, "harness": "claude", "request_id": uuid.NewString()}, nil)
}

func TestAFailedQuerySavesNothingAboutRuns(t *testing.T) {
	b, a, _, ws, do := faultyLab(t)
	mine := b.personalToken(t, a)
	daemon := func(path string, body, out any) {
		t.Helper()
		b.request(t, "POST", "/api/daemon/"+path, mine, "", body, out)
	}
	c := b.idleCard(t, a, ws, "Does sleep consolidate memory?")
	var rts []idOnly
	daemon("register", map[string]any{"workspace_id": ws, "daemon_id": "d1", "harnesses": []string{"claude"}}, &rts)
	ref := map[string]any{"workspace_id": ws, "runtime_id": rts[0].ID}
	daemon("heartbeat", map[string]any{"runtimes": []any{ref}}, nil)
	for _, end := range []string{"complete", "fail"} {
		b.queue(t, ws, c.ID, b.userID(t, a), "claude")
		var claimed []struct {
			AgentRun struct {
				ID      string
				Attempt int32
			} `json:"agent_run"`
			Token string
		}
		daemon("agent-runs/claim", map[string]any{"runtimes": []any{ref}, "slots": 1}, &claimed)
		if len(claimed) != 1 {
			t.Fatalf("claimed %+v", claimed)
		}
		run := "agent-runs/" + claimed[0].AgentRun.ID
		call := map[string]any{"workspace_id": ws, "runtime_id": rts[0].ID, "attempt": claimed[0].AgentRun.Attempt}
		daemon(run+"/start", call, nil)
		call["messages"] = []any{map[string]any{"seq": 1, "type": "text", "content": "Reading."}}
		daemon(run+"/messages", call, nil)
		delete(call, "messages")
		b.request(t, "GET", fmt.Sprintf("/api/daemon/%s/status?workspace_id=%s&runtime_id=%s&attempt=%d", run, ws, rts[0].ID, claimed[0].AgentRun.Attempt), mine, "", nil, nil)
		b.request(t, "POST", "/api/role/records", claimed[0].Token, "", map[string]any{"kind": "question", "body": map[string]string{"text": "Do naps count?"}}, nil)
		daemon(run+"/"+end, call, nil)
	}
	do("PATCH", "/api/runtimes/"+rts[0].ID, map[string]string{"custom_name": "Laptop"}, nil)
	do("DELETE", "/api/runtimes/"+rts[0].ID, nil, nil)
}
