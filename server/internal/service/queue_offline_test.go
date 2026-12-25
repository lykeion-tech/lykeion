package service

import (
	"testing"

	"github.com/google/uuid"

	"lykeion/server/internal/board"
	"lykeion/server/internal/store"
	db "lykeion/server/pkg/db/generated"
)

func (f *fixture) offline(t *testing.T, run uuid.UUID) bool {
	t.Helper()
	if err := f.T.Store.Global().MarkQueueOffline(t.Context()); err != nil {
		t.Fatal(err)
	}
	var out bool
	if err := f.Env.Owner.QueryRow(t.Context(), "SELECT queue_reason IS NOT DISTINCT FROM 'runtime_offline' FROM agent_run WHERE id = $1", run).Scan(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

func (f *fixture) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := f.Env.Owner.Exec(t.Context(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

// A run that waits for a shared machine that is online but busy is not offline.
func TestARunOnASharedMachineWaitsForThatMachine(t *testing.T) {
	f := setup(t)
	ref, colleague, rerun := colleagueRerun(t, f)
	f.exec(t, "UPDATE runtime SET os = 'linux' WHERE id = $1", ref.RuntimeID)
	var role db.AgentRun
	if err := f.T.Store.InWorkspace(t.Context(), f.WS, colleague, func(tx *store.Tx) (err error) {
		role, err = f.T.Enqueue(t.Context(), tx, colleague, NewAgentRun{Card: f.Card, Column: board.Grounding, Round: 1, Role: "scoper", Harness: "claude", Prompt: "p"})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	both := func(want bool, when string) {
		t.Helper()
		if a, b := f.offline(t, rerun), f.offline(t, role.ID); a != want || b != want {
			t.Fatalf("%s: rerun offline %v, role offline %v", when, a, b)
		}
	}
	both(false, "shared and online")
	// A machine that is online but unwell is neither offline nor ready.
	waiting := func() (s string) {
		t.Helper()
		if err := f.Env.Owner.QueryRow(t.Context(), "SELECT COALESCE(card_run_waiting(workspace_id, id), '') FROM agent_run WHERE id = $1", rerun).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	f.exec(t, "UPDATE runtime SET unhealthy_reason = 'sandbox', custom_name = 'Lab box'")
	both(false, "unwell")
	if got := waiting(); got != "Waiting for Lab box: it needs attention." {
		t.Fatalf("%q", got)
	}
	f.exec(t, "INSERT INTO inbox_item (workspace_id, user_id, kind, text, runtime_id, cause) VALUES ($1, $2, 'waiting_for_machine', 'its sandbox is missing.', $3, 'sandbox')", f.WS, f.Owner, ref.RuntimeID)
	if got := waiting(); got != "Waiting for Lab box: its sandbox is missing." {
		t.Fatalf("%q", got)
	}
	f.exec(t, "UPDATE runtime SET unhealthy_reason = NULL")
	if got := waiting(); got != "" {
		t.Fatalf("well again: %q", got)
	}
	f.exec(t, "UPDATE runtime SET visibility = 'private'")
	both(true, "no longer shared")
	f.exec(t, "UPDATE runtime SET visibility = 'workspace', status = 'offline'")
	both(true, "offline")
}

// A proof's recheck has no lead of its own: it goes to the machine of the
// laboratory agent that led its Proof stage, and waits for that one.
func TestALaboratoryProofsRecheckGoesToItsMachine(t *testing.T) {
	l := newLabFixture(t)
	own := l.register(t, l.member, "member-own", "claude", "linux")
	bound := l.register(t, l.Owner, "owner-bound", "claude", "linux")
	l.bind(t, bound)
	proof := uuid.New()
	l.exec(t, `INSERT INTO card (id, workspace_id, number, title, question, owner_id, board_column, round, state, kind) VALUES ($1, $2, 99, 't', 'q', $3, 'validation', 4, 'working', 'proof')`, proof, l.WS, l.member)
	l.exec(t, `INSERT INTO agent_run (workspace_id, card_id, agent_id, responsible_user_id, board_column, round, role, kind, harness, prompt, status) VALUES ($1, $2, $3, $4, 'experimentation', 3, 'leader', 'role', 'claude', 'p', 'completed')`,
		l.WS, proof, l.leader.ID, l.member)
	var run db.AgentRun
	if err := l.T.Store.InWorkspace(t.Context(), l.WS, l.member, func(tx *store.Tx) (err error) {
		run, err = l.T.EnqueueRerun(t.Context(), tx, l.member, proof, 4, false, false, false)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if l.offline(t, run.ID) {
		t.Fatal("the bound machine is online")
	}
	takes := func(ref RuntimeRef) bool {
		t.Helper()
		var n int
		if err := l.Env.Owner.QueryRow(t.Context(), "SELECT count(*) FROM agent_run_laboratory($1, $2) WHERE runtime_id = $3", l.WS, run.ID, ref.RuntimeID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n == 1
	}
	if takes(own) || !takes(bound) {
		t.Fatal("the recheck isn't the bound machine's")
	}
	l.exec(t, "UPDATE runtime SET status = 'offline' WHERE id = $1", bound.RuntimeID)
	if !l.offline(t, run.ID) {
		t.Fatal("the bound machine is offline")
	}
}
