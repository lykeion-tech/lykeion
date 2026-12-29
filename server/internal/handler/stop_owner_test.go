package handler

import (
	"testing"

	"lykeion/server/internal/pack"
)

type stopState struct {
	Ending, State, Column string
}

func (s *server) stopState(t *testing.T, id string) stopState {
	t.Helper()
	var st stopState
	if err := s.Env.Owner.QueryRow(t.Context(), `SELECT ending, state, board_column FROM card WHERE id = $1`, id).Scan(&st.Ending, &st.State, &st.Column); err != nil {
		t.Fatal(err)
	}
	return st
}

// BUG-011: a workspace member could stop, and so permanently end, a study
// they don't own. Its owner stops it; a workspace owner or admin may only once
// the owner is no longer a member, as for approving a proof (proof.MayApprove).
func TestOnlyTheOwnerOrAnAdminStopsAStudy(t *testing.T) {
	s := newServer(t)
	owner := s.signIn(t, "stop-owner@lab.org")
	w := s.workspace(t, owner, "lab")
	admin := s.member(t, owner, w.ID, "stop-admin@lab.org", "admin")
	member := s.member(t, owner, w.ID, "stop-member@lab.org", "member")
	c := s.idleCard(t, owner, w.ID, "q")
	before := s.stopState(t, c.ID)
	path := "/api/cards/" + c.ID + "/stop"

	for _, body := range []any{
		map[string]any{"reason": "mine now"},
		map[string]any{"duplicate_of": 1}, // the live probe: validation inside the action
		map[string]any{"duplicate_of": c.Number},
		map[string]any{}, // body validation
		"not json",
	} {
		var out struct{ Error string }
		if code := s.call(t, "POST", path, member, w.ID, body, &out); code != 403 || out.Error != "only the study's owner stops it" {
			t.Errorf("member stop with %v: %d %q, want 403", body, code, out.Error)
		}
		if got := s.stopState(t, c.ID); got != before {
			t.Fatalf("member stop with %v changed the study: %+v from %+v", body, got, before)
		}
	}
	// An ended study answers the same to a non-owner.
	s.mustUpdate(t, `UPDATE card SET ending = 'stopped', state = 'stopped' WHERE id = $1`, c.ID)
	ended := s.stopState(t, c.ID)
	if code := s.call(t, "POST", path, member, w.ID, map[string]string{"reason": "again"}, nil); code != 403 {
		t.Errorf("member stop on an ended study: %d, want 403", code)
	}
	if got := s.stopState(t, c.ID); got != ended {
		t.Fatalf("ended study changed: %+v", got)
	}
	s.mustUpdate(t, `UPDATE card SET ending = $2, state = $3 WHERE id = $1`, c.ID, before.Ending, before.State)

	// The owner still gets the body's validation errors, then stops it.
	if code := s.call(t, "POST", path, owner, w.ID, map[string]any{}, nil); code != 400 {
		t.Errorf("owner stop without a reason: %d, want 400", code)
	}
	if code := s.call(t, "POST", path, owner, w.ID, map[string]any{"duplicate_of": 9999}, nil); code != 400 {
		t.Errorf("owner stop as a duplicate of no card: %d, want 400", code)
	}
	var out struct {
		Ending string `json:"ending"`
	}
	if code := s.call(t, "POST", path, owner, w.ID, map[string]string{"reason": "done with it"}, &out); code != 200 || out.Ending != "stopped" {
		t.Fatalf("owner stop: %d %+v", code, out)
	}

	// While the owner is still a member, an admin may not stop their study.
	other := s.idleCard(t, owner, w.ID, "q2")
	otherBefore := s.stopState(t, other.ID)
	var refused struct{ Error string }
	if code := s.call(t, "POST", "/api/cards/"+other.ID+"/stop", admin, w.ID, map[string]string{"reason": "admin"}, &refused); code != 403 || refused.Error != "only the study's owner stops it" {
		t.Errorf("admin stop while the owner is a member: %d %q, want 403", code, refused.Error)
	}
	if got := s.stopState(t, other.ID); got != otherBefore {
		t.Fatalf("admin stop changed the study: %+v from %+v", got, otherBefore)
	}

	// Once the owner has left, an admin stops it; a member still cannot.
	s.mustUpdate(t, `DELETE FROM member WHERE workspace_id = $1 AND user_id = $2`, w.ID, s.userID(t, owner))
	if code := s.call(t, "POST", "/api/cards/"+other.ID+"/stop", member, w.ID, map[string]string{"reason": "x"}, nil); code != 403 {
		t.Errorf("member stop once the owner left: %d, want 403", code)
	}
	if got := s.stopState(t, other.ID); got != otherBefore {
		t.Fatalf("member stop changed the study: %+v", got)
	}
	if code := s.call(t, "POST", "/api/cards/"+other.ID+"/stop", admin, w.ID, map[string]string{"reason": "owner left"}, &out); code != 200 || out.Ending != "stopped" {
		t.Fatalf("admin stop once the owner left: %d %+v", code, out)
	}
}

// BUG-011 on proofs: its owner stops a proof; a workspace owner or admin may
// only once the owner is no longer a member.
func TestOnlyTheOwnerOrAnAdminStopsAProof(t *testing.T) {
	s := newServer(t)
	s.H.Shipped = pack.Shipped()
	owner := s.signIn(t, "proof-stop-owner@lab.org")
	w := s.workspace(t, owner, "lab")
	admin := s.member(t, owner, w.ID, "proof-stop-admin@lab.org", "admin")
	member := s.member(t, owner, w.ID, "proof-stop-member@lab.org", "member")
	card := s.seedProof(t, owner, w.ID, "Primes").ID
	path := "/api/cards/" + card + "/stop"
	before := s.stopState(t, card)

	for _, body := range []any{
		map[string]any{"reason": "mine now"},
		map[string]any{"duplicate_of": 1}, // the live probe answered 409 before
		map[string]any{},
	} {
		var out struct{ Error string }
		if code := s.call(t, "POST", path, member, w.ID, body, &out); code != 403 || out.Error != "only the proof's owner stops it" {
			t.Errorf("member stop with %v: %d %q, want 403", body, code, out.Error)
		}
		if got := s.stopState(t, card); got != before {
			t.Fatalf("member stop with %v changed the proof: %+v from %+v", body, got, before)
		}
	}
	if code := s.call(t, "POST", path, owner, w.ID, map[string]any{}, nil); code != 400 {
		t.Errorf("owner stop without a reason: %d, want 400", code)
	}
	// While the owner is still a member, an admin may not stop their proof.
	var refused struct{ Error string }
	if code := s.call(t, "POST", path, admin, w.ID, map[string]string{"reason": "admin"}, &refused); code != 403 || refused.Error != "only the proof's owner stops it" {
		t.Errorf("admin stop while the owner is a member: %d %q, want 403", code, refused.Error)
	}
	if got := s.stopState(t, card); got != before {
		t.Fatalf("admin stop changed the proof: %+v from %+v", got, before)
	}

	byOwner := s.seedProof(t, owner, w.ID, "Second").ID
	if code := s.call(t, "POST", "/api/cards/"+byOwner+"/stop", owner, w.ID, map[string]string{"reason": "enough"}, nil); code != 200 {
		t.Fatalf("owner stop: %d", code)
	}
	if got := s.stopState(t, byOwner); got.Ending != "stopped" {
		t.Fatalf("owner stop did not end the proof: %+v", got)
	}

	// Once the owner has left, an admin can still stop it; a member cannot.
	left := s.seedProof(t, owner, w.ID, "Left").ID
	s.mustUpdate(t, `DELETE FROM member WHERE workspace_id = $1 AND user_id = $2`, w.ID, s.userID(t, owner))
	leftBefore := s.stopState(t, left)
	if code := s.call(t, "POST", "/api/cards/"+left+"/stop", member, w.ID, map[string]string{"reason": "x"}, nil); code != 403 {
		t.Errorf("member stop once the owner left: %d, want 403", code)
	}
	if got := s.stopState(t, left); got != leftBefore {
		t.Fatalf("proof changed by a member: %+v", got)
	}
	if code := s.call(t, "POST", "/api/cards/"+left+"/stop", admin, w.ID, map[string]string{"reason": "owner left"}, nil); code != 200 {
		t.Fatalf("admin stop once the owner left: %d", code)
	}
	if got := s.stopState(t, left); got.Ending != "stopped" {
		t.Fatalf("admin stop did not end the proof: %+v", got)
	}
}

// queueRun adds a queued role run on the card, responsible to its owner.
func (s *server) queueRun(t *testing.T, card string) string {
	t.Helper()
	var id string
	if err := s.Env.Owner.QueryRow(t.Context(), `INSERT INTO agent_run (workspace_id, kind, card_id, responsible_user_id, board_column, round, role, harness, prompt, continuity_scope)
		SELECT workspace_id, 'role', id, owner_id, board_column, round, 'leader', 'claude', 'p', 'card:' || id::text FROM card WHERE id = $1 RETURNING id::text`, card).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func (s *server) runStatus(t *testing.T, run string) string {
	t.Helper()
	var st string
	if err := s.Env.Owner.QueryRow(t.Context(), `SELECT status FROM agent_run WHERE id = $1`, run).Scan(&st); err != nil {
		t.Fatal(err)
	}
	return st
}

// BUG-011 on runs: any member could cancel a run on someone else's study or proof.
func TestOnlyTheOwnerOrAnAdminCancelsARun(t *testing.T) {
	s := newServer(t)
	s.H.Shipped = pack.Shipped()
	owner := s.signIn(t, "cancel-owner@lab.org")
	w := s.workspace(t, owner, "lab")
	admin := s.member(t, owner, w.ID, "cancel-admin@lab.org", "admin")
	member := s.member(t, owner, w.ID, "cancel-member@lab.org", "member")

	for _, card := range []string{s.idleCard(t, owner, w.ID, "q").ID, s.seedProof(t, owner, w.ID, "Primes").ID} {
		run := s.queueRun(t, card)
		before := s.runStatus(t, run)
		if code := s.call(t, "POST", "/api/agent-runs/"+run+"/cancel", member, w.ID, nil, nil); code != 403 {
			t.Errorf("member cancel on %s: %d, want 403", card, code)
		}
		if got := s.runStatus(t, run); got != before || got == "cancelled" {
			t.Fatalf("member cancel changed run on %s: %s from %s", card, got, before)
		}
		// While the owner is still a member, an admin may not cancel it.
		if code := s.call(t, "POST", "/api/agent-runs/"+run+"/cancel", admin, w.ID, nil, nil); code != 403 {
			t.Errorf("admin cancel on %s while the owner is a member: %d, want 403", card, code)
		}
		if got := s.runStatus(t, run); got != before || got == "cancelled" {
			t.Fatalf("admin cancel changed run on %s: %s from %s", card, got, before)
		}

		own := s.queueRun(t, card)
		if code := s.call(t, "POST", "/api/agent-runs/"+own+"/cancel", owner, w.ID, nil, nil); code != 204 {
			t.Errorf("owner cancel on %s: %d, want 204", card, code)
		}
		if got := s.runStatus(t, own); got != "cancelled" {
			t.Fatalf("owner cancel on %s: run %s", card, got)
		}
	}

	// A card-less autoresearch run belongs to its requester. The runs left
	// queued above are cancelled first, so the daemon claims this one.
	s.mustUpdate(t, `UPDATE agent_run SET status = 'cancelled' WHERE workspace_id = $1 AND status = 'queued'`, w.ID)
	_, ar, _, _ := s.runOnly(t, owner, w.ID)
	before := s.runStatus(t, *ar.AgentRunID)
	if code := s.call(t, "POST", "/api/agent-runs/"+*ar.AgentRunID+"/cancel", member, w.ID, nil, nil); code != 403 {
		t.Errorf("member cancel of an autoresearch run: %d, want 403", code)
	}
	if got := s.runStatus(t, *ar.AgentRunID); got != before {
		t.Fatalf("member cancel changed the autoresearch run: %s from %s", got, before)
	}
	if code := s.call(t, "POST", "/api/agent-runs/"+*ar.AgentRunID+"/cancel", owner, w.ID, nil, nil); code != 204 {
		t.Errorf("requester cancel of an autoresearch run: %d, want 204", code)
	}

	// Once the owner has left, an admin cancels runs on their cards; a member still cannot.
	study, prf := s.idleCard(t, owner, w.ID, "left").ID, s.seedProof(t, owner, w.ID, "Left").ID
	runs := []string{s.queueRun(t, study), s.queueRun(t, prf)}
	s.mustUpdate(t, `DELETE FROM member WHERE workspace_id = $1 AND user_id = $2`, w.ID, s.userID(t, owner))
	for _, run := range runs {
		before := s.runStatus(t, run)
		if code := s.call(t, "POST", "/api/agent-runs/"+run+"/cancel", member, w.ID, nil, nil); code != 403 {
			t.Errorf("member cancel of %s once the owner left: %d, want 403", run, code)
		}
		if got := s.runStatus(t, run); got != before {
			t.Fatalf("member cancel changed run %s: %s from %s", run, got, before)
		}
		if code := s.call(t, "POST", "/api/agent-runs/"+run+"/cancel", admin, w.ID, nil, nil); code != 204 {
			t.Errorf("admin cancel of %s once the owner left: %d, want 204", run, code)
		}
		if got := s.runStatus(t, run); got != "cancelled" {
			t.Fatalf("admin cancel of %s: run %s", run, got)
		}
	}
}
