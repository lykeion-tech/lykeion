package handler

import (
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"lykeion/server/internal/auth"
)

const shareTitleAnswer = `[{"id":"openalex:W1","title":"A title","doi":"10.1/a","year":2013}]`

type shareOut struct {
	URL     string `json:"url"`
	TakenAt string `json:"taken_at"`
}

type sharedRun struct {
	Stage, Role, Agent, Status string
	Round                      int
	Entries                    []struct {
		Type   string
		Text   string
		Titles []string
	}
	Finding      *string `json:"finding"`
	HandInStatus *string `json:"hand_in_status"`
	Sources      []struct{ Kind, ID, Title string }
}

type sharedSnapshot struct {
	Version                int
	Kind, Title, Workspace string
	SharedBy               string `json:"shared_by"`
	TakenAt                string `json:"taken_at"`
	Runs                   []sharedRun
	Messages               []struct{ Kind, Body string }
}

func (s *server) storedSnapshot(t *testing.T, sourceCol, id string) (sharedSnapshot, string) {
	t.Helper()
	var raw string
	if err := s.Env.Owner.QueryRow(t.Context(), `SELECT snapshot::text FROM chat_share WHERE `+sourceCol+` = $1`, id).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var snap sharedSnapshot
	if err := json.Unmarshal([]byte(raw), &snap); err != nil {
		t.Fatal(err)
	}
	return snap, raw
}

// shareRun files a run on the card and returns its id.
func (s *server) shareRun(t *testing.T, card, role, status, harness string, attempt int, offset string) string {
	t.Helper()
	var id string
	if err := s.Env.Owner.QueryRow(t.Context(), `INSERT INTO agent_run(workspace_id, card_id, responsible_user_id, board_column, round, role, harness, prompt, status, attempt, created_at)
		SELECT workspace_id, id, owner_id, 'grounding', 1, $2, $3, 'PROMPT_LEAK', $4, $5, now() + $6::interval FROM card WHERE id = $1 RETURNING id`,
		card, role, harness, status, attempt, offset).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func (s *server) runMessage(t *testing.T, run string, attempt, seq int, typ, tool, content string) {
	t.Helper()
	s.mustUpdate(t, `INSERT INTO agent_run_message(workspace_id, agent_run_id, attempt, seq, type, tool, content)
		SELECT workspace_id, id, $2, $3, $4, $5, $6::jsonb FROM agent_run WHERE id = $1`, run, attempt, seq, typ, tool, content)
}

func TestShareStudySnapshot(t *testing.T) {
	s := newServer(t)
	s.H.PublicURL = "https://lab.example"
	a := s.signIn(t, "a@lab.org")
	w := s.workspace(t, a, "lab-a")
	card := s.groundedStudy(t, a, w.ID, map[string]any{"answer": shareTitleAnswer}, "")

	lead := s.shareRun(t, card, "leader", "completed", "claude", 2, "0 s")
	s.runMessage(t, lead, 1, 1, "text", "", `"ATTEMPT_ONE_LEAK"`)
	s.runMessage(t, lead, 2, 1, "text", "", `"The effect holds."`)
	s.mustUpdate(t, `INSERT INTO record(workspace_id, card_id, board_column, round, kind, key, role, body, agent_run_id)
		SELECT workspace_id, card_id, 'grounding', 1, 'hand_in', 'h1', 'leader', $2::jsonb, id FROM agent_run WHERE id = $1`,
		lead, `{"attempt":2,"hand_in":{"status":"done","finding":"X raises Y.","answer":"a"}}`)

	member := s.shareRun(t, card, "member", "completed", "claude", 1, "1 s")
	s.runMessage(t, member, 1, 1, "thinking", "", `"THINKING_LEAK"`)
	s.runMessage(t, member, 1, 2, "tool_use", "Bash", `{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"python INPUT_LEAK.py --token sk-SECRET"}}`)
	s.runMessage(t, member, 1, 3, "tool_result", "", `{"tool_use_id":"t1","content":"OUTPUT_LEAK"}`)
	s.runMessage(t, member, 1, 4, "text", "", `"Member text."`)
	s.mustUpdate(t, `INSERT INTO attachment(workspace_id, uploader_id, card_id, name, content_type, size_bytes, sha256, blob_key)
		SELECT workspace_id, owner_id, id, 'ATTACHMENT_LEAK.csv', 'text/csv', 1, 'x', 'k' FROM card WHERE id = $1`, card)

	var out shareOut
	if code := s.call(t, "PUT", "/api/shares", a, w.ID, map[string]string{"source_kind": "study", "source_id": card}, &out); code != 200 {
		t.Fatalf("put %d", code)
	}
	if !strings.HasPrefix(out.URL, "https://lab.example/app/#/shared/lyks_") || out.TakenAt == "" {
		t.Fatalf("out %+v", out)
	}
	snap, raw := s.storedSnapshot(t, "card_id", card)
	if snap.Version != 1 || snap.Kind != "study" || snap.Title != "does x cause y?" || snap.Workspace != "Lab lab-a" || snap.SharedBy == "" || snap.Messages != nil {
		t.Fatalf("snapshot %s", raw)
	}
	if len(snap.Runs) != 2 || snap.Runs[0].Role != "leader" || snap.Runs[1].Role != "member" {
		t.Fatalf("runs %s", raw)
	}
	l, m := snap.Runs[0], snap.Runs[1]
	if len(l.Entries) != 1 || l.Entries[0].Text != "The effect holds." || l.Finding == nil || *l.Finding != "X raises Y." ||
		l.HandInStatus == nil || *l.HandInStatus != "done" || len(l.Sources) != 1 || l.Sources[0].ID != "doi:10.1/a" || l.Sources[0].Title != "A title" {
		t.Fatalf("lead %s", raw)
	}
	if len(m.Entries) != 2 || m.Entries[0].Type != "steps" || len(m.Entries[0].Titles) != 1 || m.Entries[0].Titles[0] != "Run a Python script" ||
		m.Entries[1].Text != "Member text." || m.Finding != nil || m.Sources != nil {
		t.Fatalf("member %s", raw)
	}
	for _, leak := range []string{"INPUT_LEAK", "sk-SECRET", "OUTPUT_LEAK", "THINKING_LEAK", "ATTEMPT_ONE_LEAK", "ATTACHMENT_LEAK", "PROMPT_LEAK"} {
		if strings.Contains(raw, leak) {
			t.Errorf("snapshot holds %s: %s", leak, raw)
		}
	}
}

func TestShareRefreshKeepsLink(t *testing.T) {
	s := newServer(t)
	a := s.signIn(t, "a@lab.org")
	w := s.workspace(t, a, "lab-a")
	card := s.idleCard(t, a, w.ID, "q").ID
	run := s.shareRun(t, card, "leader", "running", "claude", 1, "0 s")
	s.runMessage(t, run, 1, 1, "text", "", `"First."`)
	body := map[string]string{"source_kind": "study", "source_id": card}
	var first, got, second shareOut
	if code := s.call(t, "PUT", "/api/shares", a, w.ID, body, &first); code != 200 {
		t.Fatalf("put %d", code)
	}
	_, before := s.storedSnapshot(t, "card_id", card)
	s.runMessage(t, run, 1, 2, "text", "", `"Later text."`)
	q := "/api/shares?source_kind=study&source_id=" + card
	if code := s.call(t, "GET", q, a, w.ID, nil, &got); code != 200 || got != first {
		t.Fatalf("get %d %+v %+v", code, got, first)
	}
	if _, now := s.storedSnapshot(t, "card_id", card); now != before {
		t.Fatalf("GET changed the snapshot")
	}
	if code := s.call(t, "PUT", "/api/shares", a, w.ID, body, &second); code != 200 || second.URL != first.URL || second.TakenAt == first.TakenAt {
		t.Fatalf("refresh %d %+v %+v", code, second, first)
	}
	if _, raw := s.storedSnapshot(t, "card_id", card); !strings.Contains(raw, "Later text.") {
		t.Fatalf("refresh kept the old snapshot: %s", raw)
	}
}

func TestShareConcurrentPuts(t *testing.T) {
	s := newServer(t)
	a := s.signIn(t, "a@lab.org")
	w := s.workspace(t, a, "lab-a")
	card := s.idleCard(t, a, w.ID, "q").ID
	body := map[string]string{"source_kind": "study", "source_id": card}
	var wg sync.WaitGroup
	outs, codes := make([]shareOut, 2), make([]int, 2)
	for i := range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes[i] = s.call(t, "PUT", "/api/shares", a, w.ID, body, &outs[i])
		}()
	}
	wg.Wait()
	if codes[0] != 200 || codes[1] != 200 || outs[0].URL != outs[1].URL {
		t.Fatalf("codes %v outs %+v", codes, outs)
	}
	var n int
	if err := s.Env.Owner.QueryRow(t.Context(), `SELECT count(*) FROM chat_share WHERE card_id = $1`, card).Scan(&n); err != nil || n != 1 {
		t.Fatalf("rows %d %v", n, err)
	}
}

func TestShareRunningStudy(t *testing.T) {
	s := newServer(t)
	a := s.signIn(t, "a@lab.org")
	w := s.workspace(t, a, "lab-a")
	card := s.idleCard(t, a, w.ID, "q").ID
	s.shareRun(t, card, "leader", "running", "claude", 1, "0 s")
	if code := s.call(t, "PUT", "/api/shares", a, w.ID, map[string]string{"source_kind": "study", "source_id": card}, nil); code != 200 {
		t.Fatalf("put %d", code)
	}
	snap, raw := s.storedSnapshot(t, "card_id", card)
	if len(snap.Runs) != 1 || snap.Runs[0].Entries == nil || len(snap.Runs[0].Entries) != 0 || snap.Runs[0].Status != "running" {
		t.Fatalf("snapshot %s", raw)
	}
	if !strings.Contains(raw, `"entries": []`) && !strings.Contains(raw, `"entries":[]`) {
		t.Fatalf("entries not an empty list: %s", raw)
	}
}

// shareConversation files a's conversation in a project of the given mode,
// with messages in order.
func (s *server) shareConversation(t *testing.T, tok, ws, mode string, messages [][2]string) string {
	t.Helper()
	owner := s.userID(t, tok)
	agent, project, chat, conversation := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	s.mustUpdate(t, `INSERT INTO agent(id,workspace_id,owner_id,harness,name) VALUES ($1,$2,$3,'claude',$4)`, agent, ws, owner, "Aristotle "+agent)
	s.mustUpdate(t, `INSERT INTO coresearch_project(id,workspace_id,name,created_by,conversation_owner_id,mode) VALUES ($1,$2,'p',$3,$3,$4)`, project, ws, owner, mode)
	s.mustUpdate(t, `INSERT INTO coresearch_member(workspace_id,project_id,user_id,role) VALUES ($1,$2,$3,'owner')`, ws, project, owner)
	s.mustUpdate(t, `INSERT INTO coresearch_chat(id,workspace_id,project_id,owner_id,mode,cli) VALUES ($1,$2,$3,$4,$5,'claude')`, chat, ws, project, owner, mode)
	s.mustUpdate(t, `INSERT INTO coresearch_conversation(id,workspace_id,owner_id,agent_id,project_id,chat_id,title) VALUES ($1,$2,$3,$4,$5,$6,'My chat')`, conversation, ws, owner, agent, project, chat)
	for i, m := range messages {
		s.mustUpdate(t, `INSERT INTO coresearch_message(workspace_id,chat_id,kind,body,created_at) VALUES ($1,$2,$3,$4,now() + make_interval(secs => $5))`, ws, chat, m[0], m[1], i)
	}
	return conversation
}

func TestShareOwnership(t *testing.T) {
	s, owner, member, _, ws, _ := csFixture(t)
	card := s.idleCard(t, owner, ws, "q").ID
	study := map[string]string{"source_kind": "study", "source_id": card}
	if code := s.call(t, "PUT", "/api/shares", member, ws, study, nil); code != 403 {
		t.Fatalf("member put %d", code)
	}
	if code := s.call(t, "PUT", "/api/shares", owner, ws, study, nil); code != 200 {
		t.Fatalf("owner put %d", code)
	}
	if code := s.call(t, "DELETE", "/api/shares?source_kind=study&source_id="+card, member, ws, nil, nil); code != 403 {
		t.Fatalf("member delete %d", code)
	}
	conv := s.shareConversation(t, owner, ws, "experiment", nil)
	if code := s.call(t, "PUT", "/api/shares", member, ws, map[string]string{"source_kind": "conversation", "source_id": conv}, nil); code != 404 {
		t.Fatalf("member conversation %d", code)
	}
	cowrite := s.shareConversation(t, owner, ws, "cowrite", nil)
	if code := s.call(t, "PUT", "/api/shares", owner, ws, map[string]string{"source_kind": "conversation", "source_id": cowrite}, nil); code != 400 {
		t.Fatalf("cowrite %d", code)
	}
	other := s.workspace(t, owner, "share-other").ID
	if code := s.call(t, "PUT", "/api/shares", owner, other, study, nil); code != 404 {
		t.Fatalf("other workspace %d", code)
	}
	for _, in := range []map[string]string{{"source_kind": "file", "source_id": card}, {"source_kind": "study", "source_id": "nope"}} {
		if code := s.call(t, "PUT", "/api/shares", owner, ws, in, nil); code != 400 {
			t.Fatalf("%v: %d", in, code)
		}
	}
}

func TestShareConversationSnapshot(t *testing.T) {
	s := newServer(t)
	a := s.signIn(t, "a@lab.org")
	w := s.workspace(t, a, "lab-a")
	conv := s.shareConversation(t, a, w.ID, "experiment", [][2]string{
		{"turn", "Is X linked to Y?"},
		{"reply", "Yes, here is a plan.\n```study-draft\n{\"question\":\"DRAFT_LEAK\"}\n```\n"},
		{"failure", "FAILURE_LEAK"},
		{"comment", "COMMENT_LEAK"},
		{"turn", "Thanks."},
	})
	var out shareOut
	if code := s.call(t, "PUT", "/api/shares", a, w.ID, map[string]string{"source_kind": "conversation", "source_id": conv}, &out); code != 200 {
		t.Fatalf("put %d", code)
	}
	snap, raw := s.storedSnapshot(t, "conversation_id", conv)
	if snap.Kind != "conversation" || snap.Title != "My chat" || snap.Runs != nil || len(snap.Messages) != 3 ||
		snap.Messages[0].Kind != "turn" || snap.Messages[1].Body != "Yes, here is a plan." || snap.Messages[2].Body != "Thanks." {
		t.Fatalf("snapshot %s", raw)
	}
	for _, leak := range []string{"DRAFT_LEAK", "FAILURE_LEAK", "COMMENT_LEAK", "study-draft"} {
		if strings.Contains(raw, leak) {
			t.Errorf("snapshot holds %s", leak)
		}
	}
	var got shareOut
	if code := s.call(t, "GET", "/api/shares?source_kind=conversation&source_id="+conv, a, w.ID, nil, &got); code != 200 || got != out {
		t.Fatalf("get %d %+v", code, got)
	}
}

func TestShareSharerWithoutNameHidesEmail(t *testing.T) {
	s := newServer(t)
	a := s.signIn(t, "private.person@lab.org")
	w := s.workspace(t, a, "lab-a")
	s.mustUpdate(t, `UPDATE "user" SET name = '' WHERE id = $1`, s.userID(t, a))
	card := s.idleCard(t, a, w.ID, "q").ID
	if code := s.call(t, "PUT", "/api/shares", a, w.ID, map[string]string{"source_kind": "study", "source_id": card}, nil); code != 200 {
		t.Fatalf("put %d", code)
	}
	snap, raw := s.storedSnapshot(t, "card_id", card)
	if snap.SharedBy != "A Lykeion user" || strings.Contains(raw, "private.person") {
		t.Fatalf("snapshot %s", raw)
	}
}

func TestShareDelete(t *testing.T) {
	s := newServer(t)
	a := s.signIn(t, "a@lab.org")
	w := s.workspace(t, a, "lab-a")
	card := s.idleCard(t, a, w.ID, "q").ID
	q := "/api/shares?source_kind=study&source_id=" + card
	if code := s.call(t, "DELETE", q, a, w.ID, nil, nil); code != 404 {
		t.Fatalf("delete before share %d", code)
	}
	if code := s.call(t, "PUT", "/api/shares", a, w.ID, map[string]string{"source_kind": "study", "source_id": card}, nil); code != 200 {
		t.Fatalf("put %d", code)
	}
	if code := s.call(t, "DELETE", q, a, w.ID, nil, nil); code != 204 {
		t.Fatalf("delete %d", code)
	}
	if code := s.call(t, "GET", q, a, w.ID, nil, nil); code != 404 {
		t.Fatalf("get after delete %d", code)
	}
}

// Stopping a share takes access away, so it works in a read-only workspace.
func TestShareDeleteWhileReadOnly(t *testing.T) {
	s := newServer(t)
	tok, ws := s.planLab(t)
	card := s.idleCard(t, tok, ws, "q").ID
	token := s.shareToken(t, tok, ws, "study", card)
	s.people(t, ws, 1)
	s.plans(t, ws, "", 0)
	s.over(t, ws, 15)
	if code := s.call(t, "PUT", "/api/shares", tok, ws, map[string]string{"source_kind": "study", "source_id": card}, nil); code != 402 {
		t.Fatalf("put while read-only %d", code)
	}
	if code := s.call(t, "DELETE", "/api/shares?source_kind=study&source_id="+card, tok, ws, nil, nil); code != 204 {
		t.Fatalf("delete while read-only %d", code)
	}
	if code, _, _ := s.readShared(t, tok, token); code != 404 {
		t.Fatalf("link after delete %d", code)
	}
}

// readShared fetches a share link's snapshot and returns the status, the
// Cache-Control header and the body.
func (s *server) readShared(t *testing.T, tok, token string) (int, string, string) {
	t.Helper()
	req, _ := http.NewRequest("GET", s.URL+"/api/shared/"+token, nil)
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header.Get("Cache-Control"), string(body)
}

// shareToken shares a source and returns the plain token from its link.
func (s *server) shareToken(t *testing.T, tok, ws, kind, id string) string {
	t.Helper()
	var out shareOut
	if code := s.call(t, "PUT", "/api/shares", tok, ws, map[string]string{"source_kind": kind, "source_id": id}, &out); code != 200 {
		t.Fatalf("put %d", code)
	}
	_, token, ok := strings.Cut(out.URL, "/app/#/shared/")
	if !ok || !strings.HasPrefix(token, "lyks_") {
		t.Fatalf("url %q", out.URL)
	}
	return token
}

const sharedNotFound = `{"error":"not found"}` + "\n"

func TestSharedReaderOutsideWorkspace(t *testing.T) {
	s := newServer(t)
	a := s.signIn(t, "a@lab.org")
	w := s.workspace(t, a, "lab-a")
	card := s.idleCard(t, a, w.ID, "q").ID
	run := s.shareRun(t, card, "leader", "running", "claude", 1, "0 s")
	s.runMessage(t, run, 1, 1, "text", "", `"Shared text."`)
	token := s.shareToken(t, a, w.ID, "study", card)
	_, stored := s.storedSnapshot(t, "card_id", card)

	reader := s.signIn(t, "reader@elsewhere.org")
	code, cache, body := s.readShared(t, reader, token)
	if code != 200 || cache != "no-store" {
		t.Fatalf("read %d %q %s", code, cache, body)
	}
	var got, want any
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatal(err)
	}
	json.Unmarshal([]byte(stored), &want)
	if !reflect.DeepEqual(got, want) || !strings.Contains(body, "Shared text.") {
		t.Fatalf("body %s, stored %s", body, stored)
	}
	for _, ws := range []string{w.ID, uuid.NewString()} {
		if code := s.call(t, "GET", "/api/cards/"+card, reader, ws, nil, nil); code != 404 {
			t.Fatalf("card with workspace %q: %d", ws, code)
		}
	}
}

func TestSharedUnknownTokens(t *testing.T) {
	s := newServer(t)
	reader := s.signIn(t, "reader@elsewhere.org")
	unknown, _, _ := auth.NewToken("lyks_")
	for _, token := range []string{unknown, "x", "%20", strings.Repeat("z", 500)} {
		if code, _, body := s.readShared(t, reader, token); code != 404 || body != sharedNotFound {
			t.Errorf("%q: %d %q", token, code, body)
		}
	}
}

func TestSharedRevocation(t *testing.T) {
	s := newServer(t)
	a := s.signIn(t, "a@lab.org")
	w := s.workspace(t, a, "lab-a")
	reader := s.signIn(t, "reader@elsewhere.org")
	gone := func(name, token string) {
		t.Helper()
		if code, _, body := s.readShared(t, reader, token); code != 404 || body != sharedNotFound {
			t.Fatalf("%s: %d %q", name, code, body)
		}
	}
	live := func(name, token string) {
		t.Helper()
		if code, _, body := s.readShared(t, reader, token); code != 200 {
			t.Fatalf("%s before: %d %q", name, code, body)
		}
	}

	stopped := s.idleCard(t, a, w.ID, "stopped").ID
	token := s.shareToken(t, a, w.ID, "study", stopped)
	live("stop", token)
	if code := s.call(t, "DELETE", "/api/shares?source_kind=study&source_id="+stopped, a, w.ID, nil, nil); code != 204 {
		t.Fatalf("stop %d", code)
	}
	gone("stop", token)

	deleted := s.idleCard(t, a, w.ID, "deleted").ID
	token = s.shareToken(t, a, w.ID, "study", deleted)
	live("card delete", token)
	if code := s.call(t, "DELETE", "/api/cards/"+deleted, a, w.ID, nil, nil); code != 204 && code != 200 {
		t.Fatalf("delete card %d", code)
	}
	gone("card delete", token)

	conv := s.shareConversation(t, a, w.ID, "experiment", [][2]string{{"turn", "Hi."}})
	token = s.shareToken(t, a, w.ID, "conversation", conv)
	live("conversation delete", token)
	if code := s.call(t, "DELETE", "/api/coresearch/conversations/"+conv, a, w.ID, nil, nil); code != 204 && code != 200 {
		t.Fatalf("delete conversation %d", code)
	}
	gone("conversation delete", token)

	b := s.member(t, a, w.ID, "b@lab.org", "member")
	removed := s.idleCard(t, b, w.ID, "removed").ID
	token = s.shareToken(t, b, w.ID, "study", removed)
	live("member removal", token)
	if code := s.call(t, "DELETE", "/api/workspaces/"+w.ID+"/members/"+s.userID(t, b), a, w.ID, nil, nil); code != 204 && code != 200 {
		t.Fatalf("remove member %d", code)
	}
	gone("member removal", token)
}

func TestSharedSignedOut(t *testing.T) {
	s := newServer(t)
	a := s.signIn(t, "a@lab.org")
	w := s.workspace(t, a, "lab-a")
	token := s.shareToken(t, a, w.ID, "study", s.idleCard(t, a, w.ID, "q").ID)
	if code, _, body := s.readShared(t, "", token); code != 401 || strings.Contains(body, "version") {
		t.Fatalf("signed out %d %s", code, body)
	}
}

func TestSharedRateLimit(t *testing.T) {
	s := newServer(t)
	reader := s.signIn(t, "reader@elsewhere.org")
	for i := range 120 {
		if code, _, _ := s.readShared(t, reader, "x"); code != 404 {
			t.Fatalf("request %d: %d", i, code)
		}
	}
	if code, _, _ := s.readShared(t, reader, "x"); code != 429 {
		t.Fatalf("over the limit: %d", code)
	}
}

// BUG-013: a public share shows neither a loaded skill's instructions nor the
// runner's absolute paths, including shares stored before the fix.
func TestSharedSnapshotHidesSkillInstructionsAndHostPaths(t *testing.T) {
	s := newServer(t)
	a := s.signIn(t, "a@lab.org")
	w := s.workspace(t, a, "lab-a")
	card := s.idleCard(t, a, w.ID, "q").ID
	run := s.shareRun(t, card, "leader", "completed", "claude", 1, "0 s")
	dir := "/private/var/folders/m0/v4ppt1zx44lcjjqn2zbyjgrm0000gn/T/lykeion-501-desktop-packaged-app.lykeion.tech-31ff55dc7d12-d53697e1da5950a7-workspaces/6bde12c5-d3c7-475c-bc11-df8d35db1638-2/.claude/skills/lyk-evidence-brief"
	skill, _ := json.Marshal("Base directory for this skill: " + dir + "\n\n# The evidence brief\n\nSKILL_INSTRUCTION_LEAK")
	s.runMessage(t, run, 1, 1, "text", "", string(skill))
	s.runMessage(t, run, 1, 2, "text", "", `"Saved the brief to /Users/diego/brief.md. The effect holds."`)
	token := s.shareToken(t, a, w.ID, "study", card)

	// Rewrite the stored snapshot as an old share would hold it, unredacted.
	var old string
	if err := s.Env.Owner.QueryRow(t.Context(), `SELECT snapshot::text FROM chat_share WHERE card_id = $1`, card).Scan(&old); err != nil {
		t.Fatal(err)
	}
	var snap map[string]any
	if err := json.Unmarshal([]byte(old), &snap); err != nil {
		t.Fatal(err)
	}
	runs := snap["runs"].([]any)
	runs[0].(map[string]any)["entries"] = []any{
		map[string]any{"type": "text", "text": "Base directory for this skill: " + dir + "\n\n# The evidence brief\n\nSKILL_INSTRUCTION_LEAK"},
		map[string]any{"type": "steps", "titles": []string{"Read " + dir + "/SKILL.md"}},
		map[string]any{"type": "text", "text": "Saved the brief to /Users/diego/brief.md. The effect holds."},
	}
	stored, _ := json.Marshal(snap)
	s.mustUpdate(t, `UPDATE chat_share SET snapshot = $2::jsonb WHERE card_id = $1`, card, string(stored))

	reader := s.signIn(t, "reader@elsewhere.org")
	code, _, body := s.readShared(t, reader, token)
	if code != 200 {
		t.Fatalf("read %d %s", code, body)
	}
	for _, leak := range []string{"var/folders", "/Users/diego", "Base directory for this skill", "SKILL_INSTRUCTION_LEAK"} {
		if strings.Contains(body, leak) {
			t.Errorf("public share holds %q: %s", leak, body)
		}
	}
	for _, keep := range []string{"The effect holds.", "Read .claude/skills/lyk-evidence-brief/SKILL.md"} {
		if !strings.Contains(body, keep) {
			t.Errorf("public share lost %q: %s", keep, body)
		}
	}
}
