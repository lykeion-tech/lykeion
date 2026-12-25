package handler

import (
	"testing"

	"github.com/google/uuid"

	"lykeion/server/internal/pack"
	"lykeion/server/internal/proof"
	"lykeion/server/internal/records"
)

// waitForApproval has a proof wait for its statement's approval.
func (s *server) waitForApproval(t *testing.T, ws, card, owner string) string {
	t.Helper()
	s.mustUpdate(t, `UPDATE card SET board_column = 'hypotheses', state = 'blocked', block_kind = '', round = round + 1, ending = '' WHERE id = $1`, card)
	key := s.proofRecord(t, ws, card, "hypotheses", "proof_check", statementCheck())
	s.mustUpdate(t, `UPDATE record SET key = 'check:' || substr(key, 2), round = (SELECT round FROM card WHERE id = $1) WHERE card_id = $1 AND key = $2`, card, key)
	return s.holdProof(t, ws, card, owner, "statement_approval", "check:"+key[1:])
}

func (s *server) holdProof(t *testing.T, ws, card, owner, cause, check string) string {
	t.Helper()
	id := uuid.NewString()
	s.mustUpdate(t, `INSERT INTO inbox_item (id, workspace_id, card_id, user_id, kind, text, options, default_option, cause, statement_check, statement_sha256)
		VALUES ($1, $2, $3, $4, 'needs_decision', 't', '[{"id":"approve","label":"Approve statement"},{"id":"redo","label":"Ask for changes"},{"id":"park","label":"Park"}]', 'park', $5, NULLIF($6, ''), $7)`,
		id, ws, card, owner, cause, check, records.StatementSHA256(checkedStatement))
	return id
}

func TestOnlyTheOwnerApproves(t *testing.T) {
	s := newServer(t)
	s.H.Shipped = pack.Shipped()
	s.H.Engine.Inline = true
	owner := s.signIn(t, "a@lab.org")
	w := s.workspace(t, owner, "lab")
	admin, member := s.member(t, owner, w.ID, "b@lab.org", "admin"), s.member(t, owner, w.ID, "c@lab.org", "member")
	code, v, e := s.newProof(t, owner, w.ID, map[string]any{"asked": "x", "asked_in": "words"})
	if code != 201 {
		t.Fatalf("%d %s", code, e)
	}
	s.mustUpdate(t, `UPDATE agent_run SET status = 'cancelled'`)
	card, me := v.ID.String(), s.userID(t, owner)
	item := s.waitForApproval(t, w.ID, card, me)

	type seen struct {
		ID        string
		CanAnswer bool `json:"can_answer"`
	}
	sees := func(tok string, may bool) {
		t.Helper()
		var list []seen
		var n struct{ Open int }
		s.call(t, "GET", "/api/decisions", tok, w.ID, nil, &list)
		s.call(t, "GET", "/api/decisions/count", tok, w.ID, nil, &n)
		if len(list) != 1 || list[0].ID != item || list[0].CanAnswer != may || (n.Open == 1) != may {
			t.Fatalf("%+v, count %d; may answer %v", list, n.Open, may)
		}
		for _, p := range s.chart(t, tok, w.ID).People {
			if p.OpenDecisions != 0 { // it leaves proofs out, whoever may answer
				t.Fatalf("the Lab Chart counts %d of a proof's Decisions", p.OpenDecisions)
			}
		}
		if p := s.proofView(t, tok, w.ID, card); p.MayApprove != may {
			t.Fatalf("may_approve %v", p.MayApprove)
		}
	}
	sees(owner, true)
	sees(admin, false)
	sees(member, false)
	answers := func(tok string, want int, why string) {
		t.Helper()
		for path, in := range map[string]any{
			"/api/decisions/" + item + "/decide":          map[string]string{"option": "approve"},
			"/api/cards/" + card + "/redo":                map[string]string{"guidance": "g"},
			"/api/proofs/" + card + "/statement/change":   map[string]string{"guidance": "n"},
			"/api/decisions/" + item + "/decide?option=2": map[string]string{"option": "redo", "guidance": "g"},
			"/api/decisions/" + item + "/decide?option=3": map[string]string{"option": "park"},
		} {
			var out struct{ Error string }
			if code := s.call(t, "POST", path, tok, w.ID, in, &out); code != want {
				t.Errorf("%s %s: %d %s, want %d", why, path, code, out.Error, want)
			}
		}
	}
	answers(admin, 403, "an admin")
	answers(member, 403, "a member")
	if n := s.count(t, `SELECT count(*) FROM proof WHERE statement IS NOT NULL`) + s.count(t, `SELECT count(*) FROM inbox_item WHERE status <> 'open'`); n != 0 {
		t.Fatal("something was decided")
	}
	if code := s.call(t, "POST", "/api/proofs/"+card+"/statement/change", owner, w.ID, map[string]string{"guidance": " "}, nil); code != 400 {
		t.Fatalf("no note: %d", code)
	}

	// Any other proof Decision still takes an admin.
	other := s.seedProof(t, owner, w.ID, "Another")
	s.mustUpdate(t, `UPDATE card SET state = 'blocked' WHERE id = $1`, other.ID)
	stop := s.holdProof(t, w.ID, other.ID, me, "could_not_do", "")
	var out seen
	if code := s.call(t, "POST", "/api/decisions/"+stop+"/decide", admin, w.ID, map[string]string{"option": "approve"}, nil); code != 409 {
		t.Fatalf("approving what isn't a statement: %d", code)
	}
	if code := s.call(t, "POST", "/api/decisions/"+stop+"/decide", admin, w.ID, map[string]string{"option": "park"}, &out); code != 200 {
		t.Fatalf("an admin parks another stop: %d", code)
	}

	// Once the owner has left, an admin approves and owns the proof from then on.
	s.mustUpdate(t, `DELETE FROM member WHERE workspace_id = $1 AND user_id = $2`, w.ID, me)
	sees(admin, true)
	sees(member, false)
	answers(member, 403, "a member, once the owner left")
	if code := s.call(t, "POST", "/api/decisions/"+item+"/decide", admin, w.ID, map[string]string{"option": "approve"}, nil); code != 200 {
		t.Fatalf("the admin approves: %d", code)
	}
	them := s.userID(t, admin)
	p := s.proofView(t, admin, w.ID, card)
	if p.OwnerID.String() != them || p.Stage != "experimentation" || p.Approval == nil || p.Approval.ApprovedBy.String() != them || p.Approval.Statement != checkedStatement || p.Approval.LeanVersion != proof.Default.LeanVersion {
		t.Fatalf("%+v", p)
	}
	if n := s.count(t, `SELECT count(*) FROM agent_run WHERE card_id = $1 AND status = 'queued' AND board_column = 'experimentation' AND responsible_user_id = $2`, card, them); n != 1 {
		t.Fatalf("%d runs under the new owner", n)
	}
}

// The steps that follow a result: none of them reopens a proof.
func TestASettledProofStaysSettled(t *testing.T) {
	s := newServer(t)
	s.H.Shipped = pack.Shipped()
	owner := s.signIn(t, "a@lab.org")
	w := s.workspace(t, owner, "lab")
	card := s.seedProof(t, owner, w.ID, "Primes").ID
	s.mustUpdate(t, `UPDATE proof SET statement = 's', statement_sha256 = 'h', approved_at = now(), result = 'proved' WHERE card_id = $1`, card)
	for _, state := range []string{"done", "blocked"} {
		s.mustUpdate(t, `UPDATE card SET state = $2 WHERE id = $1`, card, state)
		for path, in := range map[string]any{
			"/api/cards/" + card + "/redo":              map[string]string{"guidance": "g"},
			"/api/cards/" + card + "/reopen":            map[string]string{"guidance": "g"},
			"/api/proofs/" + card + "/statement/change": map[string]string{"guidance": "n"},
		} {
			if code := s.call(t, "POST", path, owner, w.ID, in, nil); code != 409 {
				t.Errorf("%s when %s: %d", path, state, code)
			}
		}
	}
	study := s.idleCard(t, owner, w.ID, "A study")
	if code := s.call(t, "POST", "/api/proofs/"+study.ID+"/statement/change", owner, w.ID, map[string]string{"guidance": "n"}, nil); code != 404 {
		t.Errorf("a study: %d", code)
	}
}
