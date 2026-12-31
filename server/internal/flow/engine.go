// Package flow advances studies through their columns.
package flow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"lykeion/server/internal/board"
	"lykeion/server/internal/fence"
	"lykeion/server/internal/jev"
	"lykeion/server/internal/pack"
	"lykeion/server/internal/plan"
	"lykeion/server/internal/review"
	"lykeion/server/internal/service"
	"lykeion/server/internal/storage"
	"lykeion/server/internal/store"
	"lykeion/server/internal/team"
	db "lykeion/server/pkg/db/generated"
)

// Engine starts each column of a study: the leader of the column's Team, or
// the study's agent where no Team covers the column.
type Engine struct {
	Store     *store.Store
	AgentRuns *service.AgentRuns
	Blobs     storage.Storage
	Jev       *jev.Client // when set, serves every study whatever its owner's key (tests)
	// JevKey opens the TypeSafe key a person saved, or "" when they saved
	// none. Jev reviews a study only under its owner's own key.
	JevKey  func(ctx context.Context, user uuid.UUID) (string, error)
	Sources review.Sources // resolves Grounding's papers and datasets; nil reviews no Grounding column
	Retry   func() *jev.Retry
	Now     func() time.Time
	Plan    *plan.Service // nil limits nothing
	Inline  bool          // run kicks in the caller's goroutine; tests use it to stay deterministic

	reporting sync.Map // the report work in flight, by kind and study
}

// ErrPackUnavailable wraps a failure to load a card's Team.
var ErrPackUnavailable = errors.New("the card's Team cannot be loaded")

var errNoAgent = errors.New("no agent works this column")

// OnSettlement is wired to service.AgentRuns' durable settlement: a settled
// run may let its study move on, by its lead's hand-in or failure (see
// afterRun). An error leaves the settlement pending, so it is delivered
// again. A card-less run moves nothing; a settled report run has its
// hand-in judged, and a settled reply run is only kept.
func (e *Engine) OnSettlement(ctx context.Context, n service.Settlement) error {
	t := n.AgentRun
	if t.CardID == nil {
		return nil
	}
	if t.Kind == "report" {
		e.goReport("judge report", t.WorkspaceID, *t.CardID, e.judgeReport)
		return nil
	}
	// A reply run answers its owner and never moves the study.
	if t.Kind == "reply" {
		return nil
	}
	if err := e.afterRun(ctx, t); err != nil {
		return err
	}
	e.Kick(t.WorkspaceID, *t.CardID)
	return nil
}

// Kick advances a study soon, off the caller's request; Tick catches anything
// a crash dropped.
func (e *Engine) Kick(ws, card uuid.UUID) {
	run := func() {
		if err := e.Advance(context.Background(), ws, card); err != nil {
			slog.Error("advance", "card", card, "err", err)
		}
	}
	if e.Inline {
		run()
		return
	}
	go run()
}

// Tick marks queued runs whose owner is offline, expires and reminds due
// decisions, resumes unfinished report builds, and kicks every working study
// in a column with nothing in flight or a settled run to act on.
func (e *Engine) Tick(ctx context.Context) error {
	if err := e.Store.Global().MarkQueueOffline(ctx); err != nil {
		slog.Error("mark queue offline", "err", err)
	}
	if err := e.sweepDecisions(ctx, e.now()); err != nil {
		slog.Error("sweep decisions", "err", err)
	}
	if err := e.resumeReports(ctx); err != nil {
		slog.Error("resume reports", "err", err)
	}
	if err := e.answerLostComments(ctx); err != nil {
		slog.Error("answer lost comments", "err", err)
	}
	cands, err := e.Store.Global().BoardCandidates(ctx)
	if err != nil {
		return err
	}
	for _, c := range cands {
		e.Kick(c.WorkspaceID, c.CardID)
	}
	return nil
}

// Advance starts the study's current column when it is working there and no
// run of this attempt at the column exists yet. Once the column is declared
// done it starts the auditor, and once that settles it scores the column, with
// no transaction open. A study another pass holds is left to that pass, and
// one in a read-only workspace waits until the workspace fits its plan.
func (e *Engine) Advance(ctx context.Context, ws, id uuid.UUID) error {
	score := false
	err := e.Store.InWorkspace(ctx, ws, uuid.Nil, func(tx *store.Tx) error {
		if frozen, err := e.Plan.Frozen(ctx, tx); err != nil || frozen {
			return err
		}
		if _, err := tx.Q.LockWorkspaceExecution(ctx, ws); err != nil {
			return err
		}
		ok, err := tx.Q.TryLockCard(ctx, id)
		if err != nil || !ok {
			return err
		}
		c, err := tx.Q.LockCard(ctx, db.LockCardParams{ID: id, WorkspaceID: ws})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if !working(c) {
			return nil
		}
		runs, err := tx.Q.RoundAgentRuns(ctx, db.RoundAgentRunsParams{WorkspaceID: ws, CardID: id, BoardColumn: c.BoardColumn, Round: c.Round})
		if err != nil {
			return err
		}
		if c.Kind == "proof" {
			return e.advanceProof(ctx, tx, c, runs)
		}
		if len(runs) == 0 || c.BoardColumn == board.Validation &&
			!slices.ContainsFunc(runs, func(r db.AgentRun) bool { return leads(r.Role) }) {
			return e.Start(ctx, tx, c)
		}
		resuming, err := e.continueDelegation(ctx, tx, c, runs)
		if err != nil || resuming {
			return err
		}
		pending, err := e.followUp(ctx, tx, c, runs)
		if err != nil || pending {
			return err
		}
		score, err = e.afterDone(ctx, tx, c, runs)
		return err
	})
	if err != nil || !score {
		return err
	}
	return e.Score(ctx, ws, id)
}

// columnTeam reads the Team working a study's column from its row, so no blob is
// read inside the transaction. A column with no Team gives pgx.ErrNoRows.
func columnTeam(ctx context.Context, tx *store.Tx, card uuid.UUID, column string) (uuid.UUID, *pack.Manifest, error) {
	packID, err := tx.Q.GetCardTeamPack(ctx, db.GetCardTeamPackParams{WorkspaceID: tx.WS, CardID: card, BoardColumn: column})
	if err != nil {
		return uuid.Nil, nil, err
	}
	row, err := tx.Q.GetFieldPack(ctx, db.GetFieldPackParams{WorkspaceID: tx.WS, ID: packID})
	if err != nil {
		return uuid.Nil, nil, err
	}
	var m pack.Manifest
	if err := json.Unmarshal(row.Manifest, &m); err != nil {
		return uuid.Nil, nil, fmt.Errorf("%w: %v", ErrPackUnavailable, err)
	}
	return packID, &m, nil
}

// teamAgent is the study owner's agent for one member of a Team: their own
// copy, or the workspace's shared laboratory agent.
func teamAgent(ctx context.Context, tx *store.Tx, packID, owner uuid.UUID, member string) (db.Agent, error) {
	a, err := tx.Q.GetTeamAgent(ctx, db.GetTeamAgentParams{WorkspaceID: tx.WS, PackID: packID, UserID: owner, Member: member})
	if errors.Is(err, pgx.ErrNoRows) {
		return a, fmt.Errorf("%w: the study's owner has no agent for %s", ErrPackUnavailable, member)
	}
	return a, err
}

// worker is who starts the study's current column: the leader of its Team,
// or, with no Team there, the study's agent.
func (e *Engine) worker(ctx context.Context, tx *store.Tx, c db.Card) (string, *pack.Manifest, db.Agent, error) {
	packID, m, err := columnTeam(ctx, tx, c.ID, c.BoardColumn)
	if errors.Is(err, pgx.ErrNoRows) {
		if c.AssigneeID == nil || c.AssigneeType == nil || *c.AssigneeType == "member" {
			return "", nil, db.Agent{}, errNoAgent
		}
		a, err := tx.Q.GetAgent(ctx, db.GetAgentParams{WorkspaceID: tx.WS, ID: *c.AssigneeID})
		return "agent", nil, a, err
	}
	if err != nil {
		return "", nil, db.Agent{}, err
	}
	a, err := teamAgent(ctx, tx, packID, c.OwnerID, m.Leader.Name)
	return "leader", m, a, err
}

// Start enqueues the first run of the study's current column, in the
// caller's transaction: the leader's on a Team column, the study's agent's
// otherwise. A redone column's first run carries the reason for the redo.
// Validation waits for its automatic replay before briefing the lead.
func (e *Engine) Start(ctx context.Context, tx *store.Tx, c db.Card) error {
	role, m, a, err := e.worker(ctx, tx, c)
	if err != nil {
		return err
	}
	if c.BoardColumn == board.Validation {
		waits, err := awaitsRerun(ctx, tx, c.ID)
		if err != nil {
			return err
		}
		if waits {
			if err := e.startRerun(ctx, tx, c); err != nil {
				return err
			}
			replay, err := roundReplay(ctx, tx, c)
			if err != nil || replay == nil {
				return err
			}
		}
	}
	_, err = e.enqueue(ctx, tx, c, role, m, a, c.HandoffNote)
	return err
}

// enqueue queues one run of role on the study's current column. The run
// takes its harness, model and instructions from the owner's agent row, and
// the protocol for its role is appended to them; note, when set, follows the
// study in the prompt.
func (e *Engine) enqueue(ctx context.Context, tx *store.Tx, c db.Card, role string, m *pack.Manifest, a db.Agent, note string) (db.AgentRun, error) {
	p, comments, err := e.runPrompt(ctx, tx, c, role, note)
	if err != nil {
		return db.AgentRun{}, err
	}
	run, err := e.enqueueWithInput(ctx, tx, c, role, m, a, p, assignment(c, note))
	if err != nil {
		return run, err
	}
	_, err = service.DeliverComments(ctx, tx, run, service.DeliveredNextRun, comments)
	return run, err
}

// runPrompt is a run's prompt, with the study's comments it includes; the
// caller, which holds the card lock, gives the run those not yet delivered.
func (e *Engine) runPrompt(ctx context.Context, tx *store.Tx, c db.Card, role, note string) (string, []db.Comment, error) {
	comments, err := tx.Q.ListComments(ctx, db.ListCommentsParams{WorkspaceID: tx.WS, CardID: c.ID})
	if err != nil {
		return "", nil, err
	}
	comments, err = service.CommentsForRun(ctx, tx, comments, nil)
	if err != nil {
		return "", nil, err
	}
	superseded, err := tx.PendingBeforeUserStop(ctx, c.ID)
	if err != nil {
		return "", nil, err
	}
	comments = slices.DeleteFunc(comments, func(comment db.Comment) bool { return superseded[comment.ID] })
	// Read at start, so a change to the research context reaches the next run.
	ws, err := tx.Q.GetWorkspace(ctx, tx.WS)
	if err != nil {
		return "", nil, err
	}
	files, err := tx.Q.CardAttachments(ctx, db.CardAttachmentsParams{WorkspaceID: tx.WS, CardID: &c.ID})
	if err != nil {
		return "", nil, err
	}
	p := prompt(c, role, comments, ws.ResearchContext, files)
	earlierWork := earlierWork
	if c.Kind == "proof" {
		earlierWork = proofBackground
	}
	earlier, err := earlierWork(ctx, tx, c)
	if err != nil {
		return "", nil, err
	}
	if earlier != "" {
		p += "\n" + earlier
	}
	decisions, err := tx.Q.StudyAgentDecisionAnswers(ctx, db.StudyAgentDecisionAnswersParams{WorkspaceID: tx.WS, CardID: c.ID})
	if err != nil {
		return "", nil, err
	}
	var answers strings.Builder
	for _, decision := range decisions {
		answer, err := decisionAnswerNote(decision, true)
		if err != nil {
			return "", nil, err
		}
		if excerpt, truncated := Excerpt(answer, 3000); truncated {
			answer = excerpt + " [truncated]"
		}
		fmt.Fprintf(&answers, "Decision %s at %s: %s\n", decision.ID, decision.DecidedAt.UTC().Format(time.RFC3339), answer)
	}
	if answers.Len() > 0 {
		p += "\nThe following Decision answers were recorded by Lykeion, newest first. Use them as evidence of the researcher's choices for this " + noun(c) + ".\n" +
			fence.Untrusted("Recorded researcher Decision answers", answers.String())
	}
	if c.BoardColumn == board.Validation {
		replay, err := roundReplay(ctx, tx, c)
		if err != nil {
			return "", nil, err
		}
		if replay != nil {
			p += "\nUse Lykeion's official automatic replay record for replay claims. A separate script execution is an independent check.\n" +
				fence.Untrusted("Official automatic replay", replayEvidence(*replay))
		}
		if role != "auditor" {
			mode, err := validationMode(ctx, tx, c.ID)
			if err != nil {
				return "", nil, err
			}
			p += "\n" + modeLines[mode] + "\n"
		}
	}
	if note != "" {
		p += "\n" + note + "\n"
	}
	return p, comments, nil
}

// runCLI is the CLI and model role runs on, and whether only the study
// owner's own machines may take the run. A study's work model decides them for
// every role but the auditor, whatever the agent or its Team would use.
func (e *Engine) runCLI(ctx context.Context, tx *store.Tx, c db.Card, role string, m *pack.Manifest, a db.Agent) (harness, model string, own bool, err error) {
	if c.WorkModel != "" && role != "auditor" {
		return "opencode", c.WorkModel, true, nil
	}
	harness, model = a.Harness, a.Model
	if m != nil && c.StudyCli != nil && c.AuditorCli != nil {
		member := m.Leader
		if role == "auditor" {
			member = m.Auditor
		} else if role != "leader" {
			for _, candidate := range m.Members {
				if candidate.Name == role {
					member = candidate
					break
				}
			}
		}
		harness, model = studyCLI(role, *c.StudyCli, *c.AuditorCli, member.Agent)
	}
	// A laboratory agent runs on its bound runtime's CLI, whatever the study
	// chose; unbound, it keeps its own CLI and its run waits.
	if a.Laboratory != "" {
		harness, model = a.Harness, a.Model
		if a.RuntimeID != nil {
			rt, err := tx.Q.GetRuntime(ctx, db.GetRuntimeParams{WorkspaceID: tx.WS, ID: *a.RuntimeID})
			if err != nil {
				return "", "", false, err
			}
			def, err := team.LaboratoryDef(ctx, tx, a.ID)
			if err != nil {
				return "", "", false, err
			}
			harness = rt.Harness
			model, _ = team.ModelFor(def, rt.Harness)
		}
	}
	return harness, model, false, nil
}

// enqueueWithInput accepts only research inputs from an interrupted run. Agent
// instructions and role protocol are current; execution state is minted anew.
func (e *Engine) enqueueWithInput(ctx context.Context, tx *store.Tx, c db.Card, role string, m *pack.Manifest, a db.Agent, runPrompt, runAssignment string) (db.AgentRun, error) {
	agentID := a.ID
	harness, model, own, err := e.runCLI(ctx, tx, c, role, m, a)
	if err != nil {
		return db.AgentRun{}, err
	}
	instructions := a.Instructions
	if role == "agent" {
		row, err := tx.ShippedSoloTeam(ctx, a.ID, c.BoardColumn)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return db.AgentRun{}, err
		}
		if err == nil {
			var solo pack.Manifest
			if err := json.Unmarshal(row.Manifest, &solo); err != nil {
				return db.AgentRun{}, err
			}
			instructions = soloInstructions(solo)
			if solo.Stage == board.Proof {
				instructions = soloProof(solo, c.BoardColumn)
			}
		}
	}
	template := a.ReportTemplate
	builtIn, err := tx.Q.AgentIsBuiltIn(ctx, db.AgentIsBuiltInParams{WorkspaceID: tx.WS, AgentID: a.ID})
	if err != nil {
		return db.AgentRun{}, err
	}
	if builtIn {
		template = ""
	}
	requiresOutputAttestation := false
	if c.BoardColumn == board.Experimentation {
		requiresOutputAttestation, err = frozenComparisonRequiresAttestation(ctx, tx, c.ID)
		if err != nil {
			return db.AgentRun{}, err
		}
	}
	var protocol string
	if c.Kind == "proof" {
		protocol = proofProtocol(role, c.BoardColumn, m, template)
	} else {
		protocol = Protocol(role, c.BoardColumn, c.ScopeFrom, m, template)
	}
	return e.AgentRuns.Enqueue(ctx, tx, c.OwnerID, service.NewAgentRun{Card: c.ID, Column: c.BoardColumn, Round: c.Round,
		Role: role, Harness: harness, Model: model, OwnMachine: own, Prompt: runPrompt, Agent: &agentID, Assignment: runAssignment,
		RequiresOutputAttestation: requiresOutputAttestation,
		ContinuityScope:           ContinuityScope(c.ID, role, c.BoardColumn, c.Round),
		Skill:                     strings.TrimSpace(instructions + "\n\n" + protocol)})
}

func studyCLI(role, worker, auditor string, def pack.AgentDef) (string, string) {
	cli := worker
	if role == "auditor" {
		cli = auditor
	}
	if len(def.Models) > 0 {
		return cli, def.Models[cli]
	}
	if def.Harness == cli {
		return cli, def.Model
	}
	return cli, ""
}

// ContinuityScope names the CLI session a run continues on its owner's
// daemon: one per role within one attempt at a column. Every attempt (a
// study's first at a column, a redo after a low score, a redo the owner asks
// for) is a new round, so its runs start afresh, while a woken leader resumes
// its session within the attempt.
func ContinuityScope(card uuid.UUID, role, column string, round int32) string {
	return fmt.Sprintf("card:%s/column:%s/round:%d/role:%s", card, column, round, role)
}

// followUp consumes durable composer work only when the current study has no
// active work. A true result also holds scoring while pending input waits for
// active work to settle. The caller holds workspace execution and card locks.
func (e *Engine) followUp(ctx context.Context, tx *store.Tx, c db.Card, runs []db.AgentRun) (bool, error) {
	if !working(c) || (c.GatingUntil != nil && c.GatingUntil.After(e.now())) {
		return false, nil
	}
	pending, err := hasPendingComposer(ctx, tx, c)
	if err != nil || !pending {
		return false, err
	}
	// Failures and system cancellations retain their recovery policy. Only a
	// new message after a user stops a lead can resume that lead.
	seen := map[string]bool{}
	for i := len(runs) - 1; i >= 0; i-- {
		r := runs[i]
		if seen[r.Role] {
			continue
		}
		seen[r.Role] = true
		if accessInterrupted(r) || leads(r.Role) && r.Status == "failed" {
			// Keep pending input from flowing into an audit of older work too.
			return true, nil
		}
		if leads(r.Role) && r.Status == "cancelled" {
			// An explicit new message can resume a run stopped by a person, but
			// older pending input must not immediately undo that person's stop.
			fresh, err := tx.ComposerAfterUserStop(ctx, c.ID, r.ID)
			if err != nil || !fresh {
				return true, err
			}
		}
	}
	active, err := tx.Q.CardInflightStageRuns(ctx, db.CardInflightStageRunsParams{WorkspaceID: tx.WS, CardID: &c.ID})
	if err != nil {
		return false, err
	}
	// Pending composer work belongs to the lead's next input, not an auditor
	// started from an earlier hand-in while that lead is still settling.
	if len(active) > 0 {
		return true, nil
	}
	role, m, a, err := e.worker(ctx, tx, c)
	if errors.Is(err, errNoAgent) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if _, err = e.enqueue(ctx, tx, c, role, m, a, c.HandoffNote); err != nil {
		return false, err
	}
	if err = tx.Q.SupersedeColumnCompletion(ctx, db.SupersedeColumnCompletionParams{WorkspaceID: tx.WS, CardID: c.ID, BoardColumn: c.BoardColumn, Round: c.Round}); err != nil {
		return false, err
	}
	// Invalidate any expired scoring pass that was reading the old completion.
	err = tx.Q.SaveCardFlow(ctx, db.SaveCardFlowParams{WorkspaceID: tx.WS, ID: c.ID, BoardColumn: c.BoardColumn, State: c.State, BlockKind: c.BlockKind, Round: c.Round, Redos: c.Redos, HandoffNote: c.HandoffNote})
	return err == nil, err
}

// hasPendingComposer excludes cancelled, delivered and actively reserved inputs.
func hasPendingComposer(ctx context.Context, tx *store.Tx, c db.Card) (bool, error) {
	return hasPendingComposerSince(ctx, tx, c, time.Time{})
}

func hasPendingComposerSince(ctx context.Context, tx *store.Tx, c db.Card, since time.Time) (bool, error) {
	pending, err := tx.Q.UndeliveredComments(ctx, db.UndeliveredCommentsParams{WorkspaceID: tx.WS, CardID: c.ID, Since: since})
	if err != nil {
		return false, err
	}
	superseded, err := tx.PendingBeforeUserStop(ctx, c.ID)
	if err != nil {
		return false, err
	}
	for _, comment := range pending {
		if comment.ReplyRunID == nil && !superseded[comment.ID] {
			return true, nil
		}
	}
	return false, nil
}

// deferScoringForComments runs under the scoring callback's card lock. Input
// accepted while scoring was outside the transaction must reach current-column
// work before that stale result can advance or finish the study.
func (e *Engine) deferScoringForComments(ctx context.Context, tx *store.Tx, c db.Card) (bool, error) {
	pending, err := hasPendingComposer(ctx, tx, c)
	if err != nil || !pending {
		return false, err
	}
	if err := tx.Q.SetGatingLease(ctx, db.SetGatingLeaseParams{WorkspaceID: tx.WS, ID: c.ID}); err != nil {
		return false, err
	}
	c.GatingUntil = nil
	runs, err := tx.Q.RoundAgentRuns(ctx, db.RoundAgentRunsParams{WorkspaceID: tx.WS, CardID: c.ID, BoardColumn: c.BoardColumn, Round: c.Round})
	if err != nil {
		return false, err
	}
	_, err = e.followUp(ctx, tx, c, runs)
	return true, err
}

// JevFor is the optional Jev client for ancillary tasks. Stage gates use
// ownerJev to distinguish a missing key from one the server cannot read.
func (e *Engine) JevFor(ctx context.Context, ws, user uuid.UUID) *jev.Client {
	j, err := e.ownerJev(ctx, ws, user)
	if err != nil && !errors.Is(err, errNoJev) {
		slog.Warn("typesafe key unavailable", "user", user, "err", err)
	}
	return j
}

// ownerJev asks under the person's own key, or under the server's when they
// saved none and the workspace turned included Jev on. It reads the database,
// so no transaction may be open.
func (e *Engine) ownerJev(ctx context.Context, ws, user uuid.UUID) (*jev.Client, error) {
	if e.Jev != nil {
		return e.Jev, nil
	}
	if e.JevKey != nil && user != uuid.Nil {
		key, err := e.JevKey(ctx, user)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", errUnreadableJevKey, err)
		}
		if key != "" {
			return &jev.Client{BaseURL: jev.BaseURL, Key: key, Model: jev.Model}, nil
		}
	}
	j, err := e.Plan.Jev(ctx, ws)
	if err != nil {
		return nil, jevFailed(err)
	}
	if j == nil {
		return nil, errNoJev
	}
	return j, nil
}

// jevFailed says why Jev gave no answer. Included Jev that is off or used up
// is no Jev at all, so the study's owner decides instead of waiting.
func jevFailed(err error) error {
	if errors.Is(err, jev.ErrAllowance) || errors.Is(err, jev.ErrOff) {
		return fmt.Errorf("%w: %w", errNoJev, err)
	}
	return fmt.Errorf("%w: %w", errJevUnavailable, err)
}
