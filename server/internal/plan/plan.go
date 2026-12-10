// Package plan decides what a workspace may do: how many people it holds, when
// it becomes read-only, and whether the phone app and included Jev work. A nil
// Service, or one that is off, limits nothing.
package plan

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"

	"lykeion/server/internal/auth"
	"lykeion/server/internal/store"
	db "lykeion/server/pkg/db/generated"
)

const (
	Researcher = "researcher"
	Group      = "group"
	Lab        = "lab"
	Enterprise = "enterprise"
)

// Grace is how long a workspace with too many people keeps working.
const Grace = 14 * 24 * time.Hour

var ErrFull = errors.New("the workspace has as many people as its plan allows")

// ErrReadOnly is shown to people as written.
var ErrReadOnly = errors.New("This workspace is read-only because it has more people than its plan allows. An owner can fix this in Settings, under Plan.") //nolint:staticcheck

// State is one workspace's plan and how much of it is used.
type State struct {
	On                                      bool
	Plan, Period, Status                    string
	Seats, Members, Pending                 int
	PeriodEnd, CancelAt, OverSince, JevOnAt *time.Time
	Customer, Subscription                  string
}

// ReadOnlyAt is when the workspace becomes, or became, read-only.
func (s State) ReadOnlyAt() *time.Time {
	if !s.On || s.OverSince == nil || s.Members <= s.Seats {
		return nil
	}
	at := s.OverSince.Add(Grace)
	return &at
}

func (s State) ReadOnly(now time.Time) bool {
	at := s.ReadOnlyAt()
	return at != nil && !now.Before(*at)
}

func (s State) Phone() bool { return !s.On || s.Plan != Researcher }

func (s State) HasJev() bool { return s.Plan == Lab || s.Plan == Enterprise }

type Service struct {
	Store     *store.Store
	Mail      auth.Mailer
	On        bool
	PublicURL string
	Now       func() time.Time // nil means time.Now
}

// Clock is the time the service decides by.
func (s *Service) Clock() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// State reads the plan of the transaction's workspace.
func (s *Service) State(ctx context.Context, tx *store.Tx) (State, error) {
	if s == nil || !s.On {
		return State{}, nil
	}
	r, err := tx.Q.PlanState(ctx, tx.WS)
	if err != nil {
		return State{}, err
	}
	return State{On: true, Plan: r.Plan, Period: r.Period, Status: r.Status,
		Seats: int(r.Seats), Members: int(r.Members), Pending: int(r.Pending),
		PeriodEnd: r.PeriodEnd, CancelAt: r.CancelAt, OverSince: r.OverSince, JevOnAt: r.JevOnAt,
		Customer: r.Customer, Subscription: r.Subscription}, nil
}

// Sync starts or ends the 14 days after the people or the plan changed.
func (s *Service) Sync(ctx context.Context, tx *store.Tx) error {
	st, err := s.State(ctx, tx)
	if err != nil || !st.On {
		return err
	}
	over := st.Members > st.Seats
	if over == (st.OverSince != nil) {
		return nil
	}
	var since *time.Time
	if over {
		now := s.Clock()
		since = &now
	}
	if err := tx.Q.SetPlanOverSince(ctx, db.SetPlanOverSinceParams{WorkspaceID: tx.WS, OverSince: since}); err != nil {
		return err
	}
	return tx.Emit(ctx, "plan.updated", nil, store.System, nil)
}

// Frozen reports whether the transaction's workspace is read-only.
func (s *Service) Frozen(ctx context.Context, tx *store.Tx) (bool, error) {
	if s == nil || !s.On {
		return false, nil
	}
	st, err := s.State(ctx, tx)
	return st.ReadOnly(s.Clock()), err
}

// ReadOnly tells work that starts outside a request whether it may go on.
func (s *Service) ReadOnly(ctx context.Context, ws uuid.UUID) (frozen bool, err error) {
	if s == nil || !s.On {
		return false, nil
	}
	err = s.Store.InWorkspace(ctx, ws, uuid.Nil, func(tx *store.Tx) error {
		frozen, err = s.Frozen(ctx, tx)
		return err
	})
	return frozen, err
}
