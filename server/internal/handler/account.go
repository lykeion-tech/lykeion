package handler

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"lykeion/server/internal/billing"
	"lykeion/server/internal/middleware"
	"lykeion/server/internal/store"
	db "lykeion/server/pkg/db/generated"
)

var errLabJoined = errors.New("someone joined a workspace you were alone in, so your account was not deleted; try again")

// deleteAccount erases the caller. Workspaces they are alone in are deleted as
// deleteWorkspace deletes them; from the others they depart, handing
// ownership on, and what they wrote there stays, credited to "Deleted user".
// Nothing changes while a lab they would delete has an Apple plan that still
// renews, unless ?apple=keep says they know Apple goes on charging.
func (h *H) deleteAccount(w http.ResponseWriter, r *http.Request) {
	ctx, id := r.Context(), middleware.IdentityFrom(r.Context())
	me, keepApple := id.UserID, r.URL.Query().Get("apple") == "keep"
	var alone, shared []uuid.UUID
	err := h.Store.AsUser(ctx, me, id.Email, func(tx *store.Tx) error {
		labs, err := tx.Q.ListMyWorkspaces(ctx, me)
		if err != nil {
			return err
		}
		for _, lab := range labs {
			if err := tx.Workspace(ctx, lab.ID); err != nil {
				return err
			}
			n, err := tx.Q.CountMembers(ctx, lab.ID)
			if err != nil {
				return err
			}
			if n == 1 {
				alone = append(alone, lab.ID)
			} else {
				shared = append(shared, lab.ID)
			}
		}
		return nil
	})
	if err != nil {
		fail(w, r, err)
		return
	}
	if h.Billing != nil && !keepApple {
		for _, ws := range alone {
			if err := h.Billing.CheckApple(ctx, ws); err != nil {
				planFail(w, r, err)
				return
			}
		}
	}
	for _, ws := range alone {
		stillAlone := func(tx *store.Tx) error {
			if n, err := tx.Q.CountMembers(ctx, ws); err != nil || n == 1 {
				return err
			}
			return errLabJoined
		}
		err := h.deleteLab(r, ws, keepApple, stillAlone)
		switch {
		case errors.Is(err, billing.ErrUnavailable):
			writeErr(w, 503, "A plan could not be cancelled, so your account was not deleted. Try again in a few minutes.")
			return
		case errors.Is(err, errLabJoined):
			writeErr(w, 409, err.Error())
			return
		case err != nil:
			planFail(w, r, err)
			return
		}
	}
	for _, ws := range shared {
		err := h.Store.InWorkspace(ctx, ws, me, func(tx *store.Tx) error {
			if _, err := tx.Q.LockWorkspaceForMutation(ctx, ws); err != nil {
				return err
			}
			if _, err := tx.Q.LockMember(ctx, db.LockMemberParams{WorkspaceID: ws, UserID: me}); err != nil {
				return err
			}
			return h.depart(ctx, tx, ws, me, me, true)
		})
		if errors.Is(err, pgx.ErrNoRows) {
			continue // they left it meanwhile
		}
		if err != nil {
			memberFail(w, r, err)
			return
		}
	}
	// ponytail: Sign in with Apple tokens are not revoked. That needs the
	// refresh token from exchanging Apple's authorization code at sign-in
	// (stored per user) and a client secret JWT signed with a Sign in with
	// Apple key, sent to https://appleid.apple.com/auth/revoke here.
	err = h.Store.AsUser(ctx, me, id.Email, func(tx *store.Tx) error { return tx.Q.DeleteAccount(ctx, me) })
	var pg *pgconn.PgError
	switch {
	case errors.As(err, &pg) && pg.Code == "55000": // added to a lab meanwhile
		writeErr(w, 409, "You were added to a workspace meanwhile, so your account was not deleted. Try again.")
		return
	case errors.As(err, &pg) && pg.Code == "P0002": // a second request already deleted it
		w.WriteHeader(204)
		return
	case err != nil:
		fail(w, r, err)
		return
	}
	slog.Info("account deleted", "user", me)
	w.WriteHeader(204)
}
