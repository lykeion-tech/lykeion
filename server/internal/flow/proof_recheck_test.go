package flow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"lykeion/server/internal/board"
	"lykeion/server/internal/proof"
	"lykeion/server/internal/records"
	"lykeion/server/internal/service"
	"lykeion/server/internal/store"
	"lykeion/server/pkg/agent"
	db "lykeion/server/pkg/db/generated"
)

const solved = "import Statement\n\ntheorem Lykeion.result : Statement := trivial\n"

func solutionCheck(finished string) records.ProofCheck {
	return records.ProofCheck{Tool: "check_proof", Statement: primes("").Statement, Solution: solved, Accepted: true, Finished: finished, Messages: "⊢ False",
		Steps: []records.ProofStep{{Key: "a", Name: "a", Doc: "First.", Done: true}, {Key: "b", Name: "b", Done: finished != ""}}}
}

// proving is a proof whose statement its owner has approved.
func (l *proofLab) proving(t *testing.T) db.Card {
	t.Helper()
	c, item, _ := l.asked(t)
	if err := l.e.Decide(t.Context(), l.ws, item, l.owner, "approve", ""); err != nil {
		t.Fatal(err)
	}
	return c
}

// round works one round of the Proof stage, whose check says what check does.
func (l *proofLab) round(t *testing.T, card uuid.UUID, check records.ProofCheck) {
	t.Helper()
	ref, run := l.start(t, card)
	if run.BoardColumn != board.Experimentation {
		t.Fatalf("a run of %s", run.BoardColumn)
	}
	l.accepted(t, ref, run, map[string]any{"check": l.check(t, run, check)})
}

// recheck claims and starts the proof's queued recheck on refs.
func (l *proofLab) recheck(t *testing.T, user uuid.UUID, refs ...service.RuntimeRef) (service.RuntimeRef, service.Claimed) {
	t.Helper()
	claims, err := l.e.AgentRuns.Claim(t.Context(), user, refs, 4, service.ClaimOptions{Proofs: agent.ProofProtocol})
	if err != nil {
		t.Fatal(err)
	}
	if len(claims) != 1 || claims[0].AgentRun.Kind != "rerun" || claims[0].ProofRecheck == nil || claims[0].Rerun != nil {
		t.Fatalf("claimed %+v", claims)
	}
	run := claims[0].AgentRun
	ref := service.RuntimeRef{WorkspaceID: l.ws, RuntimeID: *run.RuntimeID, Attempt: run.Attempt}
	if err := l.e.AgentRuns.Start(t.Context(), user, ref, run.ID); err != nil {
		t.Fatal(err)
	}
	return ref, claims[0]
}

func says(verdict string) records.ProofRecheck {
	return records.ProofRecheck{Verdict: verdict, StatementSHA256: records.StatementSHA256(primes("").Statement), SolutionSHA256: records.StatementSHA256(solved)}
}

// verdict works the proof's recheck, which ends in v.
func (l *proofLab) verdict(t *testing.T, v records.ProofRecheck) {
	t.Helper()
	ref, c := l.recheck(t, l.owner, l.refs...)
	if err := l.e.ProofRecheckResult(t.Context(), l.owner, ref, c.AgentRun.ID, v); err != nil {
		t.Fatal(err)
	}
}

// stop is the proof's one open Decision, for cause, and its options.
func (l *proofLab) stop(t *testing.T, card uuid.UUID, cause string, options ...string) db.InboxItem {
	t.Helper()
	var id uuid.UUID
	if err := l.env.Owner.QueryRow(t.Context(), "SELECT id FROM inbox_item WHERE card_id = $1 AND status = 'open' AND cause = $2", card, cause).Scan(&id); err != nil {
		t.Fatalf("no open %s: %v", cause, err)
	}
	if n := l.count(t, "SELECT count(*) FROM inbox_item WHERE card_id = $1 AND status = 'open'", card); n != 1 {
		t.Fatalf("%d open Decisions", n)
	}
	it := l.item(t, id)
	var got []service.Option
	if err := json.Unmarshal(it.Options, &got); err != nil {
		t.Fatal(err)
	}
	var labels []string
	for _, o := range got {
		labels = append(labels, o.ID+" "+o.Label)
	}
	if !slices.Equal(labels, options) {
		t.Fatalf("options %q, want %q", labels, options)
	}
	return it
}

func (l *proofLab) decide(t *testing.T, it db.InboxItem, option, guidance string) {
	t.Helper()
	if err := l.e.Decide(t.Context(), l.ws, it.ID, l.owner, option, guidance); err != nil {
		t.Fatal(err)
	}
}

func (l *proofLab) left(t *testing.T, card uuid.UUID, rounds, timeouts int32, result string) {
	t.Helper()
	if p := l.row(t, card); p.RoundsLeft != rounds || p.RecheckTimeouts != timeouts || p.Result != result {
		t.Fatalf("%d rounds left, %d timeouts, result %q; want %d, %d, %q", p.RoundsLeft, p.RecheckTimeouts, p.Result, rounds, timeouts, result)
	}
}

var stuckOptions = []string{"try_again Keep trying", "redo Change the statement", "close End as not settled"}

func (l *proofLab) stuck(t *testing.T) (db.Card, db.InboxItem) {
	t.Helper()
	c := l.proving(t)
	for range 3 {
		l.round(t, c.ID, solutionCheck(""))
	}
	return c, l.stop(t, c.ID, "proof_stuck", stuckOptions...)
}

// An admin may answer for an owner, but not change the statement.
func TestAStuckProofSaysWhoMayChangeItsStatement(t *testing.T) {
	l := newProofLab(t)
	_, it := l.stuck(t)
	var options []service.Option
	if err := json.Unmarshal(it.Options, &options); err != nil {
		t.Fatal(err)
	}
	for _, o := range options {
		if says := strings.HasSuffix(o.Consequence, " Only the proof's owner can choose this."); says != (o.ID == "redo") {
			t.Errorf("%s: %s", o.ID, o.Consequence)
		}
	}
}

func TestThreeRoundsThenAsk(t *testing.T) {
	l := newProofLab(t)
	c := l.proving(t)
	other := solutionCheck(records.Proved)
	other.Statement = "def Statement : Prop := 1 = 1" // finished, but not the approved text
	refused := solutionCheck(records.Proved)
	refused.Accepted = false
	for i, check := range []records.ProofCheck{solutionCheck(""), other, refused} {
		l.at(t, c.ID, board.Experimentation, board.Working, int32(3+i))
		l.left(t, c.ID, int32(3-i), 0, "")
		if i > 0 && !strings.Contains(l.runs(t, c.ID)[0].Prompt, "without a finished proof") {
			t.Fatalf("round %d isn't told what happened:\n%s", i, l.runs(t, c.ID)[0].Prompt)
		}
		l.round(t, c.ID, check)
	}
	l.at(t, c.ID, board.Experimentation, "blocked", 5)
	l.left(t, c.ID, 0, 0, "")
	it := l.stop(t, c.ID, "proof_stuck", stuckOptions...)
	if !strings.HasPrefix(it.Text, "Proof #") || strings.Contains(it.Text, "study") {
		t.Fatal(it.Text)
	}
	l.tick(t)
	if q := l.runs(t, c.ID); len(q) != 0 {
		t.Fatalf("queued while it waits: %+v", q)
	}
	if n := l.count(t, "SELECT count(*) FROM agent_run WHERE kind = 'rerun'"); n != 0 {
		t.Fatalf("%d rechecks of unfinished proofs", n)
	}
	l.decide(t, it, "close", "")
	l.left(t, c.ID, 0, 0, records.NotSettled)
}

func TestKeepTryingGivesThreeMore(t *testing.T) {
	l := newProofLab(t)
	c, it := l.stuck(t)
	l.decide(t, it, "try_again", "")
	l.at(t, c.ID, board.Experimentation, board.Working, 6)
	l.left(t, c.ID, 3, 0, "")
	for range 3 {
		l.round(t, c.ID, solutionCheck(""))
	}
	l.left(t, c.ID, 0, 0, "")
	// The redo route gives rounds again too, and closes the question.
	l.redo(t, c.ID, l.owner, "Try induction.")
	l.at(t, c.ID, board.Experimentation, board.Working, 9)
	l.left(t, c.ID, 3, 0, "")
	if q := l.runs(t, c.ID); len(q) != 1 || !strings.Contains(q[0].Prompt, "Try induction.") {
		t.Fatalf("%+v", q)
	}
	if n := l.count(t, "SELECT count(*) FROM inbox_item WHERE card_id = $1 AND status = 'open'", c.ID); n != 0 {
		t.Fatalf("%d Decisions still open", n)
	}
}

// Changing the statement stays its owner's alone, also from this Decision.
func TestOnlyTheOwnerChangesTheStatementOfAStuckProof(t *testing.T) {
	l := newProofLab(t)
	c, it := l.stuck(t)
	admin := l.colleague(t, "admin@lab.org")
	l.manualExec(t, "UPDATE member SET role = 'admin' WHERE user_id = $1", admin)
	if err := l.e.Decide(t.Context(), l.ws, it.ID, admin, "redo", "Only odd primes."); !errors.Is(err, ErrNotApprover) {
		t.Fatal(err)
	}
	if p := l.row(t, c.ID); p.Statement == nil {
		t.Fatal("an admin cleared the approval")
	}
	l.stop(t, c.ID, "proof_stuck", stuckOptions...)
	l.decide(t, it, "redo", "Only odd primes.")
	l.at(t, c.ID, board.Hypotheses, board.Working, 6)
	if p := l.row(t, c.ID); p.Statement != nil || p.RoundsLeft != 3 {
		t.Fatalf("%+v", p)
	}
	if q := l.runs(t, c.ID); len(q) != 1 || !strings.Contains(q[0].Prompt, "Only odd primes.") {
		t.Fatalf("%+v", q)
	}
}

func TestRecheckUsesTheStoredText(t *testing.T) {
	l := newProofLab(t)
	c := l.proving(t)
	l.round(t, c.ID, solutionCheck(records.Proved))
	l.at(t, c.ID, board.Validation, board.Working, 4)
	l.left(t, c.ID, 3, 0, "")
	l.tick(t)
	if n := l.count(t, "SELECT count(*) FROM agent_run WHERE card_id = $1 AND board_column = 'validation' AND kind = 'rerun' AND NOT requires_lean_check", c.ID); n != 1 {
		t.Fatalf("%d rechecks", n)
	}
	if n := l.count(t, "SELECT count(*) FROM agent_run WHERE card_id = $1 AND board_column = 'validation' AND kind <> 'rerun'", c.ID); n != 0 {
		t.Fatalf("%d agents in Recheck", n)
	}
	l.manualExec(t, `UPDATE record SET body = body || '{"statement":"def Statement : Prop := True"}' WHERE card_id = $1 AND kind = 'proof_check'`, c.ID)
	_, claim := l.recheck(t, l.owner, l.refs...)
	p := l.row(t, c.ID)
	want := service.ClaimedProofRecheck{Statement: primes("").Statement, StatementSHA256: *p.StatementSha256, Solution: solved, Result: records.Proved,
		LeanVersion: p.LeanVersion, MathlibRevision: p.MathlibRevision, MathlibCommit: p.MathlibCommit}
	if *claim.ProofRecheck != want {
		t.Fatalf("%+v", *claim.ProofRecheck)
	}
	b, _ := json.Marshal(claim.ProofRecheck)
	var keys map[string]any
	if err := json.Unmarshal(b, &keys); err != nil || len(keys) != 7 {
		t.Fatalf("%s", b)
	}
	for _, k := range []string{"statement", "statement_sha256", "solution", "result", "lean_version", "mathlib_revision", "mathlib_commit"} {
		if _, ok := keys[k]; !ok {
			t.Errorf("no %s in %s", k, b)
		}
	}
}

func TestOnlyAnAcceptedRecheckProves(t *testing.T) {
	type env struct {
		l    *proofLab
		card uuid.UUID
		ref  service.RuntimeRef
		run  uuid.UUID
	}
	report := func(x env, v records.ProofRecheck) error {
		return x.l.e.ProofRecheckResult(t.Context(), x.l.owner, x.ref, x.run, v)
	}
	for name, tc := range map[string]struct {
		act  func(x env) error
		want error
	}{
		"another statement's hash": {func(x env) error {
			v := says("accepted")
			v.StatementSHA256 = records.StatementSHA256("def Statement : Prop := True")
			return report(x, v)
		}, service.ErrConflict},
		"another solution's hash": {func(x env) error {
			v := says("accepted")
			v.SolutionSHA256 = records.StatementSHA256("import Statement\n")
			return report(x, v)
		}, service.ErrConflict},
		"no hashes": {func(x env) error { return report(x, records.ProofRecheck{Verdict: "accepted"}) }, service.ErrConflict},
		"an old round": {func(x env) error {
			x.l.manualExec(t, "UPDATE card SET round = round + 1 WHERE id = $1", x.card)
			return report(x, says("accepted"))
		}, service.ErrConflict},
		"another stage": {func(x env) error {
			x.l.manualExec(t, "UPDATE card SET board_column = 'experimentation' WHERE id = $1", x.card)
			return report(x, says("accepted"))
		}, service.ErrConflict},
		"another attempt": {func(x env) error {
			x.ref.Attempt++
			return report(x, says("accepted"))
		}, service.ErrConflict},
		"an attempt that hasn't started": {func(x env) error {
			x.l.manualExec(t, "UPDATE agent_run SET status = 'dispatched' WHERE id = $1", x.run)
			return report(x, says("accepted"))
		}, service.ErrConflict},
		"another machine": {func(x env) error {
			x.ref.RuntimeID = x.l.register(t, "d2", "claude")["claude"]
			return report(x, says("accepted"))
		}, service.ErrNotYours},
		"another person": {func(x env) error {
			return x.l.e.ProofRecheckResult(t.Context(), x.l.colleague(t, "b@lab.org"), x.ref, x.run, says("accepted"))
		}, service.ErrNotYours},
		"a changed statement": {func(x env) error {
			if err := x.l.e.ChangeStatement(t.Context(), x.l.ws, x.card, x.l.owner, "Only odd primes."); err != nil {
				t.Fatal(err)
			}
			return report(x, says("accepted"))
		}, service.ErrConflict},
		"another stored text": {func(x env) error {
			x.l.manualExec(t, "UPDATE proof SET statement = 'def Statement : Prop := True' WHERE card_id = $1", x.card)
			return report(x, says("accepted"))
		}, service.ErrConflict},
		"a proof that was parked": {func(x env) error {
			x.l.manualExec(t, "UPDATE card SET state = 'blocked', block_kind = 'parked' WHERE id = $1", x.card)
			return report(x, says("accepted"))
		}, service.ErrConflict},
		"no such verdict": {func(x env) error {
			err := report(x, says("proved"))
			var invalid service.Invalid
			if !errors.As(err, &invalid) {
				t.Errorf("%v", err)
			}
			return nil
		}, nil},
		"a second result": {func(x env) error {
			v := says("rejected")
			v.Reason = "kernel"
			if err := report(x, v); err != nil {
				t.Fatal(err)
			}
			return report(x, says("accepted"))
		}, service.ErrConflict},
		"a study's result": {func(x env) error {
			return x.l.e.RerunResult(t.Context(), x.l.owner, x.ref, x.run, RerunResult{Steps: []RerunStepResult{{Key: "check:1", Output: "Lean check: accepted\n"}}})
		}, service.ErrNotYours},
		"an ordinary end": {func(x env) error {
			_, err := x.l.e.AgentRuns.Complete(t.Context(), x.l.owner, x.ref, x.run, service.Report{})
			x.l.tick(t)
			x.l.stop(t, x.card, "recheck_timeout", "try_again Try again", "faster_proof Ask for a different proof", "park Park")
			return err
		}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			l := newProofLab(t)
			c := l.proving(t)
			l.round(t, c.ID, solutionCheck(records.Proved))
			ref, claim := l.recheck(t, l.owner, l.refs...)
			if err := tc.act(env{l, c.ID, ref, claim.AgentRun.ID}); !errors.Is(err, tc.want) {
				t.Fatalf("%v, want %v", err, tc.want)
			}
			l.tick(t)
			if p := l.row(t, c.ID); p.Result != "" {
				t.Fatalf("result %q", p.Result)
			}
			if n := l.count(t, "SELECT count(*) FROM record WHERE card_id = $1 AND kind = 'proof_recheck' AND body->>'verdict' = 'accepted'", c.ID); n != 0 {
				t.Fatalf("%d accepted rechecks", n)
			}
			if got := l.inbox(t, c.ID, "done"); len(got) != 0 {
				t.Fatalf("the owner was told %q", got)
			}
		})
	}

	l := newProofLab(t)
	c := l.proving(t)
	l.round(t, c.ID, solutionCheck(records.Proved))
	ref, claim := l.recheck(t, l.owner, l.refs...)
	v := says("accepted")
	v.Used, v.Messages = []string{"b", "made up"}, "fine\x00"
	if err := l.e.ProofRecheckResult(t.Context(), l.owner, ref, claim.AgentRun.ID, v); err != nil {
		t.Fatal(err)
	}
	proved := func() {
		t.Helper()
		l.left(t, c.ID, 3, 0, records.Proved)
		if got := l.at(t, c.ID, board.Validation, board.Done, 4); got.Ending != "" {
			t.Fatal(got.Ending)
		}
		if got := l.inbox(t, c.ID, "done"); !slices.Equal(got, []string{"Proved: Infinitely many primes"}) {
			t.Fatalf("the owner was told %q", got)
		}
		if n := l.count(t, "SELECT (SELECT count(*) FROM report_build) + (SELECT count(*) FROM agent_run WHERE status IN ('queued','dispatched','running'))"); n != 0 {
			t.Fatalf("%d reports or runs", n)
		}
	}
	proved()
	var used, run string
	if err := l.env.Owner.QueryRow(t.Context(), "SELECT body->>'used', agent_run_id::text FROM record WHERE card_id = $1 AND kind = 'proof_recheck'", c.ID).Scan(&used, &run); err != nil || used != `["b"]` || run != claim.AgentRun.ID.String() {
		t.Fatalf("%s %s %v", used, run, err)
	}
	// Nothing changes a result.
	rejected := says("rejected")
	for name, err := range map[string]error{
		"a second result":  l.e.ProofRecheckResult(t.Context(), l.owner, ref, claim.AgentRun.ID, rejected),
		"change statement": l.e.ChangeStatement(t.Context(), l.ws, c.ID, l.owner, "x"),
	} {
		if !errors.Is(err, service.ErrConflict) && !errors.Is(err, ErrNotWaiting) {
			t.Errorf("%s: %v", name, err)
		}
	}
	l.redo(t, c.ID, l.owner, "Again.")
	l.tick(t)
	proved()
}

// A result kept before the daemon heard back is not recorded twice when it is
// sent again.
func TestARecheckResultIsKeptOnce(t *testing.T) {
	l := newProofLab(t)
	c := l.proving(t)
	l.round(t, c.ID, solutionCheck(records.Proved))
	ref, claim := l.recheck(t, l.owner, l.refs...)
	if _, err := l.e.keepRecheck(t.Context(), l.owner, ref, claim.AgentRun.ID, says("accepted")); err != nil {
		t.Fatal(err)
	}
	if err := l.e.ProofRecheckResult(t.Context(), l.owner, ref, claim.AgentRun.ID, says("accepted")); err != nil {
		t.Fatal(err)
	}
	l.left(t, c.ID, 3, 0, records.Proved)
	if n := l.count(t, "SELECT count(*) FROM record WHERE card_id = $1 AND kind = 'proof_recheck'", c.ID); n != 1 {
		t.Fatalf("%d records", n)
	}
	if got := l.latestRun(t, c.ID, "rerun").Status; got != "completed" {
		t.Fatal(got)
	}
}

func TestDisproofIsRecorded(t *testing.T) {
	l := newProofLab(t)
	c := l.proving(t)
	l.round(t, c.ID, solutionCheck(records.Disproved))
	l.verdict(t, says("accepted"))
	l.left(t, c.ID, 3, 0, records.Disproved)
	if got := l.inbox(t, c.ID, "done"); !slices.Equal(got, []string{"Disproved: Infinitely many primes"}) {
		t.Fatalf("the owner was told %q", got)
	}
}

func TestRejectionReturnsToProof(t *testing.T) {
	l := newProofLab(t)
	c := l.proving(t)
	for i, r := range []struct{ reason, words string }{
		{"different_statement", "it has no final theorem that states exactly what was approved"},
		{"axiom", "an axiom that is not allowed"},
		{"kernel", "checkers did not accept it"},
	} {
		l.round(t, c.ID, solutionCheck(records.Proved))
		v := says("rejected")
		v.Reason, v.Messages = r.reason, "error: 'odd' is illegal"
		l.verdict(t, v)
		l.left(t, c.ID, int32(2-i), 0, "")
		if i == 2 {
			if text := l.stop(t, c.ID, "proof_stuck", stuckOptions...).Text; !strings.Contains(text, r.words) {
				t.Fatal(text)
			}
			l.at(t, c.ID, board.Experimentation, "blocked", int32(4+2*i))
			break
		}
		l.at(t, c.ID, board.Experimentation, board.Working, int32(5+2*i))
		q := l.runs(t, c.ID)
		if len(q) != 1 || q[0].Role != "leader" || !strings.Contains(q[0].Prompt, r.words) || !strings.Contains(q[0].Prompt, "'odd' is illegal") {
			t.Fatalf("%+v", q)
		}
	}
}

func TestTimeoutsAreNeverRejections(t *testing.T) {
	l := newProofLab(t)
	c := l.proving(t)
	l.round(t, c.ID, solutionCheck(records.Proved))
	options := []string{"try_again Try again", "faster_proof Ask for a proof that checks faster", "park Park"}
	l.verdict(t, says("timeout"))
	l.at(t, c.ID, board.Validation, board.Working, 5)
	l.left(t, c.ID, 3, 1, "")
	l.verdict(t, says("timeout"))
	l.at(t, c.ID, board.Validation, "blocked", 5)
	l.left(t, c.ID, 3, 2, "")
	it := l.stop(t, c.ID, "recheck_timeout", options...)
	if !strings.HasPrefix(it.Text, "The check ran out of time on this machine") || strings.Contains(it.Text, "reject") {
		t.Fatal(it.Text)
	}
	l.decide(t, it, "try_again", "")
	l.at(t, c.ID, board.Validation, board.Working, 6)
	l.left(t, c.ID, 3, 0, "")
	l.verdict(t, says("timeout"))
	l.verdict(t, says("timeout"))
	l.decide(t, l.stop(t, c.ID, "recheck_timeout", options...), "faster_proof", "")
	l.at(t, c.ID, board.Experimentation, board.Working, 8)
	l.left(t, c.ID, 3, 0, "")
	if q := l.runs(t, c.ID); len(q) != 1 || !strings.Contains(q[0].Prompt, "checks faster") || !strings.Contains(q[0].Prompt, "ran out of time on this machine") {
		t.Fatalf("%+v", q)
	}

	// Lean's extra checker can't read some proofs, on any machine.
	l.round(t, c.ID, solutionCheck(records.Proved))
	l.verdict(t, says("unreplayable"))
	it = l.stop(t, c.ID, "recheck_timeout", "faster_proof Ask for a different proof", "park Park")
	if it.Text != "Lean's extra checker can't read this proof, so it could not be rechecked." {
		t.Fatal(it.Text)
	}
	l.left(t, c.ID, 3, 0, "")
	l.decide(t, it, "faster_proof", "Avoid strings.")
	l.at(t, c.ID, board.Experimentation, board.Working, 10)
	if q := l.runs(t, c.ID); len(q) != 1 || !strings.Contains(q[0].Prompt, "Avoid strings.") {
		t.Fatalf("%+v", q)
	}

	// Parked, it goes on when its owner asks for more work.
	l.round(t, c.ID, solutionCheck(records.Proved))
	l.verdict(t, says("unreplayable"))
	l.decide(t, l.stop(t, c.ID, "recheck_timeout", "faster_proof Ask for a different proof", "park Park"), "park", "")
	l.tick(t)
	if got := l.at(t, c.ID, board.Validation, "blocked", 11); got.BlockKind != "parked" || len(l.runs(t, c.ID)) != 0 {
		t.Fatalf("%q", got.BlockKind)
	}
	l.redo(t, c.ID, l.owner, "No strings.")
	l.at(t, c.ID, board.Experimentation, board.Working, 12)
	if q := l.runs(t, c.ID); len(q) != 1 || q[0].Role != "leader" || !strings.Contains(q[0].Prompt, "No strings.") {
		t.Fatalf("%+v", q)
	}

	// Each proof has its own retry: one that ran out of time says nothing of the next.
	l = newProofLab(t)
	c = l.proving(t)
	l.round(t, c.ID, solutionCheck(records.Proved))
	l.verdict(t, says("timeout"))
	rejected := says("rejected")
	rejected.Reason = "kernel"
	l.verdict(t, rejected)
	l.left(t, c.ID, 2, 0, "")
	l.round(t, c.ID, solutionCheck(records.Proved))
	l.verdict(t, says("timeout"))
	if got := l.at(t, c.ID, board.Validation, board.Working, 8); got.BlockKind != "" {
		t.Fatal(got.BlockKind)
	}
	l.left(t, c.ID, 2, 1, "")
}

// The next agents read why the recheck gave no verdict, whatever it was.
func TestADifferentProofIsToldWhatWentWrong(t *testing.T) {
	l := newProofLab(t)
	c := l.proving(t)
	l.round(t, c.ID, solutionCheck(records.Proved))
	ref, claim := l.recheck(t, l.owner, l.refs...)
	if _, err := l.e.AgentRuns.Fail(t.Context(), l.owner, ref, claim.AgentRun.ID, service.Report{FailureReason: "agent_error", Error: "the export is over the limit"}); err != nil {
		t.Fatal(err)
	}
	l.tick(t)
	l.decide(t, l.stop(t, c.ID, "recheck_timeout", "try_again Try again", "faster_proof Ask for a different proof", "park Park"), "faster_proof", "")
	q := l.runs(t, c.ID)
	if len(q) != 1 || !strings.Contains(q[0].Prompt, "the export is over the limit") || strings.Contains(q[0].Prompt, "ran out of time") || strings.Contains(q[0].Prompt, "could not read the proof") {
		t.Fatalf("%+v", q)
	}
}

func TestMachineFailuresUseNoRound(t *testing.T) {
	l := newProofLab(t)
	c := l.proving(t)
	l.round(t, c.ID, solutionCheck(records.Proved))
	ref, claim := l.recheck(t, l.owner, l.refs...)
	// The machine sleeps in the middle, and another one does the work.
	l.manualExec(t, "UPDATE runtime SET last_seen_at = now() - interval '5 minutes' WHERE id = $1", ref.RuntimeID)
	if err := l.e.AgentRuns.Sweep(t.Context()); err != nil {
		t.Fatal(err)
	}
	l.at(t, c.ID, board.Validation, board.Working, 4)
	l.left(t, c.ID, 3, 0, "")
	// Awake before anyone else took it: its result is refused, and the end it
	// then reports is taken, so it stops sending.
	l.manualExec(t, "UPDATE runtime SET status = 'online', last_seen_at = now() WHERE id = $1", ref.RuntimeID)
	if err := l.e.ProofRecheckResult(t.Context(), l.owner, ref, claim.AgentRun.ID, says("accepted")); !errors.Is(err, service.ErrNotYours) {
		t.Fatal(err)
	}
	if _, err := l.e.AgentRuns.Fail(t.Context(), l.owner, ref, claim.AgentRun.ID, service.Report{FailureReason: "agent_error", Error: "x"}); err != nil {
		t.Fatal(err)
	}
	l.left(t, c.ID, 3, 0, "")
	l.manualExec(t, "UPDATE agent_run SET retry_after = NULL WHERE card_id = $1", c.ID)
	second := service.RuntimeRef{WorkspaceID: l.ws, RuntimeID: l.register(t, "d2", "claude")["claude"]}
	next, again := l.recheck(t, l.owner, second)
	if again.AgentRun.ID != claim.AgentRun.ID || next.Attempt != ref.Attempt+1 {
		t.Fatalf("%+v", next)
	}
	l.manualExec(t, "UPDATE runtime SET status = 'online', last_seen_at = now()")
	if err := l.e.ProofRecheckResult(t.Context(), l.owner, ref, claim.AgentRun.ID, says("accepted")); !errors.Is(err, service.ErrConflict) {
		t.Fatalf("the first machine woke up: %v", err)
	}
	l.left(t, c.ID, 3, 0, "")
	if err := l.e.ProofRecheckResult(t.Context(), l.owner, next, claim.AgentRun.ID, says("accepted")); err != nil {
		t.Fatal(err)
	}
	l.left(t, c.ID, 3, 0, records.Proved)
}

// A proof that breaks every machine it is rechecked on is parked, and its
// owner hears why.
func TestARecheckThatKeepsFailingIsParked(t *testing.T) {
	l := newProofLab(t)
	c := l.proving(t)
	l.round(t, c.ID, solutionCheck(records.Proved))
	fail := func(detail string) {
		t.Helper()
		for range service.ParkLimit {
			ref, claim := l.recheck(t, l.owner, l.refs...)
			if _, err := l.e.AgentRuns.Fail(t.Context(), l.owner, ref, claim.AgentRun.ID, service.Report{FailureReason: "runtime_offline", Error: detail}); err != nil {
				t.Fatal(err)
			}
			l.manualExec(t, "UPDATE agent_run SET retry_after = NULL WHERE card_id = $1 AND retry_after <> $2", c.ID, service.HeldUntil)
			l.tick(t)
		}
	}
	fail("the checker was killed")
	if claims, err := l.e.AgentRuns.Claim(t.Context(), l.owner, l.refs, 4, service.ClaimOptions{Proofs: agent.ProofProtocol}); err != nil || len(claims) != 0 {
		t.Fatalf("%d claimed once parked, %v", len(claims), err)
	}
	it := l.stop(t, c.ID, "machine_failures", "try_again Try again", "park Park")
	if !strings.Contains(it.Text, "the checker was killed") {
		t.Fatal(it.Text)
	}
	l.left(t, c.ID, 3, 0, "")
	l.decide(t, it, "try_again", "")
	fail("again")
	l.decide(t, l.stop(t, c.ID, "machine_failures", "try_again Try again", "park Park"), "park", "")
	l.left(t, c.ID, 3, 0, "")
}

// An admin who takes over a proof in Recheck has its check run on their machine.
func TestWhoeverTakesOverARecheckRunsIt(t *testing.T) {
	for _, cause := range []string{"machine_failures", "recheck_timeout"} {
		l := newProofLab(t)
		l.manualExec(t, "UPDATE team_agent SET user_id = NULL WHERE pack_id = $1", l.pack.ID)
		admin := l.colleague(t, "admin@lab.org")
		l.manualExec(t, "UPDATE member SET role = 'admin' WHERE user_id = $1", admin)
		rts, err := l.e.AgentRuns.Register(t.Context(), admin, l.ws, "d2", "d2", []string{"claude"}, nil, agent.Platform{})
		if err != nil {
			t.Fatal(err)
		}
		c := l.proving(t)
		l.round(t, c.ID, solutionCheck(records.Proved))
		if cause == "recheck_timeout" {
			l.verdict(t, says("timeout"))
			l.verdict(t, says("timeout"))
		} else {
			l.manualExec(t, "UPDATE agent_run SET infra_failures = $2, retry_after = $3 WHERE card_id = $1 AND status = 'queued'", c.ID, service.ParkLimit, service.HeldUntil)
			l.in(t, func(tx *store.Tx) error {
				return service.HoldForDecision(t.Context(), tx, l.card(t, c.ID), "needs_decision", "machine_failures", "t", time.Now())
			})
		}
		l.ownerLeaves(t)
		var item uuid.UUID
		if err := l.env.Owner.QueryRow(t.Context(), "SELECT id FROM inbox_item WHERE card_id = $1 AND status = 'open' AND cause = $2", c.ID, cause).Scan(&item); err != nil {
			t.Fatal(err)
		}
		if err := l.e.Decide(t.Context(), l.ws, item, admin, "try_again", ""); err != nil {
			t.Fatal(err)
		}
		ref, claim := l.recheck(t, admin, service.RuntimeRef{WorkspaceID: l.ws, RuntimeID: rts[0].ID})
		if err := l.e.ProofRecheckResult(t.Context(), admin, ref, claim.AgentRun.ID, says("accepted")); err != nil {
			t.Fatal(err)
		}
		l.left(t, c.ID, 3, 0, records.Proved)
		if got := l.card(t, c.ID); got.OwnerID != admin {
			t.Fatalf("%s: not the admin's", cause)
		}
	}
}

// The steps a result shows are those of the solution that was rechecked.
func TestAResultShowsTheRecheckedSteps(t *testing.T) {
	l := newProofLab(t)
	c := l.proving(t)
	l.round(t, c.ID, solutionCheck(records.Proved))
	v := says("accepted")
	v.Used = []string{"a"}
	l.verdict(t, v)
	later := solutionCheck("")
	later.Solution, later.Steps = "import Statement\n", []records.ProofStep{{Key: "z", Name: "z"}}
	l.check(t, l.latestRun(t, c.ID, "leader"), later)
	l.in(t, func(tx *store.Tx) error {
		rows, err := tx.Q.ProofRows(t.Context(), db.ProofRowsParams{WorkspaceID: l.ws, CardID: &c.ID})
		if err != nil {
			return err
		}
		got, err := proof.Load(t.Context(), tx, rows[0], nil, l.owner)
		if err != nil {
			return err
		}
		if len(got.Steps) != 2 || !got.Steps[0].Used || got.Steps[1].Used || got.Recheck == nil || got.Status != "proved" {
			t.Errorf("%+v", got)
		}
		return nil
	})
}

// page is the proof as its owner reads it, and how many proof_check records it took.
func (l *proofLab) page(t *testing.T, card uuid.UUID) (v proof.View, checks int) {
	t.Helper()
	l.in(t, func(tx *store.Tx) error {
		row, open, err := proof.Current(t.Context(), tx, card)
		if err != nil {
			return err
		}
		if v, err = proof.Load(t.Context(), tx, row, open, l.owner); err != nil {
			return err
		}
		recs, err := tx.Q.ProofRecords(t.Context(), db.ProofRecordsParams{WorkspaceID: l.ws, CardID: card})
		for _, r := range recs {
			if r.Kind == "proof_check" {
				checks++
			}
		}
		return err
	})
	return v, checks
}

// A page reads the few checks it shows, however many there are.
func TestAPageReadsOnlyTheChecksItShows(t *testing.T) {
	l := newProofLab(t)
	c, item, asked := l.asked(t)
	lead := l.latestRun(t, c.ID, "leader")
	version := func(n int, builds bool) records.ProofCheck {
		k := solutionCheck("")
		k.Solution = fmt.Sprintf("%s-- %d\n", solved, n)
		k.Steps[0].Name = fmt.Sprint(n)
		if !builds {
			k.Accepted, k.Steps, k.Messages = false, nil, fmt.Sprint("error ", n)
		}
		return k
	}

	// A newer check is the one shown, though the Decision names another.
	newer := l.check(t, lead, primes("Again."))
	if v, n := l.page(t, c.ID); v.Check == nil || v.Check.Key != newer || v.Check.Assumptions != "" || n != 1 {
		t.Fatalf("the newer statement: %+v, %d checks", v.Check, n)
	}
	l.manualExec(t, "DELETE FROM record WHERE card_id = $1 AND key = $2", c.ID, newer)
	if v, _ := l.page(t, c.ID); v.Check == nil || v.Check.Key != asked || v.Check.Assumptions != "none" {
		t.Fatalf("the statement asked about: %+v", v.Check)
	}
	if err := l.e.Decide(t.Context(), l.ws, item, l.owner, "approve", ""); err != nil {
		t.Fatal(err)
	}

	lead = l.latestRun(t, c.ID, "leader")
	for n := range 20 {
		l.check(t, lead, version(n, true))
	}
	v, n := l.page(t, c.ID)
	if v.Check == nil || v.Check.Key != asked || len(v.Steps) != 2 || v.Steps[0].Name != "19" || v.Refused != nil || n != 2 {
		t.Fatalf("the newest builds: %+v, %d checks", v, n)
	}
	for n := range 20 {
		l.check(t, lead, version(20+n, false))
	}
	v, n = l.page(t, c.ID)
	if len(v.Steps) != 2 || v.Steps[0].Name != "19" || v.Refused == nil || v.Refused.Messages != "error 39" || n != 3 {
		t.Fatalf("the newest doesn't build: %+v, %d checks", v, n)
	}
	// One that is accepted builds, though an old daemon listed no steps.
	stepless := version(40, true)
	stepless.Steps = nil
	l.check(t, lead, stepless)
	if v, n = l.page(t, c.ID); len(v.Steps) != 0 || v.Refused != nil || v.SolutionSHA256 != records.StatementSHA256(stepless.Solution) || n != 2 {
		t.Fatalf("accepted with no steps: %+v, %d checks", v, n)
	}

	l.round(t, c.ID, solutionCheck(records.Proved))
	l.verdict(t, says("accepted"))
	for n := range 20 {
		l.check(t, lead, version(50+n, n < 10))
	}
	v, n = l.page(t, c.ID)
	if v.Solution != solved || v.SolutionSHA256 != records.StatementSHA256(solved) || len(v.Steps) != 2 || v.Steps[0].Name != "a" || v.Refused != nil || n != 4 {
		t.Fatalf("a check after the result: %+v, %d checks", v, n)
	}
	files, err := proof.Project(l.row(t, c.ID), v.Solution)
	if err != nil || files["Solution.lean"] != solved {
		t.Fatalf("the download: %q, %v", files["Solution.lean"], err)
	}
}

// Work on an older statement is no work on the one approved since.
func TestAChangedStatementLeavesOlderSolutionsOut(t *testing.T) {
	l := newProofLab(t)
	c := l.proving(t)
	l.check(t, l.latestRun(t, c.ID, "leader"), solutionCheck(""))
	if v, n := l.page(t, c.ID); len(v.Steps) != 2 || n != 2 {
		t.Fatalf("%+v, %d checks", v, n)
	}
	if err := l.e.ChangeStatement(t.Context(), l.ws, c.ID, l.owner, "About odd primes."); err != nil {
		t.Fatal(err)
	}
	if v, n := l.page(t, c.ID); v.Approval != nil || len(v.Steps) != 0 || len(v.History) != 1 || n != 1 {
		t.Fatalf("while it changes: %+v, %d checks", v, n)
	}
	item, check := l.state(t, c.ID, "Odd ones.")
	if err := l.e.Decide(t.Context(), l.ws, item, l.owner, "approve", ""); err != nil {
		t.Fatal(err)
	}
	if v, n := l.page(t, c.ID); v.Approval == nil || v.Check.Key != check || len(v.Steps) != 0 || v.SolutionSHA256 != "" || len(v.History) != 2 || n != 1 {
		t.Fatalf("once it changed: %+v, %d checks", v, n)
	}
}

// A result and a change of the statement at once: whichever is second is refused.
func TestResultAndChangeRace(t *testing.T) {
	l := newProofLab(t)
	for range 8 {
		c := l.proving(t)
		l.round(t, c.ID, solutionCheck(records.Proved))
		ref, claim := l.recheck(t, l.owner, l.refs...)
		var wg sync.WaitGroup
		var result, changed error
		wg.Go(func() {
			result = l.e.ProofRecheckResult(context.Background(), l.owner, ref, claim.AgentRun.ID, says("accepted"))
		})
		wg.Go(func() { changed = l.e.ChangeStatement(context.Background(), l.ws, c.ID, l.owner, "Again.") })
		wg.Wait()
		p := l.row(t, c.ID)
		switch {
		case result == nil && errors.Is(changed, ErrNotWaiting) && p.Result == records.Proved && p.Statement != nil:
		case errors.Is(result, service.ErrConflict) && changed == nil && p.Result == "" && p.Statement == nil:
		default:
			t.Fatalf("result %v, change %v, %q", result, changed, p.Result)
		}
		l.manualExec(t, "DELETE FROM card WHERE id = $1", c.ID)
	}
}
