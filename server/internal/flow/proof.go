package flow

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"lykeion/server/internal/board"
	"lykeion/server/internal/fence"
	"lykeion/server/internal/handin"
	"lykeion/server/internal/proof"
	"lykeion/server/internal/records"
	"lykeion/server/internal/service"
	"lykeion/server/internal/store"
	db "lykeion/server/pkg/db/generated"
)

// proofStages names the columns of a proof.
var proofStages = map[string]string{board.Grounding: "Background", board.Hypotheses: "Statement", board.Experimentation: "Proof", board.Validation: "Recheck"}

// noun is what people call the card.
func noun(c db.Card) string {
	if c.Kind == "proof" {
		return "proof"
	}
	return "study"
}

func couldNotDo(c db.Card, reason string) string {
	if c.Kind == "proof" {
		return fmt.Sprintf("Proof #%d: the agent could not do the %s stage: %s", c.Number, proofStages[c.BoardColumn], reason)
	}
	return couldNotDoText(c.Number, reason)
}

// cantStart says why no lead can work the card, in the card's own words.
func cantStart(c db.Card, err error) string {
	if c.Kind == "proof" {
		return "its Team or agent is no longer available"
	}
	return err.Error()
}

// advanceProof is Advance for a proof, under the same locks. A proof is never
// scored: Lean checks its files, its owner approves the statement, and Jev, the
// auditor and reports stay out of it.
func (e *Engine) advanceProof(ctx context.Context, tx *store.Tx, c db.Card, runs []db.AgentRun) error {
	if c.BoardColumn == board.Validation {
		return e.advanceRecheck(ctx, tx, c, runs)
	}
	if len(runs) == 0 {
		return e.startProof(ctx, tx, c)
	}
	if resuming, err := e.continueDelegation(ctx, tx, c, runs); err != nil || resuming {
		return e.orAskOwner(ctx, tx, c, err)
	}
	if pending, err := e.followUp(ctx, tx, c, runs); err != nil || pending {
		return e.orAskOwner(ctx, tx, c, err)
	}
	_, done, err := roundSummary(ctx, tx, c)
	if err != nil || !done || slices.ContainsFunc(runs, func(r db.AgentRun) bool { return inFlight(r.Status) }) {
		return err
	}
	switch c.BoardColumn {
	case board.Grounding:
		if c, err = moveProof(ctx, tx, c, board.Hypotheses, ""); err != nil {
			return err
		}
		return e.startProof(ctx, tx, c)
	case board.Hypotheses:
		return e.askApproval(ctx, tx, c, currentLeadRuns(runs)[0])
	}
	r, err := tx.Q.ProofSolution(ctx, db.ProofSolutionParams{WorkspaceID: tx.WS, CardID: c.ID})
	if errors.Is(err, pgx.ErrNoRows) || err == nil && r.HandedIn != c.Round {
		if c, err = e.useRound(ctx, tx, c, "The last round ended without a finished proof of the approved statement or its negation.", ""); err != nil || !working(c) {
			return err
		}
		return e.startProof(ctx, tx, c)
	}
	if err != nil {
		return err
	}
	if c, err = moveProof(ctx, tx, c, board.Validation, ""); err != nil {
		return err
	}
	return e.advanceRecheck(ctx, tx, c, nil)
}

// advanceRecheck queues the round's recheck, which no agent takes part in. A
// recheck withdrawn from its machine is queued again; one that ended without a
// verdict would end so again, so the proof's owner is asked.
func (e *Engine) advanceRecheck(ctx context.Context, tx *store.Tx, c db.Card, runs []db.AgentRun) error {
	if len(runs) == 0 || runs[len(runs)-1].Status == "cancelled" || accessInterrupted(runs[len(runs)-1]) {
		// No requires_lean_check: a claim of any proof's run needs a daemon that works proofs.
		_, err := e.AgentRuns.EnqueueRerun(ctx, tx, c.OwnerID, c.ID, c.Round, false, false, false)
		return err
	}
	last := runs[len(runs)-1]
	if inFlight(last.Status) {
		return nil
	}
	detail, _ := Excerpt(oneLine(last.Error), 300)
	if detail == "" {
		detail = "its run ended without a result"
	}
	return e.holdRecheck(ctx, tx, c, fmt.Sprintf("Proof #%d could not be rechecked: %s.", c.Number, detail), "Ask for a different proof", true)
}

// useRound takes one round of the Proof stage from c and starts the next with
// what went wrong in its note, or asks the owner when that was the last.
// messages are Lean's.
func (e *Engine) useRound(ctx context.Context, tx *store.Tx, c db.Card, why, messages string) (db.Card, error) {
	left, err := tx.Q.UseProofRound(ctx, db.UseProofRoundParams{WorkspaceID: tx.WS, CardID: c.ID})
	if err != nil {
		return c, err
	}
	note := why + " Go on from the last file and its messages."
	if messages != "" {
		text, _ := Excerpt(messages, 8000)
		note += "\n\n" + fence.Untrusted("What Lean said", text)
	}
	if left > 0 {
		return moveProof(ctx, tx, c, board.Experimentation, note)
	}
	c.BoardColumn, c.HandoffNote = board.Experimentation, note
	text := fmt.Sprintf("Proof #%d has used its rounds of the Proof stage without being settled. %s Choose what happens next.", c.Number, why)
	return e.holdProof(ctx, tx, c, func() error { return service.HoldForRounds(ctx, tx, c, text, e.now()) })
}

func (e *Engine) holdRecheck(ctx context.Context, tx *store.Tx, c db.Card, text, instead string, again bool) error {
	_, err := e.holdProof(ctx, tx, c, func() error { return service.HoldForRecheck(ctx, tx, c, text, instead, again, e.now()) })
	return err
}

// holdProof blocks c on the Decision that ask raises.
func (e *Engine) holdProof(ctx context.Context, tx *store.Tx, c db.Card, ask func() error) (db.Card, error) {
	c.State, c.BlockKind = "blocked", ""
	if err := tx.Q.SaveCardFlow(ctx, db.SaveCardFlowParams{ID: c.ID, WorkspaceID: tx.WS, BoardColumn: c.BoardColumn, State: c.State,
		Round: c.Round, Redos: c.Redos, HandoffNote: c.HandoffNote}); err != nil {
		return c, err
	}
	if err := ask(); err != nil {
		return c, err
	}
	if err := tx.Emit(ctx, "inbox.created", &c.ID, store.System, map[string]any{"card_id": c.ID}); err != nil {
		return c, err
	}
	return c, emitSteered(ctx, tx, c.ID, store.System)
}

// moveProof starts a new round of column and tells the board.
func moveProof(ctx context.Context, tx *store.Tx, c db.Card, column, note string) (db.Card, error) {
	c.BoardColumn, c.State, c.BlockKind, c.Round, c.Redos, c.HandoffNote = column, board.Working, "", c.Round+1, 0, note
	if err := tx.Q.SaveCardFlow(ctx, db.SaveCardFlowParams{ID: c.ID, WorkspaceID: tx.WS, BoardColumn: c.BoardColumn, State: c.State,
		Round: c.Round, Redos: c.Redos, HandoffNote: c.HandoffNote}); err != nil {
		return c, err
	}
	return c, emitSteered(ctx, tx, c.ID, store.System)
}

func (e *Engine) startProof(ctx context.Context, tx *store.Tx, c db.Card) error {
	return e.orAskOwner(ctx, tx, c, e.Start(ctx, tx, c))
}

// orAskOwner tells the proof's owner when err is that no lead can work it.
func (e *Engine) orAskOwner(ctx context.Context, tx *store.Tx, c db.Card, err error) error {
	if errors.Is(err, ErrPackUnavailable) || errors.Is(err, errNoAgent) {
		return e.askOwner(ctx, tx, c, cantStart(c, err))
	}
	return err
}

// statementCheck is the latest check of the statement in the proof's round.
func statementCheck(ctx context.Context, tx *store.Tx, c db.Card) (string, records.ProofCheck, error) {
	recs, err := tx.Q.CardKindRecords(ctx, db.CardKindRecordsParams{WorkspaceID: tx.WS, CardID: c.ID, Kind: "proof_check"})
	key, check := handin.LatestCheck(recs, c.Round, "check_statement")
	return key, check, err
}

// askApproval puts the statement its lead handed in to the proof's owner.
func (e *Engine) askApproval(ctx context.Context, tx *store.Tx, c db.Card, lead db.AgentRun) error {
	h, _, err := runHandIn(ctx, tx, lead)
	if err != nil {
		return err
	}
	key, check, err := statementCheck(ctx, tx, c)
	if err != nil {
		return err
	}
	if h == nil || key == "" || ptrOr(h.Check) != key || !check.Accepted {
		lead.Error = "the statement was checked again after it was handed in: check the files you mean and hand in that check"
		return e.runFailed(ctx, tx, c, lead)
	}
	// What an earlier round asked is closed, so this check gets a Decision of its own.
	if err := service.EndStudyItems(ctx, tx, c.ID, store.System); err != nil {
		return err
	}
	if err := tx.Q.GiveProofTitle(ctx, db.GiveProofTitleParams{WorkspaceID: tx.WS, CardID: c.ID, Title: strings.TrimSpace(ptrOr(h.Title))}); err != nil {
		return err
	}
	if err := tx.Q.SaveCardFlow(ctx, db.SaveCardFlowParams{ID: c.ID, WorkspaceID: tx.WS, BoardColumn: c.BoardColumn, State: "blocked",
		Round: c.Round, Redos: c.Redos, HandoffNote: c.HandoffNote}); err != nil {
		return err
	}
	text := handin.StatementText(c.Number, check, ptrOr(h.Assumptions), ptrOr(h.AssumptionsExample))
	if err := service.HoldForApproval(ctx, tx, c, text, key, check.StatementSHA256, e.now()); err != nil {
		return err
	}
	if err := tx.Emit(ctx, "inbox.created", &c.ID, store.System, map[string]any{"card_id": c.ID}); err != nil {
		return err
	}
	return emitSteered(ctx, tx, c.ID, store.System)
}

// approveStatement makes the statement d shows the one to prove, unless its
// check is no longer the round's latest or no longer holds the text shown.
func (e *Engine) approveStatement(ctx context.Context, tx *store.Tx, c db.Card, d db.InboxItem, user uuid.UUID) error {
	if d.StatementCheck == nil || d.StatementSha256 == nil || c.BoardColumn != board.Hypotheses {
		return movedOn(c)
	}
	key, check, err := statementCheck(ctx, tx, c)
	if err != nil {
		return err
	}
	if key != *d.StatementCheck || check.StatementSHA256 != *d.StatementSha256 || !check.Accepted {
		return notWaiting("The statement was checked again after this was asked. Ask for changes to see the new one.")
	}
	p, err := tx.Q.GetProof(ctx, db.GetProofParams{WorkspaceID: tx.WS, CardID: c.ID})
	if err != nil {
		return err
	}
	at := e.now().UTC().Truncate(time.Microsecond) // as PostgreSQL keeps it
	if err := tx.Q.ApproveProofStatement(ctx, db.ApproveProofStatementParams{WorkspaceID: tx.WS, CardID: c.ID, Statement: check.Statement,
		StatementSha256: check.StatementSHA256, StatementCheck: key, ApprovedBy: user, ApprovedAt: at}); err != nil {
		return err
	}
	if err := writeServer(ctx, tx, c, "proof_approval", records.ProofApproval{Statement: check.Statement, StatementSHA256: check.StatementSHA256,
		Check: key, LeanVersion: p.LeanVersion, MathlibCommit: p.MathlibCommit, ApprovedBy: user, ApprovedAt: at}); err != nil {
		return err
	}
	_, err = moveProof(ctx, tx, c, board.Experimentation, "")
	return err
}

// adopt gives a proof whose owner has left to the person now deciding on it.
// The runs left in flight are cancelled: they are of the person who left, so no
// machine may take them, and the caller starts others. The caller holds the
// workspace lock, which every change of a membership takes.
func (e *Engine) adopt(ctx context.Context, tx *store.Tx, c db.Card, user uuid.UUID) (db.Card, error) {
	if c.Kind != "proof" || user == uuid.Nil || c.OwnerID == user {
		return c, nil
	}
	may, err := proof.MayApprove(ctx, tx, c, user)
	if err != nil || !may {
		return c, err
	}
	if err := e.cancelRuns(ctx, tx, c.ID); err != nil {
		return c, err
	}
	c.OwnerID, c.Machine = user, nil
	return c, tx.Q.SetProofOwner(ctx, db.SetProofOwnerParams{WorkspaceID: tx.WS, CardID: c.ID, OwnerID: user})
}

// cancelRuns cancels the card's runs in flight, in the caller's transaction.
func (e *Engine) cancelRuns(ctx context.Context, tx *store.Tx, card uuid.UUID) error {
	runs, err := tx.Q.CardInflightAgentRuns(ctx, db.CardInflightAgentRunsParams{WorkspaceID: tx.WS, CardID: &card})
	if err != nil {
		return err
	}
	return e.cancelInTx(ctx, tx, runs)
}

// ChangeStatement sends a proof back to its Statement stage with its owner's
// note: its runs and open Decisions are cancelled and its approval no longer
// holds. The approved text stays as a record.
func (e *Engine) ChangeStatement(ctx context.Context, ws, card, user uuid.UUID, note string) error {
	note = strings.TrimSpace(note)
	if note == "" {
		return OptionError("say what should change in the statement")
	}
	err := e.Store.InWorkspace(ctx, ws, user, func(tx *store.Tx) error {
		// Decide's lock order.
		if _, err := tx.Q.LockWorkspaceForMutation(ctx, ws); err != nil {
			return err
		}
		if _, err := tx.Q.LockMember(ctx, db.LockMemberParams{WorkspaceID: ws, UserID: user}); err != nil {
			return err
		}
		c, err := lockCard(ctx, tx, card)
		if err != nil {
			return err
		}
		if c.Kind != "proof" { // or no card at all
			return pgx.ErrNoRows
		}
		return e.changeStatement(ctx, tx, c, user, note)
	})
	if err == nil {
		e.Kick(ws, card)
	}
	return err
}

// changeStatement is ChangeStatement for a locked proof; the caller kicks it.
func (e *Engine) changeStatement(ctx context.Context, tx *store.Tx, c db.Card, user uuid.UUID, note string) error {
	if may, err := proof.MayApprove(ctx, tx, c, user); err != nil {
		return err
	} else if !may {
		return ErrNotApprover
	}
	p, err := tx.Q.GetProof(ctx, db.GetProofParams{WorkspaceID: tx.WS, CardID: c.ID})
	switch {
	case err != nil:
		return err
	case p.Result != "" || c.Ending != "" || board.StageIndex(c.BoardColumn) < 0:
		return notWaiting("This proof has ended, so its statement can't change.")
	case c.BoardColumn == board.Grounding:
		return notWaiting("This proof has no statement yet. Send a message instead.")
	}
	if c, err = e.adopt(ctx, tx, c, user); err != nil {
		return err
	}
	if err := service.EndStudyItems(ctx, tx, c.ID, store.User(user)); err != nil {
		return err
	}
	if err := e.cancelRuns(ctx, tx, c.ID); err != nil {
		return err
	}
	if err := tx.Q.ClearProofApproval(ctx, db.ClearProofApprovalParams{WorkspaceID: tx.WS, CardID: c.ID}); err != nil {
		return err
	}
	_, err = moveProof(ctx, tx, c, board.Hypotheses, "The researcher asked for the statement to change:\n"+note)
	return err
}

// proofBackground is what a proof's Background handed in, for the runs of its
// later stages. The daemon tells them of the files and the last check itself.
func proofBackground(ctx context.Context, tx *store.Tx, c db.Card) (string, error) {
	if c.BoardColumn == board.Grounding {
		return "", nil
	}
	recs, err := tx.Q.ListRecords(ctx, db.ListRecordsParams{WorkspaceID: tx.WS, CardID: c.ID, BoardColumn: board.Grounding})
	if err != nil {
		return "", err
	}
	var last int32
	for _, r := range recs {
		if r.Kind == "summary" {
			last = max(last, r.Round)
		}
	}
	recs = slices.DeleteFunc(recs, func(r db.Record) bool { return r.Round != last })
	lines := handedIn(recs, standing(recs), nil)
	for _, r := range slices.Backward(recs) {
		if r.Kind != "hand_in" || !handin.Leads(r.Role) {
			continue
		}
		h := records.Body[struct {
			HandIn handin.HandIn `json:"hand_in"`
		}](r).HandIn
		for _, m := range h.Mathlib {
			lines = append(lines, "- Mathlib "+oneLine(m.Name)+": "+oneLine(m.Why))
		}
		if h.NothingFound != nil {
			lines = append(lines, "- Nothing found: "+oneLine(*h.NothingFound))
		}
		break
	}
	if len(lines) == 0 {
		return "", nil
	}
	return fence.Untrusted("What this proof's Background stage handed in", capped(lines, maxEarlierWork)), nil
}
