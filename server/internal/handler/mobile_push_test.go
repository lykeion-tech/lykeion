package handler

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"

	"lykeion/server/internal/push"
	db "lykeion/server/pkg/db/generated"
)

func TestMobilePushDevicesAndDelivery(t *testing.T) {
	s := newServer(t)
	s.H.Engine = nil
	a := s.signIn(t, "push-owner@lab.org")
	b := s.signIn(t, "push-colleague@lab.org")
	w := s.workspace(t, a, "push-lab")
	s.call(t, "POST", "/api/invitations/"+s.invite(t, a, w.ID, "push-colleague@lab.org", "member")+"/accept", b, "", nil, nil)
	other := s.workspace(t, a, "push-other")
	const token = "ExponentPushToken[owner-phone]"
	// The owner's phone signs in with a mobile session, as the app does.
	var phone struct{ Token string }
	if c := s.call(t, "POST", "/auth/mobile/send-code", "", "", map[string]string{"email": "push-owner@lab.org"}, nil); c != 204 {
		t.Fatal("send code:", c)
	}
	if c := s.call(t, "POST", "/auth/mobile/verify-code", "", "", map[string]string{"email": "push-owner@lab.org", "code": s.Mail.code("push-owner@lab.org")}, &phone); c != 200 {
		t.Fatal("verify code:", c)
	}
	// Steering routes admit the phone; the rest of the human API stays closed.
	if c := s.call(t, "GET", "/api/decisions", phone.Token, w.ID, nil, nil); c != 200 {
		t.Fatal("mobile decisions:", c)
	}
	if c := s.call(t, "GET", "/api/cards", phone.Token, w.ID, nil, nil); c != 403 {
		t.Fatal("mobile cards list:", c)
	}

	if c := s.call(t, "PUT", "/api/mobile/devices", phone.Token, w.ID, map[string]string{"token": "not-a-token", "platform": "ios"}, nil); c != 400 {
		t.Fatal("bad token:", c)
	}
	if c := s.call(t, "PUT", "/api/mobile/devices", phone.Token, w.ID, map[string]string{"token": token, "platform": "ios"}, nil); c != 204 {
		t.Fatal("register:", c)
	}
	// A colleague cannot unregister someone else's phone.
	if c := s.call(t, "DELETE", "/api/mobile/devices/"+token, b, w.ID, nil, nil); c != 204 {
		t.Fatal("colleague delete:", c)
	}
	if n := s.count(t, "SELECT count(*) FROM device_token WHERE workspace_id=$1", w.ID); n != 1 {
		t.Fatal("tokens after colleague delete:", n)
	}

	c := s.idleCard(t, a, w.ID, "Does sleep consolidate memory?")
	item := s.seedDecision(t, w.ID, c.ID, s.userID(t, a), "Grounding passed the server's checks.")
	if _, err := s.Env.Owner.Exec(t.Context(), `UPDATE inbox_item SET cause='no_jev' WHERE id=$1`, item); err != nil {
		t.Fatal(err)
	}
	var sent []push.Message
	var dead []string
	d := push.New(s.H.Store, func(_ context.Context, msgs []push.Message) ([]string, error) {
		sent = append(sent, msgs...)
		return dead, nil
	})
	card := uuid.MustParse(c.ID)
	event := func(ws string) db.Event {
		payload, _ := json.Marshal(map[string]any{"card_id": card})
		return db.Event{WorkspaceID: uuid.MustParse(ws), CardID: &card, Type: "inbox.created", Payload: payload}
	}
	// Another workspace sees neither the study's items nor this phone.
	if err := d.Deliver(t.Context(), event(other.ID)); err != nil || len(sent) != 0 {
		t.Fatal("other workspace:", err, sent)
	}
	if err := d.Deliver(t.Context(), event(w.ID)); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 1 || sent[0].To != token || sent[0].Category != "gate" || sent[0].Title != "Ready for your sign-off" ||
		!strings.Contains(sent[0].Body, "0 recorded sources") || sent[0].Data["inbox_item_id"] != item {
		t.Fatalf("sent = %+v", sent)
	}
	// Each item is pushed once.
	if err := d.Deliver(t.Context(), event(w.ID)); err != nil || len(sent) != 1 {
		t.Fatal("second delivery:", err, len(sent))
	}

	// A phone the provider no longer knows is dropped.
	s.seedDecision(t, w.ID, c.ID, s.userID(t, a), "Another stop")
	dead = []string{token}
	if err := d.Deliver(t.Context(), event(w.ID)); err != nil {
		t.Fatal(err)
	}
	if n := s.count(t, "SELECT count(*) FROM device_token WHERE workspace_id=$1", w.ID); n != 0 {
		t.Fatal("dead token kept:", n)
	}

	var comments []json.RawMessage
	if c := s.call(t, "GET", "/api/cards/"+c.ID+"/comments", phone.Token, w.ID, nil, &comments); c != 200 {
		t.Fatal("mobile comments:", c)
	}
}
