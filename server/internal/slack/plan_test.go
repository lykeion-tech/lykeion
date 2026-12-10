package slack

import (
	"context"
	"testing"
	"time"

	"lykeion/server/internal/plan"
	"lykeion/server/internal/store"
	"lykeion/server/internal/testutil"
	db "lykeion/server/pkg/db/generated"

	"github.com/google/uuid"
)

func TestSlackWhileReadOnly(t *testing.T) {
	f := inSetup(t)
	f.S.Plan = &plan.Service{Store: f.S.Store, On: true}
	f.member(t, "a@lab.org", "UA", true)
	f.dmChat(t, "UA")
	runs := f.count(t, `SELECT count(*) FROM agent_run`)
	testutil.Overfull(t, f.Env, f.WS, time.Now().Add(-plan.Grace))
	f.S.DeleteChat = func(context.Context, *store.Tx, uuid.UUID, db.LabChat) error { t.Error("deleted"); return nil }
	d := &fakeDrafter{}
	f.S.Drafter = d

	f.send(t, Message{User: "UA", Text: "what is known?"})
	if got := f.got("chat.postEphemeral"); len(got) != 1 || got[0].Form.Get("text") != plan.ErrReadOnly.Error() {
		t.Errorf("message: %+v", got)
	}
	if text, _ := f.cmd(t, Command{Name: "/to-do", Text: "sleep", User: "UA"}); text != plan.ErrReadOnly.Error() || len(d.got) != 0 {
		t.Errorf("command: %q %+v", text, d.got)
	}
	if text, err := f.S.HandleAction(t.Context(), f.Inst, Action{ID: ClearConfirmAction, User: "UA"}); err != nil || text != plan.ErrReadOnly.Error() {
		t.Errorf("button: %q %v", text, err)
	}
	if n := f.count(t, `SELECT count(*) FROM agent_run`); n != runs {
		t.Errorf("%d runs, had %d", n, runs)
	}
}
