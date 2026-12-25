package handler

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"lykeion/server/internal/board"
	"lykeion/server/internal/flow"
	"lykeion/server/internal/storageinfo"
)

// cardRows counts what is left of a card, over every table that names one.
func (s *server) cardRows(t *testing.T, id string) map[string]int {
	t.Helper()
	rows, err := s.Env.Owner.Query(t.Context(), `SELECT table_name FROM information_schema.columns c JOIN information_schema.tables USING (table_schema, table_name)
		WHERE table_schema = 'public' AND table_type = 'BASE TABLE' AND column_name = 'card_id'`)
	if err != nil {
		t.Fatal(err)
	}
	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		tables = append(tables, name)
	}
	if rows.Err() != nil || len(tables) < 10 {
		t.Fatalf("%d tables, %v", len(tables), rows.Err())
	}
	left := map[string]int{}
	for _, name := range tables {
		if n := s.count(t, `SELECT count(*) FROM "`+name+`" WHERE card_id = $1`, id); n > 0 {
			left[name] = n
		}
	}
	return left
}

func TestDeletingAProofLeavesNothing(t *testing.T) {
	for _, path := range []string{"card", "account"} {
		l := newProofLab(t)
		file := l.s.uploadData(t, l.jwt, l.ws, "notes.txt", []byte("lemma"))
		if code := l.s.call(t, "POST", "/api/cards/"+l.card+"/attachments", l.jwt, l.ws, map[string]any{"attachment_ids": []string{file}}, nil); code != 200 {
			t.Fatalf("attach: %d", code)
		}
		if code := l.s.call(t, "POST", "/api/cards/"+l.card+"/comments", l.jwt, l.ws, map[string]string{"body": "Try Euclid"}, nil); code != 201 {
			t.Fatalf("comment: %d", code)
		}
		l.s.seedDecision(t, l.ws, l.card, l.s.userID(t, l.jwt), "Which lemma?")
		l.claim(t, l.card, board.Grounding)
		l.settle(t, "proved")
		before := l.s.cardRows(t, l.card)
		for _, table := range []string{"proof", "record", "agent_run", "comment", "inbox_item", "attachment"} {
			if before[table] == 0 {
				t.Fatalf("the proof has no %s: %v", table, before)
			}
		}
		from, token, ws := "/api/cards/"+l.card, l.jwt, l.ws
		if path == "account" {
			from, ws = "/api/me", ""
			if token = l.s.phone(t, "pi@lab.org"); l.s.call(t, "POST", "/auth/send-code", "", "", map[string]string{"email": "pi@lab.org"}, nil) != 204 {
				t.Fatal("send code")
			}
		}
		if code := l.s.call(t, "DELETE", from, token, ws, nil, nil); code != 204 {
			t.Fatalf("delete the %s: %d", path, code)
		}
		if left := l.s.cardRows(t, l.card); len(left) != 0 || l.s.count(t, `SELECT count(*) FROM card WHERE id = $1`, l.card) != 0 {
			t.Errorf("deleting the %s left %v", path, left)
		}
		// The workspace's event log stays, without the proof's id or its text.
		if n := l.s.count(t, `SELECT count(*) FROM event WHERE payload::text LIKE '%Primes%' OR payload::text LIKE '%Statement%' OR payload::text LIKE '%Euclid%'`); n != 0 {
			t.Errorf("deleting the %s left the proof's text in %d events", path, n)
		}
		if rc, err := l.s.H.Blobs.Get(t.Context(), l.ws+"/attachments/"+file); err == nil {
			rc.Close()
			t.Errorf("deleting the %s left the file", path)
		}
	}
}

// A proof's runs count in what a person's machine and a study's budget show.
func TestProofUsageCounts(t *testing.T) {
	f := runtimeSkillSetup(t)
	f.s.H.Engine = nil
	guest := f.s.member(t, f.jwt, f.ws, "prover@lab.org", "member")
	now := time.Now().UTC().Add(-time.Minute)
	study := machineUsageRun(t, f, f.ws, f.rt, guest, "A study", &now)
	machineUsageRow(t, f, f.ws, study, 1, now, 10, 0, 0, 0, 1)
	run := machineUsageRun(t, f, f.ws, f.rt, guest, "A proof's run", &now)
	proof := f.s.seedProof(t, guest, f.ws, "There are infinitely many primes")
	f.s.mustUpdate(t, `UPDATE agent_run SET card_id = $2 WHERE id = $1`, run, proof.ID)
	machineUsageRow(t, f, f.ws, run, 1, now, 500, 100, 0, 0, 8)
	got := machineUsageRead(t, f, f.ws)
	if len(got.Runs) != 2 || len(got.Totals) != 1 || got.Totals[0].Last7Days != (machineUsageWindow{610, 9}) || got.Totals[0].Last30Days != (machineUsageWindow{610, 9}) {
		t.Fatalf("usage: %+v", got)
	}

	// The folder its runs leave on a machine carries its title.
	ws, id := uuid.MustParse(f.ws), uuid.MustParse(run)
	f.s.mustUpdate(t, `UPDATE agent_run SET responsible_user_id = $2 WHERE id = $1`, run, f.s.userID(t, f.jwt))
	in := storageinfo.Report{WorkspaceID: ws, RuntimeID: uuid.MustParse(f.rt), DaemonID: "skills-daemon", Snapshot: storageinfo.Snapshot{MeasuredAt: time.Now().UTC(),
		Categories: []storageinfo.Category{{Key: "workspaces", Path: "/work", Bytes: 10, Complete: true, FilesystemID: "1"}, {Key: "environments", Path: "/env", Complete: true, FilesystemID: "1"},
			{Key: "state", Path: "/state", Complete: true, FilesystemID: "1"}},
		Filesystems: []storageinfo.Filesystem{{ID: "1", AvailableBytes: 100 << 30, Paths: []string{"/work"}}},
		Items:       []storageinfo.Item{{Key: "workspaces/scope-a", Kind: storageinfo.KindStudy, Path: "/work/scope-a", Bytes: 10, Complete: true, WorkspaceID: &ws, AgentRunID: &id}}}}
	if code := f.s.call(t, "POST", "/api/daemon/storage", f.token, "", in, nil); code != 204 {
		t.Fatalf("report: %d", code)
	}
	var storage storageinfo.Response
	if code := f.s.call(t, "GET", "/api/storage", f.jwt, f.ws, nil, &storage); code != 200 || len(storage.Machines) != 1 || storage.Machines[0].Snapshot == nil {
		t.Fatalf("storage: %d %+v", code, storage)
	}
	if s := storage.Machines[0].Snapshot; s.Items[0].Label != "There are infinitely many primes" || s.Categories[0].Bytes != 10 {
		t.Fatalf("storage: %+v", s)
	}

	// A finished run's cost is the proof's spend.
	l := newProofLab(t)
	claim := l.claim(t, l.card, board.Grounding)
	if code := l.s.call(t, "POST", "/api/daemon/agent-runs/"+claim.AgentRun.ID+"/complete", l.personal, "", map[string]any{"workspace_id": l.ws, "runtime_id": l.ref.RuntimeID, "attempt": claim.AgentRun.Attempt,
		"usage": []map[string]any{{"model": "m", "input_tokens": 5, "output_tokens": 1, "cost_usd": 0.25}}}, nil); code != 200 {
		t.Fatalf("complete: %d", code)
	}
	if n := l.s.count(t, `SELECT count(*) FROM card WHERE id = $1 AND spent_usd > 0`, l.card); n != 1 || l.s.count(t, `SELECT count(*) FROM agent_run_usage WHERE agent_run_id = $1`, claim.AgentRun.ID) != 1 {
		t.Fatal("the proof's spend doesn't count its run")
	}
}

// What a person is told about a proof never calls it a study.
func TestAProofIsNeverCalledAStudy(t *testing.T) {
	l := newProofLab(t)
	colleague := l.s.member(t, l.jwt, l.ws, "colleague@lab.org", "member")
	id := "/api/cards/" + l.card
	says := func(what string, code, want int, text, has string) {
		t.Helper()
		if code != want || !strings.Contains(text, has) || strings.Contains(strings.ToLower(text), "study") {
			t.Errorf("%s: %d %q, want %d with %q", what, code, text, want, has)
		}
	}
	var e struct{ Error string }
	files := make([]string, maxStudyFiles+1)
	for i := range files {
		files[i] = uuid.NewString()
	}
	code := l.s.call(t, "POST", id+"/attachments", l.jwt, l.ws, map[string]any{"attachment_ids": files}, &e)
	says("too many files", code, 400, e.Error, "A proof can have at most 100 files")
	code = l.s.call(t, "POST", "/api/proofs", l.jwt, l.ws, map[string]any{"asked": "x", "asked_in": "words", "attachment_ids": files}, &e)
	says("too many files for a new one", code, 400, e.Error, "A proof can have at most 100 files")
	code = l.s.call(t, "PUT", "/api/shares", colleague, l.ws, map[string]string{"source_kind": "study", "source_id": l.card}, &e)
	says("a colleague shares it", code, 409, e.Error, "A proof can't be shared by link.")
	code = l.s.call(t, "PATCH", id+"/machine", colleague, l.ws, map[string]any{"machine": nil}, &e)
	says("a colleague moves it", code, 403, e.Error, "only the proof's owner")

	item := l.s.seedDecision(t, l.ws, l.card, l.s.userID(t, l.jwt), "Which lemma?")
	l.s.H.Engine = &flow.Engine{Store: l.s.H.Store, AgentRuns: l.s.H.AgentRuns, Inline: true}
	code = l.s.call(t, "POST", "/api/decisions/"+item+"/decide", colleague, l.ws, map[string]string{"option": "park"}, &e)
	says("a colleague answers its Decision", code, 403, e.Error, "Only the proof's owner")
	code = l.s.call(t, "POST", "/api/decisions/"+item+"/answers", colleague, l.ws, map[string]any{"answers": []any{}}, &e)
	says("a colleague answers its questions", code, 403, e.Error, "Only the proof's owner")
	study := l.s.idleCard(t, l.jwt, l.ws, "A study")
	l.s.seedDecision(t, l.ws, study.ID, l.s.userID(t, l.jwt), "Which method?")
	var items []map[string]any
	if code := l.s.call(t, "GET", "/api/decisions", l.jwt, l.ws, nil, &items); code != 200 || len(items) != 2 {
		t.Fatalf("decisions: %d %v", code, items)
	}
	for _, item := range items {
		title, named := item["proof_title"]
		if isProof := item["card_id"] == l.card; named != isProof || isProof && title != "Primes" {
			t.Errorf("decision: %v", item)
		}
	}

	if code := l.s.call(t, "POST", id+"/stop", l.jwt, l.ws, map[string]string{"reason": "enough"}, nil); code != 200 {
		t.Fatalf("stop: %d", code)
	}
	code = l.s.call(t, "POST", id+"/redo", l.jwt, l.ws, map[string]string{"guidance": "g"}, &e)
	says("redo after it ended", code, 409, e.Error, "Start a new proof")
}

func TestAProofCanBeAskedAboutAndItsCommentsCited(t *testing.T) {
	l := newProofLab(t)
	var chat struct{ Chat struct{ ID string } }
	if code := l.s.call(t, "POST", labChats, l.jwt, l.ws, nil, &chat); code != 201 {
		t.Fatalf("chat: %d", code)
	}
	ask := func(context string) string {
		t.Helper()
		var e struct{ Error string }
		if code := l.s.call(t, "POST", labChats+"/"+chat.Chat.ID+"/questions", l.jwt, l.ws, map[string]any{"text": "Is it proved?", "context_ref": context, "harness": "none"}, &e); code != 400 {
			t.Fatalf("ask: %d", code)
		}
		return e.Error
	}
	// The context is read before the CLI is.
	if e := ask("proof:" + l.card); e != "select a supported CLI" {
		t.Errorf("a proof as context: %s", e)
	}
	if e := ask("proof:" + uuid.NewString()); e != "context unavailable" {
		t.Errorf("no such proof: %s", e)
	}

	var comment struct{ ID string }
	if code := l.s.call(t, "POST", "/api/cards/"+l.card+"/comments", l.jwt, l.ws, map[string]string{"body": "Try Euclid"}, &comment); code != 201 {
		t.Fatalf("comment: %d", code)
	}
	var cited []struct{ Body string }
	if code := l.s.call(t, "GET", "/api/cards/"+l.card+"/comments?cite="+comment.ID, l.jwt, l.ws, nil, &cited); code != 200 || len(cited) != 1 || cited[0].Body != "Try Euclid" {
		t.Errorf("the cited comment: %d %+v", code, cited)
	}
}
