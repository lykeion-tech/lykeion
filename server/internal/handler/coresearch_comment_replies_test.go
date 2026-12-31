package handler

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"

	db "lykeion/server/pkg/db/generated"
)

func TestCowriteCommentReplies(t *testing.T) {
	s, a, b, ws, p, f := paperFixture(t)
	base := csProjects + "/" + p.ID
	url := base + "/docs/" + f + "/comments"
	anchor := map[string]any{"base": 0, "from": 1, "to": 3, "quote": "😀", "line": 1}
	with := func(extra map[string]any) map[string]any {
		in := map[string]any{}
		for k, v := range anchor {
			in[k] = v
		}
		for k, v := range extra {
			in[k] = v
		}
		return in
	}
	var root db.CoresearchComment
	s.call(t, "GET", base+"/docs/"+f, a, ws, nil, nil)
	var raw json.RawMessage
	if c := s.call(t, "POST", url, a, ws, with(map[string]any{"body": "root"}), &raw); c != 201 || json.Unmarshal(raw, &root) != nil || root.ParentID != nil {
		t.Fatalf("root %d %s %s", c, raw, url)
	}

	// A member replies without an anchor; the reply takes the root's.
	var reply db.CoresearchComment
	if c := s.call(t, "POST", url, b, ws, map[string]any{"body": "reply", "parent_id": root.ID, "mentions": []string{s.userID(t, a)}}, &reply); c != 201 {
		t.Fatalf("reply %d", c)
	}
	if reply.ParentID == nil || *reply.ParentID != root.ID || reply.FromPos != root.FromPos || reply.ToPos != root.ToPos || reply.Quote != root.Quote || reply.Line != root.Line || len(reply.Mentions) != 1 {
		t.Fatalf("reply %+v root %+v", reply, root)
	}

	// A reply to a reply answers the same root.
	var nested db.CoresearchComment
	if c := s.call(t, "POST", url, a, ws, map[string]any{"body": "reply to reply", "parent_id": reply.ID}, &nested); c != 201 || nested.ParentID == nil || *nested.ParentID != root.ID {
		t.Fatalf("nested %d %+v", c, nested)
	}

	var listed []db.CoresearchComment
	if c := s.call(t, "GET", url, b, ws, nil, &listed); c != 200 || len(listed) != 3 {
		t.Fatalf("list %d %+v", c, listed)
	}
	for _, row := range listed {
		if row.ID != root.ID && (row.ParentID == nil || *row.ParentID != root.ID) {
			t.Fatalf("list parent %+v", row)
		}
	}

	// Replies are not resolved on their own.
	if c := s.call(t, "POST", base+"/comments/"+reply.ID.String()+"/resolve", b, ws, nil, nil); c != 422 {
		t.Fatalf("resolve reply %d", c)
	}
	if c := s.call(t, "POST", base+"/comments/"+root.ID.String()+"/resolve", b, ws, map[string]any{"resolved": true}, nil); c != 200 {
		t.Fatalf("resolve root %d", c)
	}

	// Another file of the same project.
	code, other := csUpload(t, s, a, ws, p.ID, "intro.tex", 0, false, []byte("intro"))
	if code != 201 {
		t.Fatal(code)
	}
	if c := s.call(t, "POST", base+"/docs/"+other.FileID.String()+"/comments", a, ws, map[string]any{"body": "elsewhere", "parent_id": root.ID}, nil); c != 404 {
		t.Fatalf("parent in another file %d", c)
	}
	// Another project of the same workspace.
	var q csProject
	if c := s.call(t, "POST", csProjects, a, ws, map[string]string{"name": "Other paper"}, &q); c != 201 {
		t.Fatal(c)
	}
	if _, e := s.Env.Owner.Exec(t.Context(), "UPDATE coresearch_project SET mode='cowrite' WHERE id=$1", q.ID); e != nil {
		t.Fatal(e)
	}
	code, qf := csUpload(t, s, a, ws, q.ID, "main.tex", 0, false, []byte("other"))
	if code != 201 {
		t.Fatal(code)
	}
	if c := s.call(t, "POST", csProjects+"/"+q.ID+"/docs/"+qf.FileID.String()+"/comments", a, ws, map[string]any{"body": "other project", "parent_id": root.ID}, nil); c != 404 {
		t.Fatalf("parent in another project %d", c)
	}
	if c := s.call(t, "POST", url, a, ws, map[string]any{"body": "missing", "parent_id": uuid.New()}, nil); c != 404 {
		t.Fatalf("missing parent %d", c)
	}
	// Someone outside the project cannot reply.
	if c := s.call(t, "POST", url, b, ws, map[string]any{"body": "  ", "parent_id": root.ID}, nil); c != 422 {
		t.Fatalf("empty reply %d", c)
	}

	// Deleting the root keeps its replies, which become comments of their own.
	if c := s.call(t, "DELETE", base+"/comments/"+root.ID.String(), a, ws, nil, nil); c != 204 {
		t.Fatalf("delete root %d", c)
	}
	listed = nil
	if c := s.call(t, "GET", url, b, ws, nil, &listed); c != 200 || len(listed) != 2 {
		t.Fatalf("list after delete %d %+v", c, listed)
	}
	for _, row := range listed {
		if row.ParentID != nil || row.Quote != root.Quote {
			t.Fatalf("orphaned reply %+v", row)
		}
	}
	if c := s.call(t, "POST", base+"/comments/"+reply.ID.String()+"/resolve", b, ws, nil, nil); c != 200 {
		t.Fatalf("resolve orphaned reply %d", c)
	}
	// A deleted parent cannot be answered any more.
	if c := s.call(t, "POST", url, b, ws, map[string]any{"body": "late", "parent_id": root.ID}, nil); c != 404 {
		t.Fatalf("deleted parent %d", c)
	}
}

func TestCowriteCommentReplyPermissions(t *testing.T) {
	s, a, b, ws, p, f := paperFixture(t)
	base := csProjects + "/" + p.ID
	url := base + "/docs/" + f + "/comments"
	s.call(t, "GET", base+"/docs/"+f, a, ws, nil, nil)
	var root db.CoresearchComment
	if c := s.call(t, "POST", url, a, ws, map[string]any{"base": 0, "from": 1, "to": 3, "quote": "😀", "line": 1, "body": "root"}, &root); c != 201 {
		t.Fatal(c)
	}
	// A workspace member outside the project.
	c := s.signIn(t, "c@lab.org")
	if _, e := s.Env.Owner.Exec(t.Context(), "INSERT INTO member(workspace_id,user_id,role) VALUES ($1,$2,'member')", ws, s.userID(t, c)); e != nil {
		t.Fatal(e)
	}
	if code := s.call(t, "POST", url, c, ws, map[string]any{"body": "outsider", "parent_id": root.ID}, nil); code != 404 {
		t.Fatalf("non-member reply %d", code)
	}
	// Another workspace cannot reach the comment.
	other := s.workspace(t, c, "elsewhere").ID
	if code := s.call(t, "POST", url, c, other, map[string]any{"body": "other workspace", "parent_id": root.ID}, nil); code != 404 {
		t.Fatalf("other workspace reply %d", code)
	}
	if _, e := s.Env.Owner.Exec(t.Context(), "UPDATE coresearch_project SET archived_at=now() WHERE id=$1", p.ID); e != nil {
		t.Fatal(e)
	}
	if code := s.call(t, "POST", url, b, ws, map[string]any{"body": "archived", "parent_id": root.ID}, nil); code < 400 {
		t.Fatalf("archived reply %d", code)
	}
}
