package flow

import (
	"testing"
	"time"

	"lykeion/server/internal/plan"
	"lykeion/server/internal/testutil"
)

func (l *lab) tick(t *testing.T) {
	t.Helper()
	if err := l.e.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestStageWaitsWhileReadOnly(t *testing.T) {
	l := newLab(t)
	l.e.Plan = &plan.Service{Store: l.st, On: true}
	c := l.study(t, "hypotheses", true, nil)
	testutil.Overfull(t, l.env, l.ws, time.Now().Add(-plan.Grace))
	l.tick(t)
	if n := len(l.runs(t, c.ID)); n != 0 {
		t.Fatalf("%d runs started while read-only", n)
	}
	testutil.Fit(t, l.env, l.ws)
	l.tick(t)
	if n := len(l.runs(t, c.ID)); n != 1 {
		t.Fatalf("%d runs once it fits", n)
	}
}

// A score is a question to Jev, so a stage that finishes waits as well.
func TestFinishedStageWaitsWhileReadOnly(t *testing.T) {
	l := newLab(t)
	l.e.Plan = &plan.Service{Store: l.st, On: true}
	l.legacy = true
	stub := l.jev(t, 200, levels(nil))
	c := l.scoped(t, "grounding", "hypotheses", l.agent(t, "Curie", "claude", "", "You are Curie."))
	if err := l.declare(t, c.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := l.env.Owner.Exec(t.Context(), `UPDATE agent_run SET status = 'completed' WHERE card_id = $1`, c.ID); err != nil {
		t.Fatal(err)
	}
	testutil.Overfull(t, l.env, l.ws, time.Now().Add(-plan.Grace))
	l.tick(t)
	if err := l.e.Score(t.Context(), l.ws, c.ID); err != nil {
		t.Fatal(err)
	}
	if now := l.card(t, c.ID); now.BoardColumn != "grounding" || len(stub.requests) != 0 {
		t.Fatalf("while read-only: %s, %d questions to Jev", now.BoardColumn, len(stub.requests))
	}
	testutil.Fit(t, l.env, l.ws)
	l.tick(t)
	if now := l.card(t, c.ID); now.BoardColumn != "hypotheses" {
		t.Fatalf("once it fits: %s", now.BoardColumn)
	}
}

func TestDecisionWaitsWhileReadOnly(t *testing.T) {
	l := newLab(t)
	l.e.Plan = &plan.Service{Store: l.st, On: true}
	_, item := l.heldStudy(t)
	if _, err := l.env.Owner.Exec(t.Context(), `UPDATE inbox_item SET expires_at = now() - interval '1 hour' WHERE id = $1`, item); err != nil {
		t.Fatal(err)
	}
	var waiting bool
	read := func() {
		t.Helper()
		if err := l.env.Owner.QueryRow(t.Context(), `SELECT status = 'open' AND reminded_at IS NULL FROM inbox_item WHERE id = $1`, item).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
	}
	testutil.Overfull(t, l.env, l.ws, time.Now().Add(-plan.Grace))
	l.tick(t)
	if read(); !waiting {
		t.Fatal("expired or reminded while read-only")
	}
	testutil.Fit(t, l.env, l.ws)
	l.tick(t)
	if read(); waiting {
		t.Fatal("did not expire once the workspace fits")
	}
}
