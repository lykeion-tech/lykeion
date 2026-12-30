package handler

import (
	"context"
	"net/http"
	"regexp"
	"slices"

	"github.com/google/uuid"

	"lykeion/server/internal/store"
	db "lykeion/server/pkg/db/generated"
)

// workModelPattern follows card.work_model's CHECK. OpenRouter starts the ids
// of its "latest" models with ~.
var workModelPattern = regexp.MustCompile(`^openrouter/[A-Za-z0-9._:/@~-]{1,189}$`)

// checkWorkMachine refuses a study machine that isn't the person's own: a run
// on the study's work model is claimed only by its owner's computers.
func checkWorkMachine(ctx context.Context, tx *store.Tx, user uuid.UUID, machine *string) error {
	if machine == nil {
		return nil
	}
	rows, err := tx.Q.ListRuntimes(ctx, tx.WS)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(rows, func(r db.ListRuntimesRow) bool { return r.DaemonID == *machine && r.OwnerID == user }) {
		return cardInputError("A work model runs on your own computers. Choose one of yours.")
	}
	return nil
}

// checkWorkModel refuses a work model the person's own OpenCode doesn't list.
// tx must be that person's: the query reads app_user(). Empty is always valid.
func checkWorkModel(ctx context.Context, tx *store.Tx, user uuid.UUID, model string, machine *string) error {
	if model == "" {
		return nil
	}
	if !workModelPattern.MatchString(model) {
		return cardInputError("Choose an OpenRouter model for the work.")
	}
	if err := checkWorkMachine(ctx, tx, user, machine); err != nil {
		return err
	}
	listed, err := tx.Q.AristotleRuntimeModelAvailable(ctx, db.AristotleRuntimeModelAvailableParams{Harness: "opencode", Model: model})
	if err != nil {
		return err
	}
	if !listed {
		return cardInputError("OpenCode on your computers doesn't list this model. Choose another.")
	}
	return nil
}

// setCardWorkModel sets or clears a study's work model and moves its queued
// runs with it.
func (h *H) setCardWorkModel(w http.ResponseWriter, r *http.Request) {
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
		if c.Kind == "proof" {
			return cardInputError("A proof takes no work model.")
		}
		if c.OwnerID != user {
			return forbidden("only the study's owner changes its work model")
		}
		var in struct {
			WorkModel string `json:"work_model"`
		}
		if err := readJSON(r, &in); err != nil {
			return cardInputError("invalid work model: " + err.Error())
		}
		if err := checkWorkModel(r.Context(), tx, user, in.WorkModel, c.Machine); err != nil {
			return err
		}
		if _, err := tx.Q.SetCardWorkModel(r.Context(), db.SetCardWorkModelParams{WorkspaceID: ws, ID: id, WorkModel: in.WorkModel}); err != nil {
			return err
		}
		c.WorkModel = in.WorkModel
		if err := tx.Emit(r.Context(), "card.work_model_changed", &id, store.User(user), map[string]any{"work_model": in.WorkModel}); err != nil {
			return err
		}
		if h.Engine != nil {
			if err := h.Engine.ApplyWorkModel(r.Context(), tx, c); err != nil {
				return err
			}
			if err := h.Engine.Resume(r.Context(), tx, c); err != nil {
				return err
			}
		}
		out, err = viewOf(r, tx, c)
		return err
	})
	if answer(w, r, err) {
		writeJSON(w, 200, out)
	}
}
