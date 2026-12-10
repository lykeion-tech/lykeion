package handler

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/google/uuid"

	"lykeion/server/internal/plan"
	"lykeion/server/internal/push"
	db "lykeion/server/pkg/db/generated"
)

func TestRunningRunFinishes(t *testing.T) {
	s := newServer(t)
	_, ws, _, run := s.roleFixture(t)
	s.people(t, ws, 1)
	s.plans(t, ws, "", 0)
	s.over(t, ws, 15)
	if code := s.call(t, "POST", "/api/role/records", run.token, "", map[string]any{"kind": "question", "body": map[string]string{"text": "Scoped?"}}, nil); code != 201 {
		t.Errorf("record: %d", code)
	}
	if code := s.call(t, "POST", "/api/daemon/agent-runs/"+run.id+"/complete", run.personal, "", run.ref, nil); code >= 300 {
		t.Errorf("complete: %d", code)
	}
	if n := s.count(t, `SELECT count(*) FROM agent_run WHERE id = $1 AND status = 'completed'`, run.id); n != 1 {
		t.Error("the run did not complete")
	}
}

func TestRunningTurnGetsItsCells(t *testing.T) {
	s, a, _, _, ws, p := csFixture(t)
	path, _ := csChat(t, s, a, ws, p.ID)
	if code := s.call(t, "POST", path+"/cells", a, ws, map[string]string{"kernel": "python3", "source": "1+1"}, nil); code != 201 {
		t.Fatal(code)
	}
	ref := csRegister(t, s, a, ws, "work", "claude")
	s.plans(t, ws, "", 0)
	s.over(t, ws, 15)
	if got := csWork(t, s, a, "work", ref); len(got.Cells) != 1 {
		t.Errorf("%d cells", len(got.Cells))
	}
}

func TestWebhookWhileReadOnly(t *testing.T) {
	s := newServer(t)
	tok, ws := s.planLab(t)
	_, hook := s.hook(t, tok, ws, map[string]any{})
	s.people(t, ws, 1)
	s.plans(t, ws, "", 0)
	s.over(t, ws, 15)
	if code, out := s.post(t, hook, []byte(`{"event":"new"}`)); code != 402 || out["code"] != "plan_read_only" || out["error"] != plan.ErrReadOnly.Error() {
		t.Errorf("%d %+v", code, out)
	}
	if n := s.count(t, `SELECT count(*) FROM webhook_delivery WHERE workspace_id = $1`, ws); n != 0 {
		t.Errorf("%d deliveries saved", n)
	}
}

func TestNoPushOnResearcher(t *testing.T) {
	s := newServer(t)
	s.H.Engine = nil
	tok, ws := s.planLab(t)
	c := s.idleCard(t, tok, ws, "Does sleep consolidate memory?")
	card := uuid.MustParse(c.ID)
	s.mustUpdate(t, `INSERT INTO device_token (workspace_id, user_id, token, platform) VALUES ($1, $2, 'ExponentPushToken[a]', 'ios')`, ws, s.userID(t, tok))
	s.plans(t, ws, "", 0)
	sent := 0
	d := push.New(s.H.Store, func(_ context.Context, msgs []push.Message) ([]string, error) { sent += len(msgs); return nil, nil })
	d.Plan = s.H.Plan
	deliver := func() {
		t.Helper()
		s.seedDecision(t, ws, c.ID, s.userID(t, tok), "Look at this.")
		payload, _ := json.Marshal(map[string]any{"card_id": card})
		if err := d.Deliver(t.Context(), db.Event{WorkspaceID: uuid.MustParse(ws), CardID: &card, Type: "inbox.created", Payload: payload}); err != nil {
			t.Fatal(err)
		}
	}
	if deliver(); sent != 0 {
		t.Errorf("sent %d on Researcher", sent)
	}
	s.plans(t, ws, plan.Group, 5)
	if deliver(); sent != 1 { // the first one is not sent late
		t.Errorf("sent %d on Group", sent)
	}
}
