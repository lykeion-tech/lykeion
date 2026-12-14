package billing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"lykeion/server/internal/plan"
	"lykeion/server/internal/store"
	db "lykeion/server/pkg/db/generated"
)

var (
	ErrAppleOther   = errors.New("Your Apple Account already pays for another lab.")                                                                                            //nolint:staticcheck // shown to people
	ErrAppleRenews  = errors.New("Apple bills this workspace's plan. Cancel it in your Apple Account's subscriptions, or Apple keeps charging after the workspace is deleted.") //nolint:staticcheck // shown to people
	ErrAppleRefused = errors.New("This lab already has a plan that Apple doesn't bill. Cancel the new subscription in your Apple Account and ask Apple for a refund.")          //nolint:staticcheck // shown to people

	// ErrAppleTwice is an ErrAppleRefused.
	ErrAppleTwice error = refused("Another Apple Account already pays for this lab's plan. Cancel the new subscription in your Apple Account and ask Apple for a refund.")

	// errAppleNoLab: every purchase the app makes names its lab, so one that
	// names none was made elsewhere and may be someone else's.
	errAppleNoLab error = refused("This purchase doesn't say which lab it pays for, so it can't be used here.")

	errAppleBusy  error = retry("too many Apple notifications for subscriptions no lab holds")
	errAppleMoved error = retry("the Apple subscription moved to another lab meanwhile; try again")
)

// retry is a failure that trying again may cure: an ErrAppleUnavailable with
// its own words.
type retry string

func (e retry) Error() string { return string(e) }

func (e retry) Is(target error) bool { return target == ErrAppleUnavailable }

// refused is a refusal with its own words that is also ErrAppleRefused.
type refused string

func (e refused) Error() string        { return string(e) }
func (e refused) Is(target error) bool { return target == ErrAppleRefused }

// PrepareApple runs before Apple's payment sheet: it brings the plan up to
// date, closes Stripe's payment pages, and refuses a lab that Stripe or
// Enterprise decides. A live Apple plan may be changed.
func (s *Service) PrepareApple(ctx context.Context, ws uuid.UUID) error {
	return s.locked(ctx, ws, func(conn *pgxpool.Conn) error {
		if err := s.sync(ctx, conn, ws); err != nil {
			return err
		}
		if err := s.closeOpen(ctx, conn, ws); err != nil {
			return err
		}
		st, _, err := s.state(ctx, conn, ws)
		switch {
		case err != nil:
			return err
		case st.Plan == plan.Enterprise:
			return ErrEnterprise
		case st.Subscribed() && st.Seller() == "stripe":
			return ErrSubscribed
		}
		return nil
	})
}

// SubmitApple applies the subscription of a transaction an owner of ws sent.
// It must name its lab: a transaction id alone proves nothing.
func (s *Service) SubmitApple(ctx context.Context, ws uuid.UUID, transaction string) error {
	sub, err := s.Apple.subscription(ctx, transaction)
	if err != nil {
		return err
	}
	if sub.Workspace == uuid.Nil {
		return errAppleNoLab
	}
	return s.applyApple(ctx, sub, ws)
}

// AppleEvent handles one App Store Server Notification. Apple must have
// signed it, and it only names the subscription to read again from Apple. An
// error asks Apple to send it again.
//
// allow is asked only about a subscription no workspace holds.
func (s *Service) AppleEvent(ctx context.Context, body []byte, allow func() bool) error {
	original, err := s.Apple.notified(body)
	if err != nil {
		slog.Warn("Apple notification not signed by Apple", "err", err)
		return nil
	}
	if !appleTransaction.MatchString(original) {
		slog.Info("Apple notification without a transaction")
		return nil
	}
	holder, err := appleHolder(ctx, s.Store.Global(), original)
	if err != nil {
		return err
	}
	if holder == uuid.Nil && !allow() {
		return errAppleBusy
	}
	sub, err := s.Apple.subscription(ctx, original)
	if errors.Is(err, ErrAppleUnknown) {
		slog.Info("Apple notification for a subscription Apple doesn't know", "original", original)
		return nil
	}
	if err != nil {
		return err
	}
	switch err = s.applyApple(ctx, sub, uuid.Nil); {
	case errors.Is(err, errGone):
		slog.Error("Apple notification for a workspace that is gone; check that nobody is still paying", "workspace", sub.Workspace, "original", sub.Original)
		return nil
	case errors.Is(err, ErrAppleRefused):
		return nil // logged
	}
	return err
}

// notified reads the original transaction id from a notification Apple
// signed. It decides only which subscription to ask Apple about.
func (a *Apple) notified(body []byte) (string, error) {
	var outer struct {
		SignedPayload string `json:"signedPayload"`
	}
	var payload struct {
		Data struct {
			SignedTransactionInfo string `json:"signedTransactionInfo"`
		} `json:"data"`
	}
	var tx struct {
		OriginalTransactionID string `json:"originalTransactionId"`
	}
	if err := json.Unmarshal(body, &outer); err != nil {
		return "", err
	}
	if err := a.verify(outer.SignedPayload); err != nil {
		return "", err
	}
	if appleDecode(outer.SignedPayload, &payload) != nil || appleDecode(payload.Data.SignedTransactionInfo, &tx) != nil {
		return "", nil
	}
	return tx.OriginalTransactionID, nil
}

// applyApple gives a subscription just read from Apple to its lab: the one
// its token names, else the one holding it. submitter is the lab an owner
// submitted it for, uuid.Nil for a notification. A lab that held it for
// another goes back to Researcher first. The two labs' locks are taken one after the other.
func (s *Service) applyApple(ctx context.Context, sub appleSubscription, submitter uuid.UUID) error {
	holder, err := appleHolder(ctx, s.Store.Global(), sub.Original)
	if err != nil {
		return err
	}
	lab := sub.Workspace
	if lab == uuid.Nil {
		lab = holder
	}
	switch {
	case lab == uuid.Nil:
		slog.Info("Apple subscription for no lab", "original", sub.Original)
		return nil
	case submitter != uuid.Nil && lab != submitter:
		return ErrAppleOther
	}
	if holder != uuid.Nil && holder != lab {
		if err := s.locked(ctx, holder, func(conn *pgxpool.Conn) error {
			return s.releaseApple(ctx, conn, holder, sub.Original, "moved to another lab")
		}); err != nil {
			return err
		}
	}
	return s.locked(ctx, lab, func(conn *pgxpool.Conn) error {
		fresh, err := s.Apple.subscription(ctx, sub.Original)
		if err != nil {
			return err
		}
		holder, err := appleHolder(ctx, db.New(conn), fresh.Original)
		if err != nil {
			return err
		}
		if fresh.Workspace != uuid.Nil && fresh.Workspace != lab || holder != uuid.Nil && holder != lab {
			return errAppleMoved
		}
		return s.saveApple(ctx, conn, lab, fresh)
	})
}

// syncApple reads the lab's Apple subscription again. The caller holds the
// lab's plan lock.
func (s *Service) syncApple(ctx context.Context, conn *pgxpool.Conn, ws uuid.UUID, original string) error {
	sub, err := s.Apple.subscription(ctx, original)
	if errors.Is(err, ErrAppleUnknown) {
		// It can't be renewed. An hour past the period end, so a brief 404
		// from Apple changes nothing, the lab stops holding it.
		st, _, err := s.state(ctx, conn, ws)
		if err != nil {
			return err
		}
		if st.PeriodEnd == nil || time.Since(*st.PeriodEnd) <= time.Hour {
			slog.Error("Apple doesn't know a subscription a lab holds", "workspace", ws, "original", original)
			return nil
		}
		return s.releaseApple(ctx, conn, ws, original, "Apple doesn't know it")
	}
	if err != nil {
		return err
	}
	if sub.Workspace != uuid.Nil && sub.Workspace != ws {
		return s.releaseApple(ctx, conn, ws, original, "moved to another lab") // the other lab takes it when it is submitted or notified
	}
	return s.saveApple(ctx, conn, ws, sub)
}

// SweepApple reads Apple again for plans whose period ended an hour ago, in
// case a notification never came. With Apple off nobody can say they renewed,
// so they go back to Researcher. One lab failing doesn't stop the others.
func (s *Service) SweepApple(ctx context.Context) error {
	if s == nil {
		return nil
	}
	ids, err := s.Store.Global().ApplePlansDue(ctx, time.Now())
	if err != nil {
		return err
	}
	var errs []error
	for _, ws := range ids {
		// One lab's lock at a time.
		err := s.locked(ctx, ws, func(conn *pgxpool.Conn) error {
			st, _, err := s.state(ctx, conn, ws)
			if err != nil || st.Apple == "" {
				return err
			}
			if s.Apple == nil {
				return s.releaseApple(ctx, conn, ws, st.Apple, "Apple in-app purchases are off")
			}
			return s.syncApple(ctx, conn, ws, st.Apple)
		})
		if err != nil {
			errs = append(errs, fmt.Errorf("workspace %s: %w", ws, err))
		}
	}
	return errors.Join(errs...)
}

func appleHolder(ctx context.Context, q *db.Queries, original string) (uuid.UUID, error) {
	ws, err := q.ApplePlanWorkspace(ctx, original)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, nil
	}
	return ws, err
}

// releaseApple puts a lab back on Researcher when the subscription it holds
// no longer pays for it. The caller holds this lab's plan lock.
func (s *Service) releaseApple(ctx context.Context, conn *pgxpool.Conn, ws uuid.UUID, original, why string) error {
	return s.Store.InWorkspaceOn(ctx, conn, ws, uuid.Nil, func(tx *store.Tx) error {
		if _, err := tx.Q.LockWorkspaceForMutation(ctx, ws); err != nil {
			return err
		}
		st, err := s.Plan.State(ctx, tx)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && st.Apple != original {
			return nil
		}
		if err != nil {
			return err
		}
		slog.Info("Apple subscription released", "why", why, "workspace", ws, "original", original)
		return s.Plan.Save(ctx, tx, db.SavePlanParams{WorkspaceID: ws, Plan: plan.Researcher, Seats: 1, Status: "canceled"})
	})
}

// saveApple makes the lab's plan what a subscription just read from Apple
// says, unless another seller or Enterprise decides it. The caller holds the
// lab's plan lock.
func (s *Service) saveApple(ctx context.Context, conn *pgxpool.Conn, ws uuid.UUID, sub appleSubscription) error {
	live := appleLive(sub)
	st, _, err := s.state(ctx, conn, ws)
	if errors.Is(err, pgx.ErrNoRows) {
		if live {
			return errGone
		}
		return nil
	}
	if err != nil {
		return err
	}
	// Another Apple Account's subscription may have ended without our hearing.
	// One Apple doesn't know can't be renewed, so it counts as ended.
	ended := ""
	if live && st.Apple != "" && st.Apple != sub.Original && plan.Live(st.Status) {
		old, err := s.Apple.subscription(ctx, st.Apple)
		if errors.Is(err, ErrAppleUnavailable) {
			return err
		}
		if err != nil || !appleLive(old) {
			ended = st.Apple
		}
	}
	return s.Store.InWorkspaceOn(ctx, conn, ws, uuid.Nil, func(tx *store.Tx) error {
		if _, err := tx.Q.LockWorkspaceForMutation(ctx, ws); err != nil {
			return err
		}
		st, err := s.Plan.State(ctx, tx)
		if err != nil {
			return err
		}
		refuse := func(why string, err error) error {
			slog.Error("Apple subscription not applied; someone may be paying twice", "why", why, "workspace", ws, "original", sub.Original, "status", sub.Status)
			return err
		}
		if !live {
			if st.Apple != sub.Original {
				return nil // another seller, Enterprise or nobody decides the plan
			}
		} else {
			switch {
			case sub.Price == (Price{}):
				return refuse("its product is not one of ours", ErrAppleRefused)
			case st.Plan == plan.Enterprise:
				return refuse("the lab is on Enterprise", ErrAppleRefused)
			case st.Seller() == "stripe" && plan.Live(st.Status):
				return refuse("the lab has a live Stripe subscription", ErrAppleRefused)
			case st.Apple != "" && st.Apple != sub.Original && plan.Live(st.Status) && st.Apple != ended:
				return refuse("the lab has another live Apple subscription", ErrAppleTwice)
			}
		}
		p := db.SavePlanParams{WorkspaceID: ws, Plan: plan.Researcher, Seats: 1, AppleSubscription: sub.Original, Status: sub.Status}
		if live {
			p.Plan, p.Seats, p.Period, p.PeriodEnd = sub.Price.Plan, seats[sub.Price.Plan], sub.Price.Period, sub.Expires
			if !sub.AutoRenew {
				p.CancelAt = sub.Expires
			}
			if sub.Sandbox && st.Apple != sub.Original {
				slog.Info("Apple sandbox purchase applied", "workspace", ws, "original", sub.Original)
			}
		}
		return s.Plan.Save(ctx, tx, p)
	})
}
