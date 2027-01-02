package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"lykeion/server/internal/board"
	"lykeion/server/internal/handin"
	"lykeion/server/internal/labmemory"
	"lykeion/server/internal/report"
	"lykeion/server/internal/service"
	"lykeion/server/internal/store"
	"lykeion/server/internal/team"
	"lykeion/server/pkg/agent"
	db "lykeion/server/pkg/db/generated"
)

type newCard struct {
	Machine    *string     `json:"machine"`
	StudyCLI   *string     `json:"study_cli"`
	AuditorCLI *string     `json:"auditor_cli"`
	ResearchID *uuid.UUID  `json:"research_id"`
	Title      string      `json:"title"`
	Question   string      `json:"question"`
	Deadline   *time.Time  `json:"deadline"`
	StartDate  *time.Time  `json:"start_date"`
	Priority   string      `json:"priority"`
	Assignee   *assigneeIn `json:"assignee"`
	Scope      *scopeIn    `json:"scope"`
	// AttachmentIDs are the caller's pending uploads the study takes as its files.
	AttachmentIDs []uuid.UUID  `json:"attachment_ids"`
	Services      []newService `json:"services"`
	// Report false skips the end-of-study report; absent means true.
	Report *bool `json:"report"`
	// WorkModel is the OpenRouter model for the study's work; empty keeps the agents' own.
	WorkModel string `json:"work_model"`
}

func validPlanningPriority(priority string) bool {
	switch priority {
	case "", "none", "urgent", "high", "medium", "low":
		return true
	}
	return false
}

// assigneeIn is Teams by column; an Autoresearch may instead name an agent, or
// an agent for the columns no Team covers.
type assigneeIn struct {
	Type    string               `json:"type"`
	ID      *uuid.UUID           `json:"id"`
	Teams   map[string]uuid.UUID `json:"teams"`
	AgentID *uuid.UUID           `json:"agent_id"`
}

type scopeIn struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// scopeOf gives the stages a scope names, every stage when none is sent.
func scopeOf(s *scopeIn) (from, to string, err error) {
	if s == nil {
		return board.Stages[0], board.Stages[len(board.Stages)-1], nil
	}
	if board.StageIndex(s.From) < 0 || board.StageIndex(s.To) < 0 {
		return "", "", cardInputError("scope names a column outside the stages")
	}
	if board.StageIndex(s.From) > board.StageIndex(s.To) {
		return "", "", cardInputError("scope must run from an earlier stage to a later one")
	}
	return s.From, s.To, nil
}

// studyScope gives the stages a researcher's study covers and who works it:
// the Teams they chose for some of its columns, or one agent for all of them.
// A lone Team with no scope keeps the study in its column.
func studyScope(in newCard) (from, to string, chosen map[string]uuid.UUID, agent *uuid.UUID, err error) {
	a := in.Assignee
	switch {
	case a == nil:
	case a.Type == "member":
		return "", "", nil, nil, cardInputError("a study is worked by one agent or by Teams")
	case (a.Type == "agent" && (a.Teams != nil || a.AgentID != nil)) || (a.Type == "team" && a.AgentID != nil):
		return "", "", nil, nil, cardInputError("a study is worked by one agent or by Teams, not both")
	case a.Type == "agent":
		if a.ID == nil {
			return "", "", nil, nil, cardInputError("assignee id required")
		}
		from, to, err = scopeOf(in.Scope)
		return from, to, nil, a.ID, err
	case a.Type != "team" || a.ID != nil:
		return "", "", nil, nil, checkAssigneeShape(a)
	}
	if from, to, err = scopeOf(in.Scope); err != nil || a == nil {
		return from, to, nil, nil, err
	}
	chosen = a.Teams
	if len(chosen) == 0 {
		return "", "", nil, nil, cardInputError("a Team assignment names no Team")
	}
	for col := range chosen {
		i := board.StageIndex(col)
		switch {
		case i < 0:
			return "", "", nil, nil, cardInputError("a Team is placed on a column outside the stages")
		case len(chosen) == 1 && in.Scope == nil:
			return col, col, chosen, nil, nil
		case i < board.StageIndex(from) || i > board.StageIndex(to):
			return "", "", nil, nil, cardInputError("a Team is placed outside the study's scope")
		}
	}
	return from, to, chosen, nil, nil
}

// checkStudyAgent refuses an agent the creator may not assign.
// An empty from skips the stage check, for a draft whose stages the agent picks.
func checkStudyAgent(ctx context.Context, tx *store.Tx, ws, creator, id uuid.UUID, from, to string) error {
	refused := cardInputError("you can't start a study with this agent")
	var inputErr cardInputError
	if err := checkAssignee(ctx, tx, ws, creator, "agent", id); errors.As(err, &inputErr) {
		return refused
	} else if err != nil {
		return err
	}
	a, err := tx.Q.GetAgent(ctx, db.GetAgentParams{WorkspaceID: ws, ID: id})
	if err != nil {
		return err
	}
	if a.BuiltInKey == "aristotle" {
		return refused
	}
	if from == "" {
		return nil
	}
	return checkAgentStage(a, from, to)
}

// checkAgentStage refuses an agent that takes no study, or a scope beyond its stage.
func checkAgentStage(a db.Agent, from, to string) error {
	if err := board.CheckAgentStage(a.Stage, from, to); err != nil {
		return cardInputError(err.Error())
	}
	return nil
}

// checkAutoresearchStage holds an Autoresearch's agent to its own stage: all of
// the scope for a lone agent, each column no Team covers for a filler.
func checkAutoresearchStage(r *http.Request, tx *store.Tx, ws uuid.UUID, a *assigneeIn, from, to string) error {
	var id *uuid.UUID
	if a.Type == "agent" {
		id = a.ID
	} else {
		id = a.AgentID
	}
	if id == nil {
		return nil
	}
	ag, err := tx.Q.GetAgent(r.Context(), db.GetAgentParams{WorkspaceID: ws, ID: *id})
	if err != nil {
		return err
	}
	if a.Type == "agent" {
		return checkAgentStage(ag, from, to)
	}
	for _, col := range board.Stages[board.StageIndex(from) : board.StageIndex(to)+1] {
		if _, covered := a.Teams[col]; !covered {
			if err := checkAgentStage(ag, col, col); err != nil {
				return err
			}
		}
	}
	return nil
}

// resolveScope gives the stages an Autoresearch's studies cover. A lone Team
// with no wider scope keeps the study in its column; a Team set names an agent
// for the columns no Team covers.
func resolveScope(in newCard) (from, to string, err error) {
	if from, to, err = scopeOf(in.Scope); err != nil {
		return "", "", err
	}
	a := in.Assignee
	if a == nil || a.Type != "team" {
		return from, to, nil
	}
	if len(a.Teams) == 0 {
		return "", "", cardInputError("a Team assignment names no Team")
	}
	for col := range a.Teams {
		if board.StageIndex(col) < 0 {
			return "", "", cardInputError("a Team is placed on a column outside the stages")
		}
	}
	if len(a.Teams) == 1 {
		for col := range a.Teams {
			switch {
			case in.Scope == nil || (from == col && to == col):
				return col, col, nil
			case a.AgentID == nil:
				return "", "", cardInputError("one Team covers its own column only; name an agent to cover more")
			}
		}
	}
	for i := board.StageIndex(from); i <= board.StageIndex(to); i++ {
		if _, ok := a.Teams[board.Stages[i]]; !ok && a.AgentID == nil {
			return "", "", cardInputError("name an agent for the columns no Team covers")
		}
	}
	for col := range a.Teams {
		if i := board.StageIndex(col); i < board.StageIndex(from) || i > board.StageIndex(to) {
			return "", "", cardInputError("a Team is placed outside the study's scope")
		}
	}
	return from, to, nil
}

// checkAssigneeShape refuses an assignee whose fields don't fit its type.
func checkAssigneeShape(a *assigneeIn) error {
	if a == nil {
		return nil
	}
	switch a.Type {
	case "member", "agent":
		if a.ID == nil {
			return cardInputError("assignee id required")
		}
		if a.Teams != nil || a.AgentID != nil {
			return cardInputError("a member or agent assignee takes only an id")
		}
	case "team":
		if a.ID != nil {
			return cardInputError("a Team assignee takes teams and agent_id, not id")
		}
	default:
		return cardInputError("assignee type must be member, agent or team")
	}
	return nil
}

// checkAssigneeRefs refuses an assignee the person cannot assign: a member or
// agent they cannot see, or a Team they have not added.
func checkAssigneeRefs(r *http.Request, tx *store.Tx, ws, user uuid.UUID, a *assigneeIn) error {
	if a.Type != "team" {
		return checkAssignee(r.Context(), tx, ws, user, a.Type, *a.ID)
	}
	for _, pack := range a.Teams {
		if err := ensureTeam(r, tx, user, pack, "study"); err != nil {
			return err
		}
	}
	if a.AgentID != nil {
		return checkAssignee(r.Context(), tx, ws, user, "agent", *a.AgentID)
	}
	return nil
}

// checkAssignee refuses a member or agent the creator cannot assign.
func checkAssignee(ctx context.Context, tx *store.Tx, ws, creator uuid.UUID, typ string, id uuid.UUID) error {
	if typ == "member" {
		if _, err := tx.Q.GetMember(ctx, db.GetMemberParams{WorkspaceID: ws, UserID: id}); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return cardInputError("assignee is not a workspace member")
			}
			return err
		}
		return nil
	}
	a, err := tx.Q.GetAgentForShare(ctx, db.GetAgentForShareParams{WorkspaceID: ws, ID: id})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return cardInputError("agent is unavailable")
		}
		return err
	}
	if !agentVisible(ctx, a, creator) || a.ArchivedAt != nil || (a.Visibility == "private" && a.OwnerID != creator) {
		return cardInputError("agent is unavailable")
	}
	return nil
}

// ensureTeam readies a Team for the person to work a card of kind: a shipped
// Team gives them their agents on the spot, an uploaded one must already be added.
func ensureTeam(r *http.Request, tx *store.Tx, user, pack uuid.UUID, kind string) error {
	err := team.Ensure(r.Context(), tx, user, pack, kind)
	if errors.Is(err, team.ErrNotAdded) {
		return cardInputError(err.Error())
	}
	return teamInput(err)
}

type cardTeamView struct {
	PackID uuid.UUID `json:"pack_id"`
	Name   string    `json:"name"`
	Stage  string    `json:"stage"`
}

// studyView is a card with the Team of each column and the columns whose Team
// is labelled for another stage.
type studyView struct {
	db.Card
	StartDate     *time.Time `json:"start_date"`
	MachineLabel  string     `json:"machine_label"`
	MachineNotice string     `json:"machine_notice"`
	// HoldText says why a study held outside a low score waits for its owner.
	HoldText string                  `json:"hold_text"`
	Teams    map[string]cardTeamView `json:"teams"`
	OffLabel []string                `json:"off_label"`
	// Attachments are the files attached at creation, never their storage.
	Attachments []attachmentView  `json:"attachments"`
	Services    []serviceNameView `json:"services"`
	// HasReport says the study page links to a report.
	HasReport bool `json:"has_report"`
}

type serviceNameView struct {
	Name string `json:"name"`
}

type attachmentView struct {
	RecordKey   string    `json:"record_key,omitempty"`
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	SizeBytes   int64     `json:"size_bytes"`
	ContentType string    `json:"content_type"`
}

func viewOf(r *http.Request, tx *store.Tx, c db.Card) (studyView, error) {
	v := studyView{Card: c, Teams: map[string]cardTeamView{}, OffLabel: []string{}, Attachments: []attachmentView{}, Services: []serviceNameView{}}
	var err error
	v.StartDate, err = tx.StudyStartDate(r.Context(), c.ID)
	if err != nil {
		return v, err
	}
	if v.HasReport, err = report.Has(r.Context(), tx, c); err != nil {
		return v, err
	}
	files, err := tx.Q.CardAttachments(r.Context(), db.CardAttachmentsParams{WorkspaceID: c.WorkspaceID, CardID: &c.ID})
	if err != nil {
		return v, err
	}
	for _, f := range files {
		attachment := attachmentView{ID: f.ID, Name: f.Name, SizeBytes: f.SizeBytes, ContentType: f.ContentType}
		if f.BlobKey == c.WorkspaceID.String()+"/attachments/"+f.ID.String() {
			attachment.RecordKey = f.RecordKey
		}
		v.Attachments = append(v.Attachments, attachment)
	}
	services, err := tx.Q.CardServices(r.Context(), db.CardServicesParams{WorkspaceID: c.WorkspaceID, CardID: &c.ID})
	if err != nil {
		return v, err
	}
	for _, s := range services {
		v.Services = append(v.Services, serviceNameView{Name: *s.ServiceName})
	}
	rows, err := tx.Q.CardTeams(r.Context(), db.CardTeamsParams{WorkspaceID: c.WorkspaceID, CardID: c.ID})
	if err != nil {
		return v, err
	}
	for _, row := range rows {
		v.Teams[row.BoardColumn] = cardTeamView{PackID: row.PackID, Name: row.Name, Stage: row.Stage}
	}
	for _, col := range board.Stages {
		if t, ok := v.Teams[col]; ok && t.Stage != "" && t.Stage != col && c.Kind != "proof" {
			v.OffLabel = append(v.OffLabel, col)
		}
	}
	if c.State == "blocked" && c.BlockKind == "" && c.Ending == "" {
		text, err := tx.Q.CardHoldText(r.Context(), db.CardHoldTextParams{WorkspaceID: c.WorkspaceID, CardID: &c.ID})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return v, err
		}
		v.HoldText = text
	}
	if err := machineView(r.Context(), tx, &v); err != nil {
		return v, err
	}
	return v, nil
}

type cardInputError string

func (e cardInputError) Error() string { return string(e) }

func titleFrom(question string) string {
	question = strings.Join(strings.Fields(question), " ")
	if utf8.RuneCountInString(question) > 80 {
		runes := []rune(question)
		return string(runes[:79]) + "…"
	}
	return question
}

func cardID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, "not found")
		return uuid.Nil, false
	}
	return id, true
}

type duplicateStudy struct{ db.ActiveDuplicateRow }

func (d duplicateStudy) Error() string {
	return fmt.Sprintf("an active study already asks this: #%d", d.Number)
}

type preparedCard struct {
	newCard
	from, to string
	chosen   map[string]uuid.UUID
	agent    *uuid.UUID
	kind     string // "proof", or "" for a study
}

func prepareCard(in newCard) (preparedCard, error) {
	if strings.TrimSpace(in.Question) == "" {
		return preparedCard{}, cardInputError("question required")
	}
	if !validPlanningPriority(in.Priority) {
		return preparedCard{}, cardInputError("invalid priority")
	}
	if in.StartDate != nil && in.Deadline != nil && in.StartDate.After(*in.Deadline) {
		return preparedCard{}, cardInputError("start date must be on or before the due date")
	}
	if err := checkServices(in.Services); err != nil {
		return preparedCard{}, err
	}
	if strings.TrimSpace(in.Title) == "" {
		in.Title = titleFrom(in.Question)
	} else if utf8.RuneCountInString(strings.TrimSpace(in.Title)) > 200 {
		return preparedCard{}, cardInputError("Write a title of 1 to 200 characters.")
	}
	from, to, chosen, agent, err := studyScope(in)
	validCLI := func(s *string) bool { return s == nil || *s == "claude" || *s == "codex" }
	if err == nil && (!validCLI(in.StudyCLI) || !validCLI(in.AuditorCLI)) {
		err = cardInputError("invalid CLI")
	}
	if err == nil && ((in.AuditorCLI == nil) != (in.StudyCLI == nil) || (in.AuditorCLI != nil && agent != nil)) {
		err = cardInputError("auditor CLI requires a Team and a study CLI")
	}
	if err == nil && in.WorkModel != "" && in.StudyCLI != nil {
		err = cardInputError("Choose a work model or a study CLI, not both.")
	}
	if err != nil {
		return preparedCard{}, cardInputError(err.Error())
	}
	return preparedCard{newCard: in, from: from, to: to, chosen: chosen, agent: agent}, nil
}

func lockCardCreation(r *http.Request, tx *store.Tx) error {
	if _, err := tx.Q.LockWorkspaceExecution(r.Context(), tx.WS); err != nil {
		return err
	}
	return tx.Q.LockWorkspaceEvents(r.Context(), tx.WS)
}

func (in preparedCard) checkAssignment(r *http.Request, tx *store.Tx, user uuid.UUID) (map[string]uuid.UUID, error) {
	ws, agent := tx.WS, in.agent
	if in.ResearchID != nil {
		if _, err := tx.Q.GetResearch(r.Context(), db.GetResearchParams{WorkspaceID: ws, ID: *in.ResearchID}); err != nil {
			if errors.Is(err, pgx.ErrNoRows) && in.kind != "proof" {
				return nil, cardInputError("research is not in this workspace")
			}
			return nil, err
		}
	}
	if in.kind == "proof" {
		return in.checkProver(r, tx, user)
	}
	// Every column has a Team, or the study its agent, from the start, so
	// the study starts at once.
	var teams map[string]uuid.UUID
	var err error
	if agent != nil {
		if err := checkStudyAgent(r.Context(), tx, ws, user, *agent, in.from, in.to); err != nil {
			return nil, err
		}
	} else {
		if teams, err = team.ColumnTeams(r.Context(), tx, in.from, in.to, in.chosen); err != nil {
			return nil, err
		}
		for _, col := range board.Stages[board.StageIndex(in.from) : board.StageIndex(in.to)+1] {
			if err := ensureTeam(r, tx, user, teams[col], "study"); err != nil {
				return nil, err
			}
		}
	}
	return teams, nil
}

// checkProver is checkAssignment for a proof: one proof agent, or one proof
// Team for every stage an agent works. The recheck, the last, has none.
func (in preparedCard) checkProver(r *http.Request, tx *store.Tx, user uuid.UUID) (map[string]uuid.UUID, error) {
	if in.agent != nil {
		if err := checkAssignee(r.Context(), tx, tx.WS, user, "agent", *in.agent); err != nil {
			return nil, err
		}
		a, err := tx.Q.GetAgent(r.Context(), db.GetAgentParams{WorkspaceID: tx.WS, ID: *in.agent})
		if err != nil {
			return nil, err
		}
		if err := board.CheckWorker("proof", "agent", a.Stage); err != nil {
			return nil, cardInputError(err.Error())
		}
		return nil, nil
	}
	pack, ok := in.chosen[board.Proof]
	if !ok {
		p, err := tx.Q.DefaultStageTeam(r.Context(), db.DefaultStageTeamParams{WorkspaceID: tx.WS, Stage: board.Proof})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, team.NoBuiltInError{Stage: board.Proof}
		}
		if err != nil {
			return nil, err
		}
		pack = p.ID
	}
	if err := ensureTeam(r, tx, user, pack, "proof"); err != nil {
		return nil, err
	}
	teams := map[string]uuid.UUID{}
	for _, col := range []string{board.Grounding, board.Hypotheses, board.Experimentation} {
		teams[col] = pack
	}
	return teams, nil
}

// createCardTx runs under the workspace execution and event locks.
func (h *H) createCardTx(r *http.Request, tx *store.Tx, user uuid.UUID, in preparedCard, files []db.Attachment, c *studyView) error {
	ws := tx.WS
	from, to, agent := in.from, in.to, in.agent
	services, err := pendingServices(r, tx, ws, user, in.Services)
	if err != nil {
		return err
	}
	if err := checkStudyFileLimits(append(slices.Clone(files), services...)); err != nil {
		return err
	}
	teams, err := in.checkAssignment(r, tx, user)
	if err != nil {
		return err
	}
	assignee := "team"
	if agent != nil {
		assignee = "agent"
	}
	params := db.CreateCardParams{
		WorkspaceID: ws, Title: in.Title, Question: in.Question, OwnerID: user, ResearchID: in.ResearchID,
		Deadline: in.Deadline, ScopeFrom: from, ScopeTo: to, BoardColumn: from,
		AssigneeType: &assignee, AssigneeID: agent, Round: 1,
		StudyCli: in.StudyCLI, AuditorCli: in.AuditorCLI, Kind: in.kind, WorkModel: in.WorkModel,
	}
	if in.Machine != nil {
		params.Machine, err = h.machineFor(r.Context(), tx, user, *in.Machine)
		if err != nil {
			return err
		}
	}
	// The engine applies a work model to any card that has one, proofs included.
	if in.kind == "proof" && in.WorkModel != "" {
		return cardInputError("A proof takes no work model.")
	}
	if err := checkWorkModel(r.Context(), tx, user, in.WorkModel, params.Machine); err != nil {
		return err
	}
	// No study may ask what an active study asks. The workspace lock makes two
	// identical studies created at once see each other.
	if in.kind != "proof" {
		d, err := tx.Q.ActiveDuplicate(r.Context(), db.ActiveDuplicateParams{WorkspaceID: ws, Title: in.Title, Question: in.Question})
		switch {
		case err == nil:
			return duplicateStudy{d}
		case !errors.Is(err, pgx.ErrNoRows):
			return err
		}
	}
	n, err := tx.Q.NextCardNumber(r.Context(), ws)
	if err != nil {
		return err
	}
	params.Number = n
	card, err := tx.Q.CreateCard(r.Context(), params)
	if err != nil {
		return err
	}
	if in.Priority != "" && in.Priority != "none" {
		if err := tx.SetStudyPriority(r.Context(), card.ID, in.Priority); err != nil {
			return err
		}
		card.Priority = in.Priority
	}
	if in.StartDate != nil {
		if err := tx.SetStudyStartDate(r.Context(), card.ID, in.StartDate); err != nil {
			return err
		}
	}
	if in.Report != nil && !*in.Report {
		if err := tx.SetStudyReport(r.Context(), card.ID, false); err != nil {
			return err
		}
		card.Report = false
	}
	for col, pack := range teams {
		if err := tx.Q.InsertCardTeam(r.Context(), db.InsertCardTeamParams{WorkspaceID: ws, CardID: card.ID, BoardColumn: col, PackID: pack}); err != nil {
			return err
		}
	}
	if err := linkStudyFiles(r, tx, h.Blobs, card, files); err != nil {
		return err
	}
	if err := linkStudyServices(r, tx, card, user, in.Services); err != nil {
		return err
	}
	if *c, err = viewOf(r, tx, card); err != nil {
		return err
	}
	if err := tx.Emit(r.Context(), "card.created", &c.ID, store.User(user), map[string]any{"number": c.Number, "title": c.Title}); err != nil {
		return err
	}
	if engine := h.Engine; engine != nil {
		tx.AfterPublish(func() { engine.Kick(ws, c.ID) })
	}
	return nil
}

func answerCardCreate(w http.ResponseWriter, r *http.Request, err error) bool {
	var d duplicateStudy
	var noBuiltIn team.NoBuiltInError
	switch {
	case errors.As(err, &d):
		writeJSON(w, 409, map[string]any{"error": d.Error(), "card_id": d.ID, "number": d.Number})
		return false
	case errors.As(err, &noBuiltIn):
		writeErr(w, 422, noBuiltIn.Error())
		return false
	default:
		return answer(w, r, err)
	}
}

func (h *H) createCard(w http.ResponseWriter, r *http.Request) {
	var in newCard
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "invalid card: "+err.Error())
		return
	}
	study, err := prepareCard(in)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	files, err := h.studyFiles(r, in.AttachmentIDs)
	if !answer(w, r, err) {
		return
	}
	var c studyView
	err = h.inWS(r, func(tx *store.Tx, ws, user uuid.UUID) error {
		if err := lockCardCreation(r, tx); err != nil {
			return err
		}
		return h.createCardTx(r, tx, user, study, files, &c)
	})
	if answerCardCreate(w, r, err) {
		writeJSON(w, 201, c)
	}
}

var errTeamStarted = errors.New("that column has been reached")

// setCardTeams changes the Team of columns the study has not reached.
func (h *H) setCardTeams(w http.ResponseWriter, r *http.Request) {
	id, ok := cardID(w, r)
	if !ok {
		return
	}
	var in map[string]uuid.UUID
	if err := readJSON(r, &in); err != nil || len(in) == 0 {
		writeErr(w, 400, "send a Team id for each column to change")
		return
	}
	var out studyView
	err := h.inWS(r, func(tx *store.Tx, ws, user uuid.UUID) error {
		c, err := tx.Q.LockCard(r.Context(), db.LockCardParams{ID: id, WorkspaceID: ws})
		if err != nil {
			return err
		}
		if err := refuseProof(c, "A proof keeps its Team."); err != nil {
			return err
		}
		if c.OwnerID != user {
			return forbidden("only the study's owner changes its Teams")
		}
		if c.AssigneeType == nil || *c.AssigneeType != "team" {
			return cardInputError("only a study assigned a Team has Teams to change")
		}
		for col, pack := range in {
			i := board.StageIndex(col)
			if i < board.StageIndex(c.ScopeFrom) || i > board.StageIndex(c.ScopeTo) {
				return cardInputError("column " + col + " is outside the study's scope")
			}
			if c.Ending != "" || i <= board.StageIndex(c.BoardColumn) {
				return errTeamStarted
			}
			if err := ensureTeam(r, tx, c.OwnerID, pack, c.Kind); err != nil {
				return err
			}
			if err := tx.Q.SetCardTeam(r.Context(), db.SetCardTeamParams{WorkspaceID: ws, CardID: id, BoardColumn: col, PackID: pack}); err != nil {
				return err
			}
		}
		if out, err = viewOf(r, tx, c); err != nil {
			return err
		}
		return tx.Emit(r.Context(), "card.teams_changed", &id, store.User(user), map[string]any{"teams": in})
	})
	var inputErr cardInputError
	switch {
	case errors.Is(err, errTeamStarted):
		writeErr(w, 409, err.Error())
	case errors.As(err, &inputErr):
		writeErr(w, 400, inputErr.Error())
	default:
		if answer(w, r, err) {
			writeJSON(w, 200, out)
		}
	}
}

type cardListView struct {
	db.ListCardsRow
	Teams       map[string]cardTeamView `json:"teams"`
	StartDate   *time.Time              `json:"start_date"`
	HoldText    string                  `json:"hold_text"`
	RunningCLIs []store.CardRunningCLI  `json:"running_clis"`
}

func (h *H) listCards(w http.ResponseWriter, r *http.Request) {
	cards := []cardListView{}
	err := h.inWS(r, func(tx *store.Tx, ws, _ uuid.UUID) error {
		rows, err := tx.Q.ListCards(r.Context(), ws)
		if err != nil {
			return err
		}
		starts, err := tx.StudyStartDates(r.Context())
		if err != nil {
			return err
		}
		assignments, err := tx.CardTeamAssignments(r.Context())
		if err != nil {
			return err
		}
		running, err := tx.CardRunningCLIs(r.Context())
		if err != nil {
			return err
		}
		clisByCard := make(map[uuid.UUID][]store.CardRunningCLI)
		for _, cli := range running {
			clisByCard[cli.CardID] = append(clisByCard[cli.CardID], cli)
		}
		byCard := make(map[uuid.UUID]map[string]cardTeamView)
		for _, assignment := range assignments {
			if byCard[assignment.CardID] == nil {
				byCard[assignment.CardID] = make(map[string]cardTeamView)
			}
			byCard[assignment.CardID][assignment.Column] = cardTeamView{PackID: assignment.PackID, Name: assignment.Name, Stage: assignment.Stage}
		}
		for _, card := range rows {
			teams := byCard[card.ID]
			if teams == nil {
				teams = map[string]cardTeamView{}
			}
			var start *time.Time
			if date, ok := starts[card.ID]; ok {
				start = &date
			}
			var hold string
			if card.State == "blocked" && card.BlockKind == "" && card.Ending == "" {
				hold, err = tx.Q.CardHoldText(r.Context(), db.CardHoldTextParams{WorkspaceID: ws, CardID: &card.ID})
				if err != nil && !errors.Is(err, pgx.ErrNoRows) {
					return err
				}
			}
			cards = append(cards, cardListView{ListCardsRow: card, Teams: teams, StartDate: start, HoldText: hold, RunningCLIs: clisByCard[card.ID]})
		}
		return nil
	})
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, cards)
}

// cardRuns lists a card's agent runs, oldest first, for its transcript.
func (h *H) cardRuns(w http.ResponseWriter, r *http.Request) {
	id, ok := cardID(w, r)
	if !ok {
		return
	}
	runs := []db.CardAgentRunsRow{}
	err := h.inWS(r, func(tx *store.Tx, ws, _ uuid.UUID) error {
		if _, err := tx.Q.GetCard(r.Context(), db.GetCardParams{WorkspaceID: ws, ID: id}); err != nil {
			return err
		}
		var err error
		runs, err = tx.Q.CardAgentRuns(r.Context(), db.CardAgentRunsParams{WorkspaceID: ws, CardID: &id})
		return err
	})
	if err != nil {
		fail(w, r, err)
		return
	}
	if runs == nil {
		runs = []db.CardAgentRunsRow{}
	}
	writeJSON(w, http.StatusOK, runs)
}

func (h *H) getCard(w http.ResponseWriter, r *http.Request) {
	id, ok := cardID(w, r)
	if !ok {
		return
	}
	// The card names its Teams, so a colleague who cannot see an uploaded
	// Team still reads which ones the study runs on.
	var v studyView
	err := h.inWS(r, func(tx *store.Tx, ws, _ uuid.UUID) error {
		c, err := tx.Q.GetCard(r.Context(), db.GetCardParams{WorkspaceID: ws, ID: id})
		if err != nil {
			return err
		}
		v, err = viewOf(r, tx, c)
		return err
	})
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (h *H) createComment(w http.ResponseWriter, r *http.Request) {
	id, ok := cardID(w, r)
	if !ok {
		return
	}
	var in struct {
		Body          string      `json:"body"`
		TargetRunID   *uuid.UUID  `json:"target_run_id"`
		AttachmentIDs []uuid.UUID `json:"attachment_ids"`
	}
	if err := readJSON(r, &in); err != nil || (strings.TrimSpace(in.Body) == "" && len(in.AttachmentIDs) == 0) {
		writeErr(w, http.StatusBadRequest, "body required")
		return
	}
	// Postgres TEXT cannot store NUL, which would otherwise fail the insert as a 500.
	if strings.ContainsRune(in.Body, 0) {
		writeErr(w, http.StatusBadRequest, "body must not contain NUL")
		return
	}
	files, err := h.studyFiles(r, in.AttachmentIDs)
	if !answer(w, r, err) {
		return
	}
	var comment db.Comment
	err = h.inWS(r, func(tx *store.Tx, ws, user uuid.UUID) error {
		if _, err := tx.Q.LockWorkspaceExecution(r.Context(), ws); err != nil {
			return err
		}
		if _, err := tx.Q.LockCard(r.Context(), db.LockCardParams{WorkspaceID: ws, ID: id}); err != nil {
			return err
		}
		var attempt *int32
		if in.TargetRunID != nil {
			run, err := tx.Q.GetAgentRun(r.Context(), db.GetAgentRunParams{WorkspaceID: ws, ID: *in.TargetRunID})
			if err != nil {
				return err
			}
			if run.CardID == nil || *run.CardID != id {
				return pgx.ErrNoRows
			}
			// Claude and ACP providers take a comment in their running turn.
			if run.Status == "running" && (run.Harness == "claude" || agent.IsACP(run.Harness)) && run.Kind == "role" {
				attempt = &run.Attempt
			}
		}
		var err error
		comment, err = tx.Q.CreateComment(r.Context(), db.CreateCommentParams{
			WorkspaceID: ws, CardID: id, AuthorID: user, Body: in.Body, ReplyRunID: in.TargetRunID, SteerAttempt: attempt,
		})
		if err != nil {
			return err
		}
		for _, f := range files {
			n, err := tx.Q.LinkCommentAttachment(r.Context(), db.LinkCommentAttachmentParams{CommentID: &comment.ID, WorkspaceID: ws, UploaderID: user, ID: f.ID})
			if err != nil {
				return err
			}
			if n != 1 {
				return errFileTaken
			}
		}
		// The engine reads the comment once it is committed.
		if h.Engine != nil {
			c := comment
			tx.AfterCommit(func() { h.Engine.OnComment(c.WorkspaceID, c.CardID, c.AuthorID, c.ID, c.ReplyRunID) })
		}
		return tx.Emit(r.Context(), "comment.created", &id, store.User(user), map[string]string{
			"comment_id": comment.ID.String(),
		})
	})
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, listedComment{Comment: comment, Attachments: commentFileViews(files)})
}

func (h *H) cancelComment(w http.ResponseWriter, r *http.Request) {
	id, ok := cardID(w, r)
	if !ok {
		return
	}
	comment, err := uuid.Parse(chi.URLParam(r, "comment"))
	if err != nil {
		writeErr(w, 404, "not found")
		return
	}
	err = h.inWS(r, func(tx *store.Tx, ws, user uuid.UUID) error {
		if _, err := tx.Q.LockWorkspaceExecution(r.Context(), ws); err != nil {
			return err
		}
		if _, err := tx.Q.LockCard(r.Context(), db.LockCardParams{WorkspaceID: ws, ID: id}); err != nil {
			return err
		}
		ok, err := tx.CancelStudyComment(r.Context(), id, comment, user)
		if err != nil {
			return err
		}
		if !ok {
			return pgx.ErrNoRows
		}
		// A reply still queued answers the messages left, or nothing.
		if h.Engine != nil {
			replies, err := tx.Q.CommentReplies(r.Context(), db.CommentRepliesParams{WorkspaceID: ws, CardID: id})
			if err != nil {
				return err
			}
			for _, cr := range replies {
				if cr.CommentID == comment && cr.Status == "queued" {
					if err := h.Engine.RefreshReply(r.Context(), tx, db.AgentRun{ID: cr.AgentRunID}); err != nil {
						return err
					}
				}
			}
		}
		return tx.Emit(r.Context(), "comment.cancelled", &id, store.User(user), map[string]string{"comment_id": comment.String()})
	})
	if err != nil {
		fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// listedComment is a comment with where it went: which run's work it
// reached and how, or nil while it waits for the next step.
type listedComment struct {
	Attachments []commentFile `json:"attachments,omitempty"`
	Cancelled   bool          `json:"cancelled,omitempty"`
	db.Comment
	Delivery *commentDelivery `json:"delivery"`
	Reply    *commentReply    `json:"reply"`
}

// commentReply is the agent's reply to an owner's message.
type commentReply struct {
	AgentRunID uuid.UUID `json:"agent_run_id"`
	Status     string    `json:"status"`
	Answer     string    `json:"answer,omitempty"`
	Needs      string    `json:"needs,omitempty"`
	Waiting    string    `json:"waiting,omitempty"`
}

// replyView maps a reply run's state and hand-in to what the owner sees.
// Needs is judged against the study as it is now: an ended study is never
// reopened or redone, so more work there means a new study.
func replyView(row db.CommentRepliesRow, card db.Card) *commentReply {
	v := &commentReply{AgentRunID: row.AgentRunID}
	switch row.Status {
	case "queued", "dispatched":
		v.Status, v.Waiting = "queued", row.Waiting
	case "running":
		v.Status = "running"
	case "completed":
		raw, _ := json.Marshal(row.HandIn)
		h, probs := handin.ParseReply(raw)
		if row.HandIn == nil || len(probs) > 0 || h.Status != "done" {
			v.Status = "failed"
			return v
		}
		v.Status, v.Answer = "answered", h.Answer
		switch {
		case h.Needs == "none":
		case card.Ending != "":
			v.Needs = "new_study"
		case h.Needs == "reopen" && board.Reopenable(card):
			v.Needs = "reopen"
		case h.Needs == "redo" && board.Redoable(card):
			v.Needs = "redo"
		case h.Needs == "new_study":
			v.Needs = "new_study"
		}
	default:
		v.Status = "failed"
	}
	return v
}

type commentDelivery struct {
	How  string `json:"how"`
	Role string `json:"role"`
}

func (h *H) listComments(w http.ResponseWriter, r *http.Request) {
	id, ok := cardID(w, r)
	if !ok {
		return
	}
	out := []listedComment{}
	err := h.inWS(r, func(tx *store.Tx, ws, who uuid.UUID) error {
		card, err := tx.Q.GetCard(r.Context(), db.GetCardParams{WorkspaceID: ws, ID: id})
		if err != nil {
			return err
		}
		// Timeline lists exclude cancellations. A citation explicitly requests a
		// single historical source, using the same member projection as the chat.
		if r.URL.Query().Has("cite") {
			ref, err := labmemory.ParseRef("comment:" + r.URL.Query().Get("cite"))
			if err != nil {
				return pgx.ErrNoRows
			}
			fact, err := labmemory.Read(r.Context(), tx, who, ref)
			if errors.Is(err, labmemory.ErrNotFound) {
				return nil
			}
			if err != nil {
				return err
			}
			if !slices.ContainsFunc(fact.Links, func(l labmemory.Ref) bool { return l.ID == id }) {
				return nil
			}
			var comment db.Comment
			if err = json.Unmarshal([]byte(fact.Text), &comment); err != nil {
				return err
			}
			out = append(out, listedComment{Comment: comment, Cancelled: fact.Superseded})
			return nil
		}
		comments, err := tx.Q.ListComments(r.Context(), db.ListCommentsParams{WorkspaceID: ws, CardID: id})
		if err != nil {
			return err
		}
		receipts, err := tx.Q.CommentDeliveries(r.Context(), db.CommentDeliveriesParams{WorkspaceID: ws, CardID: id})
		if err != nil {
			return err
		}
		replies, err := tx.Q.CommentReplies(r.Context(), db.CommentRepliesParams{WorkspaceID: ws, CardID: id})
		if err != nil {
			return err
		}
		replied := map[uuid.UUID]*commentReply{}
		for _, cr := range replies {
			replied[cr.CommentID] = replyView(cr, card)
		}
		went := map[uuid.UUID]*commentDelivery{}
		for _, body := range receipts {
			var d service.CommentDelivery
			if json.Unmarshal(body, &d) == nil {
				went[d.CommentID] = &commentDelivery{How: d.How, Role: d.Role}
			}
		}
		for _, c := range comments {
			files, err := tx.Q.CommentAttachments(r.Context(), db.CommentAttachmentsParams{WorkspaceID: ws, CommentID: &c.ID})
			if err != nil {
				return err
			}
			out = append(out, listedComment{Comment: c, Delivery: went[c.ID], Reply: replied[c.ID], Attachments: commentFileViews(files)})
		}
		return nil
	})
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *H) cardEvents(w http.ResponseWriter, r *http.Request) {
	id, ok := cardID(w, r)
	if !ok {
		return
	}
	var after int64
	if value, present := r.URL.Query()["after"]; present {
		if len(value) != 1 {
			writeErr(w, http.StatusBadRequest, "after must be a non-negative integer")
			return
		}
		parsed, err := strconv.ParseInt(value[0], 10, 64)
		if err != nil || parsed < 0 {
			writeErr(w, http.StatusBadRequest, "after must be a non-negative integer")
			return
		}
		after = parsed
	}
	events := []db.Event{}
	err := h.inWS(r, func(tx *store.Tx, ws, _ uuid.UUID) error {
		if _, err := tx.Q.GetCard(r.Context(), db.GetCardParams{WorkspaceID: ws, ID: id}); err != nil {
			return err
		}
		var err error
		events, err = tx.Q.CardEventsAfter(r.Context(), db.CardEventsAfterParams{WorkspaceID: ws, CardID: id, After: after})
		return err
	})
	if err != nil {
		fail(w, r, err)
		return
	}
	if events == nil {
		events = []db.Event{}
	}
	writeJSON(w, http.StatusOK, events)
}

// resolveInbox is the owner saying a machine's wait is dealt with: the
// machine is cleared, as a pass at daemon start would, which is the only
// other way a fence breach clears. Only an open wait of the caller's own
// does anything.
func (h *H) resolveInbox(w http.ResponseWriter, r *http.Request) {
	id, ok := cardID(w, r)
	if !ok {
		return
	}
	// The shared legacy route dispatches private notes before machine actions.
	var manual bool
	err := h.inWS(r, func(tx *store.Tx, ws, user uuid.UUID) error {
		item, e := tx.Q.GetDecision(r.Context(), db.GetDecisionParams{ID: id, WorkspaceID: ws, Viewer: user})
		if e == nil {
			manual = item.InboxItem.Kind == "manual_decision"
		}
		return e
	})
	if err != nil {
		fail(w, r, err)
		return
	}
	if manual {
		h.closeManualDecision(w, r, "decided")
		return
	}

	err = h.inWS(r, func(tx *store.Tx, ws, user uuid.UUID) error {
		item, err := tx.Q.ResolveOpenOwnerItem(r.Context(), db.ResolveOpenOwnerItemParams{ID: id, WorkspaceID: ws, UserID: user})
		if err != nil {
			return err
		}
		if item.RuntimeID != nil {
			// A machine that is no longer the caller's stays as it is.
			if err := service.ClearRuntime(r.Context(), tx, user, *item.RuntimeID); err != nil && !errors.Is(err, service.ErrNotYours) {
				return err
			}
		}
		return tx.Emit(r.Context(), "inbox.resolved", item.CardID, store.User(user), map[string]string{"inbox_item_id": id.String()})
	})
	if err != nil {
		fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// deleteCard removes a study and everything recorded on it, at any point of
// its work. Its open agent runs are cancelled first, so
// their tokens stop working. Its events stay, with the card's id in the
// payload; the database clears their card reference and drops its runs.
func (h *H) deleteCard(w http.ResponseWriter, r *http.Request) {
	id, ok := cardID(w, r)
	if !ok {
		return
	}
	err := h.inWS(r, func(tx *store.Tx, ws, user uuid.UUID) error {
		if _, err := tx.Q.LockWorkspaceExecution(r.Context(), ws); err != nil {
			return err
		}
		if err := tx.Q.LockWorkspaceEvents(r.Context(), ws); err != nil {
			return err
		}
		c, err := tx.Q.LockCard(r.Context(), db.LockCardParams{ID: id, WorkspaceID: ws})
		if err != nil {
			return err
		}
		if err := service.CancelCardRuns(r.Context(), tx, user, id); err != nil {
			return err
		}
		runs, err := tx.Q.FailRunsForDeletedCard(r.Context(), db.FailRunsForDeletedCardParams{WorkspaceID: ws, CardID: &id})
		if err != nil {
			return err
		}
		for _, run := range runs {
			if err := tx.Emit(r.Context(), "autoresearch_run.failed", nil, store.User(user), map[string]any{
				"run_id": run.ID, "autoresearch_id": run.AutoresearchID, "status": run.Status, "reason": run.Reason,
				"source": run.Source, "card_id": run.CardID, "agent_run_id": run.AgentRunID,
			}); err != nil {
				return err
			}
		}
		files, err := tx.Q.CardAttachments(r.Context(), db.CardAttachmentsParams{WorkspaceID: ws, CardID: &id})
		if err != nil {
			return err
		}
		blobKeys, err := tx.Q.CardBlobKeys(r.Context(), db.CardBlobKeysParams{WorkspaceID: ws, CardID: id})
		if err != nil {
			return err
		}
		services, err := tx.Q.CardServices(r.Context(), db.CardServicesParams{WorkspaceID: ws, CardID: &id})
		if err != nil {
			return err
		}
		files = append(files, services...)
		commentFiles, err := tx.Q.CardCommentAttachments(r.Context(), db.CardCommentAttachmentsParams{WorkspaceID: ws, CardID: id})
		if err != nil {
			return err
		}
		files = append(files, commentFiles...)
		if err := tx.Q.DeleteCard(r.Context(), db.DeleteCardParams{ID: id, WorkspaceID: ws}); err != nil {
			return err
		}
		h.deleteFilesAfterCommit(r, tx, files)
		h.deleteBlobsAfterCommit(r, tx, blobKeys)
		return tx.Emit(r.Context(), "card.deleted", nil, store.User(user), map[string]any{"card_id": id, "number": c.Number})
	})
	if answer(w, r, err) {
		w.WriteHeader(http.StatusNoContent)
	}
}

// machineFor resolves only runtimes the study owner may use in this workspace.
func (h *H) machineFor(ctx context.Context, tx *store.Tx, user uuid.UUID, ref string) (*string, error) {
	if ref == "" || ref == "mine" {
		return nil, nil
	}
	rows, err := tx.Q.ListRuntimes(ctx, tx.WS)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		label := row.DeviceName
		if row.CustomName != nil {
			label = *row.CustomName
		}
		if row.DaemonID != ref && label != ref {
			continue
		}
		rt, err := tx.Q.GetRuntime(ctx, db.GetRuntimeParams{WorkspaceID: tx.WS, ID: row.ID})
		if err != nil {
			return nil, err
		}
		allowed, err := service.RuntimeAllowsUser(ctx, tx, rt, user)
		if err != nil {
			return nil, err
		}
		if allowed {
			return &rt.DaemonID, nil
		}
	}
	return nil, cardInputError("No machine named " + ref + " is shared with you")
}

func machineView(ctx context.Context, tx *store.Tx, v *studyView) error {
	if v.Machine == nil {
		v.MachineLabel = "My machines"
		return nil
	}
	rows, err := tx.Q.ListRuntimes(ctx, tx.WS)
	if err != nil {
		return err
	}
	available, ownersOnly := map[string]bool{}, map[string]bool{}
	allowedAny := false
	for _, row := range rows {
		if row.DaemonID != *v.Machine {
			continue
		}
		rt, err := tx.Q.GetRuntime(ctx, db.GetRuntimeParams{WorkspaceID: tx.WS, ID: row.ID})
		if err != nil {
			return err
		}
		if v.MachineLabel == "" {
			label := rt.DeviceName
			if rt.CustomName != nil {
				label = *rt.CustomName
			}
			owner, err := tx.Q.GetUser(ctx, rt.OwnerID)
			if err != nil {
				return err
			}
			ownerName := owner.Name
			if ownerName == "" {
				ownerName = owner.Email
			}
			v.MachineLabel = label + " (" + ownerName + ")"
		}
		allowed, err := service.RuntimeAllowsUser(ctx, tx, rt, v.OwnerID)
		if err != nil {
			return err
		}
		if !allowed {
			continue
		}
		allowedAny = true
		// Without an API key a CLI runs only its owner's studies.
		if rt.OwnerID == v.OwnerID || rt.HasApiKey {
			available[rt.Harness] = true
		} else {
			ownersOnly[rt.Harness] = true
		}
	}
	if v.MachineLabel == "" {
		v.MachineLabel = *v.Machine
	}
	if !allowedAny {
		v.MachineNotice = "This " + v.Kind + "'s machine is no longer shared with you; choose another."
		return nil
	}
	needed := map[string]bool{}
	if v.WorkModel != "" {
		// The auditor's machine is the lab's concern.
		needed["opencode"] = true
	} else if v.StudyCli != nil && v.AuditorCli != nil {
		runs, err := tx.Q.CardAgentRuns(ctx, db.CardAgentRunsParams{WorkspaceID: tx.WS, CardID: &v.ID})
		if err != nil {
			return err
		}
		for _, run := range runs {
			if run.Status == "queued" || run.Status == "dispatched" || run.Status == "running" {
				needed[run.Harness] = true
			}
		}
	} else {
		for _, t := range v.Teams {
			agents, err := tx.Q.TeamAgentsFor(ctx, db.TeamAgentsForParams{WorkspaceID: tx.WS, PackID: t.PackID, UserID: v.OwnerID})
			if err != nil {
				return err
			}
			for _, member := range agents {
				harness, err := tx.Q.AgentHarnessForHistory(ctx, db.AgentHarnessForHistoryParams{WorkspaceID: tx.WS, ID: member.AgentID})
				if err != nil {
					return err
				}
				needed[harness] = true
			}
		}
	}
	for _, p := range agent.Providers {
		if needed[p.Key] && !available[p.Key] {
			v.MachineNotice = "This " + v.Kind + "'s machine has no " + p.Name + " shared with you; choose another."
			if ownersOnly[p.Key] {
				v.MachineNotice = "This " + v.Kind + "'s machine " + service.OwnersOnly(p.Key).Error() + "; choose another."
			}
			break
		}
	}
	return nil
}

func (h *H) setCardMachine(w http.ResponseWriter, r *http.Request) {
	id, ok := cardID(w, r)
	if !ok {
		return
	}
	var out studyView
	err := h.inWS(r, func(tx *store.Tx, ws, user uuid.UUID) error {
		if _, err := tx.Q.LockWorkspaceExecution(r.Context(), ws); err != nil {
			return err
		}
		if err := tx.Q.WaitLockCard(r.Context(), id); err != nil {
			return err
		}
		c, err := tx.Q.LockCard(r.Context(), db.LockCardParams{WorkspaceID: ws, ID: id})
		if err != nil {
			return err
		}
		if c.OwnerID != user {
			return forbidden("only the " + c.Kind + "'s owner changes its machine")
		}
		var in struct {
			Machine *string `json:"machine"`
		}
		if err := readJSON(r, &in); err != nil {
			return cardInputError("invalid machine: " + err.Error())
		}
		var machine *string
		if in.Machine != nil {
			machine, err = h.machineFor(r.Context(), tx, user, *in.Machine)
			if err != nil {
				return err
			}
		}
		own, err := tx.Q.HasWorkModelRun(r.Context(), db.HasWorkModelRunParams{WorkspaceID: ws, CardID: id})
		if err != nil {
			return err
		}
		if own || c.WorkModel != "" {
			if err := checkWorkMachine(r.Context(), tx, user, machine); err != nil {
				return err
			}
		}
		if _, err := tx.Q.SetCardMachine(r.Context(), db.SetCardMachineParams{WorkspaceID: ws, ID: id, Machine: machine}); err != nil {
			return err
		}
		c.Machine = machine
		if err := tx.Emit(r.Context(), "card.machine_changed", &id, store.User(user), map[string]any{"machine": machine}); err != nil {
			return err
		}
		if h.Engine != nil {
			if err := h.Engine.Resume(r.Context(), tx, c); err != nil {
				return err
			}
		}
		out, err = viewOf(r, tx, c)
		return err
	})
	var inputErr cardInputError
	if errors.As(err, &inputErr) {
		writeErr(w, 400, inputErr.Error())
		return
	}
	if answer(w, r, err) {
		writeJSON(w, 200, out)
	}
}
