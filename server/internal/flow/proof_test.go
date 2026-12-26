package flow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"lykeion/server/internal/board"
	"lykeion/server/internal/handin"
	"lykeion/server/internal/jev"
	"lykeion/server/internal/pack"
	"lykeion/server/internal/proof"
	"lykeion/server/internal/records"
	"lykeion/server/internal/service"
	"lykeion/server/internal/store"
	"lykeion/server/internal/team"
	"lykeion/server/pkg/agent"
	db "lykeion/server/pkg/db/generated"
)

// proofLab is a lab with the shipped Proof Team, a machine that works proofs
// and a Jev that fails the test when it is asked anything.
type proofLab struct {
	*lab
	refs []service.RuntimeRef
}

func newProofLab(t *testing.T) *proofLab {
	t.Helper()
	l := &proofLab{lab: newLab(t)}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("Jev was asked about a proof")
		w.WriteHeader(500)
	}))
	t.Cleanup(srv.Close)
	l.e.Jev = &jev.Client{BaseURL: srv.URL, Key: "k", Model: jev.Model}
	l.refs = []service.RuntimeRef{{WorkspaceID: l.ws, RuntimeID: l.register(t, "d1", "claude")["claude"]}}
	_, p, err := pack.ReadShipped(pack.Shipped(), "Proof Team")
	if err != nil {
		t.Fatal(err)
	}
	l.man = p.Manifest
	manifest, _ := json.Marshal(p.Manifest)
	l.in(t, func(tx *store.Tx) (err error) {
		if l.pack, err = tx.Q.InsertFieldPack(t.Context(), db.InsertFieldPackParams{WorkspaceID: l.ws, Name: p.Manifest.Name, Version: p.Manifest.Version,
			Sha256: p.SHA256, Manifest: manifest, BlobKey: "k", Source: "shipped", Stage: p.Manifest.Stage}); err != nil {
			return err
		}
		rows, err := team.Add(t.Context(), tx, l.pack, l.man, l.owner)
		for _, r := range rows {
			l.team[r.Member] = r.AgentID
		}
		return err
	})
	return l
}

const askedToProve = "Are there infinitely many primes?"

// proof files a proof worked by the Team, or by agent alone, and starts it.
func (l *proofLab) proof(t *testing.T, agent *uuid.UUID) db.Card {
	t.Helper()
	typ := "team"
	if agent != nil {
		typ = "agent"
	}
	var c db.Card
	l.in(t, func(tx *store.Tx) error {
		n, err := tx.Q.NextCardNumber(t.Context(), l.ws)
		if err != nil {
			return err
		}
		if c, err = tx.Q.CreateCard(t.Context(), db.CreateCardParams{WorkspaceID: l.ws, Number: n, Title: askedToProve, Question: askedToProve, OwnerID: l.owner, Kind: "proof",
			ScopeFrom: board.Grounding, ScopeTo: board.Validation, AssigneeType: &typ, AssigneeID: agent, BoardColumn: board.Grounding, Round: 1}); err != nil {
			return err
		}
		if _, err = tx.Q.CreateProof(t.Context(), db.CreateProofParams{WorkspaceID: l.ws, CardID: c.ID, AskedIn: "words",
			LeanVersion: proof.Default.LeanVersion, MathlibRevision: proof.Default.MathlibRevision, MathlibCommit: proof.Default.MathlibCommit}); err != nil || agent != nil {
			return err
		}
		for _, col := range []string{board.Grounding, board.Hypotheses, board.Experimentation} {
			if err := tx.Q.InsertCardTeam(t.Context(), db.InsertCardTeamParams{WorkspaceID: l.ws, CardID: c.ID, BoardColumn: col, PackID: l.pack.ID}); err != nil {
				return err
			}
		}
		return nil
	})
	l.e.Kick(l.ws, c.ID)
	return c
}

func (l *proofLab) row(t *testing.T, card uuid.UUID) db.Proof {
	t.Helper()
	var p db.Proof
	l.in(t, func(tx *store.Tx) (err error) {
		p, err = tx.Q.GetProof(t.Context(), db.GetProofParams{WorkspaceID: l.ws, CardID: card})
		return err
	})
	return p
}

// start claims and starts the proof's one queued run, as a daemon would.
func (l *proofLab) start(t *testing.T, card uuid.UUID) (service.RuntimeRef, db.AgentRun) {
	t.Helper()
	claims, err := l.e.AgentRuns.Claim(t.Context(), l.owner, l.refs, 4, service.ClaimOptions{Proofs: agent.ProofProtocol})
	if err != nil {
		t.Fatal(err)
	}
	if len(claims) != 1 || *claims[0].AgentRun.CardID != card {
		t.Fatalf("%d runs claimed", len(claims))
	}
	run := claims[0].AgentRun
	ref := service.RuntimeRef{WorkspaceID: l.ws, RuntimeID: *run.RuntimeID, Attempt: run.Attempt}
	if err := l.e.AgentRuns.Start(t.Context(), l.owner, ref, run.ID); err != nil {
		t.Fatal(err)
	}
	return ref, run
}

func (l *proofLab) handIn(t *testing.T, ref service.RuntimeRef, run db.AgentRun, extra map[string]any) []string {
	t.Helper()
	h := map[string]any{"status": "done", "answer": "Done.", "reason": nil, "decision": nil, "finding": "It is done."}
	maps.Copy(h, extra)
	raw, err := json.Marshal(h)
	if err != nil {
		t.Fatal(err)
	}
	hs := handin.HandIns{Runs: l.e.AgentRuns, SentBack: l.e.SentBack}
	probs, err := hs.SubmitWithMessageSeq(t.Context(), l.owner, ref, run.ID, raw, 0)
	if err != nil {
		t.Fatal(err)
	}
	return probs
}

func (l *proofLab) accepted(t *testing.T, ref service.RuntimeRef, run db.AgentRun, extra map[string]any) {
	t.Helper()
	if probs := l.handIn(t, ref, run, extra); len(probs) > 0 {
		t.Fatalf("refused: %v", probs)
	}
	l.settle(t, run, "completed", "", "")
}

// check records what a quick check said, as the daemon's route does.
func (l *proofLab) check(t *testing.T, run db.AgentRun, c records.ProofCheck) string {
	t.Helper()
	c.StatementSHA256 = records.StatementSHA256(c.Statement)
	c.LeanVersion, c.MathlibCommit = proof.Default.LeanVersion, proof.Default.MathlibCommit
	b, _ := json.Marshal(c)
	var key string
	l.in(t, func(tx *store.Tx) (err error) {
		if key, err = records.NextCheckKey(t.Context(), tx, *run.CardID); err != nil {
			return err
		}
		_, err = tx.Q.InsertRecord(t.Context(), db.InsertRecordParams{WorkspaceID: l.ws, CardID: *run.CardID, BoardColumn: run.BoardColumn, Round: run.Round,
			Kind: "proof_check", Role: run.Role, Key: key, Body: b, AgentRunID: &run.ID})
		return err
	})
	return key
}

func primes(extra string) records.ProofCheck {
	words := strings.TrimSpace("Primes go on. " + extra)
	statement := "/-- " + words + " -/\ndef Statement : Prop := True"
	const example = "/-- 2 is prime. -/\ntheorem two_is_prime : Nat.Prime 2 := Nat.prime_two"
	return records.ProofCheck{Tool: "check_statement", Statement: "variable (n : ℕ)\n\n" + statement + "\n", Examples: "import Statement\n\n" + example + "\n", Accepted: true,
		Entries:        []records.ProofEntry{{Kind: "variable", Source: "variable (n : ℕ)"}, {Kind: "def", Name: "Statement", Doc: words, Source: statement}},
		ExampleEntries: []records.ProofEntry{{Kind: "import", Source: "import Statement"}, {Kind: "theorem", Name: "two_is_prime", Doc: "2 is prime.", Source: example}},
		Close:          []records.MathlibMatch{{Name: "Nat.exists_infinite_primes", Statement: "∀ (n : ℕ), ∃ p, n ≤ p ∧ Nat.Prime p"}}}
}

func statementOf(check string) map[string]any {
	return map[string]any{"check": check, "title": "Infinitely many primes", "assumptions": "none", "assumptions_example": nil}
}

var foundNothing = map[string]any{"mathlib": []any{}, "papers": []any{}, "nothing_found": "Searched for primes."}

// asked brings a proof to its statement's approval and returns the Decision
// and the check it names.
func (l *proofLab) asked(t *testing.T) (db.Card, uuid.UUID, string) {
	t.Helper()
	c := l.proof(t, nil)
	ref, run := l.start(t, c.ID)
	l.accepted(t, ref, run, foundNothing)
	item, check := l.state(t, c.ID, "")
	return l.card(t, c.ID), item, check
}

// state works the Statement round under way up to its Decision.
func (l *proofLab) state(t *testing.T, card uuid.UUID, extra string) (uuid.UUID, string) {
	t.Helper()
	ref, run := l.start(t, card)
	check := l.check(t, run, primes(extra))
	l.accepted(t, ref, run, statementOf(check))
	return l.approval(t, card), check
}

// approval is the proof's one open Decision, which asks for its approval.
func (l *proofLab) approval(t *testing.T, card uuid.UUID) uuid.UUID {
	t.Helper()
	if n := l.count(t, "SELECT count(*) FROM inbox_item WHERE card_id = $1 AND status = 'open'", card); n != 1 {
		t.Fatalf("%d open Decisions", n)
	}
	var id uuid.UUID
	if err := l.env.Owner.QueryRow(t.Context(), "SELECT id FROM inbox_item WHERE card_id = $1 AND status = 'open' AND cause = 'statement_approval' AND user_id = $2", card, l.owner).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func (l *proofLab) item(t *testing.T, id uuid.UUID) db.InboxItem {
	t.Helper()
	var it db.InboxItem
	l.in(t, func(tx *store.Tx) (err error) {
		it, err = tx.Q.LockDecision(t.Context(), db.LockDecisionParams{ID: id, WorkspaceID: l.ws})
		return err
	})
	return it
}

func (l *proofLab) at(t *testing.T, card uuid.UUID, column, state string, round int32) db.Card {
	t.Helper()
	c := l.card(t, card)
	if c.BoardColumn != column || c.State != state || c.Round != round {
		t.Fatalf("%s %s round %d, want %s %s round %d", c.BoardColumn, c.State, c.Round, column, state, round)
	}
	return c
}

// A whole proof up to its hand-in in the Proof stage: Jev, the auditor, scores,
// gates and reports stay out of it.
func TestProofNeverAsksJev(t *testing.T) {
	l := newProofLab(t)
	c, item, _ := l.asked(t)
	if err := l.e.Decide(t.Context(), l.ws, item, l.owner, "approve", ""); err != nil {
		t.Fatal(err)
	}
	ref, run := l.start(t, c.ID)
	if run.BoardColumn != board.Experimentation || run.Role != "leader" {
		t.Fatalf("%s %s", run.BoardColumn, run.Role)
	}
	check := l.check(t, run, records.ProofCheck{Tool: "check_proof", Statement: primes("").Statement, Solution: "import Statement\n"})
	if probs := l.handIn(t, ref, run, map[string]any{"status": "ask", "finding": nil, "check": nil}); len(probs) == 0 {
		t.Fatal("the Proof stage may ask the researcher")
	}
	l.accepted(t, ref, run, map[string]any{"check": check})
	for range 2 {
		if err := errors.Join(l.e.Score(t.Context(), l.ws, c.ID), l.e.Audit(t.Context(), l.ws, c.ID), l.e.Tick(t.Context())); err != nil {
			t.Fatal(err)
		}
	}
	// Unfinished, so the next round goes on.
	l.at(t, c.ID, board.Experimentation, board.Working, 4)
	if q := l.runs(t, c.ID); len(q) != 1 || q[0].Role != "leader" {
		t.Fatalf("queued after the Proof hand-in: %+v", q)
	}
	if n := l.count(t, "SELECT (SELECT count(*) FROM agent_run WHERE role NOT IN ('leader')) + (SELECT count(*) FROM report_build) + (SELECT count(*) FROM record WHERE kind IN ('outcome','review','audit','server_checks')) + (SELECT count(*) FROM inbox_item WHERE status = 'open')"); n != 0 {
		t.Fatalf("%d study runs, reviews, reports or Decisions", n)
	}
	// No reply run answers a message.
	l.say(t, l.card(t, c.ID), l.owner, "Use induction.")
	if q := l.runs(t, c.ID); len(q) != 1 || q[0].Role != "leader" {
		t.Fatalf("after a message: %+v", q)
	}
}

func TestBackgroundMovesToStatement(t *testing.T) {
	l := newProofLab(t)
	c := l.proof(t, nil)
	ref, run := l.start(t, c.ID)
	if run.BoardColumn != board.Grounding || run.Role != "leader" {
		t.Fatalf("%s %s", run.BoardColumn, run.Role)
	}
	for name, h := range map[string]map[string]any{
		"nothing":                {"mathlib": []any{}, "papers": []any{}, "nothing_found": nil},
		"a paper nobody fetched": {"mathlib": []any{}, "papers": []any{map[string]any{"id": "doi:10.1/x", "why": "w"}}, "nothing_found": nil},
		"a study's fields":       {"mathlib": []any{}, "papers": []any{}, "nothing_found": "n", "datasets": []any{}},
	} {
		if probs := l.handIn(t, ref, run, h); len(probs) == 0 {
			t.Errorf("%s: accepted", name)
		}
	}
	l.accepted(t, ref, run, map[string]any{"mathlib": []any{map[string]any{"name": "Nat.exists_infinite_primes", "why": "It is the result itself."}}, "papers": []any{}, "nothing_found": nil})
	l.at(t, c.ID, board.Hypotheses, board.Working, 2)
	q := l.runs(t, c.ID)
	if len(q) != 1 || q[0].Column != board.Hypotheses || q[0].Role != "leader" {
		t.Fatalf("%+v", q)
	}
	for _, want := range []string{"proof #", "Statement stage", askedToProve, "Nat.exists_infinite_primes: It is the result itself."} {
		if !strings.Contains(q[0].Prompt, want) {
			t.Errorf("the Statement prompt lacks %q:\n%s", want, q[0].Prompt)
		}
	}
	if !strings.Contains(q[0].Skill, "assumptions_example") {
		t.Error("the Statement protocol doesn't list its fields")
	}
}

func TestStatementHandInNamesItsRoundsLatestCheck(t *testing.T) {
	l := newProofLab(t)
	c := l.proof(t, nil)
	ref, run := l.start(t, c.ID)
	early := l.check(t, run, primes("")) // of Background's round
	l.accepted(t, ref, run, foundNothing)
	ref, run = l.start(t, c.ID)
	refuse := func(name string, h map[string]any) {
		t.Helper()
		if probs := l.handIn(t, ref, run, h); len(probs) == 0 {
			t.Errorf("%s: accepted", name)
		}
	}
	with := func(check string, change map[string]any) map[string]any {
		h := statementOf(check)
		maps.Copy(h, change)
		return h
	}
	refuse("a check of another round", with(early, nil))
	refuse("no such check", with("check:9", nil))
	first := l.check(t, run, primes("one"))
	bad := primes("two")
	bad.Accepted = false
	refused := l.check(t, run, bad)
	refuse("an older check", with(first, nil))
	refuse("a refused check", with(refused, nil))
	last := l.check(t, run, primes("three"))
	refuse("no title", with(last, map[string]any{"title": nil}))
	refuse("a title of two lines", with(last, map[string]any{"title": "a\nb"}))
	refuse("no assumptions", with(last, map[string]any{"assumptions": nil}))
	refuse("an unknown example", with(last, map[string]any{"assumptions": "shown", "assumptions_example": "three_is_prime"}))
	refuse("an example with nothing shown", with(last, map[string]any{"assumptions_example": "two_is_prime"}))
	if _, err := l.env.Owner.Exec(t.Context(), "UPDATE record SET superseded_at = now() WHERE key = $1", last); err != nil {
		t.Fatal(err)
	}
	refuse("a superseded check", with(last, nil))
	long := primes(strings.Repeat("x", handin.MaxStatementText))
	if probs := l.handIn(t, ref, run, with(l.check(t, run, long), nil)); len(probs) != 1 || !strings.Contains(probs[0], "Shorten") {
		t.Errorf("a text too long to show whole: %v", probs)
	}
	bidi := primes("\u202e")
	refuse("text that reads in another order than it is written", with(l.check(t, run, bidi), nil))
	l.accepted(t, ref, run, with(l.check(t, run, primes("")), map[string]any{"assumptions": "shown", "assumptions_example": "two_is_prime"}))
	if text := l.item(t, l.approval(t, c.ID)).Text; !strings.Contains(text, "two_is_prime") {
		t.Error(text)
	}
}

func TestStatementWaitsForItsOwner(t *testing.T) {
	l := newProofLab(t)
	c, item, check := l.asked(t)
	l.at(t, c.ID, board.Hypotheses, "blocked", 2)
	it := l.item(t, item)
	var options []service.Option
	if err := json.Unmarshal(it.Options, &options); err != nil {
		t.Fatal(err)
	}
	var labels []string
	for _, o := range options {
		labels = append(labels, o.ID+" "+o.Label)
	}
	if !slices.Equal(labels, []string{"approve Approve statement", "redo Ask for changes", "park Park"}) || ptrOr(it.StatementCheck) != check ||
		ptrOr(it.StatementSha256) != records.StatementSHA256(primes("").Statement) || c.Title != "Infinitely many primes" {
		t.Fatalf("%v %v %q", labels, ptrOr(it.StatementCheck), c.Title)
	}
	l.say(t, c, l.owner, "Looking at it.")
	l.tick(t)
	if q := l.runs(t, c.ID); len(q) != 0 {
		t.Fatalf("queued while it waits: %+v", q)
	}
	l.approval(t, c.ID)
	if err := l.e.sweepDecisions(t.Context(), time.Now().Add(service.DecisionWindow+time.Hour)); err != nil {
		t.Fatal(err)
	}
	if c = l.at(t, c.ID, board.Hypotheses, "blocked", 2); c.BlockKind != "parked" {
		t.Fatalf("after 7 days: %q", c.BlockKind)
	}
	if p := l.row(t, c.ID); p.Statement != nil {
		t.Fatal("it approved itself")
	}
	if err := l.e.Decide(t.Context(), l.ws, item, l.owner, "approve", ""); !errors.Is(err, ErrDecisionClosed) {
		t.Fatalf("an expired Decision: %v", err)
	}
}

func TestApprovalStoresTheText(t *testing.T) {
	l := newProofLab(t)
	c, item, check := l.asked(t)
	if err := l.e.Decide(t.Context(), l.ws, item, l.owner, "approve", ""); err != nil {
		t.Fatal(err)
	}
	l.at(t, c.ID, board.Experimentation, board.Working, 3)
	text := primes("").Statement
	p := l.row(t, c.ID)
	if ptrOr(p.Statement) != text || ptrOr(p.StatementSha256) != records.StatementSHA256(text) || ptrOr(p.StatementCheck) != check || p.ApprovedBy == nil || *p.ApprovedBy != l.owner || p.ApprovedAt == nil {
		t.Fatalf("%+v", p)
	}
	var a records.ProofApproval
	l.in(t, func(tx *store.Tx) error {
		recs, err := tx.Q.ProofRecords(t.Context(), db.ProofRecordsParams{WorkspaceID: l.ws, CardID: c.ID})
		for _, r := range recs {
			if r.Kind == "proof_approval" {
				a = records.Body[records.ProofApproval](r)
			}
		}
		return err
	})
	if a.Statement != text || a.Check != check || a.ApprovedBy != l.owner || !a.ApprovedAt.Equal(*p.ApprovedAt) || a.LeanVersion != proof.Default.LeanVersion || a.MathlibCommit != proof.Default.MathlibCommit {
		t.Fatalf("%+v", a)
	}
	if q := l.runs(t, c.ID); len(q) != 1 || q[0].Column != board.Experimentation {
		t.Fatalf("%+v", q)
	}
	if err := l.e.Decide(t.Context(), l.ws, item, l.owner, "approve", ""); !errors.Is(err, ErrDecisionClosed) {
		t.Fatalf("approved twice: %v", err)
	}
}

// The Decision names the check it shows: any later check of the round makes
// approving it a conflict, and so does a record that no longer holds its text.
func TestApprovalNeedsTheLatestCheck(t *testing.T) {
	for name, change := range map[string]func(l *proofLab, run db.AgentRun, check string){
		"a new check": func(l *proofLab, run db.AgentRun, _ string) { l.check(t, run, primes("")) }, // even of the same text
		"a superseded check": func(l *proofLab, _ db.AgentRun, check string) {
			l.manualExec(t, "UPDATE record SET superseded_at = now() WHERE key = $1", check)
		},
		"another text": func(l *proofLab, _ db.AgentRun, check string) {
			l.manualExec(t, `UPDATE record SET body = body || '{"statement":"def Statement : Prop := False"}' WHERE key = $1`, check)
		},
	} {
		l := newProofLab(t)
		c, item, check := l.asked(t)
		change(l, l.latestRun(t, c.ID, "leader"), check)
		if err := l.e.Decide(t.Context(), l.ws, item, l.owner, "approve", ""); !errors.Is(err, ErrNotWaiting) || strings.Contains(err.Error(), "study") {
			t.Fatalf("%s: %v", name, err)
		}
		l.at(t, c.ID, board.Hypotheses, "blocked", 2)
		if p := l.row(t, c.ID); p.Statement != nil {
			t.Fatalf("%s: approved", name)
		}
		l.approval(t, c.ID)
	}
}

func TestAskForChangesStartsARound(t *testing.T) {
	l := newProofLab(t)
	c, item, _ := l.asked(t)
	if err := l.e.Decide(t.Context(), l.ws, item, l.owner, "redo", " "); err == nil {
		t.Fatal("changes asked for without a note")
	}
	if err := l.e.Decide(t.Context(), l.ws, item, l.owner, "redo", "Say it about odd primes."); err != nil {
		t.Fatal(err)
	}
	l.at(t, c.ID, board.Hypotheses, board.Working, 3)
	q := l.runs(t, c.ID)
	if len(q) != 1 || !strings.Contains(q[0].Prompt, "Say it about odd primes.") {
		t.Fatalf("%+v", q)
	}
	next, _ := l.state(t, c.ID, "Odd ones.")
	if next == item {
		t.Fatal("a new check reused the old Decision")
	}
	if err := l.e.Decide(t.Context(), l.ws, item, l.owner, "approve", ""); !errors.Is(err, ErrDecisionClosed) {
		t.Fatalf("the old Decision: %v", err)
	}
	// Parked, it goes on from the owner's redo, and that answers nothing open.
	if err := l.e.Decide(t.Context(), l.ws, next, l.owner, "park", ""); err != nil {
		t.Fatal(err)
	}
	l.redo(t, c.ID, l.owner, "Again.")
	l.at(t, c.ID, board.Hypotheses, board.Working, 4)
	// The redo route answers the open Decision itself.
	last, _ := l.state(t, c.ID, "Once more.")
	l.redo(t, c.ID, l.owner, "And again.")
	l.at(t, c.ID, board.Hypotheses, board.Working, 5)
	if it := l.item(t, last); it.Status != "decided" || it.ChosenOption != "redo" {
		t.Fatalf("%s %s", it.Status, it.ChosenOption)
	}
}

func TestChangingTheStatementClearsApproval(t *testing.T) {
	l := newProofLab(t)
	c, item, _ := l.asked(t)
	if err := l.e.Decide(t.Context(), l.ws, item, l.owner, "approve", ""); err != nil {
		t.Fatal(err)
	}
	_, run := l.start(t, c.ID)
	l.manualExec(t, "UPDATE proof SET rounds_left = 1 WHERE card_id = $1", c.ID)
	if err := l.e.ChangeStatement(t.Context(), l.ws, c.ID, l.owner, " "); err == nil {
		t.Fatal("changed without a note")
	}
	if err := l.e.ChangeStatement(t.Context(), l.ws, c.ID, l.owner, "Only odd primes."); err != nil {
		t.Fatal(err)
	}
	l.at(t, c.ID, board.Hypotheses, board.Working, 4)
	p := l.row(t, c.ID)
	if p.Statement != nil || p.StatementSha256 != nil || p.StatementCheck != nil || p.ApprovedBy != nil || p.ApprovedAt != nil || p.RoundsLeft != 3 {
		t.Fatalf("%+v", p)
	}
	if n := l.count(t, "SELECT count(*) FROM agent_run WHERE id = $1 AND status = 'cancelled'", run.ID); n != 1 {
		t.Fatal("the Proof run goes on")
	}
	if q := l.runs(t, c.ID); len(q) != 1 || q[0].Column != board.Hypotheses || !strings.Contains(q[0].Prompt, "Only odd primes.") {
		t.Fatalf("%+v", q)
	}
	if n := l.count(t, "SELECT count(*) FROM record WHERE card_id = $1 AND kind = 'proof_approval' AND superseded_at IS NULL", c.ID); n != 1 {
		t.Fatalf("%d approved versions", n)
	}
	// It cancels an open Decision too.
	open, _ := l.state(t, c.ID, "Odd.")
	if err := l.e.ChangeStatement(t.Context(), l.ws, c.ID, l.owner, "No, all of them."); err != nil {
		t.Fatal(err)
	}
	if it := l.item(t, open); it.Status != "cancelled" {
		t.Fatal(it.Status)
	}
	l.at(t, c.ID, board.Hypotheses, board.Working, 5)
	// Not once there is a result, nor once stopped.
	l.manualExec(t, "UPDATE proof SET result = 'not_settled' WHERE card_id = $1", c.ID)
	if err := l.e.ChangeStatement(t.Context(), l.ws, c.ID, l.owner, "x"); !errors.Is(err, ErrNotWaiting) {
		t.Fatalf("with a result: %v", err)
	}
	study := l.study(t, "hypotheses", true, nil)
	if err := l.e.ChangeStatement(t.Context(), l.ws, study.ID, l.owner, "x"); err == nil {
		t.Fatal("changed a study's statement")
	}
}

// Both at once: whichever comes first, the change wins, and no approval is
// left of the text it replaced.
func TestApprovalAndChangeRace(t *testing.T) {
	l := newProofLab(t)
	c, item, _ := l.asked(t)
	for i := range 20 {
		round := l.card(t, c.ID).Round
		var wg sync.WaitGroup
		var approved, changed error
		wg.Go(func() { approved = l.e.Decide(context.Background(), l.ws, item, l.owner, "approve", "") })
		wg.Go(func() { changed = l.e.ChangeStatement(context.Background(), l.ws, c.ID, l.owner, "Again.") })
		wg.Wait()
		if changed != nil || approved != nil && !errors.Is(approved, ErrDecisionClosed) && !errors.Is(approved, ErrNotWaiting) {
			t.Fatalf("%d: approve %v, change %v", i, approved, changed)
		}
		got := l.card(t, c.ID)
		if p := l.row(t, c.ID); p.Statement != nil || got.BoardColumn != board.Hypotheses || got.State != board.Working || got.Round <= round {
			t.Fatalf("%d: %s %s round %d, approved %v", i, got.BoardColumn, got.State, got.Round, p.Statement != nil)
		}
		if q := l.runs(t, c.ID); len(q) != 1 || q[0].Column != board.Hypotheses {
			t.Fatalf("%d: %+v", i, q)
		}
		item, _ = l.state(t, c.ID, fmt.Sprint(i))
	}
}

func TestATitleAPersonGaveAProofStays(t *testing.T) {
	l := newProofLab(t)
	c, item, _ := l.asked(t)
	if err := l.e.Decide(t.Context(), l.ws, item, l.owner, "redo", "Again."); err != nil {
		t.Fatal(err)
	}
	propose := func(title string) {
		t.Helper()
		ref, run := l.start(t, c.ID)
		h := statementOf(l.check(t, run, primes(title)))
		h["title"] = title
		l.accepted(t, ref, run, h)
	}
	propose("Primes never end")
	if got := l.card(t, c.ID).Title; got != "Primes never end" {
		t.Fatalf("a new proposal: %q", got)
	}
	l.manualExec(t, "UPDATE card SET title = 'Euclid' WHERE id = $1", c.ID)
	l.redo(t, c.ID, l.owner, "Again.")
	propose("Primes go on")
	if got := l.card(t, c.ID).Title; got != "Euclid" {
		t.Fatalf("a person's title became %q", got)
	}
}

// A lead may ask the researcher, and its round goes on with the answer, or
// without one once the question expires.
func TestAProofsQuestionContinuesItsRound(t *testing.T) {
	l := newProofLab(t)
	c := l.proof(t, nil)
	for i, answer := range []func(item uuid.UUID) error{
		func(item uuid.UUID) error { return l.e.Decide(t.Context(), l.ws, item, l.owner, "adults", "") },
		func(uuid.UUID) error { return l.e.sweepDecisions(t.Context(), time.Now().Add(8*24*time.Hour)) },
	} {
		_, run := l.start(t, c.ID)
		l.askBy(t, run, "")
		if c := l.at(t, c.ID, board.Grounding, "blocked", 1); c.BlockKind != "decision" {
			t.Fatal(c.BlockKind)
		}
		var item uuid.UUID
		if err := l.env.Owner.QueryRow(t.Context(), "SELECT id FROM inbox_item WHERE card_id = $1 AND status = 'open' AND kind = 'agent_decision'", c.ID).Scan(&item); err != nil {
			t.Fatal(err)
		}
		if err := answer(item); err != nil {
			t.Fatal(err)
		}
		l.at(t, c.ID, board.Grounding, board.Working, 1)
		if q := l.runs(t, c.ID); len(q) != 1 || !strings.Contains(q[0].Prompt, "Which population?") {
			t.Fatalf("%d: %+v", i, q)
		}
	}
}

// Every stop of a proof ends it as not settled, in a proof's words.
func TestAProofsStopReadsAsAProofs(t *testing.T) {
	l := newProofLab(t)
	stop := func(card uuid.UUID) db.InboxItem {
		t.Helper()
		var id uuid.UUID
		if err := l.env.Owner.QueryRow(t.Context(), "SELECT id FROM inbox_item WHERE card_id = $1 AND status = 'open'", card).Scan(&id); err != nil {
			t.Fatal(err)
		}
		it := l.item(t, id)
		if !strings.Contains(string(it.Options), "End as not settled") || strings.Contains(string(it.Options), "negative result") || strings.Contains(string(it.Options), "study") ||
			!strings.HasPrefix(it.Text, "Proof #") || strings.Contains(it.Text, "column") {
			t.Fatalf("%s\n%s", it.Text, it.Options)
		}
		return it
	}
	a := l.proof(t, nil)
	ref, run := l.start(t, a.ID)
	l.accepted(t, ref, run, map[string]any{"status": "could_not_do", "reason": "No source opened.", "finding": nil, "mathlib": []any{}, "papers": []any{}, "nothing_found": nil})
	it := stop(a.ID)
	if err := l.e.Decide(t.Context(), l.ws, it.ID, l.owner, "close", ""); err != nil {
		t.Fatal(err)
	}
	if c, p := l.card(t, a.ID), l.row(t, a.ID); p.Result != "not_settled" || c.Ending == "" || strings.Contains(c.EndReason, "negative") {
		t.Fatalf("%q %q %q", p.Result, c.Ending, c.EndReason)
	}
	b := l.proof(t, nil)
	for range 2 {
		_, run := l.start(t, b.ID)
		l.settle(t, run, "failed", "agent_error", "it broke")
	}
	stop(b.ID)
	l.redo(t, b.ID, l.owner, "Again.")
	l.at(t, b.ID, board.Grounding, board.Working, 3)
}

// With one agent there is no Team to lead, in any stage.
func TestASoloProofAgentWorksAlone(t *testing.T) {
	l := newProofLab(t)
	leader := l.team["leader"]
	c := l.proof(t, &leader)
	works := func(own string, others ...string) {
		t.Helper()
		q := l.runs(t, c.ID)
		if len(q) != 1 || q[0].Role != "agent" {
			t.Fatalf("%+v", q)
		}
		if !strings.Contains(q[0].Skill, own) {
			t.Errorf("%s: no instructions for the stage's own work", q[0].Column)
		}
		for _, bad := range append(others, "You lead", "ask_member", "member_result", "the leader", "`librarian`", "`formaliser`", "`prover`") {
			if strings.Contains(q[0].Skill, bad) {
				t.Errorf("%s: the solo instructions say %q", q[0].Column, bad)
			}
		}
	}
	works("You find what is already known", "check_proof` after each")
	ref, run := l.start(t, c.ID)
	l.accepted(t, ref, run, foundNothing)
	works("It defines `Statement : Prop`", "check_proof` after each")
	item, _ := l.state(t, c.ID, "")
	if err := l.e.Decide(t.Context(), l.ws, item, l.owner, "approve", ""); err != nil {
		t.Fatal(err)
	}
	works("theorem Lykeion.result : Statement", "It defines `Statement : Prop`")
	ref, run = l.start(t, c.ID)
	l.accepted(t, ref, run, map[string]any{"check": l.check(t, run, records.ProofCheck{Tool: "check_proof", Statement: primes("").Statement, Solution: "import Statement\n"})})
	if err := errors.Join(l.e.Score(t.Context(), l.ws, c.ID), l.e.Audit(t.Context(), l.ws, c.ID)); err != nil {
		t.Fatal(err)
	}
	l.at(t, c.ID, board.Experimentation, board.Working, 4)
	if n := l.count(t, "SELECT count(*) FROM record WHERE card_id = $1 AND kind IN ('outcome','review','audit','server_checks')", c.ID); n != 0 {
		t.Fatalf("%d study reviews", n)
	}
}

// Once a proof's owner has left, whoever decides on it owns it, and their own
// machine can take the work that follows, whichever way they decided.
func TestWhoeverTakesOverAProofCanWorkIt(t *testing.T) {
	for name, tc := range map[string]struct {
		column string
		act    func(l *proofLab, c db.Card, admin uuid.UUID) error
	}{
		"approve": {board.Experimentation, func(l *proofLab, c db.Card, admin uuid.UUID) error {
			return l.e.Decide(t.Context(), l.ws, l.approval(t, c.ID), admin, "approve", "")
		}},
		"ask for changes": {board.Hypotheses, func(l *proofLab, c db.Card, admin uuid.UUID) error {
			return l.e.Decide(t.Context(), l.ws, l.approval(t, c.ID), admin, "redo", "Again.")
		}},
		"redo": {board.Hypotheses, func(l *proofLab, c db.Card, admin uuid.UUID) error {
			l.redo(t, c.ID, admin, "Again.")
			return nil
		}},
		"change the statement": {board.Hypotheses, func(l *proofLab, c db.Card, admin uuid.UUID) error {
			return l.e.ChangeStatement(t.Context(), l.ws, c.ID, admin, "Again.")
		}},
		"answer a question": {board.Hypotheses, func(l *proofLab, c db.Card, admin uuid.UUID) error {
			l.redo(t, c.ID, l.owner, "Again.")
			_, run := l.start(t, c.ID)
			l.askBy(t, run, "")
			l.ownerLeaves(t)
			var item uuid.UUID
			if err := l.env.Owner.QueryRow(t.Context(), "SELECT id FROM inbox_item WHERE card_id = $1 AND status = 'open' AND kind = 'agent_decision'", c.ID).Scan(&item); err != nil {
				return err
			}
			return l.e.Decide(t.Context(), l.ws, item, admin, "adults", "")
		}},
		"try again": {board.Hypotheses, func(l *proofLab, c db.Card, admin uuid.UUID) error {
			l.redo(t, c.ID, l.owner, "Again.")
			l.manualExec(t, "UPDATE agent_run SET infra_failures = $2, retry_after = $3 WHERE card_id = $1 AND status = 'queued'", c.ID, service.ParkLimit, service.HeldUntil)
			l.in(t, func(tx *store.Tx) error {
				return service.HoldForDecision(t.Context(), tx, l.card(t, c.ID), "needs_decision", "machine_failures", "t", time.Now())
			})
			l.ownerLeaves(t)
			var item uuid.UUID
			if err := l.env.Owner.QueryRow(t.Context(), "SELECT id FROM inbox_item WHERE card_id = $1 AND status = 'open' AND cause = 'machine_failures'", c.ID).Scan(&item); err != nil {
				return err
			}
			return l.e.Decide(t.Context(), l.ws, item, admin, "try_again", "")
		}},
	} {
		t.Run(name, func(t *testing.T) {
			l := newProofLab(t)
			// As the built-in Team's, the agents are the workspace's.
			l.manualExec(t, "UPDATE team_agent SET user_id = NULL WHERE pack_id = $1", l.pack.ID)
			admin := l.colleague(t, "admin@lab.org")
			l.manualExec(t, "UPDATE member SET role = 'admin' WHERE user_id = $1", admin)
			rts, err := l.e.AgentRuns.Register(t.Context(), admin, l.ws, "d2", "d2", []string{"claude"}, nil, agent.Platform{})
			if err != nil {
				t.Fatal(err)
			}
			c, _, _ := l.asked(t)
			if name != "answer a question" && name != "try again" {
				l.ownerLeaves(t)
			}
			if err := tc.act(l, c, admin); err != nil {
				t.Fatal(err)
			}
			if got := l.card(t, c.ID); got.OwnerID != admin || got.BoardColumn != tc.column || got.State != board.Working {
				t.Fatalf("%s %s, taken over: %v", got.BoardColumn, got.State, got.OwnerID == admin)
			}
			claims, err := l.e.AgentRuns.Claim(t.Context(), admin, []service.RuntimeRef{{WorkspaceID: l.ws, RuntimeID: rts[0].ID}}, 4, service.ClaimOptions{Proofs: agent.ProofProtocol})
			if err != nil || len(claims) != 1 || claims[0].AgentRun.BoardColumn != tc.column {
				t.Fatalf("%d claimed, %v", len(claims), err)
			}
			if n := l.count(t, "SELECT count(*) FROM agent_run WHERE card_id = $1 AND responsible_user_id = $2 AND status IN ('queued','dispatched','running')", c.ID, l.owner); n != 0 {
				t.Fatalf("%d runs of the person who left", n)
			}
		})
	}
}

func (l *proofLab) ownerLeaves(t *testing.T) {
	t.Helper()
	l.manualExec(t, "DELETE FROM member WHERE workspace_id = $1 AND user_id = $2", l.ws, l.owner)
}

// A message no lead can read any more asks the owner instead of failing on
// every pass.
func TestAProofWithNoLeadForAMessageAsksItsOwner(t *testing.T) {
	l := newProofLab(t)
	c := l.proof(t, nil)
	ref, run := l.start(t, c.ID)
	l.say(t, c, l.owner, "Use induction.")
	l.manualExec(t, "DELETE FROM team_agent WHERE pack_id = $1", l.pack.ID)
	l.accepted(t, ref, run, foundNothing)
	l.at(t, c.ID, board.Grounding, "blocked", 1)
	if n := l.count(t, "SELECT count(*) FROM inbox_item WHERE card_id = $1 AND status = 'open' AND cause = 'could_not_do'", c.ID); n != 1 {
		t.Fatalf("%d Decisions", n)
	}
}

// The proof's page promises this once a person stopped the last run.
func TestAMessageRestartsAProofWhoseRunWasStopped(t *testing.T) {
	for _, column := range []string{board.Grounding, board.Hypotheses, board.Experimentation} {
		l := newProofLab(t)
		var c db.Card
		switch column {
		case board.Grounding:
			c = l.proof(t, nil)
		case board.Hypotheses:
			c = l.proof(t, nil)
			ref, run := l.start(t, c.ID)
			l.accepted(t, ref, run, foundNothing)
		case board.Experimentation:
			c = l.proving(t)
		}
		_, run := l.start(t, c.ID)
		if run.BoardColumn != column {
			t.Fatalf("a run of %s, want %s", run.BoardColumn, column)
		}
		if err := l.e.AgentRuns.Cancel(t.Context(), l.ws, l.owner, run.ID); err != nil {
			t.Fatal(err)
		}
		l.tick(t)
		if q := l.runs(t, c.ID); len(q) != 0 {
			t.Fatalf("%s restarted by itself: %+v", column, q)
		}
		l.composer(t, c, "Go on.", nil)
		l.tick(t)
		if q := l.runs(t, c.ID); len(q) != 1 || q[0].Column != column || !strings.Contains(q[0].Prompt, "Go on.") {
			t.Fatalf("%s after a message: %+v", column, q)
		}
	}
}
