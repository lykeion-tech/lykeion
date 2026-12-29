package handler

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"lykeion/server/internal/auth"
	"lykeion/server/internal/flow"
	"lykeion/server/internal/middleware"
	"lykeion/server/internal/seal"
	"lykeion/server/internal/share"
	"lykeion/server/internal/store"
	db "lykeion/server/pkg/db/generated"
)

// shareSnapshot is a shared chat as of taken_at: text only, the same body
// the reader is answered with.
type shareSnapshot struct {
	Version   int            `json:"version"`
	Kind      string         `json:"kind"`
	Title     string         `json:"title"`
	Workspace string         `json:"workspace"`
	SharedBy  string         `json:"shared_by"`
	TakenAt   time.Time      `json:"taken_at"`
	Runs      []shareRun     `json:"runs,omitzero"`
	Messages  []shareMessage `json:"messages,omitzero"`
}

type shareRun struct {
	Stage        string            `json:"stage"`
	Round        int32             `json:"round"`
	Role         string            `json:"role"`
	Agent        string            `json:"agent"`
	Status       string            `json:"status"`
	Entries      []share.Entry     `json:"entries"`
	Finding      *string           `json:"finding"`
	HandInStatus *string           `json:"hand_in_status"`
	Sources      []flow.SourceItem `json:"sources,omitzero"`
}

type shareMessage struct {
	Kind string `json:"kind"`
	Body string `json:"body"`
}

type shareView struct {
	URL     string    `json:"url"`
	TakenAt time.Time `json:"taken_at"`
}

var errCowriteShare = errors.New("only experiment conversations can be shared")

// shareSource reads source_kind and source_id; it answers 400 when either is
// not one.
func shareSource(w http.ResponseWriter, kind, id string) (string, uuid.UUID, bool) {
	parsed, err := uuid.Parse(id)
	if (kind != "study" && kind != "conversation") || err != nil {
		writeErr(w, http.StatusBadRequest, "source_kind must be study or conversation and source_id a UUID")
		return "", uuid.Nil, false
	}
	return kind, parsed, true
}

func shareFail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, middleware.ErrForbidden):
		writeErr(w, http.StatusForbidden, "only the study's owner can share it")
	case errors.Is(err, errCowriteShare):
		writeErr(w, http.StatusBadRequest, err.Error())
	default:
		answer(w, r, err)
	}
}

// ownStudy is the caller's study, or ErrForbidden when it is someone else's.
func ownStudy(ctx context.Context, tx *store.Tx, ws, user, id uuid.UUID) (db.Card, error) {
	c, err := tx.Q.GetCard(ctx, db.GetCardParams{WorkspaceID: ws, ID: id})
	if err == nil {
		err = refuseProof(c, "A proof can't be shared by link.")
	}
	if err == nil && c.OwnerID != user {
		err = middleware.ErrForbidden
	}
	return c, err
}

// shareLink opens a row's sealed token: after a conflict the row is the one
// that was there, so the link stays the same.
func (h *H) shareLink(row db.ChatShare) (shareView, error) {
	plain, err := seal.Open(h.Connectors.Secret, row.TokenSealed, []byte("share/"+row.ID.String()))
	if err != nil {
		return shareView{}, err
	}
	return shareView{URL: h.PublicURL + "/app/#/shared/" + string(plain), TakenAt: row.TakenAt}, nil
}

func (h *H) putShare(w http.ResponseWriter, r *http.Request) {
	var in struct {
		SourceKind string `json:"source_kind"`
		SourceID   string `json:"source_id"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid share: "+err.Error())
		return
	}
	kind, id, ok := shareSource(w, in.SourceKind, in.SourceID)
	if !ok {
		return
	}
	var sources map[standingKey][]flow.SourceItem
	if kind == "study" {
		var err error
		if sources, err = h.studySources(r, id); err != nil {
			shareFail(w, r, err)
			return
		}
	}
	var row db.ChatShare
	err := h.inWS(r, func(tx *store.Tx, ws, user uuid.UUID) error {
		ctx := r.Context()
		snap := shareSnapshot{Version: 1, Kind: kind, TakenAt: time.Now().UTC().Truncate(time.Microsecond)}
		var err error
		if kind == "study" {
			err = h.buildStudySnapshot(ctx, tx, ws, user, id, sources, &snap)
		} else {
			err = buildConversationSnapshot(ctx, tx, id, &snap)
		}
		if err != nil {
			return err
		}
		workspace, err := tx.Q.GetWorkspace(ctx, ws)
		if err != nil {
			return err
		}
		sharer, err := tx.Q.GetUser(ctx, user)
		if err != nil {
			return err
		}
		snap.Workspace, snap.SharedBy = workspace.Name, sharer.Name
		// Never the email: the reader may be outside the workspace.
		if snap.SharedBy == "" {
			snap.SharedBy = "A Lykeion user"
		}
		body, err := json.Marshal(snap)
		if err != nil {
			return err
		}
		// Sealed under the new row's id; a conflict keeps the old row and token.
		shareID := uuid.New()
		plain, hash, _ := auth.NewToken("lyks_")
		sealed, err := seal.Seal(h.Connectors.Secret, []byte(plain), []byte("share/"+shareID.String()))
		if err != nil {
			return err
		}
		if kind == "study" {
			row, err = tx.Q.UpsertCardShare(ctx, db.UpsertCardShareParams{ID: shareID, CardID: &id,
				TokenHash: hash, TokenSealed: sealed, Snapshot: body, TakenAt: snap.TakenAt})
		} else {
			row, err = tx.Q.UpsertConversationShare(ctx, db.UpsertConversationShareParams{ID: shareID, ConversationID: &id,
				TokenHash: hash, TokenSealed: sealed, Snapshot: body, TakenAt: snap.TakenAt})
		}
		return err
	})
	if err != nil {
		shareFail(w, r, err)
		return
	}
	out, err := h.shareLink(row)
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *H) getShare(w http.ResponseWriter, r *http.Request) {
	kind, id, ok := shareSource(w, r.URL.Query().Get("source_kind"), r.URL.Query().Get("source_id"))
	if !ok {
		return
	}
	var row db.ChatShare
	err := h.inWS(r, func(tx *store.Tx, _, _ uuid.UUID) error {
		var err error
		if kind == "study" {
			row, err = tx.Q.GetCardShare(r.Context(), &id)
		} else {
			row, err = tx.Q.GetConversationShare(r.Context(), &id)
		}
		return err
	})
	if err != nil {
		fail(w, r, err)
		return
	}
	out, err := h.shareLink(row)
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *H) deleteShare(w http.ResponseWriter, r *http.Request) {
	kind, id, ok := shareSource(w, r.URL.Query().Get("source_kind"), r.URL.Query().Get("source_id"))
	if !ok {
		return
	}
	var n int64
	err := h.inWS(r, func(tx *store.Tx, ws, user uuid.UUID) error {
		var err error
		if kind == "study" {
			if _, err = ownStudy(r.Context(), tx, ws, user, id); err != nil {
				return err
			}
			n, err = tx.Q.DeleteCardShare(r.Context(), &id)
		} else {
			n, err = tx.Q.DeleteConversationShare(r.Context(), &id)
		}
		return err
	})
	if err != nil {
		shareFail(w, r, err)
		return
	}
	if n == 0 {
		writeErr(w, http.StatusNotFound, "not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type standingKey struct {
	column string
	round  int32
}

// leadHandIn is a completed lead run's hand-in, or false for any other run.
func leadHandIn(run db.CardAgentRunsRow) (finding, status *string, ok bool) {
	if (run.Role != "agent" && run.Role != "leader") || run.Status != "completed" || run.HandIn == nil {
		return nil, nil, false
	}
	var h struct {
		Finding *string `json:"finding"`
		Status  *string `json:"status"`
	}
	b, _ := json.Marshal(run.HandIn)
	json.Unmarshal(b, &h)
	return h.Finding, h.Status, true
}

// studySources reads the sources each completed lead run stands on and fills
// their titles outside any transaction, since titles load recorded calls.
func (h *H) studySources(r *http.Request, id uuid.UUID) (map[standingKey][]flow.SourceItem, error) {
	type standing struct {
		items          []flow.SourceItem
		grounding, own []db.Record
	}
	found := map[standingKey]standing{}
	err := h.inWS(r, func(tx *store.Tx, ws, user uuid.UUID) error {
		if _, err := ownStudy(r.Context(), tx, ws, user, id); err != nil {
			return err
		}
		runs, err := tx.Q.CardAgentRuns(r.Context(), db.CardAgentRunsParams{WorkspaceID: ws, CardID: &id})
		if err != nil {
			return err
		}
		for _, run := range runs {
			key := standingKey{run.BoardColumn, run.Round}
			if _, _, lead := leadHandIn(run); !lead || found[key].items != nil {
				continue
			}
			var s standing
			if s.items, s.grounding, s.own, err = h.standingFor(r.Context(), tx, ws, id, run.BoardColumn, run.Round); err != nil {
				return err
			}
			if s.items == nil {
				s.items = []flow.SourceItem{}
			}
			found[key] = s
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	out := map[standingKey][]flow.SourceItem{}
	for key, s := range found {
		h.fillStandingTitles(r.Context(), s.items, s.grounding, s.own)
		out[key] = s.items
	}
	return out, nil
}

// buildStudySnapshot copies each run's current attempt as text. Sources come
// from studySources; a lead run that completed since then gets its sources
// without titles.
func (h *H) buildStudySnapshot(ctx context.Context, tx *store.Tx, ws, user, id uuid.UUID, sources map[standingKey][]flow.SourceItem, snap *shareSnapshot) error {
	c, err := ownStudy(ctx, tx, ws, user, id)
	if err != nil {
		return err
	}
	runs, err := tx.Q.CardAgentRuns(ctx, db.CardAgentRunsParams{WorkspaceID: ws, CardID: &id})
	if err != nil {
		return err
	}
	snap.Title, snap.Runs = c.Title, []shareRun{}
	for _, run := range runs {
		rows, err := tx.Q.ShareRunMessages(ctx, db.ShareRunMessagesParams{WorkspaceID: ws, AgentRunID: run.ID, Attempt: run.Attempt})
		if err != nil {
			return err
		}
		msgs := make([]share.Message, len(rows))
		for i, m := range rows {
			msgs[i] = share.Message{Attempt: m.Attempt, Seq: m.Seq, Type: m.Type, Tool: m.Tool, Content: m.Content}
		}
		out := shareRun{Stage: run.BoardColumn, Round: run.Round, Role: run.Role, Status: run.Status,
			Entries: share.RunEntries(msgs, run.Attempt, run.Harness != "claude" && run.Harness != "codex")}
		if run.AgentName != nil {
			out.Agent = *run.AgentName
		}
		if finding, status, lead := leadHandIn(run); lead {
			out.Finding, out.HandInStatus = finding, status
			key := standingKey{run.BoardColumn, run.Round}
			if out.Sources = sources[key]; out.Sources == nil {
				items, _, _, err := h.standingFor(ctx, tx, ws, id, run.BoardColumn, run.Round)
				if err != nil {
					return err
				}
				out.Sources = append([]flow.SourceItem{}, items...)
			}
		}
		snap.Runs = append(snap.Runs, out)
	}
	return nil
}

// buildConversationSnapshot copies an experiment conversation's turns and
// replies. Another person's conversation is not visible: pgx.ErrNoRows.
func buildConversationSnapshot(ctx context.Context, tx *store.Tx, id uuid.UUID, snap *shareSnapshot) error {
	c, err := tx.Q.ShareConversation(ctx, id)
	if err != nil {
		return err
	}
	if c.Mode != "experiment" {
		return errCowriteShare
	}
	rows, err := tx.Q.ShareConversationMessages(ctx, c.ChatID)
	if err != nil {
		return err
	}
	snap.Title, snap.Messages = c.Title, make([]shareMessage, len(rows))
	for i, m := range rows {
		snap.Messages[i] = shareMessage{Kind: m.Kind, Body: m.Body}
	}
	return nil
}

// sharedSnapshot answers a signed-in reader holding a share link. It sets no
// workspace: chat_share's token branch shows the one row whose hash matches,
// and only its snapshot is read. Every miss is the same 404.
func (h *H) sharedSnapshot(w http.ResponseWriter, r *http.Request) {
	id := middleware.IdentityFrom(r.Context())
	ok, err := h.Limit.Allow(r.Context(), "shared:"+id.UserID.String(), 120, time.Minute)
	if err != nil {
		writeErr(w, 503, "try again later")
		return
	}
	if !ok {
		writeErr(w, 429, "too many requests")
		return
	}
	var snap json.RawMessage
	err = h.Store.AsUser(r.Context(), id.UserID, id.Email, func(tx *store.Tx) error {
		hash := auth.Hash(chi.URLParam(r, "token"))
		if err := tx.Q.SetShareTokenHash(r.Context(), hash); err != nil {
			return err
		}
		snap, err = tx.Q.SharedSnapshot(r.Context(), hash)
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		writeErr(w, http.StatusNotFound, "not found")
		return
	}
	if err != nil {
		// The pattern, not r.URL.Path: the path holds a live token.
		slog.Error("request failed", "method", r.Method, "path", "/api/shared/{token}", "err", err)
		writeErr(w, http.StatusInternalServerError, "internal error")
		return
	}
	// Snapshots are stored as built; clean them on the way out so shares
	// stored before the fix lose skill instructions and runner paths too.
	clean, err := share.RedactSnapshot(snap)
	if err != nil {
		slog.Error("shared snapshot unreadable", "err", err)
		writeErr(w, http.StatusInternalServerError, "internal error")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	w.Write(clean)
}
