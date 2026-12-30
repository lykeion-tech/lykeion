package handler

import (
	"strings"
	"testing"

	"lykeion/server/internal/plan"
)

func TestInvitationRefusesExistingWorkspaceMembers(t *testing.T) {
	s := newServer(t)
	owner, ws := s.planLab(t)
	member := s.member(t, owner, ws, "member@lab.test", "member")
	admin := s.member(t, owner, ws, "admin@lab.test", "admin")
	other := s.workspace(t, owner, "other-invite-lab")
	s.people(t, other.ID, 1)
	s.plans(t, ws, plan.Group, 5)
	s.invite(t, owner, ws, "pending@lab.test", "member")
	memberID := s.userID(t, member)

	assertRefused := func(t *testing.T, caller, email string) {
		t.Helper()
		invites := s.count(t, "SELECT count(*) FROM workspace_invitation WHERE workspace_id=$1", ws)
		pending := s.count(t, "SELECT count(*) FROM workspace_invitation WHERE workspace_id=$1 AND accepted_at IS NULL", ws)
		events := s.count(t, "SELECT count(*) FROM event WHERE workspace_id=$1 AND type='invitation.created'", ws)
		before := s.planState(t, ws)
		s.Mail.mu.Lock()
		s.Mail.last = map[string]string{}
		s.Mail.mu.Unlock()

		var out refusal
		code := s.call(t, "POST", "/api/workspaces/"+ws+"/invitations", caller, "", map[string]string{"email": email, "role": "member"}, &out)
		if code != 409 || out.Error != "This person is already a member of this workspace." {
			t.Errorf("invite %q: %d %+v, want 409 already a member", email, code, out)
		}
		if n := s.count(t, "SELECT count(*) FROM workspace_invitation WHERE workspace_id=$1", ws); n != invites {
			t.Errorf("invite %q: invitation rows %d, want %d", email, n, invites)
		}
		if n := s.count(t, "SELECT count(*) FROM workspace_invitation WHERE workspace_id=$1 AND accepted_at IS NULL", ws); n != pending {
			t.Errorf("invite %q: pending rows %d, want %d", email, n, pending)
		}
		if n := s.count(t, "SELECT count(*) FROM event WHERE workspace_id=$1 AND type='invitation.created'", ws); n != events {
			t.Errorf("invite %q: invitation events %d, want %d", email, n, events)
		}
		if after := s.planState(t, ws); after.Members != before.Members || after.Pending != before.Pending || after.Seats != before.Seats {
			t.Errorf("invite %q: seats changed from %+v to %+v", email, before, after)
		}
		s.Mail.mu.Lock()
		sent := len(s.Mail.last)
		s.Mail.mu.Unlock()
		if sent != 0 {
			t.Errorf("invite %q sent %d emails", email, sent)
		}
	}

	cases := []struct {
		name, caller, email string
	}{
		{"member", owner, "member@lab.test"},
		{"different case", owner, "MEMBER@LAB.TEST"},
		{"whitespace", owner, "  Member@Lab.Test \t\n"},
		{"owner", owner, "OWNER@lab.test"},
		{"admin inviting member", admin, "member@lab.test"},
		{"admin self", admin, "admin@lab.test"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { assertRefused(t, c.caller, c.email) })
	}

	s.mustUpdate(t, "UPDATE \"user\" SET email=$2 WHERE id=$1", memberID, " Member@Lab.Test ")
	t.Run("stored email not normalized", func(t *testing.T) { assertRefused(t, owner, "member@lab.test") })
	s.mustUpdate(t, "UPDATE \"user\" SET email=$2 WHERE id=$1", memberID, "member@lab.test")

	s.plans(t, other.ID, plan.Group, 10)
	// Membership in another workspace doesn't prevent an invitation.
	if code, out := s.tryInvite(t, owner, other.ID, "member@lab.test"); code != 201 {
		t.Fatalf("invite member of another workspace: %d %+v", code, out)
	}
	var extra string
	if err := s.Env.Owner.QueryRow(t.Context(), "SELECT u.email FROM member m JOIN \"user\" u ON u.id=m.user_id WHERE m.workspace_id=$1 AND u.id<>$2", other.ID, s.userID(t, owner)).Scan(&extra); err != nil {
		t.Fatal(err)
	}
	if code, out := s.tryInvite(t, owner, ws, extra); code != 201 {
		t.Fatalf("invite outsider from another workspace: %d %+v", code, out)
	}

	t.Run("full workspace", func(t *testing.T) {
		st := s.planState(t, ws)
		s.plans(t, ws, plan.Group, st.Members+st.Pending)
		assertRefused(t, owner, strings.ToUpper("member@lab.test"))
	})

	// A former member can be invited again.
	s.plans(t, ws, plan.Group, 10)
	if code := s.call(t, "DELETE", "/api/workspaces/"+ws+"/members/"+memberID, owner, "", nil, nil); code != 204 {
		t.Fatalf("remove member: %d", code)
	}
	if code, out := s.tryInvite(t, owner, ws, " Member@Lab.Test "); code != 201 {
		t.Fatalf("invite former member: %d %+v", code, out)
	}
	s.Mail.mu.Lock()
	body := s.Mail.last["member@lab.test"]
	s.Mail.mu.Unlock()
	if !strings.Contains(body, "You have been invited") {
		t.Fatalf("former member did not receive an invitation: %q", body)
	}
}
