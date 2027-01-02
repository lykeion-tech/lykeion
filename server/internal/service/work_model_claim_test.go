package service

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"lykeion/server/internal/board"
	"lykeion/server/internal/store"
	"lykeion/server/pkg/agent"
	db "lykeion/server/pkg/db/generated"
)

const (
	openModel    = "openrouter/deepseek/deepseek-v4.1-flash"
	waitsForOpen = "Waiting for OpenCode with deepseek/deepseek-v4.1-flash on one of your computers."
)

// workRun queues the leader's run on the member's study under a work model.
func (l *labFixture) workRun(t *testing.T, model string) db.AgentRun {
	t.Helper()
	var run db.AgentRun
	if err := l.T.Store.InWorkspace(t.Context(), l.WS, l.member, func(tx *store.Tx) (err error) {
		run, err = l.T.Enqueue(t.Context(), tx, l.member, NewAgentRun{Card: l.study, Column: board.Grounding, Round: 1, Role: "leader",
			Harness: "opencode", Model: model, OwnMachine: true, Prompt: "p", Agent: &l.leader.ID})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return run
}

// lists makes a runtime's CLI list openModel, or nothing, on a current daemon.
func (l *labFixture) lists(t *testing.T, ref RuntimeRef, listed bool) {
	t.Helper()
	models := `[]`
	if listed {
		models = `[{"value":"openrouter/deepseek/deepseek-v4.1-flash","label":"OpenRouter/DeepSeek V4.1 Flash"}]`
	}
	l.exec(t, `UPDATE runtime SET models = $2, work_models = true WHERE id = $1`, ref.RuntimeID, models)
}

// waits is what the study says its queued run waits for, empty for nothing.
func (l *labFixture) waits(t *testing.T, run uuid.UUID) (s string) {
	t.Helper()
	if err := l.Env.Owner.QueryRow(t.Context(), `SELECT COALESCE(card_run_waiting(workspace_id, id), '') FROM agent_run WHERE id = $1`, run).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestAWorkModelRunGoesOnlyToItsOwnersListingRuntime(t *testing.T) {
	l := newLabFixture(t)
	bound := l.register(t, l.Owner, "owner-bound", "claude", "linux")
	l.bind(t, bound)
	shared := l.register(t, l.Owner, "owner-shared", "opencode", "linux")
	l.exec(t, `UPDATE runtime SET visibility = 'workspace' WHERE id = $1`, shared.RuntimeID)
	l.lists(t, shared, true)
	other := l.register(t, l.member, "member-other", "opencode", "darwin")
	own := l.register(t, l.member, "member-own", "opencode", "darwin")
	l.lists(t, own, true)
	run := l.workRun(t, openModel)
	// A study may already name the shared machine: that opens it to no marked run.
	for _, machine := range []*string{ptr("owner-shared"), nil} {
		l.exec(t, `UPDATE card SET machine = $2 WHERE id = $1`, l.study, machine)
		for name, c := range map[string]struct {
			user uuid.UUID
			ref  RuntimeRef
		}{"the bound machine": {l.Owner, bound}, "a shared machine": {l.Owner, shared}, "a runtime that doesn't list the model": {l.member, other}} {
			if got := l.claims(t, c.user, c.ref, guest); len(got) != 0 {
				t.Fatalf("%s claimed the run", name)
			}
			if s := l.status(t, run.ID); s != "queued" {
				t.Fatalf("after %s asked, the run is %s", name, s)
			}
		}
	}
	got := l.claims(t, l.member, own)
	if len(got) != 1 || got[0].AgentRun.ID != run.ID || got[0].AgentRun.Harness != "opencode" || got[0].AgentRun.RequestedModel != openModel {
		t.Fatalf("the owner's listing runtime claims %+v", got)
	}
}

func TestAWorkModelRerunGoesToTheOwnersMachine(t *testing.T) {
	l := newLabFixture(t)
	bound := l.register(t, l.Owner, "owner-bound", "claude", "linux")
	l.bind(t, bound)
	own := l.register(t, l.member, "member-own", "codex", "darwin")
	l.exec(t, `UPDATE card SET board_column = 'validation', work_model = $2 WHERE id = $1`, l.study, openModel)
	var rerun db.AgentRun
	if err := l.T.Store.InWorkspace(t.Context(), l.WS, l.member, func(tx *store.Tx) error {
		// The leader of the round, whose machine an unmarked rerun would go to.
		if _, err := l.T.Enqueue(t.Context(), tx, l.member, NewAgentRun{Card: l.study, Column: board.Validation, Round: 1, Role: "leader",
			Harness: "opencode", Model: openModel, OwnMachine: true, Prompt: "p", Agent: &l.leader.ID}); err != nil {
			return err
		}
		var err error
		rerun, err = l.T.EnqueueRerun(t.Context(), tx, l.member, l.study, 1, false, false, false)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if !rerun.OwnMachine {
		t.Fatal("the rerun of a study with a work model isn't marked")
	}
	if got := l.claims(t, l.Owner, bound, guest); len(got) != 0 {
		t.Fatalf("the bound machine claims %+v", got)
	}
	got := l.claims(t, l.member, own)
	if len(got) != 1 || got[0].AgentRun.ID != rerun.ID {
		t.Fatalf("the owner's machine claims %+v", got)
	}
	// Interrupted, it waits for that machine by name, as any rerun does.
	if _, err := l.T.Fail(t.Context(), l.member, own, rerun.ID, Report{FailureReason: "runtime_offline"}); err != nil {
		t.Fatal(err)
	}
	l.exec(t, `UPDATE runtime SET status = 'offline' WHERE id = $1`, own.RuntimeID)
	if s := l.waits(t, rerun.ID); s != "Waiting for member-own: it is offline." {
		t.Fatalf("%q", s)
	}
}

// rebind binds the leader to another runtime with its queued runs.
func (l *labFixture) rebind(t *testing.T, ref RuntimeRef) {
	t.Helper()
	if err := l.T.Store.InWorkspace(t.Context(), l.WS, l.Owner, func(tx *store.Tx) error {
		rt, err := tx.Q.GetRuntime(t.Context(), db.GetRuntimeParams{WorkspaceID: l.WS, ID: ref.RuntimeID})
		if err != nil {
			return err
		}
		return BindLaboratoryRuntime(t.Context(), tx, l.leader, rt)
	}); err != nil {
		t.Fatal(err)
	}
}

func TestRebindingTheLabLeavesWorkModelRunsAlone(t *testing.T) {
	l := newLabFixture(t)
	l.bind(t, l.register(t, l.Owner, "owner-bound", "claude", "linux"))
	codex := l.register(t, l.Owner, "owner-codex", "codex", "linux")
	marked, plain := l.workRun(t, openModel), l.run(t, l.leader.ID, "claude")
	l.rebind(t, codex)
	read := func(id uuid.UUID) (harness, model string) {
		t.Helper()
		if err := l.Env.Owner.QueryRow(t.Context(), `SELECT harness, requested_model FROM agent_run WHERE id = $1`, id).Scan(&harness, &model); err != nil {
			t.Fatal(err)
		}
		return
	}
	if h, m := read(marked.ID); h != "opencode" || m != openModel {
		t.Fatalf("the marked run moved to %s %s", h, m)
	}
	if h, _ := read(plain.ID); h != "codex" {
		t.Fatalf("the unmarked run stayed on %s", h)
	}
}

func TestAWorkModelRunSaysWhatItWaitsFor(t *testing.T) {
	l := newLabFixture(t)
	run := l.workRun(t, openModel) // the leader is unbound
	var n int
	if err := l.Env.Owner.QueryRow(t.Context(), `SELECT count(*) FROM inbox_item WHERE workspace_id = $1 AND kind = 'waiting_for_machine'`, l.WS).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("%d notices about a machine the run doesn't need", n)
	}
	want := func(when, text string) {
		t.Helper()
		if got := l.waits(t, run.ID); got != text {
			t.Fatalf("%s: %q, want %q", when, got, text)
		}
	}
	want("no OpenCode runtime", waitsForOpen)
	shared := l.register(t, l.Owner, "owner-shared", "opencode", "linux")
	l.exec(t, `UPDATE runtime SET visibility = 'workspace' WHERE id = $1`, shared.RuntimeID)
	l.lists(t, shared, true)
	l.exec(t, `UPDATE card SET machine = 'owner-shared' WHERE id = $1`, l.study)
	want("a colleague's machine lists it", waitsForOpen)
	l.exec(t, `UPDATE card SET machine = NULL WHERE id = $1`, l.study)
	own := l.register(t, l.member, "member-own", "opencode", "darwin")
	want("online, not listing it", waitsForOpen)
	l.lists(t, own, true)
	want("listing it, online", "")
	l.exec(t, `UPDATE runtime SET status = 'offline' WHERE id = $1`, own.RuntimeID)
	want("listing it, offline", "Waiting for member-own: it is offline.")

	l.exec(t, `UPDATE runtime SET status = 'online' WHERE id = $1`, own.RuntimeID)
	if got := l.claims(t, l.member, own); len(got) != 1 {
		t.Fatalf("claims %d", len(got))
	}
	if got, err := l.T.Fail(t.Context(), l.member, own, run.ID, Report{FailureReason: "runtime_offline"}); err != nil || got.Status != "queued" {
		t.Fatalf("requeue: %s %v", got.Status, err)
	}
	want("requeued, still listing it", "")
	l.lists(t, own, false)
	want("requeued, no longer listing it", waitsForOpen)
}

// Only a machine that may take a marked run is reported as holding it up.
func TestOfflineNoticesNameTheWorkModelsMachine(t *testing.T) {
	l := newLabFixture(t)
	other := l.register(t, l.member, "member-other", "opencode", "darwin")
	own := l.register(t, l.member, "member-own", "opencode", "darwin")
	l.lists(t, own, true)
	shared := l.register(t, l.Owner, "owner-shared", "opencode", "linux")
	l.exec(t, `UPDATE runtime SET visibility = 'workspace' WHERE id = $1`, shared.RuntimeID)
	l.lists(t, shared, true)
	run := l.workRun(t, openModel)
	l.exec(t, `UPDATE runtime SET status = 'offline' WHERE workspace_id = $1`, l.WS)
	holding := func() (ids []uuid.UUID) {
		t.Helper()
		if err := l.T.Store.InWorkspace(t.Context(), l.WS, l.member, func(tx *store.Tx) error {
			rows, err := tx.Q.OfflineRuntimesWithQueuedRuns(t.Context(), l.WS)
			for _, r := range rows {
				ids = append(ids, r.ID)
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return ids
	}
	if got := holding(); len(got) != 1 || got[0] != own.RuntimeID {
		t.Fatalf("holding up the run: %v, want only %v", got, own.RuntimeID)
	}
	l.exec(t, `UPDATE card SET machine = 'owner-shared' WHERE id = $1`, l.study)
	if got := holding(); len(got) != 0 {
		t.Fatalf("a colleague's machine holds up the run: %v", got)
	}
	l.exec(t, `UPDATE card SET machine = NULL WHERE id = $1`, l.study)
	// A rerun has no model, so any of the owner's machines may take it.
	l.exec(t, `UPDATE agent_run SET kind = 'rerun', harness = '', requested_model = '' WHERE id = $1`, run.ID)
	if got := holding(); len(got) != 2 || !slices.Contains(got, own.RuntimeID) || !slices.Contains(got, other.RuntimeID) {
		t.Fatalf("holding up the rerun: %v", got)
	}
}

// A marked report or reply run is pinned to its owner's runtime, whichever
// machine the study names, and takes the work model there or waits.
func TestAWorkModelReportOrReplyWaitsForItsModel(t *testing.T) {
	for _, kind := range []string{"report", "reply"} {
		t.Run(kind, func(t *testing.T) {
			l := newLabFixture(t)
			own := l.register(t, l.member, "member-own", "opencode", "darwin")
			l.exec(t, `UPDATE card SET machine = 'elsewhere' WHERE id = $1`, l.study)
			var run db.AgentRun
			if err := l.T.Store.InWorkspace(t.Context(), l.WS, l.member, func(tx *store.Tx) (err error) {
				if kind == "report" {
					run, err = tx.Q.InsertReportAgentRun(t.Context(), db.InsertReportAgentRunParams{WorkspaceID: l.WS, CardID: l.study, BoardColumn: board.Grounding, Round: 1,
						Harness: "opencode", PinnedRuntimeID: &own.RuntimeID, RequestedModel: openModel, OwnMachine: true})
					return err
				}
				run, err = tx.Q.InsertReplyAgentRun(t.Context(), db.InsertReplyAgentRunParams{WorkspaceID: l.WS, CardID: l.study, BoardColumn: board.Grounding, Round: 1,
					Harness: "opencode", PinnedRuntimeID: &own.RuntimeID, RequestedModel: openModel, OwnMachine: true})
				return err
			}); err != nil {
				t.Fatal(err)
			}
			if run.RequestedModel != openModel || !run.OwnMachine {
				t.Fatalf("queued as %q, own machine %v", run.RequestedModel, run.OwnMachine)
			}
			if s := l.waits(t, run.ID); s != waitsForOpen {
				t.Fatalf("not listing it: %q", s)
			}
			claim := func() (ok bool) {
				t.Helper()
				if err := l.T.Store.InWorkspace(t.Context(), l.WS, l.member, func(tx *store.Tx) error {
					n, err := tx.Q.ClaimAgentRun(t.Context(), db.ClaimAgentRunParams{WorkspaceID: l.WS, RuntimeID: &own.RuntimeID})
					if errors.Is(err, pgx.ErrNoRows) {
						return nil
					}
					ok = n.ID == run.ID
					return err
				}); err != nil {
					t.Fatal(err)
				}
				return ok
			}
			if claim() {
				t.Fatal("claimed without the model")
			}
			l.lists(t, own, true)
			if s := l.waits(t, run.ID); s != "" {
				t.Fatalf("listing it: %q", s)
			}
			l.exec(t, `UPDATE runtime SET status = 'offline' WHERE id = $1`, own.RuntimeID)
			if s := l.waits(t, run.ID); s != "Waiting for member-own: it is offline." {
				t.Fatalf("offline: %q", s)
			}
			l.exec(t, `UPDATE runtime SET status = 'online' WHERE id = $1`, own.RuntimeID)
			if !claim() {
				t.Fatal("its runtime lists the model but didn't take it")
			}
		})
	}
}

// A daemon from before work models would discard the run, so it takes none, and
// the study says which computer to update.
func TestAnOldDaemonNeverClaimsAWorkModelRun(t *testing.T) {
	const update = "Update Lykeion on member-own to run this model."
	l := newLabFixture(t)
	run := l.workRun(t, openModel)
	own := l.register(t, l.member, "member-own", "opencode", "darwin")
	models := map[string]json.RawMessage{"opencode": json.RawMessage(`[{"value":"` + openModel + `","label":"Open"}]`)}
	beat := func(current bool) {
		t.Helper()
		if _, err := l.T.Heartbeat(t.Context(), l.member, []RuntimeRef{own}, nil, RuntimeTelemetry{Models: models, WorkModels: current}); err != nil {
			t.Fatal(err)
		}
	}
	refused := func(when string) {
		t.Helper()
		if got := l.claims(t, l.member, own); len(got) != 0 {
			t.Fatalf("%s: it took %d runs", when, len(got))
		}
		if got := l.waits(t, run.ID); got != update {
			t.Fatalf("%s: waits %q, want %q", when, got, update)
		}
	}
	beat(false)
	refused("an old daemon")
	beat(true)
	if got := l.waits(t, run.ID); got != "" {
		t.Fatalf("updated, still waits %q", got)
	}
	// Going back to the old one registers again before it asks for work.
	l.register(t, l.member, "member-own", "opencode", "darwin")
	refused("downgraded")
	// A study kept to another computer isn't helped by updating this one.
	l.exec(t, `UPDATE card SET machine = 'study-box' WHERE id = $1`, l.study)
	if got := l.waits(t, run.ID); got == update {
		t.Fatalf("kept to another computer, it waits %q", got)
	}
	l.exec(t, `UPDATE card SET machine = NULL WHERE id = $1`, l.study)
	// An updated one says so when it registers, before its first heartbeat.
	if _, err := l.T.Register(t.Context(), l.member, l.WS, "member-own", "member-own", []string{"opencode"}, nil, agent.Platform{OS: "darwin", WorkModels: true}); err != nil {
		t.Fatal(err)
	}
	if got := l.waits(t, run.ID); got != "" {
		t.Fatalf("updated again, still waits %q", got)
	}
	if got := l.claims(t, l.member, own); len(got) != 1 {
		t.Fatalf("updated, it took %d runs", len(got))
	}
}

func TestMigration0117RoundTrips(t *testing.T) {
	l := newLabFixture(t)
	bound := l.register(t, l.Owner, "owner-bound", "claude", "linux")
	l.bind(t, bound)
	run := l.run(t, l.leader.ID, "claude")
	migrate := func(name string) {
		t.Helper()
		b, err := os.ReadFile(filepath.Join("..", "..", "migrations", name))
		if err != nil {
			t.Fatal(err)
		}
		l.exec(t, string(b))
	}
	columns := func() (n int) {
		t.Helper()
		if err := l.Env.Owner.QueryRow(t.Context(), `SELECT count(*) FROM information_schema.columns
			WHERE (table_name, column_name) IN (('card', 'work_model'), ('agent_run', 'own_machine'), ('runtime', 'work_models'))`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	goesToBound := func() {
		t.Helper()
		var rt uuid.UUID
		if err := l.Env.Owner.QueryRow(t.Context(), `SELECT runtime_id FROM agent_run_laboratory($1, $2)`, l.WS, run.ID).Scan(&rt); err != nil || rt != bound.RuntimeID {
			t.Fatalf("the built-in agent's run goes to %v, %v", rt, err)
		}
		if s := l.waits(t, run.ID); s != "" {
			t.Fatalf("it waits: %q", s)
		}
	}
	// Unmarked, a run under a work model could go to someone else's machine, so
	// going back waits until none is left.
	down, err := os.ReadFile(filepath.Join("..", "..", "migrations", "0117_study_work_model.down.sql"))
	if err != nil {
		t.Fatal(err)
	}
	for _, status := range []string{"queued", "dispatched", "running"} {
		l.exec(t, `UPDATE agent_run SET own_machine = true, status = $2 WHERE id = $1`, run.ID, status)
		if _, err := l.Env.Owner.Exec(t.Context(), string(down)); err == nil || !strings.Contains(err.Error(), "finish or cancel") {
			t.Fatalf("down with a %s run under a work model: %v", status, err)
		}
		if n := columns(); n != 3 {
			t.Fatalf("%d columns left after a refused down", n)
		}
	}
	l.exec(t, `UPDATE agent_run SET own_machine = false, status = 'queued' WHERE id = $1`, run.ID)
	migrate("0117_study_work_model.down.sql")
	if n := columns(); n != 0 {
		t.Fatalf("%d columns after down", n)
	}
	goesToBound()
	migrate("0117_study_work_model.up.sql")
	var model string
	var own bool
	if err := l.Env.Owner.QueryRow(t.Context(), `SELECT c.work_model, t.own_machine FROM agent_run t JOIN card c ON c.id = t.card_id WHERE t.id = $1`, run.ID).Scan(&model, &own); err != nil {
		t.Fatal(err)
	}
	if model != "" || own {
		t.Fatalf("an existing study has work model %q, its run's mark is %v", model, own)
	}
	goesToBound()
	for model, ok := range map[string]bool{"": true, openModel: true, "openrouter/~deepseek/deepseek-flash-latest": true, "openrouter/bad model": false, "-flag": false} {
		_, err := l.Env.Owner.Exec(t.Context(), `UPDATE card SET work_model = $2 WHERE id = $1`, l.study, model)
		if (err == nil) != ok {
			t.Errorf("work model %q: %v", model, err)
		}
	}
}

// retarget moves a queued run as a change of its study's work model does.
func (l *labFixture) retarget(t *testing.T, run uuid.UUID, harness, model string, own bool) (out db.AgentRun) {
	t.Helper()
	if err := l.T.Store.InWorkspace(t.Context(), l.WS, l.member, func(tx *store.Tx) (err error) {
		out, err = l.T.Retarget(t.Context(), tx, run, harness, model, own)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

// breach has a runtime claim the run and break the fence with it.
func (l *labFixture) breach(t *testing.T, user uuid.UUID, ref RuntimeRef, run uuid.UUID, attempt int32, opts ...ClaimOptions) db.AgentRun {
	t.Helper()
	if got := l.claims(t, user, ref, opts...); len(got) != 1 || got[0].AgentRun.ID != run {
		t.Fatalf("attempt %d: claimed %+v", attempt, got)
	}
	ref.Attempt = attempt
	if err := l.T.Start(t.Context(), user, ref, run); err != nil {
		t.Fatal(err)
	}
	out, err := l.T.Fail(t.Context(), user, ref, run, Report{FailureReason: agent.ReasonFenceBreach, Error: "used x, which is outside Lykeion's sources"})
	if err != nil || out.Status != "queued" || out.RetryAfter == nil {
		t.Fatalf("attempt %d: %+v %v", attempt, out, err)
	}
	return out
}

// hold has a runtime break the fence twice with the run, which holds it.
func (l *labFixture) hold(t *testing.T, user uuid.UUID, ref RuntimeRef, run uuid.UUID, opts ...ClaimOptions) {
	t.Helper()
	l.breach(t, user, ref, run, 1, opts...)
	l.exec(t, `UPDATE agent_run SET retry_after = NULL WHERE id = $1`, run)
	if out := l.breach(t, user, ref, run, 2, opts...); !out.RetryAfter.Equal(HeldUntil) {
		t.Fatalf("two breaches hold the run until %v", out.RetryAfter)
	}
}

// Two fence breaches hold a run for the machine it ran on. Moved to another
// CLI it is free, and the next breach is that CLI's first.
func TestAHeldRunIsFreeOnceItsCLIChanges(t *testing.T) {
	l := newLabFixture(t)
	bound := l.register(t, l.Owner, "owner-bound", "hermes", "linux")
	l.bind(t, bound)
	own := l.register(t, l.member, "member-own", "opencode", "darwin")
	l.lists(t, own, true)
	run := l.run(t, l.leader.ID, "hermes")
	l.hold(t, l.Owner, bound, run.ID, guest)
	l.retarget(t, run.ID, "opencode", openModel, true)
	if s := l.waits(t, run.ID); s != "" {
		t.Fatalf("free, it waits: %q", s)
	}
	if out := l.breach(t, l.member, own, run.ID, 3); out.RetryAfter.Equal(HeldUntil) {
		t.Fatal("OpenCode's first breach held the run")
	}
}

// Binding the lab to another CLI frees its held runs, but not one that waits
// for its study's owner.
func TestRebindingTheLabFreesItsHeldRuns(t *testing.T) {
	l := newLabFixture(t)
	flagged := l.register(t, l.Owner, "claude-box", "hermes", "linux")
	l.bind(t, flagged)
	run := l.run(t, l.leader.ID, "hermes")
	l.hold(t, l.Owner, flagged, run.ID, guest)
	codex := l.register(t, l.Owner, "codex-box", "codex", "linux")
	l.rebind(t, codex)
	l.exec(t, `UPDATE card SET owner_id = $2 WHERE id = $1`, l.study, l.Owner)
	l.exec(t, `UPDATE agent_run SET responsible_user_id = $2 WHERE id = $1`, run.ID, l.Owner)
	if out := l.breach(t, l.Owner, codex, run.ID, 3); out.RetryAfter.Equal(HeldUntil) {
		t.Fatal("Codex's first breach held the run")
	}
	l.exec(t, `UPDATE agent_run SET harness = 'claude', retry_after = $2, infra_failures = $3 WHERE id = $1`, run.ID, HeldUntil, ParkLimit)
	l.rebind(t, codex)
	var held bool
	var reason *string
	if err := l.Env.Owner.QueryRow(t.Context(), `SELECT COALESCE(retry_after = $2, false), failure_reason FROM agent_run WHERE id = $1 AND harness = 'codex'`, run.ID, HeldUntil).Scan(&held, &reason); err != nil {
		t.Fatal(err)
	}
	if !held || reason != nil {
		t.Fatalf("waiting for the owner: held %v, reason %v", held, reason)
	}
}

// Another model frees a held run too, but not for the machine flagged by it.
func TestAHeldRunIsFreeOnceItsModelChanges(t *testing.T) {
	const other = "openrouter/qwen/qwen4-coder"
	l := newLabFixture(t)
	flagged := l.register(t, l.member, "flagged-box", "opencode", "darwin")
	l.lists(t, flagged, true)
	run := l.workRun(t, openModel)
	l.hold(t, l.member, flagged, run.ID)
	l.retarget(t, run.ID, "opencode", other, true)
	refused := func(when, want string) {
		t.Helper()
		if got := l.claims(t, l.member, flagged); len(got) != 0 {
			t.Fatalf("%s, the flagged machine claimed %+v", when, got)
		}
		if s := l.waits(t, run.ID); s != want {
			t.Errorf("%s: %q, want %q", when, s, want)
		}
	}
	refused("no machine lists the model", "Waiting for OpenCode with qwen/qwen4-coder on one of your computers.")
	l.exec(t, `UPDATE runtime SET work_models = true, models = jsonb_build_array(jsonb_build_object('value', $2::text)) WHERE id = $1`, flagged.RuntimeID, other)
	refused("only the flagged machine lists it", "Waiting for flagged-box: A run on flagged-box used x, which is outside Lykeion's sources, so its work was discarded. Check OpenCode's apps and plugins on that machine.")
	healthy := l.register(t, l.member, "healthy-box", "opencode", "darwin")
	l.exec(t, `UPDATE runtime SET work_models = true, models = jsonb_build_array(jsonb_build_object('value', $2::text)) WHERE id = $1`, healthy.RuntimeID, other)
	// Off its last machine's list, the run waits for the one that has the model.
	l.lists(t, flagged, true)
	l.exec(t, `UPDATE runtime SET status = 'offline' WHERE id = $1`, healthy.RuntimeID)
	refused("the only one listing it is offline", "Waiting for healthy-box: it is offline.")
	l.exec(t, `UPDATE runtime SET status = 'online' WHERE id = $1`, healthy.RuntimeID)
	refused("a healthy machine lists it", "")
	if out := l.breach(t, l.member, healthy, run.ID, 3); out.RetryAfter.Equal(HeldUntil) {
		t.Fatal("the new model's first breach held the run")
	}
}

func TestRetargetKeepsTheHoldsThatStillApply(t *testing.T) {
	l := newLabFixture(t)
	run := l.workRun(t, openModel)
	for name, tc := range map[string]struct {
		harness, model string
		failures       int
		held, reason   bool
	}{
		"another CLI":                          {"claude", "", 2, false, false},
		"another model":                        {"opencode", "openrouter/x/other", 2, false, false},
		"only the mark":                        {"opencode", openModel, 2, true, true},
		"another CLI, waiting for the owner":   {"claude", "", ParkLimit, true, false},
		"another model, waiting for the owner": {"opencode", "openrouter/x/other", ParkLimit, true, false},
	} {
		l.exec(t, `UPDATE agent_run SET harness = 'opencode', requested_model = $2, own_machine = true, retry_after = $3, infra_failures = $4, failure_reason = 'fence_breach' WHERE id = $1`,
			run.ID, openModel, HeldUntil, tc.failures)
		out := l.retarget(t, run.ID, tc.harness, tc.model, false)
		if held := out.RetryAfter != nil && out.RetryAfter.Equal(HeldUntil); held != tc.held || (out.FailureReason != nil) != tc.reason || int(out.InfraFailures) != tc.failures {
			t.Errorf("%s: retry after %v, reason %v, %d failures", name, out.RetryAfter, out.FailureReason, out.InfraFailures)
		}
	}
}

// A run moved back to its agent's CLI waits for that CLI's machine, not for
// the one its last attempt ran on.
func TestAClearedRunSaysWhatItsNewCLIWaitsFor(t *testing.T) {
	l := newLabFixture(t)
	bound := l.register(t, l.Owner, "claude-box", "hermes", "linux")
	l.bind(t, bound)
	open := l.register(t, l.member, "open-box", "opencode", "darwin")
	l.lists(t, open, true)
	run := l.workRun(t, openModel)
	if got := l.claims(t, l.member, open); len(got) != 1 {
		t.Fatalf("claimed %+v", got)
	}
	if _, err := l.T.Fail(t.Context(), l.member, open, run.ID, Report{FailureReason: agent.ReasonRuntimeOffline}); err != nil {
		t.Fatal(err)
	}
	l.retarget(t, run.ID, "hermes", "", false)
	for _, tc := range []struct{ claude, opencode, want string }{
		{"online", "offline", ""},
		{"offline", "online", "Waiting for claude-box: it is offline."},
	} {
		l.exec(t, `UPDATE runtime SET status = $2 WHERE id = $1`, bound.RuntimeID, tc.claude)
		l.exec(t, `UPDATE runtime SET status = $2 WHERE id = $1`, open.RuntimeID, tc.opencode)
		if s := l.waits(t, run.ID); s != tc.want {
			t.Errorf("claude-box %s, open-box %s: %q, want %q", tc.claude, tc.opencode, s, tc.want)
		}
	}
	l.exec(t, `UPDATE agent SET runtime_id = NULL WHERE id = $1`, l.leader.ID)
	if s := l.waits(t, run.ID); !strings.Contains(s, "is not bound to one yet") {
		t.Errorf("unbound: %q", s)
	}
}
