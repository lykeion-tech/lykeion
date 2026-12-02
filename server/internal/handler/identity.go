package handler

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"lykeion/server/internal/auth"
	db "lykeion/server/pkg/db/generated"
)

// errNoEmail is a first sign-in whose provider shared no email address.
var errNoEmail = errors.New("the provider did not share an email address")

// googleUser finds the account for a verified Google identity. The Google
// subject is stable while the email can change, so the subject wins: a known
// subject signs into its account and follows a new email when no other
// account uses it. Only an unknown subject links by verified email.
func (h *H) googleUser(ctx context.Context, sub, email, name string) (db.User, error) {
	q := h.Store.Global()
	u, err := q.UserByGoogleSub(ctx, &sub)
	if err == nil {
		return h.followEmail(ctx, u, email)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return db.User{}, err
	}
	if email == "" {
		return db.User{}, errNoEmail
	}
	return q.UpsertUserByGoogle(ctx, db.UpsertUserByGoogleParams{Email: normEmail(email), Name: name, GoogleSub: &sub})
}

// appleUser is googleUser for Sign in with Apple, which shares the email
// (often a private relay) only the first time.
func (h *H) appleUser(ctx context.Context, sub, email, name string) (db.User, error) {
	q := h.Store.Global()
	u, err := q.UserByAppleSub(ctx, &sub)
	if err == nil {
		return h.followEmail(ctx, u, email)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return db.User{}, err
	}
	if email == "" {
		return db.User{}, errNoEmail
	}
	return q.UpsertUserByApple(ctx, db.UpsertUserByAppleParams{Email: normEmail(email), Name: name, AppleSub: &sub})
}

func (h *H) followEmail(ctx context.Context, u db.User, email string) (db.User, error) {
	if email == "" || normEmail(email) == u.Email {
		return u, nil
	}
	moved, err := h.Store.Global().FollowUserEmail(ctx, db.FollowUserEmailParams{ID: u.ID, Email: normEmail(email)})
	if errors.Is(err, pgx.ErrNoRows) {
		// Another account owns the new address; keep this one unchanged.
		return u, nil
	}
	return moved, err
}

// issueMobileSession starts a 30-day phone session for an account and answers
// as the email sign-in does.
func (h *H) issueMobileSession(w http.ResponseWriter, r *http.Request, u db.User, method string) {
	tok, hash, _ := auth.NewToken(auth.MobilePrefix)
	_, err := h.Store.Pool.Exec(r.Context(), "DELETE FROM mobile_session WHERE user_id=$1 AND expires_at<=now()", u.ID)
	if err == nil {
		_, err = h.Store.Pool.Exec(r.Context(), "INSERT INTO mobile_session(token_hash,user_id,expires_at) VALUES($1,$2,now()+interval '30 days')", hash, u.ID)
	}
	if err != nil {
		signInEvent(r, method, "error", nil, "session")
		fail(w, r, err)
		return
	}
	signInEvent(r, method, "success", &u.ID, "")
	writeJSON(w, http.StatusOK, map[string]any{"token": tok, "user": u})
}

// signInEvent records one sign-in outcome for audit and alerting: method,
// outcome, the account on success and a short reason on failure. It never
// logs tokens, codes or email addresses.
func signInEvent(r *http.Request, method, outcome string, user *uuid.UUID, reason string) {
	attrs := []any{"method", method, "outcome", outcome}
	if user != nil {
		attrs = append(attrs, "user", user.String())
	}
	if reason != "" {
		attrs = append(attrs, "reason", reason)
	}
	level := slog.LevelInfo
	if outcome == "error" {
		level = slog.LevelError
	} else if outcome != "success" {
		level = slog.LevelWarn
	}
	slog.Log(r.Context(), level, "sign_in", attrs...)
}
