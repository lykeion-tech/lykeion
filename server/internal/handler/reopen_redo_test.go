package handler

import "testing"

func (l *teamLab) act(t *testing.T, tok, action, guidance string) int {
	t.Helper()
	return l.s.call(t, "POST", "/api/cards/"+l.card.ID+"/"+action, tok, l.ws, map[string]any{"guidance": guidance}, nil)
}

func TestOwnerReopensDoneStudy(t *testing.T) {
	l, leader := replyLab(t)
	l.settleAs(t, leader, "done", "")
	before := l.flow(t)
	if code := l.act(t, l.jwt, "reopen", "  "); code != 400 {
		t.Fatalf("blank guidance: %d", code)
	}
	if code := l.act(t, l.jwt, "reopen", "Add the mouse papers."); code != 200 {
		t.Fatalf("reopen %d", code)
	}
	got := l.flow(t)
	if got.state != "working" || got.column != "grounding" || got.round != before.round+1 {
		t.Fatalf("reopened study %+v from %+v", got, before)
	}
	if n := l.s.count(t, `SELECT count(*) FROM agent_run WHERE card_id = $1 AND kind = 'role' AND status IN ('queued','dispatched','running') AND id <> $2`, l.card.ID, leader.id); n == 0 {
		t.Fatal("reopening queued no role run")
	}
	if code := l.act(t, l.jwt, "reopen", "Again."); code != 409 {
		t.Fatalf("reopening a working study: %d", code)
	}
}

func TestReopenRefusals(t *testing.T) {
	l, leader := replyLab(t)
	l.settleAs(t, leader, "done", "")
	other := l.colleague(t, "other@lab.org")
	if code := l.act(t, other, "reopen", "Please."); code != 403 {
		t.Fatalf("member: %d", code)
	}
	l.s.mustUpdate(t, `UPDATE card SET state = 'stopped', ending = 'stopped' WHERE id = $1`, l.card.ID)
	if code := l.act(t, l.jwt, "reopen", "Please."); code != 409 {
		t.Fatalf("stopped study: %d", code)
	}
	l.s.mustUpdate(t, `UPDATE card SET state = 'done', ending = '', workflow = 'wf' WHERE id = $1`, l.card.ID)
	if code := l.act(t, l.jwt, "reopen", "Please."); code != 409 {
		t.Fatalf("workflow study: %d", code)
	}
}

func TestOwnerRedoesBlockedStudy(t *testing.T) {
	l, leader := replyLab(t)
	l.settleAs(t, leader, "blocked", "low_score")
	before := l.flow(t)
	if code := l.act(t, l.jwt, "redo", "Use the GTEx data."); code != 200 {
		t.Fatalf("redo %d", code)
	}
	if got := l.flow(t); got.state != "working" || got.round != before.round+1 || got.column != before.column {
		t.Fatalf("redone study %+v from %+v", got, before)
	}
	if code := l.act(t, l.jwt, "redo", "Again."); code != 409 {
		t.Fatalf("redo on a working study: %d", code)
	}
}

func TestRedoRefusals(t *testing.T) {
	l, leader := replyLab(t)
	l.settleAs(t, leader, "blocked", "decision")
	if code := l.act(t, l.jwt, "redo", "Go."); code != 409 {
		t.Fatalf("decision hold: %d", code)
	}
	l.settleAs(t, leader, "blocked", "parked")
	other := l.colleague(t, "other@lab.org")
	if code := l.act(t, other, "redo", "Go."); code != 403 {
		t.Fatalf("member: %d", code)
	}
	if code := l.act(t, l.jwt, "redo", " "); code != 400 {
		t.Fatalf("blank guidance: %d", code)
	}
	stranger := l.s.signIn(t, "stranger@else.org")
	other2 := l.s.workspace(t, stranger, "elsewhere")
	if code := l.s.call(t, "POST", "/api/cards/"+l.card.ID+"/redo", stranger, other2.ID, map[string]any{"guidance": "Go."}, nil); code != 404 {
		t.Fatalf("other workspace: %d", code)
	}
}

// Reopening a study that wrote a report cancels its open report run and
// clears the report, so its next finish builds a fresh one.
func TestReopenClearsTheReport(t *testing.T) {
	l, leader := replyLab(t)
	l.settleAs(t, leader, "done", "")
	var report string
	if err := l.s.Env.Owner.QueryRow(t.Context(), `INSERT INTO agent_run (workspace_id, kind, card_id, responsible_user_id, board_column, round, role, harness, prompt, continuity_scope, pinned_runtime_id)
		SELECT workspace_id, 'report', card_id, responsible_user_id, board_column, round, 'reporter', harness, 'p', 'report:' || card_id::text, runtime_id
		FROM agent_run WHERE id = $1 RETURNING id::text`, leader.id).Scan(&report); err != nil {
		t.Fatal(err)
	}
	l.s.mustUpdate(t, `INSERT INTO report_build (workspace_id, card_id, agent_run_id, status, checks_status) VALUES ($1, $2, $3, 'queued', 'done')`, l.ws, l.card.ID, report)
	l.s.mustUpdate(t, `INSERT INTO report_concept (workspace_id, card_id, key, label, type) VALUES ($1, $2, 'k', 'K', 'method')`, l.ws, l.card.ID)
	if code := l.act(t, l.jwt, "reopen", "Add the mouse papers."); code != 200 {
		t.Fatalf("reopen %d", code)
	}
	if n := l.s.count(t, `SELECT count(*) FROM agent_run WHERE id = $1 AND status = 'cancelled'`, report); n != 1 {
		t.Fatal("the report run is still open")
	}
	if n := l.s.count(t, `SELECT (SELECT count(*) FROM report_build WHERE card_id = $1) + (SELECT count(*) FROM report_concept WHERE card_id = $1)`, l.card.ID); n != 0 {
		t.Fatalf("%d report rows left", n)
	}
}
