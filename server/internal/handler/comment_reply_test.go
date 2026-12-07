package handler

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"lykeion/server/internal/service"
	"lykeion/server/internal/store"
	db "lykeion/server/pkg/db/generated"
)

type replyRun struct {
	id, status, prompt, skill string
	pinned, responsible       uuid.UUID
}

type cardFlow struct {
	state, column, blockKind string
	round                    int32
}

// replyLab is groundingLab with the engine run inline, so a comment's
// effects land before the request returns.
func replyLab(t *testing.T) (*teamLab, teamRun) {
	t.Helper()
	l, leader := groundingLab(t)
	l.s.H.Engine.Inline = true
	return l, leader
}

// settleAs ends the leader's run and puts the study in state, as its owner
// would find it after the leader's last run.
func (l *teamLab) settleAs(t *testing.T, leader teamRun, state, blockKind string) {
	t.Helper()
	l.s.mustUpdate(t, `UPDATE agent_run SET status = 'completed', completed_at = now() WHERE id = $1`, leader.id)
	column := "board_column"
	if state == "done" {
		column = "'done'"
	}
	l.s.mustUpdate(t, `UPDATE card SET state = $2, block_kind = $3, board_column = `+column+` WHERE id = $1`, l.card.ID, state, blockKind)
}

func (l *teamLab) flow(t *testing.T) cardFlow {
	t.Helper()
	var f cardFlow
	if err := l.s.Env.Owner.QueryRow(t.Context(), `SELECT state, board_column, block_kind, round FROM card WHERE id = $1`, l.card.ID).
		Scan(&f.state, &f.column, &f.blockKind, &f.round); err != nil {
		t.Fatal(err)
	}
	return f
}

func (l *teamLab) replyRuns(t *testing.T) []replyRun {
	t.Helper()
	rows, err := l.s.Env.Owner.Query(t.Context(), `SELECT id::text, status, prompt, skill, pinned_runtime_id, responsible_user_id
		FROM agent_run WHERE card_id = $1 AND kind = 'reply' ORDER BY created_at, id`, l.card.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []replyRun
	for rows.Next() {
		var r replyRun
		var pinned *uuid.UUID
		if err := rows.Scan(&r.id, &r.status, &r.prompt, &r.skill, &pinned, &r.responsible); err != nil {
			t.Fatal(err)
		}
		if pinned != nil {
			r.pinned = *pinned
		}
		out = append(out, r)
	}
	return out
}

// tryClaim makes one claim for runtime rt and reports what it got.
func (l *teamLab) tryClaim(t *testing.T, rt string) (string, bool) {
	t.Helper()
	var claims []struct {
		AgentRun struct{ ID string } `json:"agent_run"`
	}
	ref := map[string]any{"workspace_id": l.ws, "runtime_id": rt}
	if c := l.s.call(t, "POST", "/api/daemon/agent-runs/claim", l.personal, "", map[string]any{"runtimes": []any{ref}, "slots": 1}, &claims); c != 200 {
		t.Fatalf("claim %d", c)
	}
	if len(claims) == 0 {
		return "", false
	}
	return claims[0].AgentRun.ID, true
}

func (l *teamLab) ownerID(t *testing.T) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := l.s.Env.Owner.QueryRow(t.Context(), `SELECT owner_id FROM card WHERE id = $1`, l.card.ID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func (l *teamLab) colleague(t *testing.T, email string) string {
	t.Helper()
	tok := l.s.signIn(t, email)
	if _, err := l.s.Env.Owner.Exec(t.Context(), `INSERT INTO member(workspace_id,user_id,role) VALUES($1,$2,'member')`, l.ws, l.s.userID(t, tok)); err != nil {
		t.Fatal(err)
	}
	return tok
}

func TestOwnerCommentOnDoneStudyQueuesReply(t *testing.T) {
	l, leader := replyLab(t)
	l.settleAs(t, leader, "done", "")
	before := l.flow(t)
	l.comment(t, "Why did you leave out the mouse papers?")
	rs := l.replyRuns(t)
	if len(rs) != 1 || rs[0].status != "queued" || rs[0].pinned.String() != l.rts || rs[0].responsible != l.ownerID(t) {
		t.Fatalf("reply runs %+v", rs)
	}
	if !strings.Contains(rs[0].prompt, "Why did you leave out the mouse papers?") || rs[0].skill == "" {
		t.Fatalf("reply prompt %q skill %q", rs[0].prompt, rs[0].skill)
	}
	if got := l.flow(t); got != before {
		t.Fatalf("the comment changed the study: %+v → %+v", before, got)
	}
}

func TestNonOwnerCommentQueuesNothing(t *testing.T) {
	l, leader := replyLab(t)
	l.settleAs(t, leader, "done", "")
	other := l.colleague(t, "other@lab.org")
	if code := l.s.call(t, "POST", "/api/cards/"+l.card.ID+"/comments", other, l.ws, map[string]any{"body": "Nice work."}, nil); code != 201 {
		t.Fatalf("comment %d", code)
	}
	if rs := l.replyRuns(t); len(rs) != 0 {
		t.Fatalf("a member's comment queued %+v", rs)
	}
}

func TestOwnerCommentOnBlockedStudyRepliesNotRedo(t *testing.T) {
	for _, kind := range []string{"low_score", "parked"} {
		t.Run(kind, func(t *testing.T) {
			l, leader := replyLab(t)
			l.settleAs(t, leader, "blocked", kind)
			before := l.flow(t)
			l.comment(t, "Try the GTEx data.")
			if rs := l.replyRuns(t); len(rs) != 1 || rs[0].status != "queued" {
				t.Fatalf("reply runs %+v", rs)
			}
			if got := l.flow(t); got != before || got.state != "blocked" {
				t.Fatalf("the comment changed the study: %+v → %+v", before, got)
			}
			if n := l.s.count(t, `SELECT count(*) FROM agent_run WHERE card_id = $1 AND kind = 'role' AND status = 'queued'`, l.card.ID); n != 0 {
				t.Fatalf("the comment queued %d role runs", n)
			}
		})
	}
}

func TestRunningAgentTakesCommentNoReply(t *testing.T) {
	l, leader := replyLab(t)
	id := l.comment(t, "Prefer human cohorts.")
	if rs := l.replyRuns(t); len(rs) != 0 {
		t.Fatalf("a comment to a running agent queued %+v", rs)
	}
	if code, got := l.runComments(t, leader); code != 200 || len(got) != 1 || got[0].ID != id {
		t.Fatalf("running turn: %d %+v", code, got)
	}
	if d := l.listComments(t)[id].Delivery; d == nil || d.How != "running_turn" {
		t.Fatalf("delivery %+v", d)
	}
}

func TestIdleWorkingStudyRepliesAndStillDelivers(t *testing.T) {
	l, leader := replyLab(t)
	// A settled leader, the study still working: its next run is queued.
	l.s.mustUpdate(t, `UPDATE agent_run SET status = 'completed', completed_at = now() WHERE id = $1`, leader.id)
	id := l.comment(t, "Check the independent control cohort.")
	rs := l.replyRuns(t)
	if len(rs) != 1 || rs[0].status != "queued" {
		t.Fatalf("reply runs %+v", rs)
	}
	if n := l.s.count(t, `SELECT count(*) FROM agent_run WHERE card_id = $1 AND kind = 'role' AND status = 'queued'`, l.card.ID); n != 1 {
		t.Fatalf("%d queued role runs", n)
	}
	if reply := l.claim(t); reply.id != rs[0].id || reply.role != "replier" {
		t.Fatalf("first claim %+v", reply)
	}
	next := l.claim(t)
	if next.role != "leader" || !strings.Contains(next.prompt, "Check the independent control cohort.") {
		t.Fatalf("next run %+v", next)
	}
	var launch struct {
		CommentIDs []string `json:"comment_ids"`
	}
	if code := l.s.call(t, "POST", "/api/daemon/agent-runs/"+next.id+"/comments/launch", l.personal, "", next.ref, &launch); code != 200 {
		t.Fatalf("launch %d", code)
	}
	l.ackComments(t, next, launch.CommentIDs...)
	if d := l.listComments(t)[id].Delivery; d == nil || d.How != "next_run" {
		t.Fatalf("delivery %+v", d)
	}
}

func TestRapidCommentsShareOneReply(t *testing.T) {
	l, leader := replyLab(t)
	l.settleAs(t, leader, "done", "")
	for _, b := range []string{"First question.", "Second question.", "Third question."} {
		l.comment(t, b)
	}
	rs := l.replyRuns(t)
	if len(rs) != 1 {
		t.Fatalf("reply runs %+v", rs)
	}
	for _, b := range []string{"First question.", "Second question.", "Third question."} {
		if !strings.Contains(rs[0].prompt, b) {
			t.Fatalf("prompt lacks %q:\n%s", b, rs[0].prompt)
		}
	}
	first := l.claim(t)
	if first.id != rs[0].id {
		t.Fatalf("claimed %+v", first)
	}
	l.comment(t, "Fourth question.")
	rs = l.replyRuns(t)
	queued := slices.DeleteFunc(slices.Clone(rs), func(r replyRun) bool { return r.status != "queued" })
	if len(rs) != 2 || len(queued) != 1 || !strings.Contains(queued[0].prompt, "Fourth question.") || strings.Contains(queued[0].prompt, "First question.") {
		t.Fatalf("after the claim: %+v", rs)
	}
	if id, ok := l.tryClaim(t, l.rts); ok {
		t.Fatalf("a second reply ran beside the first: %s", id)
	}
	l.complete(t, first)
	if second := l.claim(t); second.id != queued[0].id {
		t.Fatalf("second claim %+v", second)
	}
}

func TestCancelCommentUpdatesReply(t *testing.T) {
	l, leader := replyLab(t)
	l.settleAs(t, leader, "done", "")
	a := l.comment(t, "Question A.")
	l.comment(t, "Question B.")
	cancel := func(id string) {
		if code := l.s.call(t, "DELETE", "/api/cards/"+l.card.ID+"/comments/"+id, l.jwt, l.ws, nil, nil); code != 204 {
			t.Fatalf("cancel %d", code)
		}
	}
	cancel(a)
	rs := l.replyRuns(t)
	if len(rs) != 1 || rs[0].status != "queued" || strings.Contains(rs[0].prompt, "Question A.") || !strings.Contains(rs[0].prompt, "Question B.") {
		t.Fatalf("after cancelling A: %+v", rs)
	}
	var b string
	if err := l.s.Env.Owner.QueryRow(t.Context(), `SELECT id::text FROM comment WHERE card_id = $1 AND body = 'Question B.'`, l.card.ID).Scan(&b); err != nil {
		t.Fatal(err)
	}
	cancel(b)
	if rs = l.replyRuns(t); len(rs) != 1 || rs[0].status != "cancelled" {
		t.Fatalf("after cancelling every message: %+v", rs)
	}
}

func TestReplyClaimOnlyOnPinnedRuntime(t *testing.T) {
	l, leader := replyLab(t)
	l.settleAs(t, leader, "done", "")
	var rts []struct{ ID string }
	if c := l.s.call(t, "POST", "/api/daemon/register", l.personal, "", map[string]any{"workspace_id": l.ws, "daemon_id": "d2", "harnesses": []string{"claude"}}, &rts); c != 200 || len(rts) != 1 {
		t.Fatalf("register %d %+v", c, rts)
	}
	l.comment(t, "What did the second cohort show?")
	if id, ok := l.tryClaim(t, rts[0].ID); ok {
		t.Fatalf("another of the owner's runtimes claimed %s", id)
	}
	// Without the owner's membership the pinned runtime can't take it either.
	l.s.mustUpdate(t, `DELETE FROM member WHERE workspace_id = $1 AND user_id = $2`, l.ws, l.ownerID(t))
	ws, rt := uuid.MustParse(l.ws), uuid.MustParse(l.rts)
	err := l.s.H.Store.InWorkspace(t.Context(), ws, uuid.Nil, func(tx *store.Tx) error {
		_, err := tx.Q.ClaimAgentRun(t.Context(), db.ClaimAgentRunParams{WorkspaceID: ws, RuntimeID: &rt})
		return err
	})
	if !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("claimed without the owner's membership: %v", err)
	}
	if rs := l.replyRuns(t); len(rs) != 1 || rs[0].status != "queued" {
		t.Fatalf("reply runs %+v", rs)
	}
}

func TestReplyTokenHasOnlyHandInScope(t *testing.T) {
	l, leader := replyLab(t)
	l.settleAs(t, leader, "done", "")
	l.comment(t, "Summarise the evidence.")
	r := l.claim(t)
	if r.role != "replier" || r.callToken != "" || r.outputSchema == "" {
		t.Fatalf("claim %+v", r)
	}
	var scopes []string
	if err := l.s.Env.Owner.QueryRow(t.Context(), `SELECT scopes FROM agent_run_token WHERE agent_run_id = $1`, r.id).Scan(&scopes); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(scopes, []string{service.ScopeHandIn}) {
		t.Fatalf("scopes %v", scopes)
	}
}

func TestReplyHandInRecordedOnce(t *testing.T) {
	l, leader := replyLab(t)
	l.settleAs(t, leader, "done", "")
	before := l.flow(t)
	l.comment(t, "Was the effect large?")
	r := l.claim(t)
	h := map[string]any{"status": "done", "reason": nil, "answer": "Moderate, per the hand-in.", "needs": "none", "cites": []string{"question"}}
	for i := range 2 {
		if out := l.handIn(t, r, h); !out.Accepted || len(out.Problems) > 0 {
			t.Fatalf("hand-in %d: %+v", i, out)
		}
	}
	if n := l.s.count(t, `SELECT count(*) FROM record WHERE agent_run_id = $1 AND kind = 'hand_in'`, r.id); n != 1 {
		t.Fatalf("%d hand-in records", n)
	}
	l.complete(t, r)
	if got := l.flow(t); got != before {
		t.Fatalf("the reply changed the study: %+v → %+v", before, got)
	}
}

func TestNoLeadNoReply(t *testing.T) {
	s := newServer(t)
	s.builtIns(t)
	s.H.Engine.Inline = true
	a := s.signIn(t, "a@lab.org")
	w := s.workspace(t, a, "lab-a")
	id := s.finishedStudy(t, a, w.ID)
	if code := s.call(t, "POST", "/api/cards/"+id+"/comments", a, w.ID, map[string]any{"body": "Any news?"}, nil); code != 201 {
		t.Fatalf("comment %d", code)
	}
	if n := s.count(t, `SELECT count(*) FROM agent_run WHERE card_id = $1 AND kind = 'reply'`, id); n != 0 {
		t.Fatalf("%d reply runs without a lead", n)
	}
}

// queuedWork counts the study's queued runs that work its stages.
func (l *teamLab) queuedWork(t *testing.T) int {
	return l.s.count(t, "SELECT count(*) FROM agent_run WHERE card_id = $1 AND status = 'queued' AND kind NOT IN ('report', 'reply')", l.card.ID)
}

// claimWork is claim, passing over the reply runs an owner's comments queue.
func (l *teamLab) claimWork(t *testing.T) teamRun {
	t.Helper()
	for {
		if r := l.claim(t); r.role != "replier" {
			return r
		}
	}
}

// A reply run sharing the leader's round is never a member's work to collect.
func TestReplyRunIsNotMemberWork(t *testing.T) {
	l, leader := groundingLab(t)
	var reply string
	if err := l.s.Env.Owner.QueryRow(t.Context(), `INSERT INTO agent_run (workspace_id, kind, card_id, responsible_user_id, board_column, round, role, harness, prompt, continuity_scope, status, completed_at)
		SELECT t.workspace_id, 'reply', t.card_id, t.responsible_user_id, t.board_column, t.round, 'replier', t.harness, 'p', 'reply:' || t.card_id::text, 'completed', now()
		FROM agent_run t WHERE t.id = $1 RETURNING id::text`, leader.id).Scan(&reply); err != nil {
		t.Fatal(err)
	}
	if code, out := l.result(t, leader.token, reply); code != 404 {
		t.Fatalf("the leader collected a reply run as member work: %d %+v", code, out)
	}
}

type listedReply struct {
	ID    string
	Reply *struct {
		AgentRunID string `json:"agent_run_id"`
		Status     string
		Answer     string
		Needs      string
		Waiting    string
	}
}

func (l *teamLab) listedReply(t *testing.T, id string) *listedReply {
	t.Helper()
	var out []listedReply
	if c := l.s.call(t, "GET", "/api/cards/"+l.card.ID+"/comments", l.jwt, l.ws, nil, &out); c != 200 {
		t.Fatalf("list %d", c)
	}
	for i := range out {
		if out[i].ID == id {
			return &out[i]
		}
	}
	t.Fatalf("comment %s not listed", id)
	return nil
}

func TestListCommentsShowsReply(t *testing.T) {
	l, leader := replyLab(t)
	l.settleAs(t, leader, "done", "")
	id := l.comment(t, "Was the effect large?")
	if got := l.listedReply(t, id); got.Reply == nil || got.Reply.Status != "queued" || got.Reply.Waiting != "" {
		t.Fatalf("queued online: %+v", got.Reply)
	}
	l.s.mustUpdate(t, `UPDATE runtime SET status = 'offline' WHERE id = $1`, l.rts)
	if got := l.listedReply(t, id); got.Reply.Status != "queued" || !strings.HasPrefix(got.Reply.Waiting, "Waiting for ") || !strings.Contains(got.Reply.Waiting, "offline") {
		t.Fatalf("queued offline: %+v", got.Reply)
	}
	l.s.mustUpdate(t, `UPDATE runtime SET status = 'online' WHERE id = $1`, l.rts)
	r := l.claim(t)
	if got := l.listedReply(t, id); got.Reply.Status != "running" && got.Reply.Status != "queued" {
		t.Fatalf("claimed: %+v", got.Reply)
	}
	h := map[string]any{"status": "done", "reason": nil, "answer": "Moderate.", "needs": "reopen", "cites": []string{}}
	if out := l.handIn(t, r, h); !out.Accepted {
		t.Fatalf("hand-in %+v", out)
	}
	l.complete(t, r)
	got := l.listedReply(t, id)
	if got.Reply.Status != "answered" || got.Reply.Answer != "Moderate." || got.Reply.Needs != "reopen" || got.Reply.AgentRunID != r.id {
		t.Fatalf("answered: %+v", got.Reply)
	}
}

func TestReplyNeedsNormalised(t *testing.T) {
	answer := func(t *testing.T, state, blockKind, ending, needs string) string {
		l, leader := replyLab(t)
		l.settleAs(t, leader, state, blockKind)
		if ending != "" {
			l.s.mustUpdate(t, `UPDATE card SET ending = $2 WHERE id = $1`, l.card.ID, ending)
		}
		id := l.comment(t, "Can you do more?")
		r := l.claim(t)
		h := map[string]any{"status": "done", "reason": nil, "answer": "Yes.", "needs": needs, "cites": []string{}}
		if out := l.handIn(t, r, h); !out.Accepted {
			t.Fatalf("hand-in %+v", out)
		}
		l.complete(t, r)
		return l.listedReply(t, id).Reply.Needs
	}
	for _, c := range []struct{ state, kind, ending, needs, want string }{
		{"done", "", "", "reopen", "reopen"},
		{"done", "", "stopped", "reopen", "new_study"},
		{"working", "", "", "redo", ""},
		{"blocked", "low_score", "", "redo", "redo"},
		{"blocked", "low_score", "stopped", "redo", "new_study"},
		{"done", "", "", "none", ""},
	} {
		if got := answer(t, c.state, c.kind, c.ending, c.needs); got != c.want {
			t.Errorf("%s/%s/%s says %s: got %q, want %q", c.state, c.kind, c.ending, c.needs, got, c.want)
		}
	}
}

func TestReplyViewRedoOnlyWhenRedoable(t *testing.T) {
	row := db.CommentRepliesRow{Status: "completed", HandIn: map[string]any{"status": "done", "reason": nil, "answer": "a", "needs": "redo", "cites": []string{}}}
	for kind, want := range map[string]string{"": "redo", "low_score": "redo", "parked": "redo", "other": ""} {
		if got := replyView(row, db.Card{State: "blocked", BlockKind: kind}).Needs; got != want {
			t.Errorf("block kind %q: got %q, want %q", kind, got, want)
		}
	}
}

func TestReplyListingIsWorkspaceScoped(t *testing.T) {
	l, leader := replyLab(t)
	l.settleAs(t, leader, "done", "")
	l.comment(t, "Was the effect large?")
	stranger := l.s.signIn(t, "stranger@elsewhere.org")
	if c := l.s.call(t, "GET", "/api/cards/"+l.card.ID+"/comments", stranger, l.ws, nil, nil); c != 404 && c != 403 {
		t.Fatalf("a stranger listed the comments: %d", c)
	}
}

// register adds another of the owner's machines, running Claude.
func (l *teamLab) register(t *testing.T, daemon string) string {
	t.Helper()
	var rts []struct{ ID string }
	if c := l.s.call(t, "POST", "/api/daemon/register", l.personal, "", map[string]any{"workspace_id": l.ws, "daemon_id": daemon, "harnesses": []string{"claude"}}, &rts); c != 200 || len(rts) != 1 {
		t.Fatalf("register %d %+v", c, rts)
	}
	return rts[0].ID
}

// The study's machine is offline: the reply waits for it, saying so, and no
// other machine of the owner's takes it.
func TestReplyWaitsForItsOfflineMachine(t *testing.T) {
	l, leader := replyLab(t)
	l.settleAs(t, leader, "done", "")
	other := l.register(t, "d2")
	// A machine that never said its name is still named.
	l.s.mustUpdate(t, `UPDATE runtime SET status = 'offline', device_name = '' WHERE id = $1`, l.rts)
	id := l.comment(t, "What did the second cohort show?")
	if got, ok := l.tryClaim(t, other); ok {
		t.Fatalf("another machine claimed %s", got)
	}
	if got := l.listedReply(t, id).Reply; got == nil || got.Status != "queued" || got.Waiting != "Waiting for the study's machine: it is offline." {
		t.Fatalf("listed %+v", got)
	}
}

// A queued reply whose machine was removed can never run: the owner's next
// message replaces it with one on a machine the study still has, answering
// both messages.
func TestReplyWhoseMachineWasRemovedIsReplaced(t *testing.T) {
	l, leader := replyLab(t)
	l.settleAs(t, leader, "done", "")
	gone := l.register(t, "d2")
	// The study's newest leading run was on the machine about to go.
	l.s.mustUpdate(t, `INSERT INTO agent_run (workspace_id, kind, card_id, responsible_user_id, agent_id, board_column, round, role, harness, prompt, continuity_scope, status, completed_at, runtime_id, created_at)
		SELECT workspace_id, 'role', card_id, responsible_user_id, agent_id, board_column, round, role, harness, 'p', continuity_scope, 'completed', now(), $2, now() + interval '1 second'
		FROM agent_run WHERE id = $1`, leader.id, gone)
	first := l.comment(t, "Question A.")
	rs := l.replyRuns(t)
	if len(rs) != 1 || rs[0].pinned.String() != gone {
		t.Fatalf("reply runs %+v", rs)
	}
	l.s.mustUpdate(t, `DELETE FROM runtime WHERE id = $1`, gone)
	if got := l.listedReply(t, first).Reply; got.Status != "queued" || !strings.Contains(got.Waiting, "removed") {
		t.Fatalf("listed %+v", got)
	}
	l.comment(t, "Question B.")
	rs = l.replyRuns(t)
	if len(rs) != 2 || rs[0].status != "cancelled" || rs[1].status != "queued" || rs[1].pinned.String() != l.rts ||
		!strings.Contains(rs[1].prompt, "Question A.") || !strings.Contains(rs[1].prompt, "Question B.") {
		t.Fatalf("reply runs %+v", rs)
	}
	if got, ok := l.tryClaim(t, l.rts); !ok || got != rs[1].id {
		t.Fatalf("claimed %q %v", got, ok)
	}
	if got := l.listedReply(t, first).Reply; got.AgentRunID != rs[1].id {
		t.Fatalf("the first message is answered by %s", got.AgentRunID)
	}
}

// A run that is dispatched but not yet running takes only comments posted
// after it starts, so the owner's message gets a reply.
func TestCommentWhileRunDispatchedGetsReply(t *testing.T) {
	l, leader := replyLab(t)
	l.s.mustUpdate(t, `UPDATE agent_run SET status = 'dispatched', started_at = NULL WHERE id = $1`, leader.id)
	l.comment(t, "Prefer human cohorts.")
	if rs := l.replyRuns(t); len(rs) != 1 || rs[0].status != "queued" {
		t.Fatalf("reply runs %+v", rs)
	}
}

// A running Codex turn takes the owner's message only on a daemon that
// steers Codex; otherwise the message gets a reply.
func TestCodexTurnTakesCommentsOnlyWhenItsDaemonSteers(t *testing.T) {
	l, leader := replyLab(t)
	l.s.mustUpdate(t, `UPDATE agent_run SET harness = 'codex' WHERE id = $1`, leader.id)
	first := l.comment(t, "Prefer human cohorts.")
	if got := l.listedReply(t, first).Reply; got == nil || got.Status != "queued" {
		t.Fatalf("without steering: %+v", got)
	}
	l.s.mustUpdate(t, `UPDATE runtime SET codex_steering = true WHERE id = $1`, l.rts)
	second := l.comment(t, "And the older ones.")
	if got := l.listedReply(t, second).Reply; got != nil {
		t.Fatalf("a steered Codex turn's message got a reply: %+v", got)
	}
}

// Only a Codex runtime of a daemon that says it steers Codex is marked so.
func TestRegisterMarksCodexSteering(t *testing.T) {
	l, _ := replyLab(t)
	register := func(platform map[string]any) map[string]bool {
		var rts []struct {
			Harness       string
			CodexSteering bool `json:"codex_steering"`
		}
		body := map[string]any{"workspace_id": l.ws, "daemon_id": "d3", "harnesses": []string{"claude", "codex"}, "platform": platform}
		if c := l.s.call(t, "POST", "/api/daemon/register", l.personal, "", body, &rts); c != 200 || len(rts) != 2 {
			t.Fatalf("register %d %+v", c, rts)
		}
		out := map[string]bool{}
		for _, r := range rts {
			out[r.Harness] = r.CodexSteering
		}
		return out
	}
	if got := register(map[string]any{"codex_steering": true}); got["claude"] || !got["codex"] {
		t.Fatalf("steering daemon: %v", got)
	}
	if got := register(map[string]any{}); got["claude"] || got["codex"] {
		t.Fatalf("daemon without steering: %v", got)
	}
}

// A running ACP turn takes the owner's message as its next prompt, so the
// message gets no reply run.
func TestACPTurnTakesCommentsNoReply(t *testing.T) {
	l, leader := replyLab(t)
	l.s.mustUpdate(t, `UPDATE agent_run SET harness = 'kimi' WHERE id = $1`, leader.id)
	id := l.comment(t, "Prefer human cohorts.")
	if got := l.listedReply(t, id).Reply; got != nil {
		t.Fatalf("a running ACP turn's message got a reply: %+v", got)
	}
}
