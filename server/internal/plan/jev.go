package plan

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"lykeion/server/internal/jev"
	"lykeion/server/internal/store"
	db "lykeion/server/pkg/db/generated"
)

// ErrNoIncludedJev is turning Jev on where the plan or the server has none.
var ErrNoIncludedJev = errors.New("this workspace's plan doesn't include Jev")

// NextMonth is when the allowance in use at now starts again.
func NextMonth(now time.Time) time.Time { return month(now).Time.AddDate(0, 1, 0) }

func month(now time.Time) pgtype.Date {
	y, m, _ := now.UTC().Date()
	return pgtype.Date{Time: time.Date(y, m, 1, 0, 0, 0, 0, time.UTC), Valid: true}
}

// OffersJev reports whether the workspace can have Jev on the server's key.
func (s *Service) OffersJev(st State) bool { return s != nil && s.JevKey != "" && st.On && st.HasJev() }

// JevUsed counts the workspace's requests on the server's key this month.
func (s *Service) JevUsed(ctx context.Context, tx *store.Tx) (int, error) {
	n, err := tx.Q.JevUsed(ctx, db.JevUsedParams{WorkspaceID: tx.WS, Month: month(s.Clock())})
	return int(n), err
}

// Jev is a client on the server's key, which counts each request before it is
// sent and gives back one that TypeSafe refused. It is nil where included Jev is not offered or not turned on, and
// jev.ErrAllowance when the month's requests are used up.
func (s *Service) Jev(ctx context.Context, ws uuid.UUID) (*jev.Client, error) {
	if s == nil || !s.On || s.JevKey == "" {
		return nil, nil
	}
	switch err := s.Store.InWorkspace(ctx, ws, uuid.Nil, func(tx *store.Tx) error { return s.jevStands(ctx, tx) }); {
	case errors.Is(err, jev.ErrOff):
		return nil, nil
	case err != nil:
		return nil, err
	}
	return &jev.Client{BaseURL: cmp.Or(s.JevURL, jev.BaseURL), Key: s.JevKey, Model: jev.Model, Before: func(ctx context.Context) error {
		return s.Store.InWorkspace(ctx, ws, uuid.Nil, func(tx *store.Tx) error {
			n, err := tx.Q.CountJevRequest(ctx, db.CountJevRequestParams{WorkspaceID: ws, Month: month(s.Clock()), Monthly: int32(s.JevLimit)})
			if err != nil || n == 1 {
				return err
			}
			return cmp.Or(s.jevStands(ctx, tx), jev.ErrAllowance)
		})
	}, Refund: func(ctx context.Context) {
		if err := s.Store.InWorkspace(ctx, ws, uuid.Nil, func(tx *store.Tx) error {
			return tx.Q.RefundJevRequest(ctx, db.RefundJevRequestParams{WorkspaceID: ws, Month: month(s.Clock())})
		}); err != nil {
			slog.Warn("a refused Jev request stays counted", "workspace", ws, "err", err)
		}
	}}, nil
}

// jevStands is jev.ErrOff, jev.ErrAllowance, or nil when a request may be sent.
func (s *Service) jevStands(ctx context.Context, tx *store.Tx) error {
	st, err := s.State(ctx, tx)
	if err != nil {
		return err
	}
	if !s.OffersJev(st) || st.JevOnAt == nil {
		return jev.ErrOff
	}
	used, err := s.JevUsed(ctx, tx)
	if err == nil && used >= s.JevLimit {
		return jev.ErrAllowance
	}
	return err
}

// SetJev turns included Jev on or off and keeps who turned it on and when. The
// caller holds the workspace lock and has checked that user is an owner.
func (s *Service) SetJev(ctx context.Context, tx *store.Tx, user uuid.UUID, on bool) error {
	st, err := s.State(ctx, tx)
	if err != nil {
		return err
	}
	if on && !s.OffersJev(st) {
		return ErrNoIncludedJev
	}
	if on == (st.JevOnAt != nil) {
		return nil
	}
	p := db.SetPlanJevParams{WorkspaceID: tx.WS}
	if on {
		now := s.Clock()
		p.JevOnAt, p.JevOnBy = &now, &user
	}
	if err := tx.Q.SetPlanJev(ctx, p); err != nil {
		return err
	}
	return tx.Emit(ctx, "plan.updated", nil, store.User(user), nil)
}
