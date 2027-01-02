package service

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"

	"lykeion/server/internal/board"
	"lykeion/server/internal/pack"
	"lykeion/server/internal/storage"
	"lykeion/server/internal/store"
	"lykeion/server/internal/team"
	"lykeion/server/pkg/agent"
	db "lykeion/server/pkg/db/generated"
)

// labFixture is a workspace with the built-in laboratory installed, its owner
// (f.Owner), a member who owns a study, and the Grounding Team's leader.
type labFixture struct {
	*fixture
	member uuid.UUID
	study  uuid.UUID
	leader db.Agent
}

func newLabFixture(t *testing.T) *labFixture {
	t.Helper()
	f := setup(t)
	ctx := context.Background()
	m, err := f.T.Store.Global().UpsertUserByEmail(ctx, "member@lab.org")
	if err != nil {
		t.Fatal(err)
	}
	l := &labFixture{fixture: f, member: m.ID}
	if err := f.T.Store.InWorkspace(ctx, f.WS, f.Owner, func(tx *store.Tx) error {
		if err := tx.Q.AddMember(ctx, db.AddMemberParams{WorkspaceID: f.WS, UserID: m.ID, Role: "member"}); err != nil {
			return err
		}
		return pack.InstallShipped(ctx, tx, storage.Local{Dir: t.TempDir()}, pack.Shipped())
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.T.Store.InWorkspace(ctx, f.WS, uuid.Nil, func(tx *store.Tx) error { return team.InstallLaboratory(ctx, tx) }); err != nil {
		t.Fatal(err)
	}
	if err := f.T.Store.InWorkspace(ctx, f.WS, m.ID, func(tx *store.Tx) error {
		c, err := tx.Q.CreateCard(ctx, db.CreateCardParams{BoardColumn: board.Grounding, WorkspaceID: f.WS, Number: 2, Title: "m", Question: "q", OwnerID: m.ID})
		l.study = c.ID
		return err
	}); err != nil {
		t.Fatal(err)
	}
	l.leader = l.agent(t)
	if l.leader.Laboratory == "" {
		t.Fatal("no laboratory leader")
	}
	return l
}

// agent reads the Grounding Team's shared leader as it now stands.
func (l *labFixture) agent(t *testing.T) db.Agent {
	t.Helper()
	var id uuid.UUID
	if err := l.Env.Owner.QueryRow(t.Context(), `SELECT t.agent_id FROM team_agent t JOIN field_pack p ON p.id = t.pack_id
		WHERE t.workspace_id = $1 AND t.user_id IS NULL AND t.member = 'leader' AND p.source = 'shipped' AND p.stage = 'grounding'`, l.WS).Scan(&id); err != nil {
		t.Fatal(err)
	}
	var a db.Agent
	if err := l.T.Store.InWorkspace(t.Context(), l.WS, l.Owner, func(tx *store.Tx) (err error) {
		a, err = tx.Q.GetAgent(t.Context(), db.GetAgentParams{WorkspaceID: l.WS, ID: id})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return a
}

// register brings one runtime online for user on daemon, which has a key for
// Hermes alone.
func (l *labFixture) register(t *testing.T, user uuid.UUID, daemon, harness, os string) RuntimeRef {
	t.Helper()
	rs, err := l.T.Register(t.Context(), user, l.WS, daemon, daemon, []string{harness}, nil, agent.Platform{OS: os, APIKeyCLIs: []string{"hermes"}})
	if err != nil || len(rs) != 1 {
		t.Fatalf("register %s: %v", daemon, err)
	}
	return RuntimeRef{WorkspaceID: l.WS, RuntimeID: rs[0].ID, Attempt: 1}
}

// bind points the leader at a runtime, as the workspace owner would.
func (l *labFixture) bind(t *testing.T, ref RuntimeRef) {
	t.Helper()
	if _, err := l.Env.Owner.Exec(t.Context(), `UPDATE agent SET runtime_id = $2 WHERE id = $1`, l.leader.ID, ref.RuntimeID); err != nil {
		t.Fatal(err)
	}
}

// run queues a role run of agent a on the member's study.
func (l *labFixture) run(t *testing.T, a uuid.UUID, harness string) db.AgentRun {
	t.Helper()
	var run db.AgentRun
	if err := l.T.Store.InWorkspace(t.Context(), l.WS, l.member, func(tx *store.Tx) (err error) {
		run, err = l.T.Enqueue(t.Context(), tx, l.member, NewAgentRun{Card: l.study, Column: board.Grounding, Round: 1, Role: "leader", Harness: harness, Prompt: "p", Agent: &a})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return run
}

func (l *labFixture) claims(t *testing.T, user uuid.UUID, ref RuntimeRef, options ...ClaimOptions) []Claimed {
	t.Helper()
	got, err := l.T.Claim(t.Context(), user, []RuntimeRef{ref}, 1, options...)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

var guest = ClaimOptions{GuestIsolation: agent.GuestIsolationProtocol}

func TestBoundLabRunGoesOnlyToItsRuntime(t *testing.T) {
	l := newLabFixture(t)
	own := l.register(t, l.member, "member-own", "hermes", "linux")
	other := l.register(t, l.Owner, "owner-other", "hermes", "linux")
	bound := l.register(t, l.Owner, "owner-bound", "hermes", "linux")
	l.bind(t, bound)
	for _, machine := range []*string{nil, ptr("member-own")} {
		if _, err := l.Env.Owner.Exec(t.Context(), `UPDATE card SET machine = $2 WHERE id = $1`, l.study, machine); err != nil {
			t.Fatal(err)
		}
		run := l.run(t, l.leader.ID, "hermes")
		if got := l.claims(t, l.member, own, guest); len(got) != 0 {
			t.Fatalf("machine %v: the study owner's own runtime claimed", machine)
		}
		if got := l.claims(t, l.Owner, other, guest); len(got) != 0 {
			t.Fatalf("machine %v: another runtime claimed", machine)
		}
		got := l.claims(t, l.Owner, bound, guest)
		if len(got) != 1 || got[0].AgentRun.ID != run.ID || got[0].AgentRun.ResponsibleUserID != l.member {
			t.Fatalf("machine %v: bound runtime claims %+v", machine, got)
		}
		if _, err := l.Env.Owner.Exec(t.Context(), `UPDATE agent_run SET status = 'cancelled' WHERE id = $1`, run.ID); err != nil {
			t.Fatal(err)
		}
	}
}

func ptr(s string) *string { return &s }

func TestBoundLabRunOnColleagueMachineNeedsGuestIsolation(t *testing.T) {
	l := newLabFixture(t)
	mac := l.register(t, l.Owner, "owner-mac", "hermes", "darwin")
	l.bind(t, mac)
	l.run(t, l.leader.ID, "hermes")
	if got := l.claims(t, l.Owner, mac, guest); len(got) != 0 {
		t.Fatal("a colleague's Mac ran the study")
	}
	linux := l.register(t, l.Owner, "owner-linux", "hermes", "linux")
	l.bind(t, linux)
	if got := l.claims(t, l.Owner, linux); len(got) != 0 {
		t.Fatal("a colleague's machine without guest isolation ran the study")
	}
	if got := l.claims(t, l.Owner, linux, guest); len(got) != 1 {
		t.Fatalf("guest-isolated Linux runtime claims %d", len(got))
	}
}

// A bound machine that stops allowing the agent's owner takes nothing more.
func TestBoundLabRunNeedsTheMachinesConsent(t *testing.T) {
	l := newLabFixture(t)
	shared := l.register(t, l.member, "member-shared", "claude", "linux")
	if _, err := l.Env.Owner.Exec(t.Context(), `UPDATE runtime SET visibility = 'workspace' WHERE id = $1`, shared.RuntimeID); err != nil {
		t.Fatal(err)
	}
	l.bind(t, shared)
	l.run(t, l.leader.ID, "claude")
	if _, err := l.Env.Owner.Exec(t.Context(), `UPDATE runtime SET visibility = 'private' WHERE id = $1`, shared.RuntimeID); err != nil {
		t.Fatal(err)
	}
	if got := l.claims(t, l.member, shared, guest); len(got) != 0 {
		t.Fatal("a machine no longer shared with the agent's owner ran its study")
	}
	if _, err := l.Env.Owner.Exec(t.Context(), `UPDATE runtime SET visibility = 'workspace' WHERE id = $1`, shared.RuntimeID); err != nil {
		t.Fatal(err)
	}
	if got := l.claims(t, l.member, shared, guest); len(got) != 1 {
		t.Fatalf("shared again, claims %d", len(got))
	}
}

func TestUnboundLabRunWaits(t *testing.T) {
	l := newLabFixture(t)
	own := l.register(t, l.member, "member-own", "claude", "linux")
	shared := l.register(t, l.member, "member-shared", "hermes", "linux")
	if _, err := l.Env.Owner.Exec(t.Context(), `UPDATE runtime SET visibility = 'workspace' WHERE id = $1`, shared.RuntimeID); err != nil {
		t.Fatal(err)
	}
	l.run(t, l.leader.ID, "claude")
	l.run(t, l.leader.ID, "claude")
	for _, ref := range []RuntimeRef{own, shared} {
		if got := l.claims(t, l.member, ref, guest); len(got) != 0 {
			t.Fatal("an unbound laboratory run was claimed")
		}
	}
	var n int
	var text string
	if err := l.Env.Owner.QueryRow(t.Context(), `SELECT count(*), min(text) FROM inbox_item WHERE workspace_id = $1 AND user_id = $2
		AND kind = 'waiting_for_machine' AND resolved_at IS NULL`, l.WS, l.Owner).Scan(&n, &text); err != nil {
		t.Fatal(err)
	}
	if n != 1 || !strings.Contains(text, l.leader.Name) {
		t.Fatalf("owner's notices: %d %q", n, text)
	}
	var waiting *string
	if err := l.Env.Owner.QueryRow(t.Context(), `SELECT agent_run_waiting(workspace_id, id) FROM agent_run WHERE card_id = $1 LIMIT 1`, l.study).Scan(&waiting); err != nil {
		t.Fatal(err)
	}
	if waiting == nil || !strings.Contains(*waiting, l.leader.Name) {
		t.Fatalf("study's wait: %v", waiting)
	}
	// Binding the agent answers the notice.
	if _, err := l.Env.Owner.Exec(t.Context(), `UPDATE field_pack SET manifest = jsonb_set(manifest, '{leader,agent,models}', '{"hermes": "h"}') WHERE workspace_id = $1`, l.WS); err != nil {
		t.Fatal(err)
	}
	if err := l.T.Store.InWorkspace(t.Context(), l.WS, l.Owner, func(tx *store.Tx) error {
		rt, err := tx.Q.GetRuntime(t.Context(), db.GetRuntimeParams{WorkspaceID: l.WS, ID: shared.RuntimeID})
		if err != nil {
			return err
		}
		return BindLaboratoryRuntime(t.Context(), tx, l.leader, rt)
	}); err != nil {
		t.Fatal(err)
	}
	if err := l.Env.Owner.QueryRow(t.Context(), `SELECT count(*) FROM inbox_item WHERE workspace_id = $1 AND kind = 'waiting_for_machine' AND resolved_at IS NULL`, l.WS).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("open notices after binding: %d", n)
	}
}

func TestOwnAgentRunUnchanged(t *testing.T) {
	l := newLabFixture(t)
	var mine db.Agent
	if err := l.T.Store.InWorkspace(t.Context(), l.WS, l.member, func(tx *store.Tx) (err error) {
		mine, err = tx.Q.CreateAgent(t.Context(), db.CreateAgentParams{WorkspaceID: l.WS, Name: "mine", Harness: "hermes", Visibility: "private", OwnerID: l.member})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	ownerMachine := l.register(t, l.Owner, "owner-machine", "hermes", "linux")
	own := l.register(t, l.member, "member-own", "hermes", "linux")
	l.run(t, mine.ID, "hermes")
	if got := l.claims(t, l.Owner, ownerMachine, guest); len(got) != 0 {
		t.Fatal("someone else's machine took an unpinned study")
	}
	if got := l.claims(t, l.member, own, guest); len(got) != 1 {
		t.Fatalf("the owner's runtime claims %d", len(got))
	}
	if _, err := l.Env.Owner.Exec(t.Context(), `UPDATE card SET machine = 'owner-machine' WHERE id = $1`, l.study); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Env.Owner.Exec(t.Context(), `INSERT INTO runtime_share (workspace_id, runtime_id, user_id) VALUES ($1, $2, $3)`, l.WS, ownerMachine.RuntimeID, l.member); err != nil {
		t.Fatal(err)
	}
	l.run(t, mine.ID, "hermes")
	if got := l.claims(t, l.member, own, guest); len(got) != 0 {
		t.Fatal("a pinned study ran on its owner's other machine")
	}
	if got := l.claims(t, l.Owner, ownerMachine, guest); len(got) != 1 {
		t.Fatalf("the pinned shared machine claims %d", len(got))
	}
}

func TestOwnerMachineAutoBinds(t *testing.T) {
	l := newLabFixture(t)
	bound := func() map[string]int {
		out := map[string]int{}
		rows, err := l.Env.Owner.Query(t.Context(), `SELECT coalesce(r.daemon_id || '/' || r.harness, 'none') FROM agent a LEFT JOIN runtime r ON r.id = a.runtime_id
			WHERE a.workspace_id = $1 AND a.laboratory <> '' AND a.deleted_at IS NULL`, l.WS)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		for rows.Next() {
			var k string
			if err := rows.Scan(&k); err != nil {
				t.Fatal(err)
			}
			out[k]++
		}
		return out
	}
	if _, err := l.T.Register(t.Context(), l.member, l.WS, "member-first", "m", []string{"claude", "codex"}, nil, agent.Platform{OS: "linux"}); err != nil {
		t.Fatal(err)
	}
	if got := bound(); len(got) != 1 || got["none"] != 22 {
		t.Fatalf("a member's machine bound: %v", got)
	}
	if _, err := l.T.Register(t.Context(), l.Owner, l.WS, "owner", "o", []string{"codex", "claude"}, nil, agent.Platform{OS: "darwin"}); err != nil {
		t.Fatal(err)
	}
	if got := bound(); len(got) != 1 || got["owner/claude"] != 22 {
		t.Fatalf("after the owner's machine: %v", got)
	}
	if _, err := l.T.Register(t.Context(), l.member, l.WS, "member-later", "m", []string{"claude"}, nil, agent.Platform{OS: "linux"}); err != nil {
		t.Fatal(err)
	}
	if got := bound(); len(got) != 1 || got["owner/claude"] != 22 {
		t.Fatalf("after a member's later machine: %v", got)
	}
}

// A rerun in a round a laboratory agent leads goes to that agent's bound
// machine, on any of its runtimes.
func TestLabRerunGoesToTheLeadersMachine(t *testing.T) {
	l := newLabFixture(t)
	own := l.register(t, l.member, "member-own", "claude", "linux")
	rs, err := l.T.Register(t.Context(), l.Owner, l.WS, "owner-box", "box", []string{"claude", "codex"}, nil, agent.Platform{OS: "linux"})
	if err != nil || len(rs) != 2 {
		t.Fatalf("register: %v", err)
	}
	var codex RuntimeRef
	for _, r := range rs {
		if r.Harness == "codex" {
			codex = RuntimeRef{WorkspaceID: l.WS, RuntimeID: r.ID, Attempt: 1}
		} else {
			l.bind(t, RuntimeRef{WorkspaceID: l.WS, RuntimeID: r.ID})
		}
	}
	if _, err := l.Env.Owner.Exec(t.Context(), `UPDATE card SET board_column = 'validation' WHERE id = $1`, l.study); err != nil {
		t.Fatal(err)
	}
	var rerun db.AgentRun
	if err := l.T.Store.InWorkspace(t.Context(), l.WS, l.member, func(tx *store.Tx) error {
		a := l.leader.ID
		if _, err := l.T.Enqueue(t.Context(), tx, l.member, NewAgentRun{Card: l.study, Column: board.Validation, Round: 1, Role: "leader", Harness: "claude", Prompt: "p", Agent: &a}); err != nil {
			return err
		}
		var err error
		rerun, err = l.T.EnqueueRerun(t.Context(), tx, l.member, l.study, 1, false, false, false)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if got := l.claims(t, l.member, own, guest); len(got) != 0 {
		t.Fatalf("the study owner's machine took %d runs", len(got))
	}
	got := l.claims(t, l.Owner, codex, guest)
	if len(got) != 1 || got[0].AgentRun.ID != rerun.ID {
		t.Fatalf("the bound machine's other runtime claims %+v", got)
	}
}

// An offline bound runtime is the machine named in the offline notice, not
// the study owner's own machines.
func TestOfflineNoticeNamesTheBoundMachine(t *testing.T) {
	l := newLabFixture(t)
	own := l.register(t, l.member, "member-own", "hermes", "linux")
	bound := l.register(t, l.Owner, "owner-bound", "hermes", "linux")
	l.bind(t, bound)
	l.run(t, l.leader.ID, "hermes")
	staleRuntime(t, l.fixture, own.RuntimeID)
	staleRuntime(t, l.fixture, bound.RuntimeID)
	if err := l.T.Sweep(t.Context()); err != nil {
		t.Fatal(err)
	}
	rows, err := l.Env.Owner.Query(t.Context(), `SELECT user_id, runtime_id FROM inbox_item WHERE workspace_id = $1 AND kind = 'machine_offline' AND resolved_at IS NULL`, l.WS)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []uuid.UUID
	for rows.Next() {
		var user, rt uuid.UUID
		if err := rows.Scan(&user, &rt); err != nil {
			t.Fatal(err)
		}
		if user != l.Owner {
			t.Fatalf("notice went to %v, not the bound machine's owner", user)
		}
		got = append(got, rt)
	}
	if len(got) != 1 || got[0] != bound.RuntimeID {
		t.Fatalf("offline notices for %v, want only the bound runtime %v", got, bound.RuntimeID)
	}
}

// A machine runs a colleague's study only on an API key, never on its owner's
// sign-in. A laboratory agent bound to its owner's machine keeps their studies;
// a colleague's waits, and says why.
func TestBoundMachineKeepsItsSignInForItsOwner(t *testing.T) {
	for _, tc := range []struct{ harness, os, why string }{
		{"claude", "darwin", "owner-box runs Claude Code only on its owner's studies."},
		{"claude", "linux", "owner-box has no API key for Claude Code, so it runs it only on its owner's studies."},
		{"codex", "linux", "owner-box has no API key for Codex, so it runs it only on its owner's studies."},
		{"devin", "linux", "owner-box runs Devin only on its owner's studies."},
		{"hermes", "darwin", "owner-box runs Hermes Agent only on its owner's studies."},
	} {
		t.Run(tc.harness+"/"+tc.os, func(t *testing.T) {
			l := newLabFixture(t)
			box := l.register(t, l.Owner, "owner-box", tc.harness, tc.os)
			l.bind(t, box)
			run := l.run(t, l.leader.ID, tc.harness)
			if got := l.claims(t, l.Owner, box, guest); len(got) != 0 {
				t.Fatal("a colleague's study ran on the owner's sign-in")
			}
			want := "Waiting for a machine: " + tc.why + " " + l.leader.Name + " is bound to it; agents you create run on your own machine."
			if got := l.waits(t, run.ID); got != want {
				t.Fatalf("study's wait: %q, want %q", got, want)
			}
			l.exec(t, `UPDATE card SET owner_id = $2 WHERE id = $1`, l.study, l.Owner)
			l.exec(t, `UPDATE agent_run SET responsible_user_id = $2 WHERE id = $1`, run.ID, l.Owner)
			if got := l.claims(t, l.Owner, box, guest); len(got) != 1 {
				t.Fatalf("the owner's own study: claims %d", len(got))
			}
		})
	}
}

// A study that chose a colleague's shared machine waits too, and a rerun,
// which starts no CLI, still goes there.
func TestSharedMachineKeepsItsSignInForItsOwner(t *testing.T) {
	f, owner, _ := sharedClaimFixture(t, true)
	claude := f.runtime(t, owner, "shared", "claude")
	if _, err := f.Env.Owner.Exec(t.Context(), `UPDATE runtime SET visibility = 'workspace' WHERE id = $1`, claude.RuntimeID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Env.Owner.Exec(t.Context(), `UPDATE agent_run SET harness = 'claude' WHERE card_id = $1`, f.Card); err != nil {
		t.Fatal(err)
	}
	claims := func() []Claimed {
		got, err := f.T.Claim(t.Context(), owner, []RuntimeRef{claude}, 1, guest)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := claims(); len(got) != 0 {
		t.Fatal("a colleague's study ran on the owner's sign-in")
	}
	var waiting *string
	if err := f.Env.Owner.QueryRow(t.Context(), `SELECT agent_run_waiting(workspace_id, id) FROM agent_run WHERE card_id = $1`, f.Card).Scan(&waiting); err != nil {
		t.Fatal(err)
	}
	if want := "Waiting for a machine: laptop has no API key for Claude Code, so it runs it only on its owner's studies. Choose another machine."; waiting == nil || *waiting != want {
		t.Fatalf("study's wait: %v, want %q", waiting, want)
	}
	if _, err := f.Env.Owner.Exec(t.Context(), `UPDATE agent_run SET status = 'cancelled' WHERE card_id = $1`, f.Card); err != nil {
		t.Fatal(err)
	}
	if err := f.T.Store.InWorkspace(t.Context(), f.WS, f.Owner, func(tx *store.Tx) error {
		_, err := f.T.EnqueueRerun(t.Context(), tx, f.Owner, f.Card, 1, false, false, false)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if got := claims(); len(got) != 1 || got[0].AgentRun.Kind != "rerun" {
		t.Fatalf("rerun claims %+v", got)
	}
}

// The server and the database agree on which CLIs take a key, and on names.
func TestGuestRefusalMatchesRegistry(t *testing.T) {
	f := setup(t)
	for _, p := range agent.Providers {
		for _, os := range []string{"linux", "darwin"} {
			var got string
			if err := f.Env.Owner.QueryRow(t.Context(), `SELECT guest_refusal('Box', $1, $2)`, os, p.Key).Scan(&got); err != nil {
				t.Fatal(err)
			}
			want := "Box runs " + p.Name + " only on its owner's studies."
			if os == "linux" && agent.TakesAPIKey(p.Key) {
				want = "Box has no API key for " + p.Name + ", so it runs it only on its owner's studies."
			}
			if got != want {
				t.Errorf("%s on %s: %q", p.Key, os, got)
			}
		}
	}
}

// beat is a heartbeat from a daemon with keys for these CLIs.
func (f *fixture) beat(t *testing.T, owner uuid.UUID, ref RuntimeRef, clis ...string) {
	t.Helper()
	if n, err := f.T.Heartbeat(t.Context(), owner, []RuntimeRef{ref}, nil, RuntimeTelemetry{APIKeyCLIs: clis}); err != nil || n != 1 {
		t.Fatalf("heartbeat: %d, %v", n, err)
	}
}

// A shared machine takes colleagues' runs while it has a key for the CLI, and
// its owner's with or without one. The key's coming and going reaches open pages.
func TestColleagueRunNeedsAnAPIKey(t *testing.T) {
	f, owner, _ := sharedClaimFixture(t, true)
	claude := f.runtime(t, owner, "shared", "claude")
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := f.Env.Owner.Exec(t.Context(), sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`UPDATE runtime SET visibility = 'workspace' WHERE id = $1`, claude.RuntimeID)
	exec(`UPDATE agent_run SET harness = 'claude' WHERE card_id = $1`, f.Card)
	claims := func() int {
		t.Helper()
		got, err := f.T.Claim(t.Context(), owner, []RuntimeRef{claude}, 1, guest)
		if err != nil {
			t.Fatal(err)
		}
		exec(`UPDATE agent_run SET status = 'cancelled' WHERE card_id = $1 AND status = 'dispatched'`, f.Card)
		return len(got)
	}
	updates := func() (n int) {
		t.Helper()
		if err := f.Env.Owner.QueryRow(t.Context(), `SELECT count(*) FROM event WHERE type = 'runtime.updated' AND payload->>'action' = 'support'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if claims() != 0 {
		t.Fatal("a colleague's study ran without a key")
	}
	f.beat(t, owner, claude, "codex")
	if claims() != 0 {
		t.Fatal("a colleague's study ran on another CLI's key")
	}
	before := updates()
	f.beat(t, owner, claude, "claude")
	f.beat(t, owner, claude, "claude")
	if n := updates() - before; n != 1 {
		t.Fatalf("a new key told open pages %d times", n)
	}
	if claims() != 1 {
		t.Fatal("a colleague's study did not run on the key")
	}
	f.beat(t, owner, claude)
	f.enqueue(t, 1, "claude")
	if claims() != 0 {
		t.Fatal("a colleague's study ran after the key was removed")
	}
	var waiting string
	if err := f.Env.Owner.QueryRow(t.Context(), `SELECT agent_run_waiting(workspace_id, id) FROM agent_run WHERE card_id = $1 AND status = 'queued'`, f.Card).Scan(&waiting); err != nil {
		t.Fatal(err)
	}
	if want := "Waiting for a machine: laptop has no API key for Claude Code, so it runs it only on its owner's studies. Choose another machine."; waiting != want {
		t.Fatalf("wait %q", waiting)
	}
	exec(`UPDATE card SET owner_id = $2 WHERE id = $1`, f.Card, owner)
	exec(`UPDATE agent_run SET responsible_user_id = $2 WHERE card_id = $1`, f.Card, owner)
	if claims() != 1 {
		t.Fatal("the machine owner's own study needed a key")
	}
}

// Built-in agents bound to a machine run colleagues' studies on its keys; a CLI
// without one waits by name.
func TestBuiltInTeamsRunForColleagues(t *testing.T) {
	l := newLabFixture(t)
	rs, err := l.T.Register(t.Context(), l.Owner, l.WS, "owner-box", "owner-box", []string{"claude", "codex"}, nil, agent.Platform{OS: "linux", APIKeyCLIs: []string{"claude"}})
	if err != nil || len(rs) != 2 {
		t.Fatalf("register: %v", err)
	}
	refs := map[string]RuntimeRef{}
	for _, r := range rs {
		refs[r.Harness] = RuntimeRef{WorkspaceID: l.WS, RuntimeID: r.ID}
	}
	var codexAgent uuid.UUID
	var codexName string
	if err := l.Env.Owner.QueryRow(t.Context(), `SELECT id, name FROM agent WHERE workspace_id = $1 AND laboratory <> '' AND id <> $2 ORDER BY id LIMIT 1`, l.WS, l.leader.ID).Scan(&codexAgent, &codexName); err != nil {
		t.Fatal(err)
	}
	l.exec(t, `UPDATE agent SET runtime_id = $2 WHERE id = $1`, codexAgent, refs["codex"].RuntimeID)
	leader, codex := l.run(t, l.leader.ID, "claude"), l.run(t, codexAgent, "codex")
	if got := l.claims(t, l.Owner, refs["claude"], guest); len(got) != 1 || got[0].AgentRun.ID != leader.ID {
		t.Fatalf("leader's run: %d claims", len(got))
	}
	if got := l.claims(t, l.Owner, refs["codex"], guest); len(got) != 0 {
		t.Fatal("the Codex agent ran without a key")
	}
	if got, want := l.waits(t, codex.ID), "Waiting for a machine: owner-box has no API key for Codex, so it runs it only on its owner's studies. "+codexName+" is bound to it; agents you create run on your own machine."; got != want {
		t.Fatalf("wait %q, want %q", got, want)
	}
	l.beat(t, l.Owner, refs["codex"], "claude", "codex")
	if got := l.claims(t, l.Owner, refs["codex"], guest); len(got) != 1 || got[0].AgentRun.ID != codex.ID {
		t.Fatalf("the Codex agent's run with a key: %d claims", len(got))
	}
}

// Its owner's missing sign-in or spent limit stops the owner's studies there,
// not colleagues', which use the key. Hermes has one key for both, and any
// other trouble is the machine's.
func TestOwnersSignInDoesNotStopColleagues(t *testing.T) {
	f, owner, hermes := sharedClaimFixture(t, true)
	claude := f.runtime(t, owner, "shared", "claude")
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := f.Env.Owner.Exec(t.Context(), sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`UPDATE runtime SET visibility = 'workspace', has_api_key = true WHERE owner_id = $1`, owner)
	for _, tc := range []struct {
		harness, reason string
		ref             RuntimeRef
		mine, runs      bool
	}{
		{"claude", agent.ReasonSignIn, claude, false, true},
		{"claude", agent.ReasonProviderQuota, claude, false, true},
		{"claude", agent.ReasonSandbox, claude, false, false},
		{"claude", agent.ReasonSignIn, claude, true, false},
		{"hermes", agent.ReasonSignIn, hermes, false, false},
	} {
		t.Run(fmt.Sprintf("%s %s mine=%v", tc.harness, tc.reason, tc.mine), func(t *testing.T) {
			study := f.Owner
			if tc.mine {
				study = owner
			}
			exec(`UPDATE card SET owner_id = $2 WHERE id = $1`, f.Card, study)
			exec(`DELETE FROM inbox_item`)
			exec(`UPDATE runtime SET unhealthy_reason = NULL WHERE owner_id = $1`, owner)
			exec(`UPDATE agent_run SET status = 'cancelled' WHERE card_id = $1`, f.Card)
			exec(`UPDATE agent_run SET status = 'queued', harness = $2, responsible_user_id = $3 WHERE id = (SELECT id FROM agent_run WHERE card_id = $1 LIMIT 1)`, f.Card, tc.harness, study)
			exec(`UPDATE runtime SET unhealthy_reason = $2 WHERE id = $1`, tc.ref.RuntimeID, tc.reason)
			exec(`INSERT INTO inbox_item(workspace_id, user_id, kind, text, runtime_id, cause) VALUES ($1, $2, 'waiting_for_machine', 'the notice', $3, $4)`, f.WS, owner, tc.ref.RuntimeID, tc.reason)
			wait := func() (text string) {
				t.Helper()
				if err := f.Env.Owner.QueryRow(t.Context(), `SELECT COALESCE(agent_run_waiting(workspace_id, id), '') FROM agent_run WHERE card_id = $1 AND status = 'queued'`, f.Card).Scan(&text); err != nil {
					t.Fatal(err)
				}
				return text
			}
			if got := wait(); (got == "") != tc.runs {
				t.Errorf("wait %q", got)
			}
			if tc.runs {
				exec(`UPDATE runtime SET status = 'offline' WHERE id = $1`, tc.ref.RuntimeID)
				if got := wait(); got != "Waiting for laptop: it is offline." {
					t.Errorf("offline: %q", got)
				}
				exec(`UPDATE runtime SET status = 'online' WHERE id = $1`, tc.ref.RuntimeID)
			}
			var online bool
			if err := f.T.Store.InWorkspace(t.Context(), f.WS, study, func(tx *store.Tx) (err error) {
				online, err = tx.Q.CardHasOnlineRuntime(t.Context(), db.CardHasOnlineRuntimeParams{WorkspaceID: f.WS, CardID: f.Card, Harness: tc.harness})
				return err
			}); err != nil || online != tc.runs {
				t.Errorf("online %v, %v", online, err)
			}
			if got, err := f.T.Claim(t.Context(), owner, []RuntimeRef{tc.ref}, 1, guest); err != nil || (len(got) == 1) != tc.runs {
				t.Errorf("claims %d, %v", len(got), err)
			}
		})
	}
}

// A refused or spent key stops the colleague's study, not the machine: its
// owner's own runs use their sign-in. After five tries the study's owner reads why.
func TestColleaguesKeyFailureLeavesTheMachineOnline(t *testing.T) {
	for reason, words := range map[string]string{
		agent.ReasonSignIn:        "the machine's API key was missing or refused",
		agent.ReasonProviderQuota: "the machine's API key reached its usage limit",
	} {
		t.Run(reason, func(t *testing.T) {
			f, owner, ref := sharedClaimFixture(t, true)
			for n := 1; n <= ParkLimit; n++ {
				got, err := f.T.Claim(t.Context(), owner, []RuntimeRef{ref}, 1, guest)
				if err != nil || len(got) != 1 {
					t.Fatalf("claim %d: %d, %v", n, len(got), err)
				}
				at := ref
				at.Attempt = got[0].AgentRun.Attempt
				if err := f.T.Start(t.Context(), owner, at, got[0].AgentRun.ID); err != nil {
					t.Fatal(err)
				}
				if run, err := f.T.Fail(t.Context(), owner, at, got[0].AgentRun.ID, Report{FailureReason: reason, Error: "401"}); err != nil || run.Status != "queued" {
					t.Fatalf("park %d: %+v, %v", n, run, err)
				}
				if why := f.unhealthy(t, ref.RuntimeID); why != "" || len(f.openWaits(t, ref.RuntimeID)) != 0 {
					t.Fatalf("the machine was flagged: %q", why)
				}
				f.clearBackoff(t)
			}
			d := f.openDecisions(t)
			if len(d) != 1 || d[0].User != f.Owner || !strings.Contains(d[0].Text, "last because "+words+" (401)") {
				t.Fatalf("items %+v", d)
			}
		})
	}
}
