package billing

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"lykeion/server/internal/billing/billingtest"
	"lykeion/server/internal/plan"
	"lykeion/server/internal/store"
	"lykeion/server/internal/testutil"
)

type lab struct {
	*Service
	t     *testing.T
	env   *testutil.Env
	fake  *billingtest.Fake
	apple *billingtest.Apple
	ws    uuid.UUID
}

var prices = map[string]Price{"p_gm": {plan.Group, "month"}, "p_gy": {plan.Group, "year"}, "p_lm": {plan.Lab, "month"}, "p_ly": {plan.Lab, "year"}}

func setup(t *testing.T) *lab {
	env := testutil.Setup(t)
	st := &store.Store{Pool: env.App}
	l := &lab{t: t, env: env, fake: billingtest.New(t)}
	l.Service = &Service{Store: st, Plan: &plan.Service{Store: st, On: true}, Key: billingtest.Key, WebhookSecret: billingtest.Secret,
		BaseURL: l.fake.URL, PublicURL: "https://lab.test", Prices: prices}
	l.Apple, l.apple = newApple(t)
	l.ws = l.workspace()
	return l
}

func (l *lab) exec(sql string, args ...any) {
	l.t.Helper()
	if _, err := l.env.Owner.Exec(l.t.Context(), sql, args...); err != nil {
		l.t.Fatal(err)
	}
}

func (l *lab) workspace() uuid.UUID {
	l.t.Helper()
	ws := uuid.New()
	l.exec(`INSERT INTO workspace (id, slug, name) VALUES ($1, $2, 'Lab')`, ws, "lab-"+ws.String())
	l.people(ws, 1)
	return ws
}

func (l *lab) people(ws uuid.UUID, n int) {
	l.t.Helper()
	for range n {
		id := uuid.New()
		l.exec(`INSERT INTO "user" (id, email) VALUES ($1, $2)`, id, id.String()+"@lab.test")
		l.exec(`INSERT INTO member (workspace_id, user_id, role) VALUES ($1, $2, 'member')`, ws, id)
	}
}

func (l *lab) state(ws uuid.UUID) (st plan.State) {
	l.t.Helper()
	if err := l.Store.InWorkspace(l.t.Context(), ws, uuid.Nil, func(tx *store.Tx) (err error) {
		st, err = l.Plan.State(l.t.Context(), tx)
		return err
	}); err != nil {
		l.t.Fatal(err)
	}
	return st
}

func (l *lab) want(plan, status string, seats int) {
	l.t.Helper()
	if st := l.state(l.ws); st.Plan != plan || st.Status != status || st.Seats != seats {
		l.t.Errorf("%s %q with %d seats; want %s %q with %d", st.Plan, st.Status, st.Seats, plan, status, seats)
	}
}

func (l *lab) checkout(plan, period string) string {
	l.t.Helper()
	url, err := l.Checkout(l.t.Context(), l.ws, uuid.New(), plan, period)
	if err != nil {
		l.t.Fatal(err)
	}
	return url[strings.LastIndex(url, "/")+1:]
}

// buy checks out, pays and delivers the notification.
func (l *lab) buy(plan, period string) (sub string) {
	l.t.Helper()
	cs := l.checkout(plan, period)
	sub = l.fake.Complete(cs)
	l.event(uuid.NewString(), "checkout.session.completed", cs)
	return sub
}

func (l *lab) event(id, typ, object string) {
	l.t.Helper()
	body, sig := l.fake.Event(id, typ, object)
	if err := l.Event(l.t.Context(), body, sig); err != nil {
		l.t.Fatalf("%s: %v", typ, err)
	}
}

// applePlan gives the workspace a Lab plan bought through Apple.
func (l *lab) applePlan(ws uuid.UUID, original, status string) {
	l.t.Helper()
	l.exec(`INSERT INTO workspace_plan (workspace_id, plan, seats, apple_subscription, status, period, period_end)
		VALUES ($1, 'lab', 10, $2, $3, 'month', now() + interval '30 days')
		ON CONFLICT (workspace_id) DO UPDATE SET plan = 'lab', seats = 10, stripe_subscription = '',
		  apple_subscription = excluded.apple_subscription, status = excluded.status, period = 'month', period_end = excluded.period_end`,
		ws, original, status)
}

func (l *lab) count(sql string, args ...any) (n int) {
	l.t.Helper()
	if err := l.env.Owner.QueryRow(l.t.Context(), sql, args...).Scan(&n); err != nil {
		l.t.Fatal(err)
	}
	return n
}

func TestStripeLeavesAnApplePlanAlone(t *testing.T) {
	l := setup(t)
	old := l.buy(plan.Group, "month")
	l.fake.Change(old, func(s *billingtest.Subscription) { s.Status = "canceled" })
	l.event("evt_1", "customer.subscription.deleted", old)
	l.applePlan(l.ws, "1000", "active")
	l.event("evt_2", "customer.subscription.updated", old) // a late message
	l.want(plan.Lab, "active", 10)
	if st := l.state(l.ws); st.Apple != "1000" || st.Seller() != "apple" {
		t.Errorf("%+v", st)
	}
	if _, err := l.Checkout(t.Context(), l.ws, uuid.New(), plan.Lab, "month"); !errors.Is(err, ErrSubscribed) {
		t.Errorf("sold twice: %v", err)
	}
	if err := l.Plan.SetEnterprise(t.Context(), l.ws, 25); !errors.Is(err, plan.ErrLiveApple) {
		t.Errorf("enterprise: %v", err)
	}
}

func TestStripeAfterAnApplePlanEnded(t *testing.T) {
	l := setup(t)
	l.applePlan(l.ws, "1000", "canceled")
	l.buy(plan.Group, "month")
	l.want(plan.Group, "active", 5)
	if st := l.state(l.ws); st.Apple != "" || st.Seller() != "stripe" {
		t.Errorf("%+v", st)
	}
}

func TestSignature(t *testing.T) {
	l := setup(t)
	cs := l.checkout(plan.Lab, "month")
	l.fake.Complete(cs)
	body, good := l.fake.Event("evt_1", "checkout.session.completed", cs)
	old := billingtest.Sign(body, billingtest.Secret, time.Now().Add(-6*time.Minute))
	for name, c := range map[string]struct {
		body []byte
		sig  string
	}{"wrong secret": {body, billingtest.Sign(body, "whsec_other", time.Now())}, "changed body": {append([]byte(" "), body...), good},
		"old": {body, old}, "missing": {body, ""}} {
		if err := l.Event(t.Context(), c.body, c.sig); !errors.Is(err, ErrSignature) {
			t.Errorf("%s: %v", name, err)
		}
	}
	l.want(plan.Researcher, "", 1)
	both := good + ",v1=" + strings.Repeat("0", 64)
	if err := l.Event(t.Context(), body, both); err != nil {
		t.Errorf("one good signature of two: %v", err)
	}
	l.want(plan.Lab, "active", 10)
}

func TestCheckoutRequest(t *testing.T) {
	l := setup(t)
	for id, p := range prices {
		l.fake.Requests()
		l.checkout(p.Plan, p.Period)
		rs := l.fake.Requests()
		r := rs[len(rs)-1]
		checkout := r.Form.Get("client_reference_id")
		want := map[string]string{"mode": "subscription", "managed_payments[enabled]": "true", "line_items[0][price]": id, "line_items[0][quantity]": "1",
			"client_reference_id": checkout, "metadata[workspace_id]": l.ws.String(), "subscription_data[metadata][workspace_id]": l.ws.String(),
			"subscription_data[metadata][checkout_id]": checkout, "success_url": "https://lab.test/app/#/settings?tab=plan&checkout=done",
			"cancel_url": "https://lab.test/app/#/settings?tab=plan"}
		if r.Path != "/v1/checkout/sessions" || len(r.Form) != len(want) || r.Key != "lykeion-checkout-"+checkout {
			t.Errorf("%s %q %v", r.Path, r.Key, r.Form)
		}
		for k, v := range want {
			if r.Form.Get(k) != v {
				t.Errorf("%s = %q, want %q", k, r.Form.Get(k), v)
			}
		}
	}
	if open := l.fake.Sessions("open"); len(open) != 1 {
		t.Errorf("%d open sessions", len(open))
	}
	for _, p := range [][2]string{{"enterprise", "month"}, {"group", "week"}, {"", ""}} {
		if _, err := l.Checkout(t.Context(), l.ws, uuid.New(), p[0], p[1]); !errors.Is(err, ErrUnknownPlan) {
			t.Errorf("%v: %v", p, err)
		}
	}
}

func TestRepeatedRequestReturnsTheFirstResult(t *testing.T) {
	l := setup(t)
	key := uuid.New()
	first, err := l.Checkout(t.Context(), l.ws, key, plan.Lab, "year")
	if err != nil {
		t.Fatal(err)
	}
	again, err := l.Checkout(t.Context(), l.ws, key, plan.Lab, "year")
	if err != nil || again != first || len(l.fake.Sessions("")) != 1 {
		t.Errorf("again %q, %v", again, err)
	}
	if _, err := l.Checkout(t.Context(), l.ws, key, plan.Group, "year"); !errors.Is(err, ErrChanged) {
		t.Errorf("same key for another plan: %v", err)
	}
	l.fake.Complete(first[strings.LastIndex(first, "/")+1:])
	if err := l.Sync(t.Context(), l.ws); err != nil {
		t.Fatal(err)
	}
	if again, err = l.Checkout(t.Context(), l.ws, key, plan.Lab, "year"); err != nil || again != first || len(l.fake.Sessions("")) != 1 {
		t.Errorf("after paying: %q, %v", again, err)
	}
	if _, err := l.Checkout(t.Context(), l.ws, uuid.New(), plan.Lab, "year"); !errors.Is(err, ErrSubscribed) {
		t.Errorf("a second purchase: %v", err)
	}
}

func TestLostAnswerIsAskedForAgain(t *testing.T) {
	l := setup(t)
	key := uuid.New()
	l.fake.LoseAnswers(5)
	if _, err := l.Checkout(t.Context(), l.ws, key, plan.Lab, "month"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("lost answer: %v", err)
	}
	l.want(plan.Researcher, "", 1)
	l.fake.LoseAnswers(0)
	first := l.fake.Requests()
	// A new address must not change what is sent again.
	l.PublicURL = "https://moved.test"
	if _, err := l.Checkout(t.Context(), l.ws, key, plan.Lab, "month"); err != nil {
		t.Fatal(err)
	}
	again := l.fake.Requests()
	a, b := first[len(first)-1], again[len(again)-1]
	if a.Key != b.Key || a.Form.Encode() != b.Form.Encode() || len(l.fake.Sessions("")) != 1 {
		t.Errorf("asked again with %v, first %v", b, a)
	}
}

func TestParallelCheckout(t *testing.T) {
	l := setup(t)
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if _, err := l.Checkout(t.Context(), l.ws, uuid.New(), plan.Lab, "month"); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if open := l.fake.Sessions("open"); len(open) != 1 {
		t.Errorf("%d open sessions", len(open))
	}
	if n := l.count(`SELECT count(*) FROM plan_checkout WHERE status = 'open'`); n != 1 {
		t.Errorf("%d open purchases", n)
	}
}

// The first page was paid in another tab just before a second was asked for.
func TestCheckoutFindsAPaidSession(t *testing.T) {
	l := setup(t)
	l.fake.Complete(l.checkout(plan.Lab, "month"))
	if _, err := l.Checkout(t.Context(), l.ws, uuid.New(), plan.Group, "month"); !errors.Is(err, ErrSubscribed) {
		t.Errorf("%v", err)
	}
	l.want(plan.Lab, "active", 10)
}

// Stripe's message can arrive before our own save of its answer.
func TestEventBeforeTheSessionIsSaved(t *testing.T) {
	l := setup(t)
	cs := l.checkout(plan.Lab, "month")
	l.exec(`UPDATE plan_checkout SET session = '', url = '', status = 'creating'`)
	l.fake.Complete(cs)
	l.event("evt_1", "checkout.session.completed", cs)
	l.want(plan.Lab, "active", 10)
	if n := l.count(`SELECT count(*) FROM plan_checkout WHERE session = $1 AND status = 'complete'`, cs); n != 1 {
		t.Error("the session was not attached")
	}
}

func TestEventWithoutItsPurchaseIsTriedAgain(t *testing.T) {
	l := setup(t)
	cs := l.checkout(plan.Lab, "month")
	l.fake.Complete(cs)
	l.exec(`DELETE FROM plan_checkout`)
	body, sig := l.fake.Event("evt_1", "checkout.session.completed", cs)
	if err := l.Event(t.Context(), body, sig); err == nil {
		t.Error("accepted")
	}
	l.want(plan.Researcher, "", 1)
	if n := l.count(`SELECT count(*) FROM stripe_event`); n != 0 {
		t.Error("marked as done")
	}
}

func TestEventsInAnyOrder(t *testing.T) {
	for _, order := range [][3]int{{0, 1, 2}, {0, 2, 1}, {1, 0, 2}, {1, 2, 0}, {2, 0, 1}, {2, 1, 0}} {
		l := setup(t)
		cs := l.checkout(plan.Group, "month")
		sub := l.fake.Complete(cs)
		l.fake.Change(sub, func(s *billingtest.Subscription) { s.Price = "p_lm" })
		events := [3][3]string{{"evt_a", "checkout.session.completed", cs}, {"evt_b", "customer.subscription.created", sub}, {"evt_c", "customer.subscription.updated", sub}}
		for _, i := range order {
			for range 2 {
				l.event(events[i][0], events[i][1], events[i][2])
			}
		}
		l.want(plan.Lab, "active", 10)
		if n := l.count(`SELECT count(*) FROM stripe_event`); n != 3 {
			t.Errorf("%v: %d events kept", order, n)
		}
	}
}

func TestRepeatedEventChangesNothing(t *testing.T) {
	l := setup(t)
	sub := l.buy(plan.Lab, "month")
	l.event("evt_1", "customer.subscription.updated", sub)
	n := l.count(`SELECT count(*) FROM event WHERE type = 'plan.updated'`)
	l.event("evt_1", "customer.subscription.updated", sub)
	if got := l.count(`SELECT count(*) FROM event WHERE type = 'plan.updated'`); got != n {
		t.Errorf("%d updates, had %d", got, n)
	}
}

func TestUnknownPriceChangesNothing(t *testing.T) {
	l := setup(t)
	sub := l.buy(plan.Lab, "month")
	l.fake.Change(sub, func(s *billingtest.Subscription) { s.Price = "p_other" })
	l.event("evt_1", "customer.subscription.updated", sub)
	l.want(plan.Lab, "active", 10)
	l.fake.Change(sub, func(s *billingtest.Subscription) { s.Status = "canceled" })
	l.event("evt_2", "customer.subscription.deleted", sub)
	l.want(plan.Researcher, "canceled", 1)
}

func TestSubscriptionMustBeBoughtHere(t *testing.T) {
	l := setup(t)
	cs := l.checkout(plan.Group, "month")
	sub := l.fake.Complete(cs)
	l.fake.Change(sub, func(s *billingtest.Subscription) { s.Metadata["checkout_id"] = uuid.NewString() })
	l.event("evt_1", "customer.subscription.created", sub)
	l.want(plan.Researcher, "", 1)
}

func TestEventForAnotherWorkspace(t *testing.T) {
	l := setup(t)
	other := l.workspace()
	sub := l.buy(plan.Lab, "month")
	l.fake.Change(sub, func(s *billingtest.Subscription) { s.Metadata["workspace_id"] = other.String() })
	l.event("evt_1", "customer.subscription.updated", sub)
	l.want(plan.Lab, "active", 10)
	if st := l.state(other); st.Plan != plan.Researcher || st.Customer != "" {
		t.Errorf("other workspace: %+v", st)
	}
	// Another customer's subscription that names this workspace.
	l.fake.Change(sub, func(s *billingtest.Subscription) {
		s.Metadata["workspace_id"], s.Customer, s.Price = l.ws.String(), "cus_other", "p_gm"
	})
	l.event("evt_2", "customer.subscription.updated", sub)
	l.want(plan.Lab, "active", 10)
}

func TestEventForADeletedWorkspace(t *testing.T) {
	l := setup(t)
	sub := l.buy(plan.Lab, "month")
	l.exec(`DELETE FROM workspace WHERE id = $1`, l.ws)
	var logs bytes.Buffer
	was := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	defer slog.SetDefault(was)
	l.event("evt_1", "customer.subscription.updated", sub)
	if !strings.Contains(logs.String(), "nobody is still paying") {
		t.Errorf("a live subscription without a workspace went unnoticed: %s", logs.String())
	}
	logs.Reset()
	l.fake.Change(sub, func(s *billingtest.Subscription) { s.Status = "canceled" })
	l.event("evt_2", "customer.subscription.deleted", sub)
	if strings.Contains(logs.String(), "nobody is still paying") {
		t.Errorf("an ended subscription raised the alarm: %s", logs.String())
	}
}

func TestStatuses(t *testing.T) {
	l := setup(t)
	sub := l.buy(plan.Lab, "year")
	for status, live := range map[string]bool{"active": true, "trialing": true, "past_due": true, "canceled": false, "unpaid": false,
		"paused": false, "incomplete": false, "incomplete_expired": false} {
		l.fake.Change(sub, func(s *billingtest.Subscription) { s.Status = status })
		l.event(uuid.NewString(), "customer.subscription.updated", sub)
		if live {
			l.want(plan.Lab, status, 10)
		} else {
			l.want(plan.Researcher, status, 1)
		}
	}
}

func TestSavesWhatTheOwnerSees(t *testing.T) {
	l := setup(t)
	sub := l.buy(plan.Lab, "year")
	st, end := l.state(l.ws), time.Date(2027, 1, 10, 0, 0, 0, 0, time.UTC)
	if st.Period != "year" || st.PeriodEnd == nil || !st.PeriodEnd.Equal(end) || st.CancelAt != nil || st.Customer == "" || st.Subscription != sub {
		t.Errorf("%+v", st)
	}
	l.fake.Change(sub, func(s *billingtest.Subscription) { s.CancelAtPeriodEnd = true })
	l.event("evt_1", "customer.subscription.updated", sub)
	if st = l.state(l.ws); st.CancelAt == nil || !st.CancelAt.Equal(end) {
		t.Errorf("ends %v", st.CancelAt)
	}
	l.fake.Change(sub, func(s *billingtest.Subscription) { s.CancelAt = end.AddDate(0, 0, -1).Unix() })
	l.event("evt_2", "customer.subscription.updated", sub)
	if st = l.state(l.ws); st.CancelAt == nil || !st.CancelAt.Equal(end.AddDate(0, 0, -1)) {
		t.Errorf("ends %v", st.CancelAt)
	}
}

func TestDowngradeStartsTheDeadline(t *testing.T) {
	l := setup(t)
	sub := l.buy(plan.Lab, "month")
	l.people(l.ws, 7)
	for price, over := range map[string]bool{"p_gm": true} {
		l.fake.Change(sub, func(s *billingtest.Subscription) { s.Price = price })
		l.event("evt_1", "customer.subscription.updated", sub)
		if st := l.state(l.ws); (st.OverSince != nil) != over || st.Seats != 5 {
			t.Errorf("%s: %+v", price, st)
		}
	}
	l.fake.Change(sub, func(s *billingtest.Subscription) { s.Price = "p_ly" })
	l.event("evt_2", "customer.subscription.updated", sub)
	if st := l.state(l.ws); st.OverSince != nil || st.Seats != 10 {
		t.Errorf("back to Lab: %+v", st)
	}
}

func TestEnterpriseSurvivesSync(t *testing.T) {
	l := setup(t)
	if err := l.Plan.SetEnterprise(t.Context(), l.ws, 25); err != nil {
		t.Fatal(err)
	}
	if err := l.Sync(t.Context(), l.ws); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Checkout(t.Context(), l.ws, uuid.New(), plan.Lab, "month"); !errors.Is(err, ErrEnterprise) {
		t.Errorf("checkout: %v", err)
	}
	l.want(plan.Enterprise, "", 25)
}

// Someone could still pay for a plan that Enterprise replaces.
func TestEnterpriseWaitsForAnOpenPayment(t *testing.T) {
	l := setup(t)
	if _, err := l.Checkout(t.Context(), l.ws, uuid.New(), plan.Lab, "month"); err != nil {
		t.Fatal(err)
	}
	if err := l.Plan.SetEnterprise(t.Context(), l.ws, 25); !errors.Is(err, plan.ErrOpenCheckout) {
		t.Errorf("with a payment page open: %v", err)
	}
	l.exec(`UPDATE plan_checkout SET created_at = now() - interval '25 hours' WHERE workspace_id = $1`, l.ws)
	if err := l.Plan.SetEnterprise(t.Context(), l.ws, 25); err != nil {
		t.Errorf("after the page expired: %v", err)
	}
	l.want(plan.Enterprise, "", 25)
}

func TestBuyAgainAfterCancelling(t *testing.T) {
	l := setup(t)
	old := l.buy(plan.Lab, "month")
	l.fake.Change(old, func(s *billingtest.Subscription) { s.Status = "canceled" })
	l.event("evt_1", "customer.subscription.deleted", old)
	customer := l.state(l.ws).Customer
	l.fake.Requests()
	l.buy(plan.Group, "year")
	l.want(plan.Group, "active", 5)
	if st := l.state(l.ws); st.Customer != customer {
		t.Errorf("customer %q, was %q", st.Customer, customer)
	}
	// A late message about the old one changes nothing.
	l.event("evt_2", "customer.subscription.updated", old)
	l.want(plan.Group, "active", 5)
}

// The end of the old subscription was missed, so it still looks live here.
func TestNewSubscriptionWhenTheOldEndWasMissed(t *testing.T) {
	l := setup(t)
	old := l.buy(plan.Lab, "month")
	l.fake.Change(old, func(s *billingtest.Subscription) { s.Status = "canceled" })
	if err := l.Sync(t.Context(), l.ws); err != nil {
		t.Fatal(err)
	}
	cs := l.checkout(plan.Group, "month")
	sub := l.fake.Complete(cs)
	l.exec(`UPDATE workspace_plan SET plan = 'lab', seats = 10, status = 'active' WHERE workspace_id = $1`, l.ws)
	l.event("evt_1", "customer.subscription.created", sub)
	l.want(plan.Group, "active", 5)
}

func TestCancel(t *testing.T) {
	l := setup(t)
	ran := 0
	then := func(context.Context) error { ran++; return nil }
	cs := l.checkout(plan.Lab, "month")
	if err := l.Cancel(t.Context(), l.ws, false, then); err != nil || ran != 1 {
		t.Fatalf("%v, ran %d", err, ran)
	}
	if open := l.fake.Sessions("open"); len(open) != 0 {
		t.Errorf("%s still open", cs)
	}
	sub := l.buy(plan.Lab, "month")
	l.fake.SetDown(true)
	if err := l.Cancel(t.Context(), l.ws, false, then); !errors.Is(err, ErrUnavailable) || ran != 1 {
		t.Errorf("Stripe down: %v, ran %d", err, ran)
	}
	l.want(plan.Lab, "active", 10)
	l.fake.SetDown(false)
	if err := l.Cancel(t.Context(), l.ws, false, then); err != nil || ran != 2 || l.fake.Subscription(sub).Status != "canceled" {
		t.Errorf("%v, ran %d, %+v", err, ran, l.fake.Subscription(sub))
	}
	l.want(plan.Researcher, "canceled", 1)
}

func TestCancelWithoutPurchaseNeedsNoStripe(t *testing.T) {
	l := setup(t)
	l.fake.SetDown(true)
	if err := l.Cancel(t.Context(), l.ws, false, func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
}

func TestPortal(t *testing.T) {
	l := setup(t)
	if _, err := l.Portal(t.Context(), l.ws, ""); !errors.Is(err, ErrNoCustomer) {
		t.Errorf("before buying: %v", err)
	}
	l.buy(plan.Lab, "month")
	l.fake.Requests()
	url, err := l.Portal(t.Context(), l.ws, "")
	if err != nil || url != "https://billing.stripe.test/"+l.state(l.ws).Customer {
		t.Errorf("%q %v", url, err)
	}
	if r := l.fake.Requests()[0]; r.Form.Get("return_url") != "https://lab.test/app/#/settings?tab=plan" || r.Form.Has("flow_data[type]") {
		t.Errorf("%v", r.Form)
	}
}

func TestPortalOpensTheStep(t *testing.T) {
	l := setup(t)
	l.buy(plan.Lab, "month")
	sub := l.state(l.ws).Subscription
	for flow, want := range map[string]string{"plan": "subscription_update", "payment": "payment_method_update", "cancel": "subscription_cancel", "": ""} {
		l.fake.Requests()
		if _, err := l.Portal(t.Context(), l.ws, flow); err != nil {
			t.Fatal(flow, err)
		}
		f := l.fake.Requests()[0].Form
		if f.Get("flow_data[type]") != want {
			t.Errorf("%s: %v", flow, f)
		}
		if want != "" && f.Get("flow_data[after_completion][redirect][return_url]") != "https://lab.test/app/#/settings?tab=plan" {
			t.Errorf("%s: %v", flow, f)
		}
		if got := f.Get("flow_data[subscription_update][subscription]") + f.Get("flow_data[subscription_cancel][subscription]"); (flow == "plan" || flow == "cancel") && got != sub {
			t.Errorf("%s: subscription %q", flow, got)
		}
	}
	// A portal without the feature: the home page instead of an error.
	l.fake.RefuseFlows(true)
	l.fake.Requests()
	url, err := l.Portal(t.Context(), l.ws, "cancel")
	if err != nil || url == "" {
		t.Fatalf("%q %v", url, err)
	}
	if r := l.fake.Requests(); len(r) != 2 || r[1].Form.Has("flow_data[type]") {
		t.Errorf("%v", r)
	}
	// Stripe not answering is a failure, not a reason to try the home page.
	l.fake.SetDown(true)
	l.fake.Requests()
	if _, err := l.Portal(t.Context(), l.ws, "cancel"); !errors.Is(err, ErrUnavailable) {
		t.Errorf("Stripe down: %v", err)
	}
	if r := l.fake.Requests(); len(r) > 1 && r[len(r)-1].Form.Get("flow_data[type]") == "" {
		t.Errorf("tried the home page after Stripe failed: %v", r)
	}
}

func TestStripeDownIsTriedAgain(t *testing.T) {
	l := setup(t)
	cs := l.checkout(plan.Lab, "month")
	l.fake.Complete(cs)
	body, sig := l.fake.Event("evt_1", "checkout.session.completed", cs)
	l.fake.SetDown(true)
	if err := l.Event(t.Context(), body, sig); !errors.Is(err, ErrUnavailable) {
		t.Errorf("%v", err)
	}
	l.fake.SetDown(false)
	if err := l.Event(t.Context(), body, sig); err != nil {
		t.Error(err)
	}
	l.want(plan.Lab, "active", 10)
}

func TestKeyStaysOutOfLogs(t *testing.T) {
	l := setup(t)
	var logs bytes.Buffer
	was := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	defer slog.SetDefault(was)
	l.fake.SetDown(true)
	if _, err := l.Checkout(t.Context(), l.ws, uuid.New(), plan.Lab, "month"); err == nil || strings.Contains(err.Error(), billingtest.Key) {
		t.Errorf("%v", err)
	}
	if out := logs.String(); !strings.Contains(out, "status=500") || !strings.Contains(out, "req_1") || strings.Contains(out, billingtest.Key) {
		t.Errorf("logs: %s", out)
	}
}

func TestPurchaseIsolation(t *testing.T) {
	l := setup(t)
	l.checkout(plan.Lab, "month")
	if err := l.Store.InWorkspace(t.Context(), l.workspace(), uuid.Nil, func(tx *store.Tx) error {
		rows, err := tx.Q.OpenPlanCheckouts(t.Context(), l.ws)
		if len(rows) != 0 {
			t.Errorf("%d purchases of another workspace", len(rows))
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}
