package service

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"lykeion/server/internal/plan"
	"lykeion/server/internal/store"
	"lykeion/server/internal/testutil"
	db "lykeion/server/pkg/db/generated"
)

func TestClaimSkipsReadOnly(t *testing.T) {
	f := setup(t)
	f.T.Plan = &plan.Service{Store: f.T.Store, On: true}
	f.enqueue(t, 1, "claude")
	full := f.runtime(t, f.Owner, "d1", "claude")
	open := &fixture{T: f.T, Env: f.Env, WS: uuid.New(), Owner: f.Owner}
	if err := f.T.Store.InWorkspace(t.Context(), open.WS, f.Owner, func(tx *store.Tx) error {
		if _, err := tx.Q.CreateWorkspace(t.Context(), db.CreateWorkspaceParams{ID: open.WS, Slug: "open", Name: "open"}); err != nil {
			return err
		}
		if err := tx.Q.AddMember(t.Context(), db.AddMemberParams{WorkspaceID: open.WS, UserID: f.Owner, Role: "owner"}); err != nil {
			return err
		}
		c, err := tx.Q.CreateCard(t.Context(), db.CreateCardParams{BoardColumn: "grounding", WorkspaceID: open.WS, Number: 1, Title: "t", Question: "q", OwnerID: f.Owner})
		open.Card = c.ID
		return err
	}); err != nil {
		t.Fatal(err)
	}
	open.enqueue(t, 1, "claude")
	refs := []RuntimeRef{full, open.runtime(t, f.Owner, "d1", "claude")}
	testutil.Overfull(t, f.Env, f.WS, time.Now().Add(-plan.Grace))

	got, err := f.T.Claim(t.Context(), f.Owner, refs, 5)
	if err != nil || len(got) != 1 || got[0].AgentRun.WorkspaceID != open.WS {
		t.Fatalf("while read-only: %d runs, %v", len(got), err)
	}
	testutil.Fit(t, f.Env, f.WS)
	got, err = f.T.Claim(t.Context(), f.Owner, refs, 5)
	if err != nil || len(got) != 1 || got[0].AgentRun.WorkspaceID != f.WS {
		t.Fatalf("once it fits: %d runs, %v", len(got), err)
	}
}
