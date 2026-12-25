package handler

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"lykeion/server/internal/board"
	"lykeion/server/internal/flow"
	"lykeion/server/internal/middleware"
	"lykeion/server/internal/proof"
	"lykeion/server/internal/records"
	"lykeion/server/internal/service"
	"lykeion/server/internal/store"
	db "lykeion/server/pkg/db/generated"
)

// refuseProof answers a study's action on a proof with why it isn't one of a
// proof's.
func refuseProof(c db.Card, why string) error {
	if c.Kind == "proof" {
		return conflict(why)
	}
	return nil
}

// forKind words the refusal of a study's files for a card of kind.
func forKind(err error, kind string) error {
	var refused cardInputError
	if kind == "proof" && errors.As(err, &refused) {
		return cardInputError(strings.Replace(string(refused), "A study", "A proof", 1))
	}
	return err
}

// createProof files a proof on the path a study takes, with its own row.
func (h *H) createProof(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Asked         string      `json:"asked"`
		AskedIn       string      `json:"asked_in"`
		Assignee      *assigneeIn `json:"assignee"`
		ResearchID    *uuid.UUID  `json:"research_id"`
		LeanVersion   *string     `json:"lean_version"`
		MathlibCommit *string     `json:"mathlib_commit"` // of the version as the person was shown it
		AttachmentIDs []uuid.UUID `json:"attachment_ids"`
		SourceCardID  *uuid.UUID  `json:"source_card_id"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "invalid proof: "+err.Error())
		return
	}
	if strings.TrimSpace(in.Asked) == "" || (in.AskedIn != "words" && in.AskedIn != "lean") {
		writeErr(w, 400, "send what to prove in asked, and words or lean in asked_in")
		return
	}
	noReport := false
	card, err := prepareCard(newCard{Question: in.Asked, ResearchID: in.ResearchID, Report: &noReport})
	if err == nil {
		card.kind = "proof"
		card.chosen, card.agent, err = proofWorker(in.Assignee)
	}
	if !answer(w, r, err) {
		return
	}
	files, err := h.studyFiles(r, in.AttachmentIDs)
	if errors.Is(err, errUnknownFile) {
		err = pgx.ErrNoRows
	}
	if !answer(w, r, forKind(err, "proof")) {
		return
	}
	var out proof.View
	err = h.inWS(r, func(tx *store.Tx, ws, user uuid.UUID) error {
		if err := lockCardCreation(r, tx); err != nil {
			return err
		}
		if in.SourceCardID != nil {
			source, err := tx.Q.GetCard(r.Context(), db.GetCardParams{WorkspaceID: ws, ID: *in.SourceCardID})
			if err != nil {
				return err
			}
			if source.Kind != "study" {
				return pgx.ErrNoRows
			}
		}
		version := proof.Default
		if in.LeanVersion != nil {
			offered, err := proofVersionsFor(r, tx, user)
			if err != nil {
				return err
			}
			i := slices.IndexFunc(offered, func(v proof.Version) bool { return v.LeanVersion == *in.LeanVersion })
			if i < 0 {
				return cardInputError("none of your machines has this Lean version")
			}
			version = offered[i]
		}
		if in.MathlibCommit != nil && *in.MathlibCommit != version.MathlibCommit {
			return conflict("The Mathlib for this Lean version has changed. Choose the version again.")
		}
		var c studyView
		if err := h.createCardTx(r, tx, user, card, files, &c); err != nil {
			return err
		}
		if _, err := tx.Q.CreateProof(r.Context(), db.CreateProofParams{WorkspaceID: ws, CardID: c.ID, AskedIn: in.AskedIn, SourceCardID: in.SourceCardID,
			LeanVersion: version.LeanVersion, MathlibRevision: version.MathlibRevision, MathlibCommit: version.MathlibCommit}); err != nil {
			return err
		}
		var err error
		out, err = readProof(r, tx, user, c.ID)
		return err
	})
	if answerCardCreate(w, r, err) {
		writeJSON(w, 201, out)
	}
}

// proofWorker reads who works a proof: one proof Team, one agent, or, with no
// assignee, the built-in Team. The Team or agent itself is checked as the card
// is created.
func proofWorker(a *assigneeIn) (map[string]uuid.UUID, *uuid.UUID, error) {
	switch {
	case a == nil:
		return nil, nil, nil
	case a.Type == "agent" && a.ID != nil && a.Teams == nil && a.AgentID == nil:
		return nil, a.ID, nil
	case a.Type == "team" && a.ID == nil && a.AgentID == nil && len(a.Teams) == 1 && a.Teams["proof"] != uuid.Nil:
		return a.Teams, nil, nil
	}
	return nil, nil, cardInputError("a proof is worked by one agent or by one proof Team")
}

// proofVersionsFor lists the versions a person may pick: the default first,
// then, newest first, each other one ready on a machine they may use. Of two
// Mathlibs with one Lean, the one on their own machine is offered, then the
// released one.
func proofVersionsFor(r *http.Request, tx *store.Tx, user uuid.UUID) ([]proof.Version, error) {
	rows, err := tx.Q.ListRuntimes(r.Context(), tx.WS)
	if err != nil {
		return nil, err
	}
	def := proof.Default
	type offer struct {
		proof.Version
		own bool
	}
	other := map[string]offer{}
	released := func(v proof.Version) bool { return strings.HasSuffix(v.LeanVersion, ":"+v.MathlibRevision) }
	for _, row := range rows {
		pairs := proof.ReadyVersions(row.LeanPairs)
		if len(pairs) == 0 {
			continue
		}
		allowed, err := service.RuntimeAllowsUser(r.Context(), tx, db.Runtime{ID: row.ID, WorkspaceID: row.WorkspaceID, OwnerID: row.OwnerID, Os: row.Os, Visibility: row.Visibility}, user)
		if err != nil {
			return nil, err
		}
		if !allowed {
			continue
		}
		for _, v := range pairs {
			if v.LeanVersion == def.LeanVersion {
				def.Ready = def.Ready || v.MathlibCommit == def.MathlibCommit
				continue
			}
			// The choice doesn't hang on which machine reported first.
			own := row.OwnerID == user
			have, ok := other[v.LeanVersion]
			better := v.MathlibCommit > have.MathlibCommit
			if released(v) != released(have.Version) {
				better = released(v)
			}
			if own != have.own {
				better = own
			}
			if !ok || better {
				other[v.LeanVersion] = offer{v, own}
			}
		}
	}
	out := []proof.Version{def}
	for _, v := range other {
		out = append(out, v.Version)
	}
	slices.SortFunc(out[1:], func(a, b proof.Version) int { return records.CompareLean(b.LeanVersion, a.LeanVersion) })
	return out, nil
}

func (h *H) proofVersions(w http.ResponseWriter, r *http.Request) {
	var out []proof.Version
	err := h.inWS(r, func(tx *store.Tx, _, user uuid.UUID) (err error) {
		out, err = proofVersionsFor(r, tx, user)
		return err
	})
	if answer(w, r, err) {
		writeJSON(w, 200, out)
	}
}

func (h *H) listProofs(w http.ResponseWriter, r *http.Request) {
	var project *uuid.UUID
	if q := r.URL.Query(); q.Has("research_id") {
		id, err := uuid.Parse(q.Get("research_id"))
		if err != nil {
			writeErr(w, 400, "invalid research_id")
			return
		}
		project = &id
	}
	out := []proof.Row{}
	err := h.inWS(r, func(tx *store.Tx, ws, user uuid.UUID) error {
		rows, err := tx.Q.ProofRows(r.Context(), db.ProofRowsParams{WorkspaceID: ws, ResearchID: project})
		if err != nil {
			return err
		}
		items, err := tx.Q.OpenProofDecisions(r.Context(), db.OpenProofDecisionsParams{WorkspaceID: ws})
		if err != nil {
			return err
		}
		open := map[uuid.UUID]*db.InboxItem{}
		for i := range items {
			open[*items[i].CardID] = &items[i]
		}
		may, err := proof.Approver(r.Context(), tx, user)
		if err != nil {
			return err
		}
		for _, row := range rows {
			v := proof.NewRow(row, open[row.Card.ID])
			v.MayApprove = may(row.Card)
			out = append(out, v)
		}
		return nil
	})
	if answer(w, r, err) {
		writeJSON(w, 200, out)
	}
}

func (h *H) getProof(w http.ResponseWriter, r *http.Request) {
	id, ok := cardID(w, r)
	if !ok {
		return
	}
	var out proof.View
	err := h.inWS(r, func(tx *store.Tx, _, user uuid.UUID) (err error) {
		out, err = readProof(r, tx, user, id)
		return err
	})
	if answer(w, r, err) {
		writeJSON(w, 200, out)
	}
}

// readProof is a proof's page as user sees it; a study's id finds nothing.
func readProof(r *http.Request, tx *store.Tx, user, id uuid.UUID) (proof.View, error) {
	ctx := r.Context()
	row, open, err := proof.Current(ctx, tx, id)
	if err != nil {
		return proof.View{}, err
	}
	v, err := proof.Load(ctx, tx, row, open, user)
	if err != nil || open == nil {
		return v, err
	}
	d, err := tx.Q.GetDecision(ctx, db.GetDecisionParams{ID: open.ID, WorkspaceID: tx.WS, Viewer: user, IsAdmin: agentAdmin(r)})
	if err != nil {
		return v, err
	}
	v.OpenDecision, err = json.Marshal(viewDecision(d.InboxItem, d.MayAnswer, d.ProofTitle))
	return v, err
}

// downloadProof serves a proof's Lean project or its summary. Only a proved or
// disproved proof has a project: any other file would be no proof.
func (h *H) downloadProof(w http.ResponseWriter, r *http.Request) {
	ws, wsErr := downloadWorkspace(r)
	id, idErr := uuid.Parse(chi.URLParam(r, "id"))
	if errors.Join(wsErr, idErr) != nil {
		writeErr(w, 404, "not found")
		return
	}
	var v proof.View
	var p db.Proof
	err := h.memberTx(r, ws, false, func(tx *store.Tx) (err error) {
		if p, err = tx.Q.GetProof(r.Context(), db.GetProofParams{WorkspaceID: ws, CardID: id}); err != nil {
			return err
		}
		v, err = readProof(r, tx, user(r), id)
		return err
	})
	if err != nil {
		logoFail(w, r, err)
		return
	}
	project := chi.URLParam(r, "file") == "lean.zip"
	switch {
	case p.Result == "":
		writeErr(w, 409, "This proof has no result yet.")
	case project && p.Result == records.NotSettled:
		writeErr(w, 409, "This proof ended without a result that Lean checked, so it has no Lean files to download.")
	case project:
		files, err := proof.Project(p, v.Solution)
		var b []byte
		if err == nil {
			b, err = proof.Zip(files)
		}
		if err != nil {
			fail(w, r, err)
			return
		}
		serveFile(w, r, proof.FileName(v.Number, v.Title)+".zip", "application/zip", int64(len(b)), bytes.NewReader(b))
	default:
		b := proof.Summary(v)
		serveFile(w, r, proof.FileName(v.Number, v.Title)+".md", "text/markdown; charset=utf-8", int64(len(b)), strings.NewReader(b))
	}
}

// changeStatement sends a proof back to its Statement stage with its owner's
// note.
func (h *H) changeStatement(w http.ResponseWriter, r *http.Request) {
	id, ok := cardID(w, r)
	if !ok {
		return
	}
	note, ok := ownerGuidance(w, r)
	if !ok {
		return
	}
	ws, err := uuid.Parse(middleware.FromHeader(r))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "X-Workspace-ID required")
		return
	}
	switch err := h.Engine.ChangeStatement(r.Context(), ws, id, user(r), note); {
	case errors.Is(err, flow.ErrNotApprover):
		writeErr(w, http.StatusForbidden, err.Error())
	case errors.Is(err, flow.ErrNotWaiting):
		writeErr(w, http.StatusConflict, err.Error())
	case err != nil:
		fail(w, r, err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// renameProof gives a proof the title its owner wrote.
func (h *H) renameProof(w http.ResponseWriter, r *http.Request, id uuid.UUID, title string) {
	if title == "" || utf8.RuneCountInString(title) > 200 || strings.ContainsRune(title, 0) {
		writeErr(w, 400, "Write a title of 1 to 200 characters.")
		return
	}
	var out db.Card
	err := h.inWS(r, func(tx *store.Tx, ws, user uuid.UUID) error {
		c, err := tx.Q.LockCard(r.Context(), db.LockCardParams{WorkspaceID: ws, ID: id})
		if err != nil {
			return err
		}
		if c.Kind != "proof" {
			return cardInputError("a study keeps its title")
		}
		if may, err := proof.MayApprove(r.Context(), tx, c, user); err != nil {
			return err
		} else if !may {
			return forbidden("Only the proof's owner can rename it.")
		}
		row, err := tx.Q.RenameProof(r.Context(), db.RenameProofParams{WorkspaceID: ws, CardID: id, Title: title})
		if err != nil {
			return err
		}
		out = row.Card
		return tx.Emit(r.Context(), "card.properties_updated", &id, store.User(user), map[string]any{"fields": []string{"title"}})
	})
	if answer(w, r, err) {
		writeJSON(w, 200, out)
	}
}

// maxProofCheck is the longest proof_check record: its files, their parts and
// Lean's messages.
const maxProofCheck = 8 << 20

// makesUp says whether entries, when there are any, are the whole of file but
// for blank space: a person approves the file by reading them.
func makesUp(entries []records.ProofEntry, file string) bool {
	blank := strings.NewReplacer(" ", "", "\t", "", "\n", "", "\r", "")
	var b strings.Builder
	for _, e := range entries {
		b.WriteString(e.Source)
	}
	return len(entries) == 0 || blank.Replace(b.String()) == blank.Replace(file)
}

// wrongProofCheck says why a check can't be one made in column, or "".
func wrongProofCheck(c records.ProofCheck, column string) string {
	for name, text := range map[string]string{"statement": c.Statement, "examples": c.Examples, "solution": c.Solution} {
		if len(text) > maxScript {
			return "the " + name + " is over 256 KiB"
		}
		if strings.Contains(text, "\x00") {
			return "the " + name + " contains a NUL character"
		}
	}
	switch {
	case c.Statement == "":
		return "the statement is required"
	case c.StatementSHA256 != records.StatementSHA256(c.Statement):
		return "statement_sha256 is not the statement's"
	case len(c.Steps) > maxLeanDeclarations:
		return "a check lists at most 1,000 steps"
	}
	switch c.Tool {
	case "check_statement":
		switch {
		case column != board.Grounding && column != board.Hypotheses:
			return "a statement is checked in Background and Statement only"
		case c.Solution != "" || c.Finished != "" || len(c.Steps) > 0:
			return "check_statement takes no solution, and has no result or steps"
		case c.Examples == "":
			return "the examples are required"
		case c.Accepted && (len(c.Entries) == 0 || len(c.ExampleEntries) == 0):
			return "an accepted statement needs the entries of both files"
		case !makesUp(c.Entries, c.Statement) || !makesUp(c.ExampleEntries, c.Examples):
			return "the entries are not what the files say"
		}
	case "check_proof":
		switch {
		case column != board.Experimentation:
			return "a solution is checked in the Proof stage only"
		case c.Solution == "" || c.Examples != "" || len(c.Entries)+len(c.ExampleEntries)+len(c.Close) > 0:
			return "check_proof takes a solution, and no examples or entries"
		case c.Finished != "" && c.Finished != records.Proved && c.Finished != records.Disproved, c.Accepted && c.Finished == "":
			return "finished must be proved or disproved, and an accepted solution needs one"
		}
	default:
		return "tool must be check_statement or check_proof"
	}
	return ""
}

// postProofCheck records what a daemon's quick check said of a proof's files.
func (h *H) postProofCheck(w http.ResponseWriter, r *http.Request) {
	var c records.ProofCheck
	if err := readJSON(r, &c); err != nil {
		writeErr(w, 400, "invalid proof check: "+err.Error())
		return
	}
	if wrong := wrongProofCheck(c, middleware.RoleFrom(r.Context()).Column); wrong != "" {
		writeErr(w, 400, wrong)
		return
	}
	b, err := json.Marshal(c)
	if err != nil {
		fail(w, r, err)
		return
	}
	if len(b) > maxProofCheck {
		writeErr(w, 400, "the check is over 8 MiB")
		return
	}
	// What a solution's code prints may hold what PostgreSQL can't.
	b = service.StorableJSON(b)
	var key string
	err = h.roleTx(r, func(tx *store.Tx, role middleware.Role) error {
		p, err := tx.Q.GetProof(r.Context(), db.GetProofParams{WorkspaceID: role.WorkspaceID, CardID: role.CardID})
		if errors.Is(err, pgx.ErrNoRows) {
			return conflict("only a proof's run records these checks")
		}
		if err != nil {
			return err
		}
		if c.LeanVersion != p.LeanVersion || c.MathlibCommit != p.MathlibCommit {
			return conflict("the check used another Lean or Mathlib than the proof's")
		}
		if c.Tool == "check_proof" && (p.StatementSha256 == nil || c.StatementSHA256 != *p.StatementSha256) {
			return conflict("the solution was not checked against the approved statement")
		}
		// The card lock roleTx took keeps two checks from taking one number.
		if key, err = records.NextCheckKey(r.Context(), tx, role.CardID); err != nil {
			return err
		}
		rec, err := tx.Q.InsertRecord(r.Context(), db.InsertRecordParams{WorkspaceID: role.WorkspaceID, CardID: role.CardID,
			BoardColumn: role.Column, Round: role.Round, Kind: "proof_check", Role: role.Role, Key: key, Body: b, AgentRunID: &role.AgentRunID})
		if err != nil {
			return err
		}
		return tx.Emit(r.Context(), "record.created", &role.CardID, store.Actor{Type: "role", ID: role.AgentRunID},
			map[string]any{"record_id": rec.ID, "kind": "proof_check", "key": key, "role": role.Role})
	})
	var refused conflict
	if errors.As(err, &refused) {
		writeErr(w, 409, string(refused))
		return
	}
	if err != nil {
		roleError(w, r, err)
		return
	}
	writeJSON(w, 201, map[string]string{"key": key})
}
