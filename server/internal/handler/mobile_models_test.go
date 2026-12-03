package handler

import (
	"slices"
	"testing"

	"github.com/google/uuid"
	db "lykeion/server/pkg/db/generated"
)

// The phone lists the models the researcher's own machine offers and can start
// a conversation on one; the server still rejects a model no own runtime offers.
func TestMobileChoosesAristotleModel(t *testing.T) {
	s, a, _, _, ws, _ := csFixture(t)
	ref := csRegister(t, s, a, ws, "phone-models", "claude")
	if _, err := s.Env.Owner.Exec(t.Context(), `UPDATE runtime SET models='[{"value":"fast","label":"Fast"},{"value":"deep","label":"Deep","description":"Slower"}]'::jsonb WHERE id=$1`, ref.RuntimeID); err != nil {
		t.Fatal(err)
	}
	if code := s.call(t, "POST", "/auth/mobile/send-code", "", "", map[string]string{"email": "a@lab.org"}, nil); code != 204 {
		t.Fatal(code)
	}
	var credentials struct{ Token string }
	if code := s.call(t, "POST", "/auth/mobile/verify-code", "", "", map[string]string{"email": "a@lab.org", "code": s.Mail.code("a@lab.org")}, &credentials); code != 200 {
		t.Fatal(code)
	}
	native := credentials.Token
	var availability struct {
		Harnesses    []string
		Models       map[string][]mobileModel
		Capabilities []string
	}
	if code := s.call(t, "GET", "/api/mobile/availability", native, ws, nil, &availability); code != 200 {
		t.Fatal(code)
	}
	if !slices.Contains(availability.Capabilities, "aristotle-models") || len(availability.Models["claude"]) != 2 ||
		availability.Models["claude"][1] != (mobileModel{Value: "deep", Label: "Deep", Description: "Slower"}) {
		t.Fatalf("%+v", availability)
	}
	turn := func(model string) (int, db.CoresearchConversation) {
		var out struct{ Conversation db.CoresearchConversation }
		in := map[string]string{"body": "Plan an experiment", "request_id": uuid.NewString(), "harness": "claude", "model": model}
		return s.call(t, "POST", "/api/coresearch/conversations", native, ws, in, &out), out.Conversation
	}
	if code, _ := turn("unknown"); code == 201 {
		t.Fatal("a model no own runtime offers was accepted")
	}
	code, conversation := turn("deep")
	var model string
	if code != 201 {
		t.Fatal(code)
	}
	if err := s.Env.Owner.QueryRow(t.Context(), `SELECT snapshot_model FROM coresearch_conversation WHERE id=$1`, conversation.ID).Scan(&model); err != nil || model != "deep" {
		t.Fatal(model, err)
	}
}
