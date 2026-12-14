// Package billing sells the Group and Lab plans through Stripe and Apple. What
// a workspace paid for always comes from the seller's own answer, read again by
// the id saved here; a notification only says when to look.
package billing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stripe/stripe-go/v87"

	"lykeion/server/internal/plan"
	"lykeion/server/internal/store"
	db "lykeion/server/pkg/db/generated"
)

// Price is what one Stripe price sells. Period is "month" or "year".
type Price struct{ Plan, Period string }

var seats = map[string]int32{plan.Group: 5, plan.Lab: 10}

type Service struct {
	Store                                  *store.Store
	Plan                                   *plan.Service
	Key, WebhookSecret, BaseURL, PublicURL string
	Prices                                 map[string]Price // by Stripe price id
	Apple                                  *Apple           // nil: nothing is sold through Apple

	once   sync.Once
	stripe *stripe.Client
	slots  chan struct{}
}

var (
	ErrUnknownPlan = errors.New("choose Group or Lab, by month or by year")
	ErrSubscribed  = errors.New("this workspace already has a plan")
	ErrEnterprise  = errors.New("this workspace is on Enterprise")
	ErrChanged     = errors.New("this request was already used for another plan")
	ErrEnded       = errors.New("this purchase has ended; start again")
	ErrNoCustomer  = errors.New("this workspace has not bought a plan")
	ErrUnavailable = errors.New("Stripe did not answer; try again in a few minutes") //nolint:staticcheck // shown to people
	ErrSignature   = errors.New("the Stripe-Signature header is missing or wrong")
)

// purchase is everything Stripe is asked for one checkout, saved before
// asking so that asking again sends the same.
type purchase struct {
	Price      string `json:"price"`
	Customer   string `json:"customer,omitempty"`
	SuccessURL string `json:"success_url"`
	CancelURL  string `json:"cancel_url"`
}

type notice struct{ id, kind string }

// locked runs fn while nobody else buys, cancels or syncs this workspace's
// plan, here or on another server. The lock is not the workspace lock: work in
// the workspace goes on while Stripe answers.
func (s *Service) locked(ctx context.Context, ws uuid.UUID, fn func(*pgxpool.Conn) error) error {
	s.init()
	// Each caller keeps a database connection while it waits for Stripe.
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	case <-ctx.Done():
		return ctx.Err()
	}
	conn, err := s.Store.Pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock(hashtextextended('plan:' || $1, 0))`, ws.String()); err != nil {
		_ = conn.Conn().Close(context.WithoutCancel(ctx)) // the lock may have been taken
		return err
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if _, err := conn.Exec(ctx, `SELECT pg_advisory_unlock(hashtextextended('plan:' || $1, 0))`, ws.String()); err != nil {
			_ = conn.Conn().Close(ctx)
		}
	}()
	return fn(conn)
}

func (s *Service) state(ctx context.Context, conn *pgxpool.Conn, ws uuid.UUID) (st plan.State, open []db.PlanCheckout, err error) {
	err = s.Store.InWorkspaceOn(ctx, conn, ws, uuid.Nil, func(tx *store.Tx) error {
		if st, err = s.Plan.State(ctx, tx); err != nil {
			return err
		}
		open, err = tx.Q.OpenPlanCheckouts(ctx, ws)
		return err
	})
	return st, open, err
}

// Checkout returns the address of Stripe's payment page for a plan. The same
// request key returns the same page. Only one page per workspace can be paid:
// asking for a new one closes the one before.
func (s *Service) Checkout(ctx context.Context, ws, request uuid.UUID, name, period string) (url string, err error) {
	price := ""
	for id, p := range s.Prices {
		if p == (Price{name, period}) {
			price = id
		}
	}
	if price == "" {
		return "", ErrUnknownPlan
	}
	err = s.locked(ctx, ws, func(conn *pgxpool.Conn) error {
		var c db.PlanCheckout
		err := s.Store.InWorkspaceOn(ctx, conn, ws, uuid.Nil, func(tx *store.Tx) (err error) {
			c, err = tx.Q.PlanCheckoutByRequest(ctx, db.PlanCheckoutByRequestParams{WorkspaceID: ws, RequestKey: request})
			return err
		})
		switch {
		case err == nil && (c.Plan != name || c.Period != period):
			return ErrChanged
		case err == nil && c.Url != "":
			url = c.Url
			return nil
		case err == nil && c.Status != "creating":
			return ErrEnded
		case errors.Is(err, pgx.ErrNoRows):
			if c, err = s.start(ctx, conn, ws, request, name, period, price); err != nil {
				return err
			}
		case err != nil:
			return err
		}
		url, err = s.open(ctx, conn, c)
		return err
	})
	return url, err
}

// start saves a new purchase once nothing else is bought or being bought.
func (s *Service) start(ctx context.Context, conn *pgxpool.Conn, ws, request uuid.UUID, name, period, price string) (c db.PlanCheckout, err error) {
	if err := s.sync(ctx, conn, ws); err != nil {
		return c, err
	}
	if err := s.closeOpen(ctx, conn, ws); err != nil {
		return c, err
	}
	st, _, err := s.state(ctx, conn, ws)
	if err != nil {
		return c, err
	}
	if st.Plan == plan.Enterprise {
		return c, ErrEnterprise
	}
	if st.Subscribed() {
		return c, ErrSubscribed
	}
	page := s.PublicURL + "/app/#/settings?tab=plan"
	params, err := json.Marshal(purchase{Price: price, Customer: st.Customer, SuccessURL: page + "&checkout=done", CancelURL: page})
	if err != nil {
		return c, err
	}
	err = s.Store.InWorkspaceOn(ctx, conn, ws, uuid.Nil, func(tx *store.Tx) error {
		c, err = tx.Q.InsertPlanCheckout(ctx, db.InsertPlanCheckoutParams{ID: uuid.New(), WorkspaceID: ws, RequestKey: request,
			Plan: name, Period: period, Params: params})
		return err
	})
	return c, err
}

// open asks Stripe for a saved purchase's page.
func (s *Service) open(ctx context.Context, conn *pgxpool.Conn, c db.PlanCheckout) (string, error) {
	var p purchase
	if err := json.Unmarshal(c.Params, &p); err != nil {
		return "", err
	}
	cs, err := s.createSession(ctx, c, p)
	status := "open"
	if err != nil {
		var e *stripe.Error
		if !errors.As(err, &e) || e.HTTPStatusCode < 400 || e.HTTPStatusCode >= 500 || e.HTTPStatusCode == 409 || e.HTTPStatusCode == 429 {
			return "", s.failed(c.WorkspaceID, "create checkout", err) // unknown: the same request asks again
		}
		status, cs = "failed", &stripe.CheckoutSession{}
	}
	if serr := s.Store.InWorkspaceOn(ctx, conn, c.WorkspaceID, uuid.Nil, func(tx *store.Tx) error {
		_, err := tx.Q.SetPlanCheckout(ctx, db.SetPlanCheckoutParams{WorkspaceID: c.WorkspaceID, ID: c.ID, Status: status, Session: cs.ID, Url: cs.URL})
		return err
	}); serr != nil {
		return "", serr
	}
	if err != nil {
		return "", s.failed(c.WorkspaceID, "create checkout", err)
	}
	return cs.URL, nil
}

// closeOpen ends the payment pages that can still be paid. One that was paid
// meanwhile is applied instead.
func (s *Service) closeOpen(ctx context.Context, conn *pgxpool.Conn, ws uuid.UUID) error {
	_, open, err := s.state(ctx, conn, ws)
	if err != nil {
		return err
	}
	for _, c := range open {
		if c.Session == "" {
			// Its address never left the server, so nobody can pay there.
			if err := s.saveCheckout(ctx, conn, c, "expired", "", nil); err != nil {
				return err
			}
			continue
		}
		cs, err := s.expireSession(ctx, c.Session)
		if err != nil {
			if cs, err = s.session(ctx, c.Session); err != nil {
				return s.failed(ws, "close checkout", err)
			}
			if cs.Status == stripe.CheckoutSessionStatusOpen {
				return ErrUnavailable
			}
		}
		if err := s.applySession(ctx, conn, c, cs, nil); err != nil {
			return err
		}
	}
	return nil
}

// Sync brings a workspace's plan up to date with Stripe.
func (s *Service) Sync(ctx context.Context, ws uuid.UUID) error {
	return s.locked(ctx, ws, func(conn *pgxpool.Conn) error { return s.sync(ctx, conn, ws) })
}

func (s *Service) sync(ctx context.Context, conn *pgxpool.Conn, ws uuid.UUID) error {
	st, open, err := s.state(ctx, conn, ws)
	if err != nil {
		return err
	}
	for _, c := range open {
		if c.Session == "" {
			continue
		}
		cs, err := s.session(ctx, c.Session)
		if err != nil {
			return s.failed(ws, "read checkout", err)
		}
		if err := s.applySession(ctx, conn, c, cs, nil); err != nil {
			return err
		}
	}
	if st.Apple != "" && s.Apple != nil {
		return s.syncApple(ctx, conn, ws, st.Apple)
	}
	if st.Subscription == "" || ended(st.Status) {
		return nil
	}
	sub, err := s.subscription(ctx, st.Subscription)
	if err != nil {
		return s.failed(ws, "read subscription", err)
	}
	return s.applySubscription(ctx, conn, ws, sub, nil)
}

// Cancel ends everything the workspace could still pay for, then runs then
// before anyone can buy again. We can't cancel an Apple subscription, so
// unless keepApple says the owner knows, a plan Apple still renews refuses.
func (s *Service) Cancel(ctx context.Context, ws uuid.UUID, keepApple bool, then func(context.Context) error) error {
	return s.locked(ctx, ws, func(conn *pgxpool.Conn) error {
		if err := s.closeOpen(ctx, conn, ws); err != nil {
			return err
		}
		st, _, err := s.state(ctx, conn, ws)
		if err != nil {
			return err
		}
		if !keepApple {
			if err := s.appleRenews(ctx, ws, st); err != nil {
				return err
			}
		}
		if st.Subscription != "" && !ended(st.Status) {
			sub, err := s.subscription(ctx, st.Subscription)
			if err == nil && !ended(string(sub.Status)) {
				sub, err = s.cancelSubscription(ctx, st.Subscription)
			}
			if err != nil {
				return s.failed(ws, "cancel subscription", err)
			}
			if !ended(string(sub.Status)) {
				return ErrUnavailable
			}
			if err := s.applySubscription(ctx, conn, ws, sub, nil); err != nil {
				return err
			}
		}
		return then(ctx)
	})
}

// CheckApple changes nothing: it returns ErrAppleRenews when Apple still
// renews the workspace's plan, as Cancel without keepApple would refuse.
func (s *Service) CheckApple(ctx context.Context, ws uuid.UUID) error {
	return s.locked(ctx, ws, func(conn *pgxpool.Conn) error {
		st, _, err := s.state(ctx, conn, ws)
		if err != nil {
			return err
		}
		return s.appleRenews(ctx, ws, st)
	})
}

// appleRenews asks Apple, because the saved row may be stale about auto-renew.
func (s *Service) appleRenews(ctx context.Context, ws uuid.UUID, st plan.State) error {
	if st.Apple == "" || s.Apple == nil || !plan.Live(st.Status) {
		return nil
	}
	sub, err := s.Apple.subscription(ctx, st.Apple)
	switch {
	case errors.Is(err, ErrAppleUnknown):
		if st.CancelAt == nil {
			return ErrAppleRenews // can't tell, so trust the saved plan
		}
	case err != nil:
		return err
	case sub.Workspace != uuid.Nil && sub.Workspace != ws:
		// it pays for another lab now
	case sub.AutoRenew && appleLive(sub):
		return ErrAppleRenews
	}
	return nil
}

// Portal returns the address of Stripe's page for managing the plan, opened
// at flow's step when Stripe allows it (see portalFlow).
func (s *Service) Portal(ctx context.Context, ws uuid.UUID, flow string) (string, error) {
	s.init()
	var st plan.State
	if err := s.Store.InWorkspace(ctx, ws, uuid.Nil, func(tx *store.Tx) (err error) {
		st, err = s.Plan.State(ctx, tx)
		return err
	}); err != nil {
		return "", err
	}
	if st.Customer == "" {
		return "", ErrNoCustomer
	}
	back := s.PublicURL + "/app/#/settings?tab=plan"
	if data := portalFlow(flow, st.Subscription, back); data != nil {
		url, err := s.portal(ctx, st.Customer, back, data)
		var refused *stripe.Error
		if err == nil {
			return url, nil
		} else if !errors.As(err, &refused) || refused.HTTPStatusCode != 400 {
			return "", s.failed(ws, "open billing page at "+flow, err)
		}
		// A portal configuration without the feature refuses the step: the
		// home page still has everything, so the click never dead-ends.
		slog.Info("Stripe billing page refused a step; opening its home", "flow", flow, "workspace", ws, "code", refused.Code)
	}
	url, err := s.portal(ctx, st.Customer, back, nil)
	if err != nil {
		return "", s.failed(ws, "open billing page", err)
	}
	return url, nil
}

// portalFlow is the step of Stripe's billing page a settings button opens:
// "plan", "payment" or "cancel". Anything else, or a step that needs a
// subscription the workspace has not got, opens the home page.
func portalFlow(flow, subscription, back string) *stripe.BillingPortalSessionCreateFlowDataParams {
	done := &stripe.BillingPortalSessionCreateFlowDataAfterCompletionParams{Type: stripe.String("redirect"),
		Redirect: &stripe.BillingPortalSessionCreateFlowDataAfterCompletionRedirectParams{ReturnURL: &back}}
	data := &stripe.BillingPortalSessionCreateFlowDataParams{AfterCompletion: done}
	switch {
	case flow == "payment":
		data.Type = stripe.String("payment_method_update")
	case flow == "plan" && subscription != "":
		data.Type = stripe.String("subscription_update")
		data.SubscriptionUpdate = &stripe.BillingPortalSessionCreateFlowDataSubscriptionUpdateParams{Subscription: &subscription}
	case flow == "cancel" && subscription != "":
		data.Type = stripe.String("subscription_cancel")
		data.SubscriptionCancel = &stripe.BillingPortalSessionCreateFlowDataSubscriptionCancelParams{Subscription: &subscription}
	default:
		return nil
	}
	return data
}

// Event handles one notification from Stripe. An error asks Stripe to send it
// again.
func (s *Service) Event(ctx context.Context, body []byte, signature string) error {
	// The version is not checked: only the id and the workspace are read here.
	ev, err := stripe.ConstructEvent(body, signature, s.WebhookSecret, stripe.WithIgnoreAPIVersionMismatch())
	if err != nil {
		return ErrSignature
	}
	subscription := strings.HasPrefix(string(ev.Type), "customer.subscription.")
	if !subscription && !strings.HasPrefix(string(ev.Type), "checkout.session.") {
		return nil
	}
	var object struct {
		ID       string
		Metadata map[string]string
	}
	if err := json.Unmarshal(ev.Data.Raw, &object); err != nil {
		return err
	}
	ws, err := uuid.Parse(object.Metadata["workspace_id"])
	if err != nil {
		slog.Info("Stripe event without a workspace", "event", ev.ID, "type", ev.Type)
		return nil
	}
	n := &notice{ev.ID, string(ev.Type)}
	err = s.locked(ctx, ws, func(conn *pgxpool.Conn) error {
		if subscription {
			sub, err := s.subscription(ctx, object.ID)
			if err != nil {
				return s.failed(ws, "read subscription", err)
			}
			return s.applySubscription(ctx, conn, ws, sub, n)
		}
		cs, err := s.session(ctx, object.ID)
		if err != nil {
			return s.failed(ws, "read checkout", err)
		}
		id, err := uuid.Parse(cs.ClientReferenceID)
		if err != nil {
			slog.Error("Stripe checkout without our reference", "event", ev.ID, "workspace", ws)
			return nil
		}
		var c db.PlanCheckout
		err = s.Store.InWorkspaceOn(ctx, conn, ws, uuid.Nil, func(tx *store.Tx) (err error) {
			if _, err = s.Plan.State(ctx, tx); errors.Is(err, pgx.ErrNoRows) {
				return errGone
			}
			c, err = tx.Q.PlanCheckout(ctx, db.PlanCheckoutParams{WorkspaceID: ws, ID: id})
			return err
		})
		if err != nil {
			return err
		}
		return s.applySession(ctx, conn, c, cs, n)
	})
	if errors.Is(err, errGone) {
		slog.Error("Stripe event for a workspace that is gone; check that nobody is still paying", "event", ev.ID, "type", ev.Type, "object", object.ID, "workspace", ws)
		return nil
	}
	return err
}

var errGone = errors.New("no such workspace")

// saveCheckout records where a purchase stands, and the notification that said so.
func (s *Service) saveCheckout(ctx context.Context, conn *pgxpool.Conn, c db.PlanCheckout, status, session string, n *notice) error {
	return s.Store.InWorkspaceOn(ctx, conn, c.WorkspaceID, uuid.Nil, func(tx *store.Tx) error {
		if fresh, err := mark(ctx, tx, n); err != nil || !fresh {
			return err
		}
		_, err := tx.Q.SetPlanCheckout(ctx, db.SetPlanCheckoutParams{WorkspaceID: c.WorkspaceID, ID: c.ID, Status: status, Session: session})
		return err
	})
}

// mark saves a notification as handled, in the transaction that applies it.
func mark(ctx context.Context, tx *store.Tx, n *notice) (fresh bool, err error) {
	if n == nil {
		return true, nil
	}
	rows, err := tx.Q.MarkStripeEvent(ctx, db.MarkStripeEventParams{ID: n.id, WorkspaceID: tx.WS, Type: n.kind})
	return rows == 1, err
}

// applySession records a checkout session just read from Stripe, and the
// subscription it ended in.
func (s *Service) applySession(ctx context.Context, conn *pgxpool.Conn, c db.PlanCheckout, cs *stripe.CheckoutSession, n *notice) error {
	if cs.ClientReferenceID != c.ID.String() || cs.Metadata["workspace_id"] != c.WorkspaceID.String() || c.Session != "" && c.Session != cs.ID {
		slog.Error("Stripe checkout does not match its purchase", "workspace", c.WorkspaceID, "purchase", c.ID, "session", cs.ID)
		return nil
	}
	if cs.Status != stripe.CheckoutSessionStatusComplete {
		return s.saveCheckout(ctx, conn, c, string(cs.Status), cs.ID, n)
	}
	if cs.Subscription == nil {
		return fmt.Errorf("checkout %s is complete without a subscription", cs.ID)
	}
	// The session is attached first; the purchase ends with its subscription.
	if err := s.saveCheckout(ctx, conn, c, "open", cs.ID, nil); err != nil {
		return err
	}
	sub, err := s.subscription(ctx, cs.Subscription.ID)
	if err != nil {
		return s.failed(c.WorkspaceID, "read subscription", err)
	}
	return s.applySubscription(ctx, conn, c.WorkspaceID, sub, n)
}

// applySubscription makes the workspace's plan what a subscription just read
// from Stripe says. One that does not belong here is logged and left alone.
func (s *Service) applySubscription(ctx context.Context, conn *pgxpool.Conn, ws uuid.UUID, sub *stripe.Subscription, n *notice) error {
	st, _, err := s.state(ctx, conn, ws)
	if errors.Is(err, pgx.ErrNoRows) {
		if !plan.Live(string(sub.Status)) {
			return nil // Deleting a workspace ends its subscription.
		}
		return errGone
	}
	if err != nil {
		return err
	}
	if st.Subscription != "" && st.Subscription != sub.ID && plan.Live(st.Status) && plan.Live(string(sub.Status)) {
		// The end of the one saved may not have reached us yet.
		saved, err := s.subscription(ctx, st.Subscription)
		if err != nil {
			return s.failed(ws, "read subscription", err)
		}
		if err := s.saveSubscription(ctx, conn, ws, saved, nil); err != nil {
			return err
		}
	}
	return s.saveSubscription(ctx, conn, ws, sub, n)
}

func (s *Service) saveSubscription(ctx context.Context, conn *pgxpool.Conn, ws uuid.UUID, sub *stripe.Subscription, n *notice) error {
	return s.Store.InWorkspaceOn(ctx, conn, ws, uuid.Nil, func(tx *store.Tx) error {
		if _, err := tx.Q.LockWorkspaceForMutation(ctx, ws); err != nil {
			return err
		}
		if fresh, err := mark(ctx, tx, n); err != nil || !fresh {
			return err
		}
		st, err := s.Plan.State(ctx, tx)
		if err != nil {
			return err
		}
		live := plan.Live(string(sub.Status))
		refuse := func(why string) error {
			slog.Error("Stripe subscription not applied", "why", why, "workspace", ws, "subscription", sub.ID, "status", sub.Status)
			return nil
		}
		if sub.Metadata["workspace_id"] != ws.String() || sub.Customer == nil {
			return refuse("it names another workspace")
		}
		if st.Customer != "" && st.Customer != sub.Customer.ID {
			return refuse("it belongs to another customer")
		}
		if st.Plan == plan.Enterprise {
			if live {
				return refuse("the workspace is on Enterprise")
			}
			return nil
		}
		if st.Apple != "" {
			if !live {
				return nil // an old one that ended
			}
			if plan.Live(st.Status) {
				return refuse("the workspace has a live Apple plan")
			}
		}
		if st.Subscription != "" && st.Subscription != sub.ID {
			if !live {
				return nil // an old one that ended
			}
			if plan.Live(st.Status) {
				return refuse("the workspace has another live subscription")
			}
		}
		price, end := "", (*time.Time)(nil)
		if sub.Items != nil && len(sub.Items.Data) == 1 && sub.Items.Data[0].Price != nil && sub.Items.Data[0].Quantity == 1 {
			price, end = sub.Items.Data[0].Price.ID, at(sub.Items.Data[0].CurrentPeriodEnd)
		}
		bought, known := s.Prices[price]
		if live && !known {
			return refuse("its price is not one of ours")
		}
		// A first notice must come from a purchase started here. A price's
		// amount can't change at Stripe, so the price saved then is the amount.
		if st.Subscription != sub.ID {
			id, err := uuid.Parse(sub.Metadata["checkout_id"])
			if err != nil {
				return refuse("it was not bought here")
			}
			c, err := tx.Q.PlanCheckout(ctx, db.PlanCheckoutParams{WorkspaceID: ws, ID: id})
			if errors.Is(err, pgx.ErrNoRows) {
				return refuse("it was not bought here")
			}
			if err != nil {
				return err
			}
			if _, err := tx.Q.SetPlanCheckout(ctx, db.SetPlanCheckoutParams{WorkspaceID: ws, ID: id, Status: "complete", Session: c.Session}); err != nil {
				return err
			}
		}
		p := db.SavePlanParams{WorkspaceID: ws, Plan: plan.Researcher, Seats: 1, StripeCustomer: sub.Customer.ID, StripeSubscription: sub.ID, Status: string(sub.Status)}
		if live {
			p.Plan, p.Seats, p.Period, p.PeriodEnd = bought.Plan, seats[bought.Plan], bought.Period, end
			if p.CancelAt = at(sub.CancelAt); p.CancelAt == nil && sub.CancelAtPeriodEnd {
				p.CancelAt = end
			}
		}
		return s.Plan.Save(ctx, tx, p)
	})
}

// ended statuses never change again.
func ended(status string) bool { return status == "canceled" || status == "incomplete_expired" }

func at(unix int64) *time.Time {
	if unix == 0 {
		return nil
	}
	t := time.Unix(unix, 0).UTC()
	return &t
}
