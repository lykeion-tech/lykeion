package flow

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math/big"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"lykeion/server/internal/board"
	"lykeion/server/internal/handin"
	"lykeion/server/internal/records"
	"lykeion/server/internal/review"
	"lykeion/server/internal/service"
	"lykeion/server/internal/store"
	"lykeion/server/pkg/agent"
	db "lykeion/server/pkg/db/generated"
)

const (
	noScriptNote             = "no recorded script run produced this value"
	environmentNote          = "the saved package list could not be rebuilt"
	mixedFilesNote           = "the scripts used different attached files; they cannot be replayed together"
	rerunFailedNote          = "the rerun failed before reporting a result"
	leanUncheckedNote        = "Lean could not recheck this file"
	missingBoundReplayOutput = "the replayed script did not produce the cited JSON output"
)

// RerunStepResult is one replayed script as the daemon reports it, under the
// key of the run record it replays.
type RerunStepResult struct {
	Key          string            `json:"key"`
	ExitStatus   int               `json:"exit_status"`
	Output       string            `json:"output"`
	Error        string            `json:"error"`
	OutputHashes map[string]string `json:"output_hashes,omitempty"`
}

// RerunOutput is a file the rerun saved through the outputs upload, named as
// the study's run saved it, with the sha256 of its text.
type RerunOutput struct {
	Name       string `json:"name"`
	TextSHA256 string `json:"text_sha256"`
}

// RerunResult is what a rerun's daemon posts. Failure is empty when every
// step ran, "environment" when the saved package list could not be rebuilt,
// or an infrastructure failure, which the harness retries.
type RerunResult struct {
	Steps         []RerunStepResult `json:"steps"`
	Outputs       []RerunOutput     `json:"outputs"`
	Failure       *string           `json:"failure"`
	ScopedOutputs bool              `json:"scoped_outputs,omitempty"`
}

// rerunBody is the server's `rerun` record: what each replayed step did;
// per value name, whether the rerun reproduced it and, if not, why; and per
// assessed hypothesis's text, trimmed, whether the rerun printed the test
// its assessment reports.
type rerunBody struct {
	Steps         []rerunStep       `json:"steps"`
	Outputs       []RerunOutput     `json:"outputs"`
	Reproduced    map[string]bool   `json:"reproduced"`
	Notes         map[string]string `json:"notes"`
	Unavailable   map[string]bool   `json:"unavailable,omitempty"`
	ScopedOutputs bool              `json:"scoped_outputs,omitempty"`
	BoundValues   map[string]string `json:"bound_values,omitempty"`
	Printed       []string          `json:"printed"` // every number the rerun printed, as exact fractions
	Failure       *string           `json:"failure"`
}

type rerunStep struct {
	Of           string `json:"of"`
	ExitStatus   int    `json:"exit_status"`
	OutputSHA256 string `json:"output_sha256"`
	Stderr       string `json:"stderr,omitempty"`
	Lean         bool   `json:"lean,omitempty"` // a Lean check, not a script
}

func roundReplay(ctx context.Context, tx *store.Tx, c db.Card) (*db.Record, error) {
	recs, err := tx.Q.ListRecords(ctx, db.ListRecordsParams{WorkspaceID: tx.WS, CardID: c.ID, BoardColumn: board.Validation})
	return replayOf(recs, c.Round), err
}

func replayOf(recs []db.Record, round int32) *db.Record {
	for _, r := range slices.Backward(recs) {
		if r.Kind == "rerun" && r.Round == round {
			return &r
		}
	}
	return nil
}

func replayEvidence(rec db.Record) string {
	body := records.Body[rerunBody](rec)
	lines := []string{fmt.Sprintf("Recorded replay %s (Validation round %d)", rec.Key, rec.Round)}
	if rec.AgentRunID != nil {
		lines = append(lines, "Replay run ID: "+rec.AgentRunID.String())
	}
	if body.Failure != nil {
		lines = append(lines, "Replay failure: "+*body.Failure)
	}
	if len(body.Steps) == 0 {
		lines = append(lines, "No scripts were recorded as replayed.")
	}
	for _, step := range body.Steps {
		what := "Script"
		if step.Lean {
			what = "Lean check"
		}
		line := fmt.Sprintf("%s run:%s: exit status %d", what, step.Of, step.ExitStatus)
		if step.Stderr != "" {
			stderr, shortened := Excerpt(oneLine(step.Stderr), 800)
			line += "; stderr: " + stderr
			if shortened {
				line += " [excerpt]"
			}
		}
		lines = append(lines, line)
	}
	for _, name := range slices.Sorted(maps.Keys(body.Reproduced)) {
		if body.Reproduced[name] {
			lines = append(lines, fmt.Sprintf("Measurement %q was reproduced", name))
		} else if body.Unavailable[name] {
			lines = append(lines, fmt.Sprintf("Measurement %q could not be checked: %s", name, body.Notes[name]))
		} else {
			lines = append(lines, fmt.Sprintf("Measurement %q was not reproduced: %s", name, body.Notes[name]))
		}
	}
	return capped(lines, 7500)
}

// checksClaims reports whether the study is checked by its claims, whose
// rerun replays only the Lean checks it cites.
func checksClaims(ctx context.Context, tx *store.Tx, card uuid.UUID) (bool, error) {
	mode, err := validationMode(ctx, tx, card)
	return mode != modeRuns, err
}

// standingReplay is the study's Experimentation as its rerun checks it: a
// study checked by its claims answers only for the values resting on a check.
func standingReplay(ctx context.Context, tx *store.Tx, card uuid.UUID) (service.Standing, error) {
	st, err := service.StandingExperimentation(ctx, tx, card)
	if err != nil {
		return st, err
	}
	claims, err := checksClaims(ctx, tx, card)
	if err == nil && claims && len(st.LeanChecks()) > 0 {
		st.Values = slices.DeleteFunc(st.Values, func(v db.Record) bool { return !st.RestsOnLean(v) })
	}
	return st, err
}

// awaitsRerun says whether Validation waits for the study's rerun: always
// when it checks the study's runs, else only when the study cites a Lean check.
func awaitsRerun(ctx context.Context, tx *store.Tx, card uuid.UUID) (bool, error) {
	claims, err := checksClaims(ctx, tx, card)
	if err != nil || !claims {
		return err == nil, err
	}
	st, err := service.StandingExperimentation(ctx, tx, card)
	return len(st.LeanChecks()) > 0, err
}

// leanRecheck is what a rerun found wrong with the Lean checks a study cites:
// those it rejected, and those no machine could repeat, which says nothing
// against them.
type leanRecheck struct {
	rejected, unchecked []review.Item
}

// leanVerdict is what steps say of the Lean check key: records.LeanAccepted or
// records.LeanRejected. Only the two exact verdicts count; a timeout or any
// other end is none, "".
func leanVerdict(steps []rerunStep, key string) string {
	for exit, verdict := range []string{records.LeanAccepted, records.LeanRejected} {
		if slices.ContainsFunc(steps, func(r rerunStep) bool {
			return r.Of == key && r.ExitStatus == exit && r.OutputSHA256 == hashText(verdict+"\n")
		}) {
			return verdict
		}
	}
	return ""
}

// recheckedLean reads what rerun says of the Lean checks st cites.
func recheckedLean(st service.Standing, rerun db.Record) leanRecheck {
	var out leanRecheck
	ran := records.Body[rerunBody](rerun).Steps
	for _, key := range st.LeanChecks() {
		name := fmt.Sprintf("Lean check of %s (run:%s)", oneLine(st.RunPath(key)), key)
		it := review.Item{Key: key, Kind: review.KindObservation, Identity: "run:" + key, Checks: []review.Check{}}
		switch leanVerdict(ran, key) {
		case records.LeanAccepted:
		case records.LeanRejected:
			it.Label, it.Status = name+" was rejected when rechecked", review.Invalid
			out.rejected = append(out.rejected, it)
		default:
			it.Label, it.Status = name+" could not be rechecked", review.Inconclusive
			out.unchecked = append(out.unchecked, it)
		}
	}
	return out
}

// settleLeanValues has the values that rest only on Lean checks follow those
// checks: what stopped the scripts, or the whole rerun, says nothing of them.
// One whose check was rejected keeps its note.
func (body *rerunBody) settleLeanValues(st service.Standing) {
	checks := st.LeanChecks()
	for _, r := range st.Values {
		v := valueOf(r)
		if len(v.Cites) == 0 || hasBinding(v) || slices.ContainsFunc(v.Cites, func(c string) bool { return !slices.Contains(checks, strings.TrimPrefix(c, "run:")) }) {
			continue
		}
		said := func(verdict string) bool {
			return slices.ContainsFunc(v.Cites, func(c string) bool { return leanVerdict(body.Steps, strings.TrimPrefix(c, "run:")) == verdict })
		}
		switch {
		case said(records.LeanRejected):
		case said(""):
			if body.Unavailable == nil {
				body.Unavailable = map[string]bool{}
			}
			body.Reproduced[v.Name], body.Unavailable[v.Name], body.Notes[v.Name] = false, true, leanUncheckedNote
		case wordsIn([]string{records.LeanAccepted}, v.Value):
			body.Reproduced[v.Name] = true
			delete(body.Notes, v.Name)
		}
	}
}

func (l leanRecheck) failed() bool { return len(l.rejected)+len(l.unchecked) > 0 }

// startRerun queues, once per Validation round, the job that replays the
// study's newest Experimentation round on its machine. A round with no
// script run to replay needs no job: its values are recorded as not
// reproduced at once.
func (e *Engine) startRerun(ctx context.Context, tx *store.Tx, c db.Card) error {
	runs, err := tx.Q.RoundAgentRuns(ctx, db.RoundAgentRunsParams{WorkspaceID: tx.WS, CardID: c.ID, BoardColumn: c.BoardColumn, Round: c.Round})
	if err != nil {
		return err
	}
	// A rerun cancelled, its machine withdrawn, or refused when claimed
	// left no record: the round gets another.
	if slices.ContainsFunc(runs, func(r db.AgentRun) bool { return r.Kind == "rerun" && r.Status != "cancelled" && !refusedAtClaim(r) }) {
		return nil
	}
	recs, err := tx.Q.ListRecords(ctx, db.ListRecordsParams{WorkspaceID: tx.WS, CardID: c.ID, BoardColumn: c.BoardColumn})
	if err != nil {
		return err
	}
	if slices.ContainsFunc(recs, func(r db.Record) bool { return r.Kind == "rerun" && r.Round == c.Round }) {
		return nil
	}
	st, err := standingReplay(ctx, tx, c.ID)
	if err != nil {
		return err
	}
	if steps := st.RerunSteps(); len(steps) > 0 {
		// A single replay folder cannot faithfully reproduce scripts that saw
		// different study files. Never silently replay them with newer inputs:
		// only the Lean checks, which read none, are still replayed.
		needsLean := slices.ContainsFunc(steps, service.RerunStep.Lean)
		claims, err := checksClaims(ctx, tx, c.ID)
		if err != nil {
			return err
		}
		leanOnly := claims && needsLean
		var source *uuid.UUID
		var snapshot []uuid.UUID
	scripts:
		for _, step := range steps {
			if step.Lean() {
				continue
			}
			for _, record := range st.Records {
				if record.Key != step.Key || record.AgentRunID == nil {
					continue
				}
				ids, err := tx.RunAttachmentSnapshot(ctx, *record.AgentRunID)
				if err != nil {
					return err
				}
				if source == nil {
					source = record.AgentRunID
					snapshot = ids
				} else if !slices.Equal(snapshot, ids) {
					if needsLean {
						leanOnly, source = true, nil
						break scripts
					}
					ok, notes := noneReproduced(st.Values, mixedFilesNote)
					return writeRerun(ctx, tx, c.ID, c.BoardColumn, c.Round, nil, rerunBody{Steps: []rerunStep{}, Outputs: []RerunOutput{}, Reproduced: ok, Notes: notes})
				}
			}
		}
		requiresOutputAttestation, err := frozenComparisonRequiresAttestation(ctx, tx, c.ID)
		if err != nil {
			return err
		}
		run, err := e.AgentRuns.EnqueueRerun(ctx, tx, c.OwnerID, c.ID, c.Round, requiresOutputAttestation, needsLean, leanOnly)
		if err != nil {
			return err
		}
		if source != nil {
			return tx.CopyRunAttachmentSnapshot(ctx, *source, run.ID)
		}
		return nil
	}
	ok, notes := noneReproduced(st.Values, noScriptNote)
	return writeRerun(ctx, tx, c.ID, c.BoardColumn, c.Round, nil, rerunBody{Steps: []rerunStep{}, Outputs: []RerunOutput{}, Reproduced: ok, Notes: notes})
}

// RerunResult takes a rerun's result from the daemon running it. An
// infrastructure failure is the harness's: the run is retried and nothing is
// recorded. Otherwise the result becomes the study's `rerun` record, once,
// and the run completes.
func (e *Engine) RerunResult(ctx context.Context, user uuid.UUID, ref service.RuntimeRef, id uuid.UUID, in RerunResult) error {
	infra := ""
	if in.Failure != nil {
		switch f := *in.Failure; {
		case f == "environment":
		case f == "machine_offline":
			infra = agent.ReasonRuntimeOffline
		case service.Infra(f):
			infra = f
		default:
			return service.Invalid("failure must be environment or an infrastructure failure")
		}
	}
	if infra != "" {
		if err := e.AgentRuns.OnRerun(ctx, user, ref, id, func(*store.Tx, db.AgentRun) error { return nil }); err != nil {
			return err
		}
		_, err := e.AgentRuns.Fail(ctx, user, ref, id, service.Report{FailureReason: infra, Error: "the rerun could not run: " + *in.Failure})
		return err
	}
	var exp, saved []db.Record
	var measures map[string]review.Measure
	var claimed []service.RerunStep
	var unreplayed []db.Record // the values whose scripts this rerun left out
	done := false
	tolerance := 0.0
	err := e.AgentRuns.OnRerun(ctx, user, ref, id, func(tx *store.Tx, t db.AgentRun) error {
		if c, err := tx.Q.GetCard(ctx, db.GetCardParams{WorkspaceID: tx.WS, ID: *t.CardID}); err != nil {
			return err
		} else if c.Kind == "proof" {
			return service.ErrNotYours // see ProofRecheckResult
		}
		own, err := tx.Q.AgentRunRecords(ctx, db.AgentRunRecordsParams{WorkspaceID: tx.WS, AgentRunID: &t.ID})
		if err != nil {
			return err
		}
		for _, r := range own {
			switch r.Kind {
			case "rerun":
				done = true
			case "rerun_output":
				saved = append(saved, r)
			}
		}
		st, err := standingReplay(ctx, tx, *t.CardID)
		if err != nil {
			return err
		}
		exp, claimed = st.Values, st.StepsOf(t)
		if t.LeanOnly {
			unreplayed = slices.DeleteFunc(slices.Clone(exp), st.RestsOnLean)
		}
		if slices.ContainsFunc(exp, func(r db.Record) bool { return hasBinding(valueOf(r)) }) {
			hyps, err := tx.Q.ListRecords(ctx, db.ListRecordsParams{WorkspaceID: tx.WS, CardID: *t.CardID, BoardColumn: board.Hypotheses})
			if err != nil {
				return err
			}
			measures = handin.AcceptedMeasures(hyps)
		}
		_, m, err := columnTeam(ctx, tx, *t.CardID, board.Experimentation)
		if err == nil {
			tolerance = m.Validation.Tolerance
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		return nil
	})
	if err != nil {
		return err
	}
	if !done {
		// A step the claim did not hand out is not the round's; it is dropped.
		in.Steps = slices.DeleteFunc(in.Steps, func(s RerunStepResult) bool {
			return !slices.ContainsFunc(claimed, func(c service.RerunStep) bool { return c.Key == s.Key })
		})
		body, err := e.rerunRecord(ctx, exp, saved, claimed, in, tolerance, measures)
		if err != nil {
			return err
		}
		_, notes := noneReproduced(unreplayed, mixedFilesNote)
		maps.Copy(body.Notes, notes)
		err = e.AgentRuns.OnRerun(ctx, user, ref, id, func(tx *store.Tx, t db.AgentRun) error {
			own, err := tx.Q.AgentRunRecords(ctx, db.AgentRunRecordsParams{WorkspaceID: tx.WS, AgentRunID: &t.ID})
			if err != nil || slices.ContainsFunc(own, func(r db.Record) bool { return r.Kind == "rerun" }) {
				return err
			}
			return writeRerun(ctx, tx, *t.CardID, t.BoardColumn, t.Round, &t.ID, body)
		})
		if err != nil {
			return err
		}
	}
	_, err = e.AgentRuns.Complete(ctx, user, ref, id, service.Report{})
	return err
}

// recheckReasons say in plain words why Lean's checkers rejected a proof.
var recheckReasons = map[string]string{
	"different_statement": "it has no final theorem that states exactly what was approved",
	"unfinished":          "it is not finished: a part of it is not proved, or does not compile",
	"axiom":               "it rests on an axiom that is not allowed",
}

// ProofRecheckResult takes a recheck's verdict on a proof from the machine that
// ran it. A result for another attempt, round, machine or text, or a second
// one, is refused and changes nothing.
func (e *Engine) ProofRecheckResult(ctx context.Context, user uuid.UUID, ref service.RuntimeRef, id uuid.UUID, in records.ProofRecheck) error {
	card, err := e.keepRecheck(ctx, user, ref, id, in)
	if err != nil {
		return err
	}
	if _, err := e.AgentRuns.Complete(ctx, user, ref, id, service.Report{}); err != nil {
		return err
	}
	e.Kick(ref.WorkspaceID, card)
	return nil
}

// keepRecheck records the verdict and applies it, in one transaction. It is
// the only way to a proved or disproved proof: what it was, the solution's own
// check says, and that it holds, an accepted recheck of the approved text.
func (e *Engine) keepRecheck(ctx context.Context, user uuid.UUID, ref service.RuntimeRef, id uuid.UUID, in records.ProofRecheck) (card uuid.UUID, err error) {
	if !slices.Contains([]string{"accepted", "rejected", "timeout", "unreplayable"}, in.Verdict) {
		return card, service.Invalid("verdict must be accepted, rejected, timeout or unreplayable")
	}
	err = e.AgentRuns.OnRerun(ctx, user, ref, id, func(tx *store.Tx, t db.AgentRun) error {
		card = *t.CardID
		c, err := tx.Q.GetCard(ctx, db.GetCardParams{WorkspaceID: tx.WS, ID: card})
		if err != nil {
			return err
		}
		if c.Kind != "proof" {
			return service.ErrNotYours
		}
		if t.Status != "running" {
			return service.ErrConflict
		}
		own, err := tx.Q.AgentRunRecords(ctx, db.AgentRunRecordsParams{WorkspaceID: tx.WS, AgentRunID: &t.ID})
		if err != nil {
			return err
		}
		if slices.ContainsFunc(own, func(r db.Record) bool { return r.Kind == "proof_recheck" }) {
			return nil // kept already; only the run's end was lost
		}
		work, body, err := service.ProofToRecheck(ctx, tx, c, t)
		if err != nil {
			return err
		}
		if in.StatementSHA256 != work.StatementSHA256 || in.SolutionSHA256 != records.StatementSHA256(work.Solution) {
			return service.ErrConflict
		}
		var check records.ProofCheck
		if err := json.Unmarshal(body, &check); err != nil {
			return err
		}
		in.Used = slices.DeleteFunc(append([]string{}, in.Used...), func(key string) bool {
			return in.Verdict != "accepted" || !slices.ContainsFunc(check.Steps, func(s records.ProofStep) bool { return s.Key == key })
		})
		raw, err := json.Marshal(in)
		if err != nil {
			return err
		}
		key, err := records.NextRecordKey(ctx, tx, c.ID)
		if err != nil {
			return err
		}
		rec, err := tx.Q.InsertRecord(ctx, db.InsertRecordParams{WorkspaceID: tx.WS, CardID: c.ID, BoardColumn: c.BoardColumn, Round: c.Round,
			Kind: "proof_recheck", Role: "server", Key: key, Body: service.StorableJSON(raw), AgentRunID: &t.ID})
		if err != nil {
			return err
		}
		if err := tx.Emit(ctx, "record.created", &c.ID, store.System, map[string]any{"record_id": rec.ID, "kind": rec.Kind, "key": key, "role": "server"}); err != nil {
			return err
		}
		switch in.Verdict {
		case "accepted":
			return settleProof(ctx, tx, c, work)
		case "rejected":
			why := recheckReasons[in.Reason]
			if why == "" {
				why = "Lean's checkers did not accept it"
			}
			_, err := e.useRound(ctx, tx, c, "The recheck rejected the last proof: "+why+".", in.Messages)
			return err
		case "unreplayable":
			return e.holdRecheck(ctx, tx, c, "Lean's extra checker can't read this proof, so it could not be rechecked.", "Ask for a different proof", false)
		}
		n, err := tx.Q.CountRecheckTimeout(ctx, db.CountRecheckTimeoutParams{WorkspaceID: tx.WS, CardID: c.ID})
		if err != nil {
			return err
		}
		if n < 2 {
			_, err = moveProof(ctx, tx, c, board.Validation, "")
			return err
		}
		return e.holdRecheck(ctx, tx, c, fmt.Sprintf("The check ran out of time on this machine, twice. This says nothing against proof #%d.", c.Number),
			"Ask for a proof that checks faster", true)
	})
	return card, err
}

// settleProof ends the locked proof c with the result an accepted recheck of
// work confirmed, and tells its owner. A proof gets no report.
func settleProof(ctx context.Context, tx *store.Tx, c db.Card, work service.ClaimedProofRecheck) error {
	n, err := tx.Q.SettleProof(ctx, db.SettleProofParams{WorkspaceID: tx.WS, CardID: c.ID, Result: work.Result, StatementSha256: work.StatementSHA256})
	if err != nil {
		return err
	}
	if n == 0 {
		return service.ErrConflict
	}
	if err := tx.Q.SaveCardFlow(ctx, db.SaveCardFlowParams{ID: c.ID, WorkspaceID: tx.WS, BoardColumn: c.BoardColumn, State: board.Done, Round: c.Round, Redos: c.Redos}); err != nil {
		return err
	}
	if err := service.EndStudyItems(ctx, tx, c.ID, store.System); err != nil {
		return err
	}
	text := map[string]string{records.Proved: "Proved: ", records.Disproved: "Disproved: "}[work.Result] + c.Title
	if err := tx.Q.InsertInboxItem(ctx, db.InsertInboxItemParams{WorkspaceID: tx.WS, CardID: c.ID, UserID: c.OwnerID, Kind: "done", Text: text}); err != nil {
		return err
	}
	if err := tx.Emit(ctx, "inbox.created", &c.ID, store.System, map[string]any{"card_id": c.ID}); err != nil {
		return err
	}
	return emitSteered(ctx, tx, c.ID, store.System)
}

// refusedAtClaim says whether the server refused a rerun when a machine
// claimed it, before any daemon started it: its machine no longer shared,
// or another claim refusal. It never ran.
func refusedAtClaim(r db.AgentRun) bool {
	return r.Status == "failed" && r.StartedAt == nil &&
		(ptrOr(r.FailureReason) == "runtime_access_denied" || strings.HasPrefix(r.Error, "refused at claim: "))
}

// afterRerun records, for a rerun that failed without a result once its
// daemon had started it, every value of its round not reproduced, so its
// Validation round does not wait for ever. A cancelled rerun, its study
// stopped or its machine withdrawn, or one refused when claimed, records
// nothing and is queued again; an infrastructure failure was parked, not
// settled.
func (e *Engine) afterRerun(ctx context.Context, t db.AgentRun) error {
	if t.Status != "failed" || refusedAtClaim(t) {
		return nil
	}
	return e.Store.InWorkspace(ctx, t.WorkspaceID, uuid.Nil, func(tx *store.Tx) error {
		if c, err := lockCard(ctx, tx, *t.CardID); err != nil || c.Kind == "proof" {
			return err
		}
		recs, err := tx.Q.ListRecords(ctx, db.ListRecordsParams{WorkspaceID: tx.WS, CardID: *t.CardID, BoardColumn: t.BoardColumn})
		if err != nil || slices.ContainsFunc(recs, func(r db.Record) bool { return r.Kind == "rerun" && r.Round == t.Round }) {
			return err
		}
		st, err := standingReplay(ctx, tx, *t.CardID)
		if err != nil {
			return err
		}
		ok, notes := noneReproduced(st.Values, rerunFailedNote)
		return writeRerun(ctx, tx, *t.CardID, t.BoardColumn, t.Round, &t.ID, rerunBody{Steps: []rerunStep{}, Outputs: []RerunOutput{}, Reproduced: ok, Notes: notes})
	})
}

// rerunRecord turns a result into the record's body, checking the standing
// values in exp and keeping every number it printed, for the tests the
// lead's assessments report, which may come later. The saved files it names
// must be outputs this rerun uploaded, with the text it names.
func (e *Engine) rerunRecord(ctx context.Context, exp, saved []db.Record, plan []service.RerunStep, in RerunResult, tolerance float64, measures map[string]review.Measure) (rerunBody, error) {
	body := rerunBody{Steps: []rerunStep{}, Outputs: []RerunOutput{}, Printed: []string{}, Failure: in.Failure, ScopedOutputs: in.ScopedOutputs}
	steps := map[string]RerunStepResult{}
	for _, s := range in.Steps {
		steps[s.Key] = s
		sum := sha256.Sum256([]byte(s.Output))
		step := rerunStep{Of: s.Key, ExitStatus: s.ExitStatus, OutputSHA256: hex.EncodeToString(sum[:]),
			Lean: slices.ContainsFunc(plan, func(p service.RerunStep) bool { return p.Key == s.Key && p.Lean() })}
		if s.ExitStatus != 0 {
			const stderrLimit = 4096
			step.Stderr = strings.ToValidUTF8(s.Error[:min(len(s.Error), stderrLimit)], "")
			if len(s.Error) > stderrLimit {
				step.Stderr += "\n[stderr truncated]"
			}
		}
		body.Steps = append(body.Steps, step)
	}
	var kept []db.Record
	for _, o := range in.Outputs {
		i := slices.IndexFunc(saved, func(r db.Record) bool {
			b := records.Body[struct{ Name, Sha256 string }](r)
			return b.Name == o.Name && b.Sha256 == o.TextSHA256
		})
		if i < 0 {
			return body, service.Invalid(fmt.Sprintf("output %s was not saved by this rerun", o.Name))
		}
		kept = append(kept, saved[i])
		body.Outputs = append(body.Outputs, o)
	}
	if in.Failure != nil {
		body.Reproduced, body.Notes = noneReproduced(exp, environmentNote)
		return body, nil
	}
	texts, err := e.outputTexts(ctx, kept)
	if err != nil {
		return body, fmt.Errorf("reading the rerun's saved files: %w", err)
	}
	files := map[string]string{}
	for _, r := range kept {
		if text, ok := texts[r.Key]; ok {
			meta := records.Body[struct{ Name, SHA256 string }](r)
			if hashText(text) == meta.SHA256 {
				files[meta.Name] = text
			}
		}
	}
	body.Reproduced, body.Notes, body.BoundValues = reproduce(exp, steps, files, tolerance, measures)
	if !in.ScopedOutputs {
		body.markLegacyReplayUnavailable(exp, plan, steps, files)
	}
	// A Lean check prints no numbers, and its failure says nothing about a
	// script's saved files.
	for _, s := range plan {
		if s.Lean() {
			delete(steps, s.Key)
		}
	}
	body.Printed = printedNumbers(steps, files)
	return body, nil
}

// markLegacyReplayUnavailable distinguishes a lost intermediate artifact from
// a replay that attested the measured field and produced a different result.
func (body *rerunBody) markLegacyReplayUnavailable(exp []db.Record, plan []service.RerunStep, steps map[string]RerunStepResult, files map[string]string) {
	lastWriter := map[string]string{}
	for _, planned := range plan {
		if step, ok := steps[planned.Key]; ok && step.ExitStatus == 0 {
			for _, path := range planned.OutputPaths {
				lastWriter[path] = planned.Key
			}
		}
	}
	for _, r := range exp {
		v := valueOf(r)
		if r.Kind != "value" || !hasBinding(v) || len(v.Cites) != 1 || body.Notes[v.Name] != missingBoundReplayOutput {
			continue
		}
		key, cited := strings.CutPrefix(v.Cites[0], "run:")
		step, ran := steps[key]
		_, final := files[v.File]
		_, scoped := files[service.ReplayOutputName(key, v.File)]
		if cited && ran && step.ExitStatus == 0 && final && !scoped && lastWriter[v.File] != "" && lastWriter[v.File] != key {
			if body.Unavailable == nil {
				body.Unavailable = map[string]bool{}
			}
			body.Unavailable[v.Name] = true
			body.Notes[v.Name] = fmt.Sprintf("the older replay saved only the final copy of %s, so the cited execution's output could not be verified", v.File)
		}
	}
}

// printedNumbers returns the replay's recorded numbers as exact fractions.
// If a script failed, saved file bytes need an attestation from a successful step.
func printedNumbers(steps map[string]RerunStepResult, files map[string]string) []string {
	var texts []string
	failed := false
	for _, s := range steps {
		if s.ExitStatus == 0 {
			texts = append(texts, s.Output)
		} else {
			failed = true
		}
	}
	if failed {
		for key, s := range steps {
			if s.ExitStatus != 0 {
				continue
			}
			for name, hash := range s.OutputHashes {
				if text, ok := replayedOutput(files, key, name, hash); ok {
					texts = append(texts, text)
				}
			}
		}
	} else {
		for _, f := range files {
			texts = append(texts, f)
		}
	}
	seen := map[string]bool{}
	for _, text := range texts {
		eachToken(text, func(_ int, t *big.Rat) bool {
			seen[t.RatString()] = true
			return true
		})
	}
	return slices.Sorted(maps.Keys(seen))
}

// testsPrinted says, per assessment's hypothesis, trimmed, whether the rerun
// printed the test the assessment reports: its statistic and, when p is
// given exactly, its p, each equal to a printed number rounded to the digits
// reported. The Team's tolerance for values does not apply: a statistic
// near the printed one is not the printed one. An assessment with no test is
// left out.
func testsPrinted(as []review.Assessment, printed []string) map[string]bool {
	var nums []*big.Rat
	for _, p := range printed {
		if r, ok := new(big.Rat).SetString(p); ok {
			nums = append(nums, r)
		}
	}
	out := map[string]bool{}
	for _, a := range as {
		if a.Test == nil {
			continue
		}
		reported := []string{strconv.FormatFloat(a.Test.Statistic, 'f', max(a.Test.StatDigits, 0), 64)}
		if a.Test.PBound == "=" {
			reported = append(reported, strconv.FormatFloat(a.Test.P, 'f', max(a.Test.PDigits, 0), 64))
		}
		found := true
		for _, v := range reported {
			n, ok := parseNumber(v)
			found = found && ok && slices.ContainsFunc(nums, func(t *big.Rat) bool {
				if n.integer {
					return t.Cmp(n.r) == 0
				}
				return roundTo(t, n.places).Cmp(n.r) == 0
			})
		}
		out[strings.TrimSpace(a.Hypothesis)] = found
	}
	return out
}

// noneReproduced marks every value in recs not reproduced, for note.
func noneReproduced(recs []db.Record, note string) (map[string]bool, map[string]string) {
	ok, notes := map[string]bool{}, map[string]string{}
	for _, r := range recs {
		if r.Kind == "value" {
			name := valueOf(r).Name
			ok[name], notes[name] = false, note
		}
	}
	return ok, notes
}

// reproduce checks each value in recs against what the rerun printed in the
// steps replaying the runs it cites and in the saved file it names. A value
// is reproduced when a number found there equals it rounded to its stated
// digits, the rule the Experimentation check uses, or lies within tolerance
// of it, relative to it. A value reported under one name more than once is
// reproduced only when each is.
func reproduce(recs []db.Record, steps map[string]RerunStepResult, files map[string]string, tolerance float64, measures map[string]review.Measure) (map[string]bool, map[string]string, map[string]string) {
	bound := map[string]string{}
	ok, notes := map[string]bool{}, map[string]string{}
	for _, r := range recs {
		if r.Kind != "value" {
			continue
		}
		v := valueOf(r)
		if prev, seen := ok[v.Name]; seen && !prev {
			continue
		}
		var yes bool
		var note string
		if hasBinding(v) {
			var m review.Measure
			if v.Measure != nil {
				m = measures[*v.Measure]
			}
			raw, why := replayBound(v, steps, files, m, tolerance)
			note, yes = why, raw != ""
			if yes {
				bound[r.Key] = raw
			}
		} else {
			yes, note = reproduced(v, steps, files, tolerance)
		}
		ok[v.Name] = yes
		if !yes {
			notes[v.Name] = note
		}
	}
	return ok, notes, bound
}

// replayedOutput accepts the saved bytes only when the execution attested them.
func replayedOutput(files map[string]string, key, name, hash string) (string, bool) {
	if hash == "" {
		return "", false
	}
	text, ok := files[service.ReplayOutputName(key, name)]
	if !ok {
		text, ok = files[name] // Older daemons saved the final file at its original path.
	}
	return text, ok && hashText(text) == hash
}

// reproduced checks one value. When it was not reproduced, the note names
// the number the rerun printed nearest to it. ponytail: nearest, not the
// number at the value's place in the original output; match by position if
// the nearest misleads.
func reproduced(v valueRecord, steps map[string]RerunStepResult, files map[string]string, tolerance float64) (bool, string) {
	var texts []string
	if len(v.Cites) > 1 {
		return false, "no exact script run was recorded for this measurement"
	}
	if len(v.Cites) == 0 {
		return false, noScriptNote
	}
	key := strings.TrimPrefix(v.Cites[0], "run:")
	step, ok := steps[key]
	if !ok {
		return false, noScriptNote
	}
	if step.ExitStatus != 0 {
		return false, fmt.Sprintf("rerun exited with status %d before reproducing %s", step.ExitStatus, v.Value)
	}
	if !v.ScriptRun {
		if text, found := replayedOutput(files, key, v.File, step.OutputHashes[v.File]); found {
			texts = append(texts, text)
		} else if text, found := files[v.File]; found && step.OutputHashes == nil && len(steps) == 1 {
			// Daemons without hashes can identify a producer only when one step ran.
			texts = append(texts, text)
		}
	}
	if step.Output != "" {
		texts = append(texts, step.Output)
	}
	n, isNumber := parseNumber(strings.TrimSpace(v.Value))
	switch {
	case len(texts) == 0:
		return false, noScriptNote
	case !isNumber:
		// A named outcome is reproduced when the rerun prints its words.
		if wordsIn(texts, v.Value) {
			return true, ""
		}
		return false, fmt.Sprintf("rerun did not print %s", strings.TrimSpace(v.Value))
	}
	tol := new(big.Rat).Mul(new(big.Rat).SetFloat64(tolerance), new(big.Rat).Abs(n.r))
	var gap *big.Rat
	nearest := ""
	for _, text := range texts {
		found := false
		eachToken(text, func(start int, t *big.Rat) bool {
			at := roundAsReported(t, n.precision())
			d := new(big.Rat).Abs(new(big.Rat).Sub(t, n.r))
			if at.Cmp(n.r) == 0 || d.Cmp(tol) <= 0 {
				found = true
				return false
			}
			if gap == nil || d.Cmp(gap) < 0 {
				gap, nearest = d, numberToken.FindString(text[start:])
			}
			return true
		})
		if found {
			return true, ""
		}
	}
	if gap == nil {
		return false, fmt.Sprintf("rerun printed no number, reported %s", v.Value)
	}
	return false, fmt.Sprintf("rerun printed %s, reported %s", nearest, v.Value)
}

// wordsIn says whether text, trimmed, is printed in texts as whole words,
// in any case.
func wordsIn(texts []string, text string) bool {
	return slices.ContainsFunc(texts, func(s string) bool { return wordIndex(s, text) >= 0 })
}

func wordIndex(source, text string) int {
	text = strings.TrimSpace(text)
	if text == "" {
		return -1
	}
	re, err := regexp.Compile(`(?i)` + regexp.QuoteMeta(text))
	if err != nil {
		return -1
	}
	first, _ := utf8.DecodeRuneInString(text)
	last, _ := utf8.DecodeLastRuneInString(text)
	isWord := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) || r == '_' }
	isSeparator := func(r rune) bool {
		return unicode.IsSpace(r) || strings.ContainsRune(",;:./!?()[]{}\"'“”‘’", r)
	}
	for offset := 0; offset < len(source); {
		loc := re.FindStringIndex(source[offset:])
		if loc == nil {
			break
		}
		start, end := offset+loc[0], offset+loc[1]
		valid := true
		if start > 0 {
			before, _ := utf8.DecodeLastRuneInString(source[:start])
			valid = !isWord(before) && (isWord(first) || isSeparator(before))
		}
		if end < len(source) {
			after, _ := utf8.DecodeRuneInString(source[end:])
			valid = valid && !isWord(after) && (isWord(last) || isSeparator(after))
		}
		if valid {
			return start
		}
		_, size := utf8.DecodeRuneInString(source[start:])
		offset = start + size
	}
	return -1
}

// writeRerun stores the server's `rerun` record for a Validation round,
// naming the rerun run that made it, if any.
func writeRerun(ctx context.Context, tx *store.Tx, card uuid.UUID, column string, round int32, run *uuid.UUID, body rerunBody) error {
	st, err := standingReplay(ctx, tx, card)
	if err != nil {
		return err
	}
	body.settleLeanValues(st)
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	key, err := records.NextRecordKey(ctx, tx, card)
	if err != nil {
		return err
	}
	rec, err := tx.Q.InsertRecord(ctx, db.InsertRecordParams{WorkspaceID: tx.WS, CardID: card, BoardColumn: column,
		Round: round, Kind: "rerun", Role: "server", Key: key, Body: b, AgentRunID: run})
	if err != nil {
		return err
	}
	return tx.Emit(ctx, "record.created", &card, store.System, map[string]any{"record_id": rec.ID, "kind": "rerun", "key": key, "role": "server"})
}
