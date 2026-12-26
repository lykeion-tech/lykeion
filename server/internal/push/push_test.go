package push

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	db "lykeion/server/pkg/db/generated"
)

func TestGateNoteNamesSourcesAndNextGate(t *testing.T) {
	ws, card, owner := uuid.New(), uuid.New(), uuid.New()
	cause := "no_jev"
	n := inboxNote(ws, db.InboxItem{ID: uuid.New(), CardID: &card, UserID: owner, Kind: "needs_decision", Cause: &cause},
		&db.PushStudyRow{Title: "Sleep & Memory", BoardColumn: "grounding", Sources: 14})
	if n.Category != "gate" || n.Title != "Ready for your sign-off" {
		t.Fatalf("note = %+v", n)
	}
	want := "'Sleep & Memory' finished Grounding (14 recorded sources). Ready for the Hypotheses gate."
	if n.Body != want {
		t.Fatalf("body = %q, want %q", n.Body, want)
	}
	if n.Data["path"] != "/studies/"+card.String()+"/decisions?ws="+ws.String() || len(n.Users) != 1 || n.Users[0] != owner {
		t.Fatalf("data = %+v users = %v", n.Data, n.Users)
	}
}

func TestMachineAndDoneNotes(t *testing.T) {
	ws, card := uuid.New(), uuid.New()
	n := inboxNote(ws, db.InboxItem{ID: uuid.New(), CardID: &card, Kind: "machine_offline", Text: "Your machine lab-mac went offline.\nMore"},
		&db.PushStudyRow{Title: "Assay", BoardColumn: "experimentation"})
	if n.Category != "machine" || n.Body != "'Assay' is waiting: Your machine lab-mac went offline." {
		t.Fatalf("machine note = %+v", n)
	}
	n = inboxNote(ws, db.InboxItem{ID: uuid.New(), CardID: &card, Kind: "done"}, &db.PushStudyRow{Title: "Assay", Sources: 1})
	if n.Body != "'Assay' is done (1 recorded source)." {
		t.Fatalf("done body = %q", n.Body)
	}
}

// A proof's phone notes say proof, give its true result, offer no approval from
// a lock screen, and open the item itself: installed apps have no proof page.
func TestProofNotes(t *testing.T) {
	ws, card := uuid.New(), uuid.New()
	approval, stuck, failures := "statement_approval", "proof_stuck", "machine_failures"
	for name, tc := range map[string]struct {
		it                    db.InboxItem
		result                string
		title, body, category string
	}{
		"approval":     {db.InboxItem{Kind: "needs_decision", Cause: &approval, Text: "Proof #3 needs your approval of its statement."}, "", "Statement needs your approval", "'Primes': read the statement before you approve it.", "decision"},
		"stuck":        {db.InboxItem{Kind: "needs_decision", Cause: &stuck, Text: "Proof #3 has used its rounds."}, "", "Decision needed", "'Primes': Proof #3 has used its rounds.", "decision"},
		"asks":         {db.InboxItem{Kind: "agent_decision", Text: "Which lemma?"}, "", "Decision needed", "'Primes': Which lemma?", "decision"},
		"machine":      {db.InboxItem{Kind: "needs_decision", Cause: &failures, Text: "Proof #3 has stopped trying."}, "", "Machine needs attention", "'Primes' is waiting: Proof #3 has stopped trying.", "machine"},
		"blocked":      {db.InboxItem{Kind: "blocked"}, "", "Proof blocked", "'Primes' is waiting for your guidance.", "decision"},
		"proved":       {db.InboxItem{Kind: "done"}, "proved", "Proved", "'Primes': Lean checked the proof.", "inbox"},
		"disproved":    {db.InboxItem{Kind: "done"}, "disproved", "Disproved", "'Primes': Lean checked that the statement is false.", "inbox"},
		"not settled":  {db.InboxItem{Kind: "done"}, "not_settled", "Proof ended", "'Primes' ended without a result.", "inbox"},
		"no result":    {db.InboxItem{Kind: "done"}, "", "Proof ended", "'Primes' ended without a result.", "inbox"},
		"never a gate": {db.InboxItem{Kind: "needs_decision", Cause: new("no_jev"), Text: "Read it."}, "", "Decision needed", "'Primes': Read it.", "decision"},
	} {
		tc.it.ID, tc.it.CardID = uuid.New(), &card
		n := inboxNote(ws, tc.it, &db.PushStudyRow{Title: "Primes", Kind: "proof", Result: tc.result, BoardColumn: "hypotheses", Sources: 2})
		if n.Title != tc.title || n.Body != tc.body || n.Category != tc.category || strings.Contains(strings.ToLower(n.Title+n.Body), "study") {
			t.Errorf("%s: %+v", name, n)
		}
		if n.Data["path"] != "/w/"+ws.String()+"?item="+tc.it.ID.String() || n.Data["card_id"] != card.String() {
			t.Errorf("%s opens %v", name, n.Data)
		}
	}
}

func TestAddressMatchesPeopleToTheirPhones(t *testing.T) {
	a, b := uuid.New(), uuid.New()
	msgs := Address([]Note{{Users: []uuid.UUID{a}, Title: "t", Data: map[string]any{"card_id": "c"}}},
		[]db.DeviceTokensForRow{{Token: "ExpoPushToken[a]", Platform: "android", UserID: a}, {Token: "ExpoPushToken[b]", Platform: "ios", UserID: b}})
	if len(msgs) != 1 || msgs[0].To != "ExpoPushToken[a]" || msgs[0].ChannelID != "lab" || msgs[0].ThreadID != "c" {
		t.Fatalf("msgs = %+v", msgs)
	}
}

func TestExpoReportsUnregisteredDevices(t *testing.T) {
	var got []Message
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret" {
			t.Errorf("authorization = %q", r.Header.Get("Authorization"))
		}
		_ = json.NewDecoder(r.Body).Decode(&got)
		_, _ = w.Write([]byte(`{"data":[{"status":"ok"},{"status":"error","details":{"error":"DeviceNotRegistered"}}]}`))
	}))
	defer srv.Close()
	dead, err := Expo(srv.Client(), srv.URL, "secret")(context.Background(),
		[]Message{{To: "ExpoPushToken[1]", Title: "a"}, {To: "ExpoPushToken[2]", Title: "b", Category: "gate"}})
	if err != nil || len(dead) != 1 || dead[0] != "ExpoPushToken[2]" {
		t.Fatalf("dead = %v err = %v", dead, err)
	}
	if len(got) != 2 || got[1].Category != "gate" {
		t.Fatalf("sent = %+v", got)
	}
	raw, _ := json.Marshal(got[1])
	if !strings.Contains(string(raw), `"categoryId":"gate"`) {
		t.Fatalf("wire = %s", raw)
	}
}
