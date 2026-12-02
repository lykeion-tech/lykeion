package handler

import (
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"lykeion/server/internal/store"
	db "lykeion/server/pkg/db/generated"
)

// validPushToken accepts the Expo push tokens the mobile app registers.
func validPushToken(t string) bool {
	return len(t) <= 255 && (strings.HasPrefix(t, "ExponentPushToken[") || strings.HasPrefix(t, "ExpoPushToken[")) && strings.HasSuffix(t, "]")
}

// registerDevice records the caller's phone for this workspace's pushes. A
// token another member registered moves to the caller: one phone, one person.
func (h *H) registerDevice(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Token    string `json:"token"`
		Platform string `json:"platform"`
	}
	if err := readJSON(r, &in); err != nil || !validPushToken(in.Token) || (in.Platform != "ios" && in.Platform != "android") {
		writeErr(w, http.StatusBadRequest, "token must be an Expo push token and platform ios or android")
		return
	}
	err := h.inWS(r, func(tx *store.Tx, ws, user uuid.UUID) error {
		return tx.Q.UpsertDeviceToken(r.Context(), db.UpsertDeviceTokenParams{WorkspaceID: ws, UserID: user, Token: in.Token, Platform: in.Platform})
	})
	if err != nil {
		fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// forgetDevice stops pushes to one of the caller's phones in this workspace.
func (h *H) forgetDevice(w http.ResponseWriter, r *http.Request) {
	token := chi.URLParam(r, "token")
	err := h.inWS(r, func(tx *store.Tx, ws, user uuid.UUID) error {
		_, err := tx.Q.DeleteDeviceToken(r.Context(), db.DeleteDeviceTokenParams{WorkspaceID: ws, UserID: user, Token: token})
		return err
	})
	if err != nil {
		fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
