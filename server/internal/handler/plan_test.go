package handler

import (
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"

	"lykeion/server/internal/plan"
	"lykeion/server/internal/store"
)

const fullInvite = "This workspace has as many people as its plan allows."
const fullAccept = "This workspace is full. Ask its owner to make room."

type refusal struct{ Error, Code string }

// plans turns plans on and gives the workspace one; an empty name saves none.
func (s *server) plans(t *testing.T, ws, name string, seats int) {
	t.Helper()
	if s.H.Plan == nil {
		s.H.Plan = &plan.Service{Store: s.H.Store, Mail: s.Mail, On: true, PublicURL: "https://lab.test"}
		s.H.AgentRuns.Plan, s.H.Autoresearch.Plan, s.H.Slack.Plan = s.H.Plan, s.H.Plan, s.H.Plan
		if s.H.Engine != nil {
			s.H.Engine.Plan = s.H.Plan
		}
	}
	if name != "" {
		s.mustUpdate(t, `INSERT INTO workspace_plan (workspace_id, plan, seats) VALUES ($1, $2, $3)
			ON CONFLICT (workspace_id) DO UPDATE SET plan = excluded.plan, seats = excluded.seats`, ws, name, seats)
	}
}

// planLab signs an owner in and gives them a workspace.
func (s *server) planLab(t *testing.T) (tok, ws string) {
	t.Helper()
	tok = s.signIn(t, "owner@lab.test")
	return tok, s.workspace(t, tok, "plan-lab").ID
}

// people adds n members straight to the database and returns their ids.
func (s *server) people(t *testing.T, ws string, n int) (ids []uuid.UUID) {
	t.Helper()
	for i := range n {
		u, err := s.H.Store.Global().UpsertUserByEmail(t.Context(), fmt.Sprintf("extra%d-%s@lab.test", i, uuid.NewString()[:8]))
		if err != nil {
			t.Fatal(err)
		}
		s.mustUpdate(t, `INSERT INTO member (workspace_id, user_id, role) VALUES ($1, $2, 'member')`, ws, u.ID)
		ids = append(ids, u.ID)
	}
	return ids
}

func (s *server) planState(t *testing.T, ws string) (st plan.State) {
	t.Helper()
	err := s.H.Store.InWorkspace(t.Context(), uuid.MustParse(ws), uuid.Nil, func(tx *store.Tx) (err error) {
		st, err = s.H.Plan.State(t.Context(), tx)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func (s *server) tryInvite(t *testing.T, tok, ws, email string) (int, refusal) {
	t.Helper()
	var out refusal
	code := s.call(t, "POST", "/api/workspaces/"+ws+"/invitations", tok, "", map[string]string{"email": email, "role": "member"}, &out)
	return code, out
}

func (s *server) accept(t *testing.T, tok, inv string) (int, refusal) {
	t.Helper()
	var out refusal
	return s.call(t, "POST", "/api/invitations/"+inv+"/accept", tok, "", nil, &out), out
}

func TestInviteStopsAtTheLimit(t *testing.T) {
	s := newServer(t)
	tok, ws := s.planLab(t)
	s.plans(t, ws, plan.Group, 5)
	s.people(t, ws, 2)
	for i, want := range []int{201, 201, 402} {
		code, out := s.tryInvite(t, tok, ws, fmt.Sprintf("new%d@lab.test", i))
		if code != want || (want == 402 && out != (refusal{fullInvite, "plan_full"})) {
			t.Errorf("invitation %d: %d %+v, want %d", i, code, out, want)
		}
	}
}

func TestInviteAgainWhenFull(t *testing.T) {
	s := newServer(t)
	tok, ws := s.planLab(t)
	s.plans(t, ws, plan.Group, 3)
	for _, c := range []struct {
		email string
		want  int
	}{{"a@new.test", 201}, {"b@new.test", 201}, {"a@new.test", 201}, {"a@new.test", 201}, {"c@new.test", 402}} {
		if code, _ := s.tryInvite(t, tok, ws, c.email); code != c.want {
			t.Errorf("%s: %d, want %d", c.email, code, c.want)
		}
	}
}

func TestInvitedTwiceTakesOneSeat(t *testing.T) {
	s := newServer(t)
	tok, ws := s.planLab(t)
	s.plans(t, ws, plan.Group, 3)
	a := s.signIn(t, "a@new.test")
	inv := s.invite(t, tok, ws, "a@new.test", "member")
	s.invite(t, tok, ws, "a@new.test", "member")
	if code, _ := s.accept(t, a, inv); code != 200 {
		t.Fatalf("accept: %d", code)
	}
	if st := s.planState(t, ws); st.Members != 2 || st.Pending != 0 {
		t.Errorf("state %+v", st)
	}
	if code, out := s.tryInvite(t, tok, ws, "b@new.test"); code != 201 {
		t.Errorf("free seat: %d %+v", code, out)
	}
}

func TestAcceptChecksMembersOnly(t *testing.T) {
	s := newServer(t)
	tok, ws := s.planLab(t)
	a, b := s.signIn(t, "a@new.test"), s.signIn(t, "b@new.test")
	invA, invB := s.invite(t, tok, ws, "a@new.test", "member"), s.invite(t, tok, ws, "b@new.test", "member")
	s.people(t, ws, 3)
	s.plans(t, ws, plan.Group, 5)
	if code, _ := s.accept(t, a, invA); code != 200 {
		t.Fatalf("last seat: %d", code)
	}
	if code, out := s.accept(t, b, invB); code != 402 || out != (refusal{fullAccept, "plan_full"}) {
		t.Fatalf("no seat: %d %+v", code, out)
	}
	if st := s.planState(t, ws); st.Members != 5 || st.Pending != 1 {
		t.Fatalf("state %+v", st)
	}
}

func TestLastSeatRace(t *testing.T) {
	s := newServer(t)
	tok, ws := s.planLab(t)
	toks := []string{s.signIn(t, "a@new.test"), s.signIn(t, "b@new.test")}
	invs := []string{s.invite(t, tok, ws, "a@new.test", "member"), s.invite(t, tok, ws, "b@new.test", "member")}
	s.people(t, ws, 3)
	s.plans(t, ws, plan.Group, 5)
	codes := make(chan int, 2)
	for i := range toks {
		go func() {
			code, _ := s.accept(t, toks[i], invs[i])
			codes <- code
		}()
	}
	if a, b := <-codes, <-codes; a+b != 602 || a == b {
		t.Errorf("answers %d and %d", a, b)
	}
	if st := s.planState(t, ws); st.Members != 5 {
		t.Errorf("members %d", st.Members)
	}
}

func TestExistingMemberAcceptsWhenFull(t *testing.T) {
	s := newServer(t)
	tok, ws := s.planLab(t)
	a := s.member(t, tok, ws, "a@new.test", "member")
	again := s.legacyInvitation(t, tok, ws, "a@new.test", "member")
	s.plans(t, ws, plan.Group, 2)
	if code, _ := s.accept(t, a, again); code != 200 {
		t.Fatalf("existing member: %d", code)
	}
}

func TestRemovingPeopleReopens(t *testing.T) {
	for _, how := range []string{"remove", "leave"} {
		t.Run(how, func(t *testing.T) {
			s := newServer(t)
			tok, ws := s.planLab(t)
			a := s.member(t, tok, ws, "a@new.test", "member")
			s.plans(t, ws, "", 0)
			s.mustUpdate(t, `INSERT INTO workspace_plan (workspace_id, over_since) VALUES ($1, $2)`, ws, time.Now())
			if how == "remove" {
				if code := s.call(t, "DELETE", "/api/workspaces/"+ws+"/members/"+s.userID(t, a), tok, "", nil, nil); code != 204 {
					t.Fatal(code)
				}
			} else if code := s.call(t, "POST", "/api/workspaces/"+ws+"/leave", a, "", nil, nil); code != 204 {
				t.Fatal(code)
			}
			if st := s.planState(t, ws); st.OverSince != nil || st.Members != 1 {
				t.Errorf("state %+v", st)
			}
		})
	}
}

func TestNoLimitsWithoutStripe(t *testing.T) {
	s := newServer(t)
	tok, ws := s.planLab(t)
	for i := range 12 {
		s.member(t, tok, ws, fmt.Sprintf("p%d@new.test", i), "member")
	}
}
