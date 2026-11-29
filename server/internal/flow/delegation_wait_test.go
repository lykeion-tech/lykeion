package flow

import (
	"strings"
	"testing"
	"time"

	"lykeion/server/internal/service"
	"lykeion/server/internal/store"
	db "lykeion/server/pkg/db/generated"
)

func TestDelegationWaitKeepsFitDecideAssignment(t *testing.T) {
	l := newLab(t)
	l.jev(t, 200, levels(nil))
	c := l.study(t, "hypotheses", true, nil)
	l.e.Kick(l.ws, c.ID)
	l.askBy(t, l.latestRun(t, c.ID, "leader"), "")
	leader := l.latestRun(t, c.ID, "leader")
	if !strings.Contains(leader.Assignment, "Decide this yourself: Which population?") {
		t.Fatalf("missing fitDecide assignment: %q", leader.Assignment)
	}
	ctx := t.Context()
	if _, err := l.env.Owner.Exec(ctx, "UPDATE agent_run SET status='running',attempt=1 WHERE id=$1", leader.ID); err != nil {
		t.Fatal(err)
	}
	leader.Status, leader.Attempt = "running", 1
	w := service.Writer{Card: c.ID, AgentRun: leader.ID, Column: c.BoardColumn, Role: leader.Role, Round: c.Round}
	var member db.AgentRun
	l.in(t, func(tx *store.Tx) error {
		if _, err := lockCard(ctx, tx, c.ID); err != nil {
			return err
		}
		_, id, err := l.e.Delegate(ctx, tx, w, l.man.Members[0].Name, "Compare the populations.")
		if err != nil {
			return err
		}
		member, err = tx.Q.GetAgentRun(ctx, db.GetAgentRunParams{WorkspaceID: l.ws, ID: id})
		return err
	})
	member.CreatedAt = member.CreatedAt.Add(-time.Minute)
	l.in(t, func(tx *store.Tx) error {
		if _, err := lockCard(ctx, tx, c.ID); err != nil {
			return err
		}
		yielded, err := l.e.YieldDelegatingLeader(ctx, tx, w, leader, member)
		if err == nil && !yielded {
			t.Error("leader did not yield")
		}
		return err
	})
	l.settle(t, member, "completed", "", "")
	next := l.latestRun(t, c.ID, "leader")
	if next.ID == leader.ID || !strings.Contains(next.Prompt, leader.Assignment) || !strings.Contains(next.Prompt, member.ID.String()) {
		t.Fatal("continued prompt lost the fitDecide assignment or member ticket")
	}
}
