package handler

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"lykeion/server/internal/middleware"
	"lykeion/server/internal/seal"
	db "lykeion/server/pkg/db/generated"
)

// openRouterKeyShape is what an API key may hold. The daemon sets the key as
// an environment variable and blanks it out of transcripts, so it has no
// spaces, quotes or control characters and is too long to be a common word.
var openRouterKeyShape = regexp.MustCompile(`^[A-Za-z0-9._~+/=-]{16,512}$`)

// openRouterKeyAD binds a sealed OpenRouter key to the person who saved it.
func openRouterKeyAD(user uuid.UUID) []byte {
	return []byte("user/" + user.String() + "/openrouter")
}

// putOpenRouterKey seals the caller's own OpenRouter key. Only their own
// daemon reads it back, for OpenCode runs on their own machines.
func (h *H) putOpenRouterKey(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Key string `json:"key"`
	}
	if err := readJSON(r, &in); err != nil || strings.TrimSpace(in.Key) == "" {
		writeErr(w, 400, "key required")
		return
	}
	key := strings.TrimSpace(in.Key)
	if !openRouterKeyShape.MatchString(key) {
		writeErr(w, 400, "that doesn't look like an OpenRouter key")
		return
	}
	if h.Connectors == nil || len(h.Connectors.Secret) == 0 {
		writeErr(w, 503, "this server cannot store keys: it has no LYK_SECRET_KEY")
		return
	}
	user := middleware.IdentityFrom(r.Context()).UserID
	sealed, err := seal.Seal(h.Connectors.Secret, []byte(key), openRouterKeyAD(user))
	if err != nil {
		fail(w, r, err)
		return
	}
	if err := h.Store.Global().SetUserOpenRouterKey(r.Context(), db.SetUserOpenRouterKeyParams{UserID: user, Ciphertext: sealed}); err != nil {
		fail(w, r, err)
		return
	}
	w.WriteHeader(204)
}

func (h *H) deleteOpenRouterKey(w http.ResponseWriter, r *http.Request) {
	if err := h.Store.Global().ClearUserOpenRouterKey(r.Context(), middleware.IdentityFrom(r.Context()).UserID); err != nil {
		fail(w, r, err)
		return
	}
	w.WriteHeader(204)
}

// daemonOpenRouterKey hands the caller's own saved key to their daemon, which
// alone holds a personal token. No key saved is an empty one.
func (h *H) daemonOpenRouterKey(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	user := middleware.IdentityFrom(r.Context()).UserID
	row, err := h.Store.Global().GetUserOpenRouterKey(r.Context(), user)
	if errors.Is(err, pgx.ErrNoRows) {
		writeJSON(w, 200, map[string]string{"key": "", "version": ""})
		return
	}
	if err != nil {
		fail(w, r, err)
		return
	}
	var key []byte
	if h.Connectors != nil {
		key, err = seal.Open(h.Connectors.Secret, row.Ciphertext, openRouterKeyAD(user))
	}
	if err != nil || len(key) == 0 {
		// The server's LYK_SECRET_KEY changed since it was saved.
		writeErr(w, 409, "your saved OpenRouter key can't be read; save it again in Settings")
		return
	}
	writeJSON(w, 200, map[string]string{"key": string(key), "version": keyVersion(row.UpdatedAt)})
}

// openRouterKeyVersion names the caller's saved key without giving it, so a
// daemon notices that it changed. It is empty when none is saved.
func (h *H) openRouterKeyVersion(ctx context.Context, user uuid.UUID) (string, error) {
	row, err := h.Store.Global().GetUserOpenRouterKey(ctx, user)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return keyVersion(row.UpdatedAt), nil
}

func keyVersion(saved time.Time) string { return strconv.FormatInt(saved.UnixMicro(), 36) }
