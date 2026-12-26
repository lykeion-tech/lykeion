package proof

import (
	"encoding/json"
	"strings"
	"testing"

	"lykeion/server/internal/board"
	"lykeion/server/internal/records"
	db "lykeion/server/pkg/db/generated"
)

func TestProofStatus(t *testing.T) {
	approval, stuck := ApprovalCause, "proof_stuck"
	ask := func(cause *string) *db.InboxItem { return &db.InboxItem{Cause: cause} }
	at := func(column string) db.Card { return db.Card{Kind: "proof", BoardColumn: column, State: board.Working} }
	blocked := func(column, kind string) db.Card {
		c := at(column)
		c.State, c.BlockKind = "blocked", kind
		return c
	}
	ended := at(board.Experimentation)
	ended.State, ended.Ending = "stopped", "stopped"
	done := db.Card{BoardColumn: "done", State: board.Done}
	flagged := at(board.Experimentation)
	flagged.Flag = "needs"
	const wait = "Update Lykeion on this machine"
	for name, tc := range map[string]struct {
		card          db.Card
		result        string
		open          *db.InboxItem
		waiting, step string
		want          string
	}{
		"background":                       {card: at(board.Grounding), want: "background"},
		"statement":                        {card: at(board.Hypotheses), want: "statement"},
		"proving":                          {card: at(board.Experimentation), want: "proving"},
		"rechecking":                       {card: at(board.Validation), want: "rechecking"},
		"asks for approval":                {card: blocked(board.Hypotheses, ""), open: ask(&approval), want: "approval"},
		"parked":                           {card: blocked(board.Experimentation, "parked"), want: "parked"},
		"asks something else":              {card: blocked(board.Experimentation, ""), open: ask(&stuck), want: "waiting"},
		"an agent asks":                    {card: at(board.Grounding), open: ask(nil), want: "waiting"},
		"blocked":                          {card: blocked(board.Grounding, ""), want: "waiting"},
		"flagged":                          {card: flagged, want: "waiting"},
		"no run can start":                 {card: at(board.Grounding), waiting: wait, want: "waiting"},
		"one run waits, another works":     {card: at(board.Grounding), waiting: wait, step: "leader", want: "background"},
		"proved":                           {card: done, result: "proved", want: "proved"},
		"disproved":                        {card: done, result: "disproved", want: "disproved"},
		"not settled, though it ended":     {card: ended, result: "not_settled", want: "not_settled"},
		"stopped":                          {card: ended, want: "stopped"},
		"stopped while it asked":           {card: ended, open: ask(&approval), want: "stopped"},
		"done with no result says no more": {card: done, want: "stopped"},
	} {
		if got := Status(tc.card, db.Proof{Result: tc.result}, tc.open, tc.waiting, tc.step); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
}

func TestReadyVersionsDropsWhatItCannotUse(t *testing.T) {
	if !records.LeanChecks(Default.LeanVersion) || !Default.Default {
		t.Fatalf("%+v", Default)
	}
	const commit = "58f6e1abecd1dd1ec62c854c5c1d0aa266502bcf"
	good := `{"lean_version":"leanprover/lean4:v4.36.0","mathlib_revision":"v4.36.0","mathlib_commit":"` + commit + `","default":true}`
	got := ReadyVersions(json.RawMessage(`[` + good + `,
		{"lean_version":"leanprover/lean4:v4.34.0","mathlib_revision":"v4.34.0","mathlib_commit":"` + commit + `"},
		{"lean_version":"leanprover/lean4:v4.36.0","mathlib_revision":"v4.36.0","mathlib_commit":"58f6"},
		{"lean_version":"leanprover/lean4:v4.36.0","mathlib_revision":"a b","mathlib_commit":"` + commit + `"},
		{"lean_version":"leanprover/lean4:v4.36.0","mathlib_revision":"--upload-pack","mathlib_commit":"` + commit + `"},
		{"lean_version":"leanprover/lean4:v4.36.0","mathlib_revision":"main","mathlib_commit":"` + commit + `"},
		{"lean_version":"leanprover/lean4:v4.36.0","mathlib_revision":"v` + strings.Repeat("4", 100) + `","mathlib_commit":"` + commit + `"},
		{"lean_version":"leanprover/lean4:v4.36","mathlib_revision":"v4.36.0","mathlib_commit":"` + commit + `"},
		{"lean_version":"leanprover/lean4:v4.36.0","mathlib_revision":"v4.36.0","mathlib_commit":"` + strings.ToUpper(commit) + `"},
		5, {"lean_version":7}]`))
	if len(got) != 1 || got[0] != (Version{LeanVersion: "leanprover/lean4:v4.36.0", MathlibRevision: "v4.36.0", MathlibCommit: commit, Ready: true}) {
		t.Fatalf("%+v", got)
	}
	for _, raw := range []string{"", "null", "{}", `"x"`} {
		if got := ReadyVersions(json.RawMessage(raw)); got == nil || len(got) != 0 {
			t.Errorf("%q: %+v", raw, got)
		}
	}
}
