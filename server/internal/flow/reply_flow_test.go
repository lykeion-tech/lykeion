package flow

import (
	"context"
	"slices"
	"testing"

	"github.com/google/uuid"

	"lykeion/server/internal/store"
	db "lykeion/server/pkg/db/generated"
)

// ledStudy is a working Team study whose leader ran its first round on a
// registered runtime and completed.
func (l *lab) ledStudy(t *testing.T) (db.Card, db.AgentRun) {
	t.Helper()
	c := l.study(t, "hypotheses", true, nil)
	l.e.Kick(l.ws, c.ID)
	lead := l.latestRun(t, c.ID, "leader")
	rt := l.register(t, "d1", lead.Harness)[lead.Harness]
	if _, err := l.env.Owner.Exec(context.Background(), `UPDATE agent_run SET status = 'completed', runtime_id = $2,
		dispatched_at = now() - interval '1 hour', completed_at = now() - interval '30 minutes' WHERE id = $1`, lead.ID, rt); err != nil {
		t.Fatal(err)
	}
	return l.card(t, c.ID), lead
}

// A reply queued into a round with no stage runs yet never keeps the round
// from starting, even once its message is cancelled.
func TestCancelledReplyLeavesAnEmptyRoundToStart(t *testing.T) {
	ctx := context.Background()
	l := newLab(t)
	c, _ := l.ledStudy(t)
	if _, err := l.env.Owner.Exec(ctx, `UPDATE card SET round = round + 1 WHERE id = $1`, c.ID); err != nil {
		t.Fatal(err)
	}
	var comment db.Comment
	l.in(t, func(tx *store.Tx) (err error) {
		if comment, err = tx.Q.CreateComment(ctx, db.CreateCommentParams{WorkspaceID: l.ws, CardID: c.ID, AuthorID: l.owner, Body: "Why?"}); err != nil {
			return err
		}
		locked, err := lockCard(ctx, tx, c.ID)
		if err != nil {
			return err
		}
		queued, err := l.e.queueReply(ctx, tx, locked, comment)
		if err == nil && !queued {
			t.Error("no reply was queued")
		}
		return err
	})
	cands, err := l.e.Store.Global().BoardCandidates(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(cands, func(r db.BoardCandidatesRow) bool { return r.CardID == c.ID }) {
		t.Fatal("a queued reply took the study off the board's candidates")
	}
	l.in(t, func(tx *store.Tx) error {
		if _, err := tx.CancelStudyComment(ctx, c.ID, comment.ID, l.owner); err != nil {
			return err
		}
		run, err := tx.Q.QueuedReplyRun(ctx, db.QueuedReplyRunParams{WorkspaceID: l.ws, CardID: c.ID})
		if err != nil {
			return err
		}
		return l.e.RefreshReply(ctx, tx, run)
	})
	if err := l.e.Advance(ctx, l.ws, c.ID); err != nil {
		t.Fatal(err)
	}
	if n := l.count(t, `SELECT count(*) FROM agent_run WHERE card_id = $1 AND kind = 'role' AND role = 'leader' AND round = $2 AND status = 'queued'`, c.ID, c.Round+1); n != 1 {
		t.Fatalf("the round started %d leader runs", n)
	}
	if n := l.count(t, `SELECT count(*) FROM agent_run WHERE card_id = $1 AND kind = 'reply' AND status = 'cancelled'`, c.ID); n != 1 {
		t.Fatalf("%d cancelled replies", n)
	}
}

// An owner's message whose wake was lost, or that a turn took and gave back,
// is answered by the board's tick, once. A message an agent took, or one
// written before replies began, is never answered.
func TestTickAnswersALostOwnerComment(t *testing.T) {
	ctx := context.Background()
	l := newLab(t)
	c, lead := l.ledStudy(t)
	if _, err := l.env.Owner.Exec(ctx, `UPDATE card SET state = 'done', board_column = 'done' WHERE id = $1`, c.ID); err != nil {
		t.Fatal(err)
	}
	// Replies began an hour ago.
	if _, err := l.env.Owner.Exec(ctx, `UPDATE comment_reply_epoch SET since = now() - interval '1 hour'`); err != nil {
		t.Fatal(err)
	}
	lost := l.composer(t, c, "Did the effect replicate?", nil) // saved, its wake never ran
	// The leader took this one mid-turn: its receipt says so.
	taken := l.composer(t, c, "Prefer human cohorts.", nil)
	// The leader's turn took this one and gave it back unread.
	released := l.composer(t, c, "Check the second cohort.", nil)
	before := l.composer(t, c, "Written before replies began.", nil)
	for id, age := range map[uuid.UUID]string{lost.ID: "2 minutes", taken.ID: "45 minutes", released.ID: "40 minutes", before.ID: "2 hours"} {
		if _, err := l.env.Owner.Exec(ctx, `UPDATE comment SET created_at = now() - $2::interval WHERE id = $1`, id, age); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := l.env.Owner.Exec(ctx, `INSERT INTO record (workspace_id, card_id, board_column, round, kind, role, body, agent_run_id)
		VALUES ($1, $2, $3, $4, 'comment_delivery', 'leader', jsonb_build_object('comment_id', $5::text, 'how', 'running_turn'), $6)`,
		l.ws, c.ID, lead.BoardColumn, lead.Round, taken.ID, lead.ID); err != nil {
		t.Fatal(err)
	}
	replies := func() int {
		return l.count(t, `SELECT count(*) FROM agent_run WHERE card_id = $1 AND kind = 'reply'`, c.ID)
	}
	for range 2 {
		if err := l.e.Tick(ctx); err != nil {
			t.Fatal(err)
		}
		if n := replies(); n != 1 {
			t.Fatalf("%d reply runs", n)
		}
	}
	for id, want := range map[uuid.UUID]int{lost.ID: 1, released.ID: 1, taken.ID: 0, before.ID: 0} {
		if n := l.count(t, `SELECT count(*) FROM comment_reply WHERE comment_id = $1`, id); n != want {
			t.Errorf("comment %s: %d replies, want %d", id, n, want)
		}
	}
}

// A reopened study that wrote a report finishes again with a fresh report:
// reopening cancels the old report run and clears the build and its graph.
func TestReopenedStudyFinishesWithAFreshReport(t *testing.T) {
	ctx := context.Background()
	l := newLab(t)
	c, _ := l.finishedStudy(t)
	old := l.latestRun(t, c.ID, "reporter")
	if _, err := l.env.Owner.Exec(ctx, `INSERT INTO report_concept (workspace_id, card_id, key, label, type) VALUES ($1, $2, 'k', 'K', 'method')`, l.ws, c.ID); err != nil {
		t.Fatal(err)
	}
	again := l.card(t, c.ID)
	l.in(t, func(tx *store.Tx) error {
		if err := l.e.ResetReport(ctx, tx, c.ID); err != nil {
			return err
		}
		// The reopened study works and finishes again.
		return l.e.finishStudy(ctx, tx, again)
	})
	if n := l.count(t, `SELECT count(*) FROM agent_run WHERE id = $1 AND status = 'cancelled'`, old.ID); n != 1 {
		t.Fatal("the old report run is still open")
	}
	fresh := l.latestRun(t, c.ID, "reporter")
	b, ok := l.reportBuild(t, c.ID)
	if fresh.ID == old.ID || fresh.Status != "queued" || !ok || b.AgentRunID == nil || *b.AgentRunID != fresh.ID || b.Status != "queued" {
		t.Fatalf("fresh report run %+v, build %+v (found %v)", fresh, b, ok)
	}
	if n := l.count(t, `SELECT count(*) FROM report_concept WHERE card_id = $1`, c.ID); n != 0 {
		t.Fatalf("%d concepts of the old report kept", n)
	}
}
