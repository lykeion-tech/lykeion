package handler

import (
	"errors"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"lykeion/server/internal/store"
	db "lykeion/server/pkg/db/generated"
)

// includeTurnedOff reports whether a list was asked for the built-in Teams, or
// their agents, that the workspace turned off.
func includeTurnedOff(r *http.Request) bool { return r.URL.Query().Get("include") == "turned_off" }

// switchBuiltInTeams turns the named built-in Teams off or on and leaves the
// others as they are. A Team turned off stays installed: whatever names it
// keeps it.
func (h *H) switchBuiltInTeams(w http.ResponseWriter, r *http.Request) {
	var in struct {
		TurnedOff map[uuid.UUID]bool `json:"turned_off"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "invalid Teams: "+err.Error())
		return
	}
	if len(in.TurnedOff) == 0 {
		writeErr(w, 400, "nothing to change")
		return
	}
	err := h.inWS(r, func(tx *store.Tx, ws, user uuid.UUID) error {
		// A study being created sees every switch or none.
		if err := lockCardCreation(r, tx); err != nil {
			return err
		}
		for id, off := range in.TurnedOff {
			n, err := tx.Q.SwitchBuiltInTeam(r.Context(), db.SwitchBuiltInTeamParams{WorkspaceID: ws, ID: id, TurnedOff: off})
			if err != nil {
				return err
			}
			if n == 0 {
				return pgx.ErrNoRows
			}
		}
		return tx.Emit(r.Context(), "team.switched", nil, store.User(user), map[string]any{"turned_off": in.TurnedOff})
	})
	if errors.Is(err, pgx.ErrNoRows) {
		writeErr(w, 404, "Unknown built-in Team")
		return
	}
	if err != nil {
		fail(w, r, err)
		return
	}
	w.WriteHeader(204)
}
