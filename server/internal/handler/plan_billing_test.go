package handler

import (
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"lykeion/server/internal/billing"
	"lykeion/server/internal/billing/billingtest"
	"lykeion/server/internal/plan"
)

// sells turns plans on and sells them through a fake Stripe.
func (s *server) sells(t *testing.T) *billingtest.Fake {
	t.Helper()
	s.plans(t, "", "", 0)
	fake := billingtest.New(t)
	s.H.Billing = &billing.Service{Store: s.H.Store, Plan: s.H.Plan, Key: billingtest.Key, WebhookSecret: billingtest.Secret,
		BaseURL: fake.URL, PublicURL: "https://lab.test", Prices: map[string]billing.Price{
			"p_gm": {Plan: plan.Group, Period: "month"}, "p_gy": {Plan: plan.Group, Period: "year"},
			"p_lm": {Plan: plan.Lab, Period: "month"}, "p_ly": {Plan: plan.Lab, Period: "year"}}}
	return fake
}

func order(name, period string) map[string]string {
	return map[string]string{"plan": name, "period": period, "request_key": uuid.NewString()}
}

// buy pays for a plan and returns its subscription. Nothing is applied yet.
func (s *server) buy(t *testing.T, fake *billingtest.Fake, tok, ws, name, period string) string {
	t.Helper()
	var out struct{ URL string }
	if code := s.call(t, "POST", "/api/workspaces/"+ws+"/plan/checkout", tok, "", order(name, period), &out); code != 200 {
		t.Fatal(code)
	}
	return fake.Complete(out.URL[strings.LastIndex(out.URL, "/")+1:])
}

func (s *server) stripeEvent(t *testing.T, body []byte, signature string) int {
	t.Helper()
	req, _ := http.NewRequest("POST", s.URL+"/api/webhooks/stripe", strings.NewReader(string(body)))
	req.Header.Set("Stripe-Signature", signature)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func TestPlanRoles(t *testing.T) {
	l := newTeamLab(t, 0)
	s, ws := l.s, l.ws
	run := l.claim(t).token
	admin := s.member(t, l.jwt, ws, "admin@lab.test", "admin")
	member := s.member(t, l.jwt, ws, "member@lab.test", "member")
	stranger := s.signIn(t, "stranger@else.test")
	phone := s.phone(t, "pi@lab.org")
	fake := s.sells(t)
	page := "/api/workspaces/" + ws + "/plan"
	fake.Requests()
	for _, who := range []struct {
		name, tok  string
		read, post int
	}{{"admin", admin, 200, 403}, {"member", member, 200, 403}, {"stranger", stranger, 404, 404}, {"run", run, 401, 401}, {"nobody", "", 401, 401}, {"phone", phone, 200, 403}} {
		if code := s.call(t, "GET", page, who.tok, "", nil, nil); code != who.read {
			t.Errorf("%s reads: %d, want %d", who.name, code, who.read)
		}
		for _, action := range []string{"checkout", "portal", "refresh"} {
			if code := s.call(t, "POST", page+"/"+action, who.tok, "", order("lab", "month"), nil); code != who.post {
				t.Errorf("%s %s: %d, want %d", who.name, action, code, who.post)
			}
		}
	}
	if asked := fake.Requests(); len(asked) != 0 {
		t.Errorf("Stripe was asked: %+v", asked)
	}

	s.buy(t, fake, l.jwt, ws, "lab", "year")
	var out map[string]any
	if code := s.call(t, "POST", page+"/refresh", l.jwt, "", nil, &out); code != 200 || out["plan"] != "lab" {
		t.Fatalf("owner: %d %+v", code, out)
	}
	if out["status"] != "active" || out["period"] != "year" || out["period_end"] == nil || out["seller"] != "stripe" {
		t.Errorf("owner sees %+v", out)
	}
	for _, tok := range []string{member, admin} {
		out = nil
		if code := s.call(t, "GET", page, tok, "", nil, &out); code != 200 || out["plan"] != "lab" || out["members"] != 3.0 || out["seats"] != 10.0 {
			t.Errorf("%d %+v", code, out)
		}
		for _, hidden := range []string{"status", "period", "period_end", "cancel_at", "seller"} {
			if _, ok := out[hidden]; ok {
				t.Errorf("%s shown to everyone", hidden)
			}
		}
	}
	var link struct{ URL string }
	if code := s.call(t, "POST", page+"/portal", l.jwt, "", nil, &link); code != 200 || link.URL == "" {
		t.Errorf("portal: %d %+v", code, link)
	}
	if code := s.call(t, "POST", page+"/portal", l.jwt, "", map[string]string{"flow": "cancel"}, &link); code != 200 || link.URL == "" {
		t.Errorf("portal at a step: %d %+v", code, link)
	}
	if code := s.call(t, "POST", page+"/portal", l.jwt, "", map[string]any{"flow": 1}, nil); code != 400 {
		t.Errorf("portal with a bad flow: %d", code)
	}
	if code := s.call(t, "POST", page+"/portal", l.jwt, "", map[string]string{"flow": "invoices"}, nil); code != 400 {
		t.Errorf("portal with an unknown flow: %d", code)
	}
}

func TestPlanOff(t *testing.T) {
	s := newServer(t)
	tok, ws := s.planLab(t)
	page := "/api/workspaces/" + ws + "/plan"
	var out map[string]any
	if code := s.call(t, "GET", page, tok, "", nil, &out); code != 200 || len(out) != 1 || out["on"] != false {
		t.Errorf("%d %+v", code, out)
	}
	for _, action := range []string{"checkout", "portal", "refresh"} {
		if code := s.call(t, "POST", page+"/"+action, tok, "", order("lab", "month"), nil); code != 404 {
			t.Errorf("%s: %d", action, code)
		}
	}
	if code := s.stripeEvent(t, []byte("{}"), ""); code != 404 {
		t.Errorf("webhook: %d", code)
	}
}

func TestPlanShowsReadOnly(t *testing.T) {
	s := newServer(t)
	tok, ws := s.readOnlyLab(t)
	s.sells(t)
	var out struct {
		On                      bool
		Seats, Members, Pending int
		ReadOnlyAt              *time.Time `json:"read_only_at"`
		Frozen                  bool       `json:"read_only"`
		Jev                     map[string]any
	}
	if code := s.call(t, "GET", "/api/workspaces/"+ws+"/plan", tok, "", nil, &out); code != 200 || !out.On || out.Seats != 1 || out.Members != 2 ||
		!out.Frozen || out.ReadOnlyAt == nil || out.ReadOnlyAt.After(time.Now()) || out.Jev["available"] != false {
		t.Errorf("%d %+v", code, out)
	}
}

func TestBuyAndReturn(t *testing.T) {
	s := newServer(t)
	tok, ws := s.planLab(t)
	fake := s.sells(t)
	page := "/api/workspaces/" + ws + "/plan"
	for name, body := range map[string]map[string]string{"unknown plan": order("enterprise", "month"), "unknown period": order("lab", "week"),
		"no key": {"plan": "lab", "period": "month"}, "bad key": {"plan": "lab", "period": "month", "request_key": "x"}} {
		if code := s.call(t, "POST", page+"/checkout", tok, "", body, nil); code != 400 {
			t.Errorf("%s: %d", name, code)
		}
	}
	if code := s.call(t, "POST", page+"/portal", tok, "", nil, nil); code != 409 {
		t.Errorf("portal before buying: %d", code)
	}

	s.buy(t, fake, tok, ws, "lab", "month")
	var out struct {
		Plan, Status string
		Seats        int
	}
	if code := s.call(t, "GET", page, tok, "", nil, &out); code != 200 || out.Plan != "researcher" {
		t.Errorf("before Stripe confirms: %d %+v", code, out)
	}
	if code := s.call(t, "POST", page+"/refresh", tok, "", nil, &out); code != 200 || out.Plan != "lab" || out.Seats != 10 || out.Status != "active" {
		t.Errorf("after returning: %d %+v", code, out)
	}
	if code := s.call(t, "POST", page+"/checkout", tok, "", order("lab", "year"), nil); code != 409 {
		t.Errorf("buying twice: %d", code)
	}
	fake.SetDown(true)
	if code := s.call(t, "POST", page+"/refresh", tok, "", nil, nil); code != 503 {
		t.Errorf("Stripe down: %d", code)
	}
}

func TestDoubleClickCheckout(t *testing.T) {
	s := newServer(t)
	tok, ws := s.planLab(t)
	fake := s.sells(t)
	path := "/api/workspaces/" + ws + "/plan/checkout"

	same := order("lab", "month")
	var urls [2]struct{ URL string }
	var wg sync.WaitGroup
	for i := range urls {
		wg.Go(func() {
			if code := s.call(t, "POST", path, tok, "", same, &urls[i]); code != 200 {
				t.Errorf("same request: %d", code)
			}
		})
	}
	wg.Wait()
	if urls[0].URL == "" || urls[0] != urls[1] || len(fake.Sessions("")) != 1 {
		t.Errorf("%+v, %d sessions", urls, len(fake.Sessions("")))
	}
	for range 2 {
		wg.Go(func() {
			if code := s.call(t, "POST", path, tok, "", order("group", "month"), nil); code != 200 {
				t.Errorf("two requests: %d", code)
			}
		})
	}
	wg.Wait()
	if open := fake.Sessions("open"); len(open) != 1 {
		t.Errorf("%d pages can be paid", len(open))
	}
}

func TestStripeWebhookRoute(t *testing.T) {
	s := newServer(t)
	tok, ws := s.planLab(t)
	fake := s.sells(t)
	sub := s.buy(t, fake, tok, ws, "group", "month")
	body, sig := fake.Event("evt_1", "customer.subscription.updated", sub)
	if code := s.stripeEvent(t, body, "t=1,v1=00"); code != 400 {
		t.Errorf("bad signature: %d", code)
	}
	fake.SetDown(true)
	if code := s.stripeEvent(t, body, sig); code != 500 {
		t.Errorf("Stripe down: %d", code)
	}
	if st := s.planState(t, ws); st.Plan != plan.Researcher {
		t.Errorf("applied without Stripe: %+v", st)
	}
	fake.SetDown(false)
	for range 2 {
		if code := s.stripeEvent(t, body, sig); code != 200 {
			t.Errorf("good: %d", code)
		}
	}
	if st := s.planState(t, ws); st.Plan != plan.Group {
		t.Errorf("not applied: %+v", st)
	}
}

func TestDeleteCancelsFirst(t *testing.T) {
	s := newServer(t)
	tok, ws := s.planLab(t)
	fake := s.sells(t)
	sub := s.buy(t, fake, tok, ws, "lab", "month")
	if code := s.call(t, "POST", "/api/workspaces/"+ws+"/plan/refresh", tok, "", nil, nil); code != 200 {
		t.Fatal(code)
	}
	admin := s.member(t, tok, ws, "admin@lab.test", "admin")
	stranger := s.signIn(t, "stranger@else.test")
	if code := s.call(t, "DELETE", "/api/workspaces/"+ws, admin, "", nil, nil); code != 403 {
		t.Errorf("admin: %d", code)
	}
	if code := s.call(t, "DELETE", "/api/workspaces/"+ws, stranger, "", nil, nil); code != 404 {
		t.Errorf("stranger: %d", code)
	}
	if got := fake.Subscription(sub).Status; got != "active" {
		t.Errorf("cancelled by someone else: %s", got)
	}
	fake.SetDown(true)
	var out refusal
	if code := s.call(t, "DELETE", "/api/workspaces/"+ws, tok, "", nil, &out); code != 503 || out.Error != "The plan could not be cancelled, so the workspace was not deleted. Try again in a few minutes." {
		t.Errorf("Stripe down: %d %+v", code, out)
	}
	if code := s.call(t, "GET", "/api/workspaces/"+ws, tok, "", nil, nil); code != 200 {
		t.Errorf("gone although Stripe was down: %d", code)
	}
	fake.SetDown(false)
	if code := s.call(t, "DELETE", "/api/workspaces/"+ws, tok, "", nil, nil); code != 204 {
		t.Errorf("owner: %d", code)
	}
	if got := fake.Subscription(sub).Status; got != "canceled" {
		t.Errorf("still paying: %s", got)
	}
	if n := s.count(t, "SELECT count(*) FROM workspace WHERE id = $1", ws); n != 0 {
		t.Error("the workspace is still there")
	}
}

const labMonthly, groupYearly = "tech.lykeion.mobile.lab.monthly", "tech.lykeion.mobile.group.yearly"

// sellsApple sells through a fake Apple as well as the fake Stripe.
func (s *server) sellsApple(t *testing.T) (*billingtest.Fake, *billingtest.Apple) {
	t.Helper()
	fake := s.sells(t)
	apple := billingtest.NewApple(t)
	s.H.Billing.Apple = &billing.Apple{Key: apple.Key, KeyID: billingtest.AppleKeyID, IssuerID: billingtest.AppleIssuerID,
		Production: apple.Production, Sandbox: apple.Sandbox, AllowSandbox: true, Roots: apple.Roots}
	return fake, apple
}

func (s *server) appleEvent(t *testing.T, body []byte) int {
	t.Helper()
	resp, err := http.Post(s.URL+"/api/webhooks/apple", "application/json", strings.NewReader(string(body)))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func TestApplePlanRoutes(t *testing.T) {
	l := newTeamLab(t, 0)
	s, ws := l.s, l.ws
	admin := s.member(t, l.jwt, ws, "admin@lab.test", "admin")
	member := s.member(t, l.jwt, ws, "member@lab.test", "member")
	stranger := s.signIn(t, "stranger@else.test")
	phone := s.phone(t, "pi@lab.org")
	_, apple := s.sellsApple(t)
	page := "/api/workspaces/" + ws + "/plan/apple"
	original := apple.Subscribe(labMonthly, ws)
	for _, who := range []struct {
		name, tok string
		want      int
	}{{"owner", l.jwt, 200}, {"phone", phone, 200}, {"admin", admin, 403}, {"member", member, 403}, {"stranger", stranger, 404}, {"nobody", "", 401}} {
		var out map[string]any
		if code := s.call(t, "POST", page+"/prepare", who.tok, "", nil, &out); code != who.want {
			t.Errorf("%s prepares: %d, want %d", who.name, code, who.want)
		} else if code == 200 && out["account_token"] != ws {
			t.Errorf("%s: %+v", who.name, out)
		}
		out = nil
		if code := s.call(t, "POST", page, who.tok, "", map[string]string{"transaction_id": original}, &out); code != who.want {
			t.Errorf("%s submits: %d, want %d", who.name, code, who.want)
		} else if code == 200 && (out["plan"] != "lab" || out["seller"] != "apple") {
			t.Errorf("%s: %+v", who.name, out)
		}
	}
	if code := s.call(t, "POST", page, l.jwt, "", map[string]string{}, nil); code != 400 {
		t.Errorf("no transaction: %d", code)
	}
}

func TestApplePlanErrors(t *testing.T) {
	s := newServer(t)
	tok, ws := s.planLab(t)
	other := s.workspace(t, tok, "other-lab").ID
	fake, apple := s.sellsApple(t)
	page := "/api/workspaces/" + ws + "/plan/apple"
	try := func(id string) (int, refusal) {
		var out refusal
		return s.call(t, "POST", page, tok, "", map[string]string{"transaction_id": id}, &out), out
	}
	if code, out := try(apple.Subscribe(labMonthly, other)); code != 409 || out.Code != "apple_other_lab" {
		t.Errorf("another lab: %d %+v", code, out)
	}
	if code, out := try("424242"); code != 404 || out.Code != "apple_unknown" {
		t.Errorf("unknown: %d %+v", code, out)
	}
	apple.SetDown(true)
	if code, _ := try(apple.Subscribe(labMonthly, ws)); code != 503 {
		t.Errorf("Apple down: %d", code)
	}
	apple.SetDown(false)
	s.buy(t, fake, tok, ws, "group", "month")
	var out refusal
	if code := s.call(t, "POST", page+"/prepare", tok, "", nil, &out); code != 409 {
		t.Errorf("prepare on Stripe's plan: %d", code)
	}
	s.call(t, "POST", "/api/workspaces/"+ws+"/plan/refresh", tok, "", nil, nil)
	if code, out := try(apple.Subscribe(groupYearly, ws)); code != 409 || out.Code != "apple_refused" {
		t.Errorf("Stripe's lab: %d %+v", code, out)
	}
}

func TestPhoneOnAFreeLabCanBuy(t *testing.T) {
	s := newServer(t)
	_, ws := s.planLab(t)
	phone := s.phone(t, "owner@lab.test")
	_, apple := s.sellsApple(t)
	page := "/api/workspaces/" + ws + "/plan"
	if code := s.call(t, "GET", "/api/researches", phone, ws, nil, nil); code != 402 {
		t.Fatalf("researches on Researcher: %d", code)
	}
	var out map[string]any
	if code := s.call(t, "GET", page, phone, "", nil, &out); code != 200 || out["plan"] != "researcher" {
		t.Fatalf("plan: %d %+v", code, out)
	}
	if code := s.call(t, "POST", page+"/apple/prepare", phone, "", nil, nil); code != 200 {
		t.Fatalf("prepare: %d", code)
	}
	if code := s.call(t, "POST", page+"/apple", phone, "", map[string]string{"transaction_id": apple.Subscribe(labMonthly, ws)}, nil); code != 200 {
		t.Fatalf("submit: %d", code)
	}
	if code := s.call(t, "GET", "/api/researches", phone, ws, nil, nil); code != 200 {
		t.Errorf("researches on Lab: %d", code)
	}
	for _, action := range []string{"checkout", "portal", "refresh"} {
		if code := s.call(t, "POST", page+"/"+action, phone, "", order("lab", "month"), nil); code != 403 {
			t.Errorf("phone %s: %d", action, code)
		}
	}
}

func TestAppleWebhookRoute(t *testing.T) {
	s := newServer(t)
	tok, ws := s.planLab(t)
	_, apple := s.sellsApple(t)
	original := apple.Subscribe(labMonthly, ws)
	if code := s.call(t, "POST", "/api/workspaces/"+ws+"/plan/apple", tok, "", map[string]string{"transaction_id": original}, nil); code != 200 {
		t.Fatal(code)
	}
	if code := s.appleEvent(t, apple.Notification(original)); code != 200 {
		t.Errorf("good: %d", code)
	}
	apple.SetDown(true)
	if code := s.appleEvent(t, apple.Notification(original)); code < 500 {
		t.Errorf("Apple down: %d", code)
	}
	apple.SetDown(false)
	if code := s.appleEvent(t, []byte(strings.Repeat("x", 1<<20+1))); code != 413 { // the body limit every POST has answers before the handler's own 400
		t.Errorf("too big: %d", code)
	}
	unknown := func(int) []byte { return apple.Notification(apple.Subscribe(labMonthly, "")) } // no lab holds it
	for i := range 60 {
		if code := s.appleEvent(t, unknown(i)); code != 200 {
			t.Fatalf("unknown %d: %d", i, code)
		}
	}
	if code := s.appleEvent(t, unknown(60)); code != 503 {
		t.Errorf("61st unknown: %d", code)
	}
	if code := s.appleEvent(t, apple.Notification(original)); code != 200 {
		t.Errorf("known after the limit: %d", code)
	}
}

func TestAppleOff(t *testing.T) {
	s := newServer(t)
	tok, ws := s.planLab(t)
	s.sells(t)
	for _, path := range []string{"/prepare", ""} {
		if code := s.call(t, "POST", "/api/workspaces/"+ws+"/plan/apple"+path, tok, "", map[string]string{"transaction_id": "1"}, nil); code != 404 {
			t.Errorf("%q: %d", path, code)
		}
	}
	if code := s.appleEvent(t, []byte("{}")); code != 404 {
		t.Errorf("webhook: %d", code)
	}
}

func TestDeleteAnAppleLab(t *testing.T) {
	// start is a fresh server whose lab Apple bills.
	start := func(t *testing.T) (s *server, tok, ws, original string, fake *billingtest.Fake, apple *billingtest.Apple) {
		s = newServer(t)
		tok, ws = s.planLab(t)
		fake, apple = s.sellsApple(t)
		original = apple.Subscribe(labMonthly, ws)
		if code := s.call(t, "POST", "/api/workspaces/"+ws+"/plan/apple", tok, "", map[string]string{"transaction_id": original}, nil); code != 200 {
			t.Fatal(code)
		}
		return
	}
	del := func(t *testing.T, s *server, tok, ws, query string) int {
		return s.call(t, "DELETE", "/api/workspaces/"+ws+query, tok, "", nil, nil)
	}
	t.Run("renewing", func(t *testing.T) {
		s, tok, ws, original, _, apple := start(t)
		admin := s.member(t, tok, ws, "admin@lab.test", "admin")
		for _, q := range []string{"", "?apple=keep"} {
			if code := del(t, s, admin, ws, q); code != 403 {
				t.Errorf("admin%s: %d", q, code)
			}
		}
		want := "Apple bills this workspace's plan. Cancel it in your Apple Account's subscriptions, or Apple keeps charging after the workspace is deleted."
		var out refusal
		if code := s.call(t, "DELETE", "/api/workspaces/"+ws, tok, "", nil, &out); code != 409 || out.Code != "plan_apple" || out.Error != want {
			t.Errorf("renewing: %d %+v", code, out)
		}
		if code := s.call(t, "GET", "/api/workspaces/"+ws, tok, "", nil, nil); code != 200 {
			t.Fatalf("gone: %d", code)
		}
		apple.SetDown(true)
		if code := del(t, s, tok, ws, ""); code != 503 {
			t.Errorf("Apple down: %d", code)
		}
		apple.SetDown(false)
		apple.Change(original, func(s *billingtest.AppleSub) { s.AutoRenew = false }) // no notification yet
		if code := del(t, s, tok, ws, ""); code != 204 {
			t.Errorf("not renewing: %d", code)
		}
	})
	t.Run("billing retry", func(t *testing.T) {
		s, tok, ws, original, _, apple := start(t)
		apple.Change(original, func(s *billingtest.AppleSub) { s.Status = 3 })
		if code := s.call(t, "POST", "/api/workspaces/"+ws+"/plan/apple", tok, "", map[string]string{"transaction_id": original}, nil); code != 200 {
			t.Fatal(code)
		}
		var out refusal
		if code := s.call(t, "DELETE", "/api/workspaces/"+ws, tok, "", nil, &out); code != 409 || out.Code != "plan_apple" {
			t.Errorf("billing retry: %d %+v", code, out)
		}
		apple.Change(original, func(s *billingtest.AppleSub) { s.AutoRenew = false })
		if code := del(t, s, tok, ws, ""); code != 204 {
			t.Errorf("not renewing: %d", code)
		}
	})
	t.Run("keep", func(t *testing.T) {
		s, tok, ws, _, _, apple := start(t)
		apple.SetDown(true)
		if code := del(t, s, tok, ws, "?apple=keep"); code != 204 {
			t.Errorf("keep with Apple down: %d", code)
		}
	})
	t.Run("keep on renewing", func(t *testing.T) {
		s, tok, ws, _, _, _ := start(t)
		if code := del(t, s, tok, ws, "?apple=keep"); code != 204 {
			t.Errorf("keep: %d", code)
		}
	})
	t.Run("Stripe", func(t *testing.T) {
		s := newServer(t)
		tok, ws := s.planLab(t)
		fake, _ := s.sellsApple(t)
		sub := s.buy(t, fake, tok, ws, "lab", "month")
		if code := del(t, s, tok, ws, "?apple=keep"); code != 204 {
			t.Errorf("Stripe: %d", code)
		}
		if got := fake.Subscription(sub).Status; got != "canceled" {
			t.Errorf("still paying: %s", got)
		}
	})
}
