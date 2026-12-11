package handler

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"testing"

	"github.com/google/uuid"
)

func TestPhoneFollowsUpOnAStudy(t *testing.T) {
	l, leader := replyLab(t)
	var email string
	if err := l.s.Env.Owner.QueryRow(t.Context(), `SELECT email FROM "user" WHERE id=$1`, l.s.userID(t, l.jwt)).Scan(&email); err != nil {
		t.Fatal(err)
	}
	owner := l.s.phone(t, email)
	l.colleague(t, "other@lab.org")
	other := l.s.phone(t, "other@lab.org")
	l.s.signIn(t, "stranger@else.org")
	stranger := l.s.phone(t, "stranger@else.org")

	path := "/api/cards/" + l.card.ID
	var study struct {
		OwnerID string `json:"owner_id"`
	}
	for _, tok := range []string{owner, other} {
		if code := l.s.call(t, "GET", path, tok, l.ws, nil, &study); code != 200 || study.OwnerID != l.s.userID(t, l.jwt) {
			t.Fatalf("read study: %d %+v", code, study)
		}
	}
	if code := l.s.call(t, "GET", path, stranger, l.ws, nil, nil); code != 404 {
		t.Fatalf("stranger read the study: %d", code)
	}

	for _, c := range []struct{ action, state, blockKind string }{{"reopen", "done", ""}, {"redo", "blocked", "low_score"}} {
		l.settleAs(t, leader, c.state, c.blockKind)
		before := l.flow(t)
		if code := l.act(t, stranger, c.action, "Go."); code != 404 {
			t.Fatalf("stranger %s: %d", c.action, code)
		}
		if code := l.act(t, other, c.action, "Go."); code != 403 {
			t.Fatalf("colleague %s: %d", c.action, code)
		}
		if got := l.flow(t); got != before {
			t.Fatalf("refused %s changed the study: %+v", c.action, got)
		}
		if code := l.act(t, owner, c.action, "Use the GTEx data."); code != 200 {
			t.Fatalf("owner %s: %d", c.action, code)
		}
		if got := l.flow(t); got.state != "working" || got.round != before.round+1 {
			t.Fatalf("%s left the study at %+v", c.action, got)
		}
	}
}

func TestPhoneAttachesFilesToAristotle(t *testing.T) {
	s := newServer(t)
	a := s.signIn(t, "files@lab.org")
	ws := s.workspace(t, a, "files").ID
	b := s.member(t, a, ws, "colleague@lab.org", "member")
	s.signIn(t, "stranger@else.org")
	csRegister(t, s, a, ws, "files-a", "claude")
	csRegister(t, s, b, ws, "files-b", "claude")
	owner, other, stranger := s.phone(t, "files@lab.org"), s.phone(t, "colleague@lab.org"), s.phone(t, "stranger@else.org")

	upload := func(tok string) (int, string) {
		t.Helper()
		var body bytes.Buffer
		mw := multipart.NewWriter(&body)
		f, _ := mw.CreateFormFile("file", "notes.txt")
		_, _ = io.WriteString(f, "Recall improved after a nap.")
		_ = mw.Close()
		req, _ := http.NewRequest("POST", s.URL+"/api/coresearch/uploads", &body)
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("X-Workspace-ID", ws)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var out struct {
			UploadID string `json:"upload_id"`
		}
		_ = json.NewDecoder(res.Body).Decode(&out)
		return res.StatusCode, out.UploadID
	}
	if code, _ := upload(stranger); code != 404 {
		t.Fatalf("stranger upload: %d", code)
	}
	code, id := upload(owner)
	if code != 201 || id == "" {
		t.Fatalf("upload: %d %q", code, id)
	}
	name := "notes.txt"
	turn := func() map[string]any {
		return map[string]any{"body": "Read my notes", "request_id": uuid.NewString(), "mode": "experiment", "harness": "claude",
			"attachments": []map[string]string{{"upload_id": id, "name": name}}}
	}
	const start = "/api/coresearch/conversations"
	if code := s.call(t, "POST", start, other, ws, turn(), nil); code != 422 {
		t.Fatalf("colleague used someone else's upload: %d", code)
	}
	var out struct{ Conversation struct{ ID string } }
	if code := s.call(t, "POST", start, owner, ws, turn(), &out); code != 201 {
		t.Fatalf("turn with a file: %d", code)
	}
	if n := s.count(t, `SELECT count(*) FROM coresearch_file f JOIN coresearch_conversation c ON c.project_id=f.project_id WHERE c.id=$1 AND f.path LIKE '%notes.txt'`, out.Conversation.ID); n != 1 {
		t.Fatalf("%d files saved with the chat", n)
	}
	// A file also goes with a later turn, but only in the person's own
	// Aristotle chat.
	s.mustUpdate(t, `UPDATE agent_run SET status='cancelled' WHERE workspace_id=$1`, ws)
	name = "more-notes.txt"
	later := start + "/" + out.Conversation.ID + "/turns"
	if _, id = upload(other); id == "" {
		t.Fatal("colleague upload failed")
	}
	if code := s.call(t, "POST", later, other, ws, turn(), nil); code != 404 {
		t.Fatalf("colleague attached a file to someone else's chat: %d", code)
	}
	if _, id = upload(owner); id == "" {
		t.Fatal("owner upload failed")
	}
	var custom struct{ Conversation struct{ ID string } }
	selected := s.stagedAgent(t, a, ws, "experimentation")
	if code := s.call(t, "POST", start, a, ws, map[string]any{"body": "Hi", "request_id": uuid.NewString(), "agent_id": selected}, &custom); code != 201 {
		t.Fatalf("custom agent chat: %d", code)
	}
	s.mustUpdate(t, `UPDATE agent_run SET status='cancelled' WHERE workspace_id=$1`, ws)
	if code := s.call(t, "POST", start+"/"+custom.Conversation.ID+"/turns", owner, ws, turn(), nil); code != 404 {
		t.Fatalf("phone attached a file to a custom agent's chat: %d", code)
	}
	if code := s.call(t, "POST", later, owner, ws, turn(), nil); code != 201 {
		t.Fatalf("later turn with a file: %d", code)
	}
	// The phone still can't choose an agent or its capabilities.
	for _, key := range []string{"agent_id", "capabilities"} {
		in := map[string]any{"body": "Hi", "request_id": uuid.NewString(), "agent_id": uuid.NewString()}
		if key == "capabilities" {
			delete(in, "agent_id")
			in[key] = map[string]any{}
		}
		if code := s.call(t, "POST", start, owner, ws, in, nil); code != 422 {
			t.Fatalf("%s on the phone: %d", key, code)
		}
	}
}
