package billing

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"lykeion/server/internal/billing/billingtest"
	"lykeion/server/internal/plan"
)

const (
	labMonthly   = "tech.lykeion.mobile.lab.monthly"
	groupMonthly = "tech.lykeion.mobile.group.monthly"
	groupYearly  = "tech.lykeion.mobile.group.yearly"
)

// subscribe buys through Apple for a lab and submits the purchase there.
func (l *lab) subscribe(product string, ws uuid.UUID) (original string) {
	l.t.Helper()
	original = l.apple.Subscribe(product, ws.String())
	if err := l.SubmitApple(l.t.Context(), ws, original); err != nil {
		l.t.Fatal(err)
	}
	return original
}

func (l *lab) notify(original string) {
	l.t.Helper()
	if err := l.AppleEvent(l.t.Context(), l.apple.Notification(original), yes); err != nil {
		l.t.Fatal(err)
	}
}

func yes() bool { return true }

func (l *lab) wantIn(ws uuid.UUID, name, status string, seats int) plan.State {
	l.t.Helper()
	st := l.state(ws)
	if st.Plan != name || st.Status != status || st.Seats != seats {
		l.t.Errorf("%s %q with %d seats; want %s %q with %d", st.Plan, st.Status, st.Seats, name, status, seats)
	}
	return st
}

// signed is a signed part with any payload and a signature nobody checks.
func signed(payload any) string {
	raw, _ := json.Marshal(payload)
	return "eyJhbGciOiJFUzI1NiJ9." + base64.RawURLEncoding.EncodeToString(raw) + ".c2ln"
}

func notification(transaction map[string]any) []byte {
	body, _ := json.Marshal(map[string]string{"signedPayload": signed(map[string]any{
		"notificationType": "DID_CHANGE_RENEWAL_PREF", "data": map[string]any{"signedTransactionInfo": signed(transaction)}})})
	return body
}

func TestAppleBuy(t *testing.T) {
	l := setup(t)
	for product, want := range map[string]Price{labMonthly: {plan.Lab, "month"}, labYearly: {plan.Lab, "year"},
		groupMonthly: {plan.Group, "month"}, groupYearly: {plan.Group, "year"}} {
		ws := l.workspace()
		original := l.subscribe(product, ws)
		st := l.wantIn(ws, want.Plan, "active", int(seats[want.Plan]))
		if st.Period != want.Period || st.PeriodEnd == nil || st.CancelAt != nil || st.Apple != original || st.Seller() != "apple" {
			t.Errorf("%s: %+v", product, st)
		}
		if err := l.SubmitApple(t.Context(), ws, original); err != nil {
			t.Fatal(err)
		}
		if again := l.state(ws); again.Plan != st.Plan || again.Status != st.Status || again.PeriodEnd == nil || !again.PeriodEnd.Equal(*st.PeriodEnd) || again.Apple != original {
			t.Errorf("%s again: %+v", product, again)
		}
	}
}

func TestAppleTokenInCapitals(t *testing.T) {
	l := setup(t)
	original := l.apple.Subscribe(labMonthly, strings.ToUpper(l.ws.String()))
	l.notify(original) // no submission: only the token can name the lab
	if st := l.wantIn(l.ws, plan.Lab, "active", 10); st.Apple != original {
		t.Errorf("%+v", st)
	}
	if err := l.SubmitApple(t.Context(), l.ws, original); err != nil {
		t.Errorf("same lab: %v", err)
	}
	other := l.workspace()
	if err := l.SubmitApple(t.Context(), other, original); !errors.Is(err, ErrAppleOther) {
		t.Errorf("another lab: %v", err)
	}
	l.wantIn(other, plan.Researcher, "", 1)
}

func TestAppleLifecycle(t *testing.T) {
	l := setup(t)
	original := l.subscribe(groupMonthly, l.ws)
	l.want(plan.Group, "active", 5)
	change := func(fn func(*billingtest.AppleSub)) {
		t.Helper()
		l.apple.Change(original, fn)
		l.notify(original)
	}
	change(func(s *billingtest.AppleSub) { s.Product = labMonthly })
	l.want(plan.Lab, "active", 10)
	change(func(s *billingtest.AppleSub) { s.AutoRenew = false })
	if st := l.state(l.ws); st.CancelAt == nil || !st.CancelAt.Equal(*st.PeriodEnd) {
		t.Errorf("ends %v, period %v", st.CancelAt, st.PeriodEnd)
	}
	change(func(s *billingtest.AppleSub) { s.Status, s.AutoRenew = 4, true })
	l.want(plan.Lab, "past_due", 10)
	change(func(s *billingtest.AppleSub) { s.Status = 3 }) // billing retry keeps the plan
	l.want(plan.Lab, "past_due", 10)
	change(func(s *billingtest.AppleSub) { s.Status = 1 })
	l.want(plan.Lab, "active", 10)
	change(func(s *billingtest.AppleSub) { s.Status = 5 })
	l.want(plan.Researcher, "canceled", 1)
}

func TestAppleForgedNotification(t *testing.T) {
	l := setup(t)
	original := l.subscribe(groupMonthly, l.ws)
	forged := notification(map[string]any{"originalTransactionId": original, "transactionId": original,
		"productId": labYearly, "appAccountToken": l.ws.String(), "bundleId": "tech.lykeion.mobile"})
	if err := l.AppleEvent(t.Context(), forged, yes); err != nil {
		t.Fatal(err)
	}
	l.want(plan.Group, "active", 5)
	l.apple.Requests()
	for name, body := range map[string][]byte{"another chain": l.apple.Forged(original), "garbage": []byte("nope"), "no payload": []byte(`{}`),
		"bad payload": []byte(`{"signedPayload":"a.b.c"}`), "no transaction": notification(map[string]any{}),
		"odd transaction": notification(map[string]any{"originalTransactionId": "../1000"})} {
		if err := l.AppleEvent(t.Context(), body, yes); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if r := l.apple.Requests(); len(r) != 0 {
		t.Errorf("asked Apple %v", r)
	}
}

func TestAppleNotificationAlone(t *testing.T) {
	l := setup(t)
	original := l.apple.Subscribe(labMonthly, l.ws.String())
	l.notify(original)
	l.want(plan.Lab, "active", 10)
	if err := l.AppleEvent(t.Context(), l.apple.Notification(original), func() bool { t.Error("asked about a held subscription"); return true }); err != nil {
		t.Fatal(err)
	}

	alone := l.apple.Subscribe(labMonthly, "")
	l.notify(alone)
	if n := l.count(`SELECT count(*) FROM workspace_plan WHERE apple_subscription = $1`, alone); n != 0 {
		t.Errorf("%d labs hold it", n)
	}

	other := l.workspace()

	l.apple.Requests()
	stranger := l.apple.Subscribe(labMonthly, other.String())
	if err := l.AppleEvent(t.Context(), l.apple.Notification(stranger), func() bool { return false }); err == nil {
		t.Error("over the limit, accepted")
	}
	if r := l.apple.Requests(); len(r) != 0 {
		t.Errorf("asked Apple %v", r)
	}
	l.wantIn(other, plan.Researcher, "", 1)
}

// Only the app's purchases name a lab; anyone could submit another's id.
func TestAppleWithoutAToken(t *testing.T) {
	l := setup(t)
	original := l.apple.Subscribe(labYearly, "")
	if err := l.SubmitApple(t.Context(), l.ws, original); !errors.Is(err, ErrAppleRefused) {
		t.Errorf("%v", err)
	}
	l.want(plan.Researcher, "", 1)
}

func TestAppleMovesToTheLabItWasBoughtFor(t *testing.T) {
	l := setup(t)
	a, b := l.ws, l.workspace()
	original := l.subscribe(labMonthly, a)
	l.apple.Change(original, func(s *billingtest.AppleSub) { s.Token = b.String() })
	if err := l.SubmitApple(t.Context(), b, original); err != nil {
		t.Fatal(err)
	}
	if st := l.wantIn(a, plan.Researcher, "canceled", 1); st.Apple != "" {
		t.Errorf("A still holds %q", st.Apple)
	}
	if st := l.wantIn(b, plan.Lab, "active", 10); st.Apple != original {
		t.Errorf("B holds %q", st.Apple)
	}
	if err := l.SubmitApple(t.Context(), a, original); !errors.Is(err, ErrAppleOther) {
		t.Errorf("%v", err)
	}
	l.wantIn(b, plan.Lab, "active", 10)
}

func TestAppleRefusals(t *testing.T) {
	l := setup(t)
	l.buy(plan.Group, "month")
	if err := l.PrepareApple(t.Context(), l.ws); !errors.Is(err, ErrSubscribed) {
		t.Errorf("prepare with Stripe: %v", err)
	}
	if err := l.SubmitApple(t.Context(), l.ws, l.apple.Subscribe(labMonthly, l.ws.String())); !errors.Is(err, ErrAppleRefused) {
		t.Errorf("submit with Stripe: %v", err)
	}
	if st := l.wantIn(l.ws, plan.Group, "active", 5); st.Seller() != "stripe" {
		t.Errorf("%+v", st)
	}

	ent := l.workspace()
	if err := l.Plan.SetEnterprise(t.Context(), ent, 25); err != nil {
		t.Fatal(err)
	}
	if err := l.PrepareApple(t.Context(), ent); !errors.Is(err, ErrEnterprise) {
		t.Errorf("prepare on Enterprise: %v", err)
	}
	if err := l.SubmitApple(t.Context(), ent, l.apple.Subscribe(labMonthly, ent.String())); !errors.Is(err, ErrAppleRefused) {
		t.Errorf("submit on Enterprise: %v", err)
	}
	l.wantIn(ent, plan.Enterprise, "", 25)

	odd := l.workspace()
	if err := l.SubmitApple(t.Context(), odd, l.apple.Subscribe("tech.lykeion.mobile.other", odd.String())); !errors.Is(err, ErrAppleRefused) {
		t.Errorf("unknown product: %v", err)
	}
	l.wantIn(odd, plan.Researcher, "", 1)

	// A second Apple Account pays for a lab that another one already pays for.
	first := l.subscribe(labMonthly, odd)
	second := l.apple.Subscribe(groupMonthly, odd.String())
	if err := l.SubmitApple(t.Context(), odd, second); !errors.Is(err, ErrAppleRefused) || !errors.Is(err, ErrAppleTwice) ||
		err.Error() != "Another Apple Account already pays for this lab's plan. Cancel the new subscription in your Apple Account and ask Apple for a refund." {
		t.Errorf("paid twice: %v", err)
	}
	if st := l.wantIn(odd, plan.Lab, "active", 10); st.Apple != first {
		t.Errorf("%+v", st)
	}
	l.apple.Change(first, func(s *billingtest.AppleSub) { s.Status = 2 })
	if err := l.SubmitApple(t.Context(), odd, second); err != nil {
		t.Errorf("after the first ended: %v", err)
	}
	if st := l.wantIn(odd, plan.Group, "active", 5); st.Apple != second {
		t.Errorf("%+v", st)
	}
}

// Apple no longer knows the subscription saved as live, so it can't block a new one.
func TestAppleReplacesASubscriptionAppleDoesNotKnow(t *testing.T) {
	l := setup(t)
	l.applePlan(l.ws, "5000", "active")
	original := l.apple.Subscribe(groupMonthly, l.ws.String())
	if err := l.SubmitApple(t.Context(), l.ws, original); err != nil {
		t.Fatal(err)
	}
	if st := l.wantIn(l.ws, plan.Group, "active", 5); st.Apple != original {
		t.Errorf("%+v", st)
	}
}

func TestApplePrepareClosesStripePages(t *testing.T) {
	l := setup(t)
	l.checkout(plan.Lab, "month")
	if err := l.PrepareApple(t.Context(), l.ws); err != nil {
		t.Fatal(err)
	}
	if open := l.fake.Sessions("open"); len(open) != 0 {
		t.Errorf("%d pages open", len(open))
	}
	l.fake.Complete(l.checkout(plan.Lab, "month"))
	if err := l.PrepareApple(t.Context(), l.ws); !errors.Is(err, ErrSubscribed) {
		t.Errorf("paid meanwhile: %v", err)
	}
	l.want(plan.Lab, "active", 10)

	other := l.workspace()
	l.subscribe(groupMonthly, other)
	if err := l.PrepareApple(t.Context(), other); err != nil {
		t.Errorf("an Apple plan: %v", err)
	}
	l.wantIn(other, plan.Group, "active", 5)
}

func TestAppleParallel(t *testing.T) {
	l := setup(t)
	run := func(ws uuid.UUID, original string) {
		t.Helper()
		body := l.apple.Notification(original)
		var wg sync.WaitGroup
		for i := range 10 {
			wg.Go(func() {
				var err error
				if i%2 == 0 {
					err = l.SubmitApple(t.Context(), ws, original)
				} else {
					err = l.AppleEvent(t.Context(), body, yes)
				}
				if err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
	}
	original := l.apple.Subscribe(labMonthly, l.ws.String())
	run(l.ws, original)
	if st := l.wantIn(l.ws, plan.Lab, "active", 10); st.Apple != original {
		t.Errorf("%+v", st)
	}

	// Two labs swap one subscription.
	b := l.workspace()
	l.apple.Change(original, func(s *billingtest.AppleSub) { s.Token = b.String() })
	run(b, original)
	l.wantIn(l.ws, plan.Researcher, "canceled", 1)
	if st := l.wantIn(b, plan.Lab, "active", 10); st.Apple != original {
		t.Errorf("%+v", st)
	}
	l.apple.Change(original, func(s *billingtest.AppleSub) { s.Token = l.ws.String() })
	run(l.ws, original)
	l.wantIn(b, plan.Researcher, "canceled", 1)
	l.wantIn(l.ws, plan.Lab, "active", 10)
}

func TestAppleDownChangesNothing(t *testing.T) {
	l := setup(t)
	original := l.subscribe(labMonthly, l.ws)
	l.apple.Change(original, func(s *billingtest.AppleSub) { s.Status = 5 })
	l.apple.SetDown(true)
	if err := l.SubmitApple(t.Context(), l.ws, original); !errors.Is(err, ErrAppleUnavailable) {
		t.Errorf("submit: %v", err)
	}
	if err := l.AppleEvent(t.Context(), l.apple.Notification(original), yes); !errors.Is(err, ErrAppleUnavailable) {
		t.Errorf("event: %v", err)
	}
	if err := l.Sync(t.Context(), l.ws); !errors.Is(err, ErrAppleUnavailable) {
		t.Errorf("sync: %v", err)
	}
	l.want(plan.Lab, "active", 10)
	l.apple.SetDown(false)
	if err := l.Sync(t.Context(), l.ws); err != nil {
		t.Fatal(err)
	}
	l.want(plan.Researcher, "canceled", 1)
}

func TestAppleForADeletedLab(t *testing.T) {
	l := setup(t)
	original := l.subscribe(labMonthly, l.ws)
	l.exec(`DELETE FROM workspace WHERE id = $1`, l.ws)
	if err := l.AppleEvent(t.Context(), l.apple.Notification(original), yes); err != nil {
		t.Error(err)
	}
}

func TestSweepApple(t *testing.T) {
	l := setup(t)
	age := func(ws uuid.UUID, ago string) {
		l.exec(`UPDATE workspace_plan SET period_end = now() - $2::interval WHERE workspace_id = $1`, ws, ago)
	}
	expired, renewed, recent, down := l.workspace(), l.workspace(), l.workspace(), l.workspace()
	oExpired, oRenewed := l.subscribe(labMonthly, expired), l.subscribe(labMonthly, renewed)
	oRecent := l.subscribe(labMonthly, recent)
	oDown := l.subscribe(labMonthly, down)
	for ws, ago := range map[uuid.UUID]string{expired: "2 hours", renewed: "2 hours", recent: "30 minutes", down: "2 hours"} {
		age(ws, ago)
	}
	l.apple.Change(oExpired, func(s *billingtest.AppleSub) { s.Status, s.Expires = 3, time.Now().Add(-2*time.Hour) })
	l.apple.Change(oRenewed, func(s *billingtest.AppleSub) {}) // still active, expires in 30 days
	l.apple.Requests()
	if err := l.SweepApple(t.Context()); err != nil {
		t.Fatal(err)
	}
	l.wantIn(expired, plan.Lab, "past_due", 10) // billing retry
	if st := l.wantIn(renewed, plan.Lab, "active", 10); st.PeriodEnd.Before(time.Now()) {
		t.Errorf("not renewed: %v", st.PeriodEnd)
	}
	l.wantIn(recent, plan.Lab, "active", 10)
	for _, r := range l.apple.Requests() {
		if strings.HasSuffix(r, "/"+oRecent) {
			t.Error("asked about a plan that ended 30 minutes ago:", r)
		}
	}

	l.apple.SetDown(true)
	age(down, "2 hours")
	age(renewed, "2 hours")
	err := l.SweepApple(t.Context())
	if !errors.Is(err, ErrAppleUnavailable) {
		t.Errorf("Apple down: %v", err)
	}
	l.wantIn(down, plan.Lab, "active", 10)
	if n := len(l.apple.Requests()); n < 2 {
		t.Errorf("stopped after the first failure: %d requests", n)
	}
	l.apple.SetDown(false)
	l.apple.Change(oDown, func(s *billingtest.AppleSub) { s.Status = 5 })
	if err := l.SweepApple(t.Context()); err != nil {
		t.Fatal(err)
	}
	l.wantIn(down, plan.Researcher, "canceled", 1)

	// A renewal after billing retry whose notification was lost.
	l.apple.Change(oExpired, func(s *billingtest.AppleSub) { s.Status, s.Expires = 1, time.Now().Add(30*24*time.Hour) })
	if err := l.SweepApple(t.Context()); err != nil {
		t.Fatal(err)
	}
	l.wantIn(expired, plan.Lab, "active", 10)

	// With Apple off, nobody can say a plan renewed.
	age(renewed, "2 hours")
	age(recent, "30 minutes")
	l.Apple = nil
	if err := l.SweepApple(t.Context()); err != nil {
		t.Fatalf("Apple off: %v", err)
	}
	if st := l.wantIn(renewed, plan.Researcher, "canceled", 1); st.Apple != "" {
		t.Errorf("still holds %q", st.Apple)
	}
	l.wantIn(recent, plan.Lab, "active", 10)
}

// A subscription Apple no longer knows, like a sandbox tester's cleared
// history, stops paying for the lab an hour after its period ends.
func TestSweepAppleForgotten(t *testing.T) {
	l := setup(t)
	forgotten, recent := l.workspace(), l.workspace()
	oForgotten, oRecent := l.subscribe(labMonthly, forgotten), l.subscribe(labMonthly, recent)
	l.exec(`UPDATE workspace_plan SET period_end = now() - interval '2 hours' WHERE workspace_id = $1`, forgotten)
	l.exec(`UPDATE workspace_plan SET period_end = now() - interval '30 minutes' WHERE workspace_id = $1`, recent)
	l.apple.Forget(oForgotten)
	l.apple.Forget(oRecent)
	if err := l.SweepApple(t.Context()); err != nil {
		t.Fatal(err)
	}
	if st := l.wantIn(forgotten, plan.Researcher, "canceled", 1); st.Apple != "" {
		t.Errorf("still holds %q", st.Apple)
	}
	if err := l.Sync(t.Context(), recent); err != nil {
		t.Fatal(err)
	}
	if st := l.wantIn(recent, plan.Lab, "active", 10); st.Apple != oRecent {
		t.Errorf("released too soon: %+v", st)
	}
	if err := l.Cancel(t.Context(), forgotten, false, func(context.Context) error { return nil }); err != nil {
		t.Errorf("delete: %v", err)
	}
}

func TestCancelAppleLab(t *testing.T) {
	l := setup(t)
	original := l.subscribe(labMonthly, l.ws)
	gone := func(context.Context) error { return nil }
	if err := l.Cancel(t.Context(), l.ws, false, gone); !errors.Is(err, ErrAppleRenews) {
		t.Errorf("renewing: %v", err)
	}
	if err := l.Cancel(t.Context(), l.ws, true, gone); err != nil {
		t.Errorf("keep: %v", err)
	}
	l.apple.Change(original, func(s *billingtest.AppleSub) { s.AutoRenew = false })
	if err := l.Cancel(t.Context(), l.ws, false, gone); err != nil {
		t.Errorf("not renewing: %v", err)
	}
}

// In billing retry Apple still renews the plan.
func TestCancelAppleLabInBillingRetry(t *testing.T) {
	l := setup(t)
	original := l.subscribe(labMonthly, l.ws)
	l.apple.Change(original, func(s *billingtest.AppleSub) { s.Status = 3 })
	if err := l.Sync(t.Context(), l.ws); err != nil {
		t.Fatal(err)
	}
	l.want(plan.Lab, "past_due", 10)
	gone := func(context.Context) error { return nil }
	if err := l.Cancel(t.Context(), l.ws, false, gone); !errors.Is(err, ErrAppleRenews) {
		t.Errorf("renewing: %v", err)
	}
	l.apple.SetDown(true)
	if err := l.Cancel(t.Context(), l.ws, false, gone); !errors.Is(err, ErrAppleUnavailable) {
		t.Errorf("Apple down: %v", err)
	}
	l.apple.SetDown(false)
	l.apple.Change(original, func(s *billingtest.AppleSub) { s.AutoRenew = false })
	if err := l.Cancel(t.Context(), l.ws, false, gone); err != nil {
		t.Errorf("not renewing: %v", err)
	}
}
