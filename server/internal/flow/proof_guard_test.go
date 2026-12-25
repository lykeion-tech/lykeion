package flow

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"

	"lykeion/server/internal/board"
	"lykeion/server/internal/jev"
	"lykeion/server/internal/store"
	db "lykeion/server/pkg/db/generated"
)

// The engine's prompts, checks, Jev and reports are a study's: it leaves a
// proof as it stands, even one with runs, messages and Decisions of its own.
func TestTheEngineLeavesProofsAlone(t *testing.T) {
	l := newLab(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("Jev was asked about a proof")
		w.WriteHeader(500)
	}))
	defer srv.Close()
	l.e.Jev = &jev.Client{BaseURL: srv.URL, Key: "k", Model: jev.Model}
	rt := l.register(t, "d1", "claude")["claude"]
	ctx := context.Background()
	team := "team"
	var c db.Card
	l.in(t, func(tx *store.Tx) (err error) {
		if c, err = tx.Q.CreateCard(ctx, db.CreateCardParams{WorkspaceID: l.ws, Number: 1, Title: "t", Question: "q", OwnerID: l.owner, Kind: "proof",
			ScopeFrom: board.Grounding, ScopeTo: board.Validation, AssigneeType: &team, BoardColumn: board.Hypotheses, Round: 1}); err != nil {
			return err
		}
		return tx.Q.InsertCardTeam(ctx, db.InsertCardTeamParams{WorkspaceID: l.ws, CardID: c.ID, BoardColumn: board.Hypotheses, PackID: l.pack.ID})
	})
	run := func(role, kind, column string) db.AgentRun {
		t.Helper()
		var id uuid.UUID
		if err := l.env.Owner.QueryRow(ctx, `INSERT INTO agent_run (workspace_id, card_id, responsible_user_id, board_column, round, role, kind, harness, prompt, status, runtime_id, attempt, dispatched_at, completed_at)
			VALUES ($1, $2, $3, $4, 1, $5, $6::text, CASE WHEN $6::text = 'rerun' THEN '' ELSE 'claude' END, 'p', 'completed', $7, 1, now(), now()) RETURNING id`, l.ws, c.ID, l.owner, column, role, kind, rt).Scan(&id); err != nil {
			t.Fatal(err)
		}
		var r db.AgentRun
		l.in(t, func(tx *store.Tx) (err error) {
			r, err = tx.Q.GetAgentRun(ctx, db.GetAgentRunParams{WorkspaceID: l.ws, ID: id})
			return err
		})
		return r
	}
	untouched := func(after, state string, runs int) {
		t.Helper()
		if got := l.card(t, c.ID); got.State != state || got.Round != 1 || got.BoardColumn != board.Hypotheses || got.Ending != "" {
			t.Fatalf("%s: %s %s round %d %q", after, got.BoardColumn, got.State, got.Round, got.Ending)
		}
		if n := l.count(t, "SELECT count(*) FROM agent_run WHERE card_id = $1", c.ID); n != runs {
			t.Fatalf("%s: %d runs, want %d", after, n, runs)
		}
	}

	l.e.Kick(l.ws, c.ID)
	untouched("kick", board.Working, 0)
	l.askBy(t, run("leader", "role", board.Hypotheses), "")
	untouched("a lead's question", board.Working, 1)
	if n := l.agentDecisions(t, c.ID); n != 0 {
		t.Fatalf("%d Decisions", n)
	}
	l.say(t, c, l.owner, "How is it going?")
	if err := l.e.answerLostComments(ctx); err != nil {
		t.Fatal(err)
	}
	untouched("a message", board.Working, 1)
	l.settle(t, run("rerun", "rerun", board.Validation), "failed", "agent_error", "x")
	if n := l.count(t, "SELECT count(*) FROM record WHERE card_id = $1 AND kind = 'rerun'", c.ID); n != 0 {
		t.Fatalf("%d study rerun records", n)
	}
	untouched("a failed recheck", board.Working, 2)

	if _, err := l.env.Owner.Exec(ctx, "UPDATE card SET state = 'blocked' WHERE id = $1", c.ID); err != nil {
		t.Fatal(err)
	}
	l.redo(t, c.ID, l.owner, "Again")
	untouched("redo", "blocked", 2)
	var item uuid.UUID
	if err := l.env.Owner.QueryRow(ctx, `INSERT INTO inbox_item (workspace_id, card_id, user_id, kind, text, options, cause)
		VALUES ($1, $2, $3, 'needs_decision', 't', '[{"id":"approve"},{"id":"redo"}]', 'could_not_do') RETURNING id`, l.ws, c.ID, l.owner).Scan(&item); err != nil {
		t.Fatal(err)
	}
	for _, option := range []string{"approve", "redo"} {
		if err := l.e.Decide(ctx, l.ws, item, l.owner, option, "g"); !errors.Is(err, ErrNotWaiting) {
			t.Fatalf("%s: %v", option, err)
		}
	}
	untouched("a study's answers", "blocked", 2)

	// An agent's question, answered or expired, wakes no study lead.
	ask := func() uuid.UUID {
		t.Helper()
		if _, err := l.env.Owner.Exec(ctx, "UPDATE card SET state = 'blocked', block_kind = 'decision' WHERE id = $1", c.ID); err != nil {
			t.Fatal(err)
		}
		var id uuid.UUID
		if err := l.env.Owner.QueryRow(ctx, `INSERT INTO inbox_item (workspace_id, card_id, user_id, kind, text, options, raised_by, expires_at)
			VALUES ($1, $2, $3, 'agent_decision', 'Which?', '[{"id":"a","label":"A"},{"id":"b","label":"B"}]', 'agent', now() + interval '1 hour') RETURNING id`, l.ws, c.ID, l.owner).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	question := ask()
	if err := l.e.Decide(ctx, l.ws, question, l.owner, "a", ""); !errors.Is(err, ErrNotWaiting) {
		t.Fatalf("an answer: %v", err)
	}
	untouched("an answered question", "blocked", 2)
	if err := l.e.sweepDecisions(ctx, time.Now().Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	untouched("an expired question", "blocked", 2)
	if n := l.count(t, "SELECT count(*) FROM inbox_item WHERE id = $1 AND status = 'open'", question); n != 0 {
		t.Fatal("the expired question is still open")
	}
	if err := l.e.Store.InWorkspace(ctx, l.ws, l.owner, func(tx *store.Tx) error {
		_, err := l.e.enqueueWithInput(ctx, tx, l.card(t, c.ID), "leader", &l.man, db.Agent{Harness: "claude"}, "p", "")
		return err
	}); !errors.Is(err, ErrNotWaiting) {
		t.Fatalf("a study's run on a proof: %v", err)
	}
}
