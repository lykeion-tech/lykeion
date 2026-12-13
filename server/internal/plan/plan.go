// Package plan decides what a workspace may do: how many people it holds, when
// it becomes read-only, and whether the phone app and included Jev work. A nil
// Service, or one that is off, limits nothing.
package plan

import (
	"context"
	"errors"
	"fmt"
	"slices"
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
	JevOnBy, Customer, Subscription, Apple  string
}

// Seller is who bills the workspace: "apple", "stripe" or "".
func (s State) Seller() string {
	switch {
	case s.Apple != "":
		return "apple"
	case s.Subscription != "":
		return "stripe"
	}
	return ""
}

// Subscribed reports whether a seller currently gives the plan.
func (s State) Subscribed() bool { return s.Seller() != "" && Live(s.Status) }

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

	JevKey   string // ours; empty includes Jev in no plan
	JevURL   string // empty means TypeSafe's own
	JevLimit int    // requests per workspace and month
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
		PeriodEnd: r.PeriodEnd, CancelAt: r.CancelAt, OverSince: r.OverSince, JevOnAt: r.JevOnAt, JevOnBy: r.JevOnBy,
		Customer: r.Customer, Subscription: r.Subscription, Apple: r.Apple}, nil
}

// Sync starts or ends the 14 days after the people or the plan changed, and
// turns included Jev off when the plan no longer has it.
func (s *Service) Sync(ctx context.Context, tx *store.Tx) error {
	st, err := s.State(ctx, tx)
	if err != nil || !st.On {
		return err
	}
	if st.JevOnAt != nil && !st.HasJev() { // Save has told the workspace
		if err := tx.Q.SetPlanJev(ctx, db.SetPlanJevParams{WorkspaceID: tx.WS}); err != nil {
			return err
		}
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

// Save writes a workspace's plan, tells the workspace, and starts or ends its
// 14 days. The caller holds the workspace lock.
func (s *Service) Save(ctx context.Context, tx *store.Tx, p db.SavePlanParams) error {
	if err := tx.Q.SavePlan(ctx, p); err != nil {
		return err
	}
	if err := tx.Emit(ctx, "plan.updated", nil, store.System, nil); err != nil {
		return err
	}
	return s.Sync(ctx, tx)
}

// ErrLiveSubscription means Stripe decides this workspace's plan.
var ErrLiveSubscription = errors.New("this workspace has a live Stripe subscription; cancel it in Stripe first")

// ErrLiveApple means Apple decides this workspace's plan.
var ErrLiveApple = errors.New("this workspace has a live Apple subscription; its owner must cancel it in their Apple Account first")

// ErrOpenCheckout means an owner could still pay on a page opened in the last day.
var ErrOpenCheckout = errors.New("an owner has a payment page open for this workspace; it expires 24 hours after it was opened")

// Live reports whether a subscription with this Stripe status gives its plan.
func Live(status string) bool {
	return status == "active" || status == "trialing" || status == "past_due"
}

// SetEnterprise gives a workspace Enterprise with the given seats; 0 seats
// puts it back on Researcher.
func (s *Service) SetEnterprise(ctx context.Context, ws uuid.UUID, seats int) error {
	p := db.SavePlanParams{WorkspaceID: ws, Plan: Enterprise, Seats: int32(seats)}
	if seats == 0 {
		p.Plan, p.Seats = Researcher, 1
	}
	return s.Store.InWorkspace(ctx, ws, uuid.Nil, func(tx *store.Tx) error {
		if _, err := tx.Q.LockWorkspaceForMutation(ctx, ws); err != nil {
			return err
		}
		st, err := s.State(ctx, tx)
		if err != nil {
			return err
		}
		if st.Subscribed() {
			if st.Seller() == "apple" {
				return ErrLiveApple
			}
			return ErrLiveSubscription
		}
		if seats > 0 {
			open, err := tx.Q.OpenPlanCheckouts(ctx, ws)
			if err != nil {
				return err
			}
			if slices.ContainsFunc(open, func(c db.PlanCheckout) bool { return time.Since(c.CreatedAt) < 24*time.Hour }) {
				return ErrOpenCheckout
			}
		}
		return s.Save(ctx, tx, p)
	})
}

// Sweep checks every workspace with more people than its plan allows, and
// writes to its owners when the 14 days start and again three days before
// they end.
func (s *Service) Sweep(ctx context.Context) error {
	if s == nil || !s.On {
		return nil
	}
	ids, err := s.Store.Global().PlanSweep(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, ws := range ids {
		if err := s.notify(ctx, ws); err != nil {
			errs = append(errs, fmt.Errorf("workspace %s: %w", ws, err))
		}
	}
	return errors.Join(errs...)
}

func (s *Service) notify(ctx context.Context, ws uuid.UUID) error {
	var owners []string
	var subject, body string
	err := s.Store.InWorkspace(ctx, ws, uuid.Nil, func(tx *store.Tx) error {
		if _, err := tx.Q.LockWorkspaceForMutation(ctx, ws); err != nil {
			return err
		}
		if err := s.Sync(ctx, tx); err != nil {
			return err
		}
		st, err := s.State(ctx, tx)
		at := st.ReadOnlyAt()
		if err != nil || at == nil || st.ReadOnly(s.Clock()) {
			return err
		}
		notice := int16(1)
		subject = "Your Lykeion workspace has more people than its plan allows"
		if !s.Clock().Before(at.AddDate(0, 0, -3)) {
			notice, subject = 2, "Your Lykeion workspace becomes read-only in 3 days"
		}
		n, err := tx.Q.ClaimPlanNotice(ctx, db.ClaimPlanNoticeParams{WorkspaceID: ws, Notice: notice})
		if err != nil || n == 0 {
			return err
		}
		w, err := tx.Q.GetWorkspace(ctx, ws)
		if err != nil {
			return err
		}
		members, err := tx.Q.ListMembers(ctx, ws)
		if err != nil {
			return err
		}
		for _, m := range members {
			if m.Role == "owner" {
				owners = append(owners, m.Email)
			}
		}
		body = fmt.Sprintf("%s has %d people and its plan allows %d. It becomes read-only on %s, when nobody can start or change work in it. "+
			"Nothing is deleted, and it opens again as soon as it fits its plan.\n\nChange the plan or the people here:\n%s/app/#/settings?tab=plan",
			w.Name, st.Members, st.Seats, at.UTC().Format("2 January 2006"), s.PublicURL)
		return nil
	})
	if err != nil {
		return err
	}
	var errs []error
	for _, to := range owners {
		if err := s.Mail.Send(ctx, to, subject, body); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
