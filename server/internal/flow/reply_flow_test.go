package flow

import (
	"context"
	"slices"
	"testing"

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

// An owner's message whose wake was lost is answered by the board's tick,
// once.
func TestTickAnswersALostOwnerComment(t *testing.T) {
	ctx := context.Background()
	l := newLab(t)
	c, _ := l.ledStudy(t)
	if _, err := l.env.Owner.Exec(ctx, `UPDATE card SET state = 'done', board_column = 'done' WHERE id = $1`, c.ID); err != nil {
		t.Fatal(err)
	}
	lost := l.composer(t, c, "Did the effect replicate?", nil) // saved, its wake never ran
	// A message written while the leader was mid-turn was the leader's to take.
	taken := l.composer(t, c, "Prefer human cohorts.", nil)
	if _, err := l.env.Owner.Exec(ctx, `UPDATE comment SET created_at = now() - interval '2 minutes' WHERE id = $1`, lost.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := l.env.Owner.Exec(ctx, `UPDATE comment SET created_at = now() - interval '45 minutes' WHERE id = $1`, taken.ID); err != nil {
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
	if n := l.count(t, `SELECT count(*) FROM comment_reply WHERE comment_id = $1`, lost.ID); n != 1 {
		t.Fatal("the lost message is not the reply's")
	}
	if n := l.count(t, `SELECT count(*) FROM comment_reply WHERE comment_id = $1`, taken.ID); n != 0 {
		t.Fatal("a message taken mid-turn was answered")
	}
}
