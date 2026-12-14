// Package billingtest is a small Stripe for tests: it keeps checkout sessions
// and subscriptions, and answers the few requests the server makes.
package billingtest

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stripe/stripe-go/v87"
)

const (
	Key    = "sk_test_never_log_this"
	Secret = "whsec_test"
)

type Session struct {
	ID, Status, Customer, Subscription string
	Form                               url.Values // what the server asked for
}

type Subscription struct {
	ID, Customer, Status, Price string
	PeriodEnd, CancelAt         int64
	CancelAtPeriodEnd           bool
	Metadata                    map[string]string
}

type Request struct {
	Method, Path, Key string
	Form              url.Values
}

type Fake struct {
	URL string

	mu       sync.Mutex
	sessions map[string]*Session
	subs     map[string]*Subscription
	keys     map[string][2]string // idempotency key: form, session id
	requests []Request
	down     bool
	noFlows  bool
	lose     int
	n        int
}

func New(t *testing.T) *Fake {
	f := &Fake{sessions: map[string]*Session{}, subs: map[string]*Subscription{}, keys: map[string][2]string{}}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/checkout/sessions", f.createSession)
	mux.HandleFunc("GET /v1/checkout/sessions/{id}", func(w http.ResponseWriter, r *http.Request) { f.session(w, r.PathValue("id")) })
	mux.HandleFunc("POST /v1/checkout/sessions/{id}/expire", func(w http.ResponseWriter, r *http.Request) {
		if s := f.sessions[r.PathValue("id")]; s != nil && s.Status != "open" {
			refuse(w, 400, "checkout_session_not_open")
			return
		} else if s != nil {
			s.Status = "expired"
		}
		f.session(w, r.PathValue("id"))
	})
	mux.HandleFunc("GET /v1/subscriptions/{id}", func(w http.ResponseWriter, r *http.Request) { f.sub(w, r.PathValue("id")) })
	mux.HandleFunc("DELETE /v1/subscriptions/{id}", func(w http.ResponseWriter, r *http.Request) {
		if s := f.subs[r.PathValue("id")]; s != nil {
			s.Status = "canceled"
		}
		f.sub(w, r.PathValue("id"))
	})
	mux.HandleFunc("POST /v1/billing_portal/sessions", func(w http.ResponseWriter, r *http.Request) {
		if f.noFlows && r.PostForm.Get("flow_data[type]") != "" {
			refuse(w, 400, "resource_missing")
			return
		}
		answer(w, map[string]any{"id": "bps_1", "object": "billing_portal.session", "url": "https://billing.stripe.test/" + r.PostForm.Get("customer")})
	})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		_ = r.ParseForm()
		f.requests = append(f.requests, Request{r.Method, r.URL.Path, r.Header.Get("Idempotency-Key"), r.PostForm})
		switch {
		case r.Header.Get("Authorization") != "Bearer "+Key:
			refuse(w, 401, "api_key_invalid")
		case f.down:
			refuse(w, 500, "api_error")
		default:
			mux.ServeHTTP(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	f.URL = srv.URL
	return f
}

func answer(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func refuse(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Request-Id", "req_1")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"type": "invalid_request_error", "code": code, "message": code}})
}

func (f *Fake) createSession(w http.ResponseWriter, r *http.Request) {
	key, form := r.Header.Get("Idempotency-Key"), r.PostForm.Encode()
	known, ok := f.keys[key]
	if ok && known[0] != form {
		refuse(w, 400, "idempotency_key_in_use")
		return
	}
	if !ok {
		f.n++
		known = [2]string{form, fmt.Sprintf("cs_%d", f.n)}
		f.keys[key] = known
		f.sessions[known[1]] = &Session{ID: known[1], Status: "open", Customer: r.PostForm.Get("customer"), Form: r.PostForm}
	}
	if f.lose > 0 {
		f.lose--
		conn, _, _ := w.(http.Hijacker).Hijack()
		conn.Close()
		return
	}
	f.session(w, known[1])
}

func (f *Fake) session(w http.ResponseWriter, id string) {
	s := f.sessions[id]
	if s == nil {
		refuse(w, 404, "resource_missing")
		return
	}
	out := map[string]any{"id": s.ID, "object": "checkout.session", "mode": "subscription", "status": s.Status, "url": "https://checkout.stripe.test/" + s.ID,
		"client_reference_id": s.Form.Get("client_reference_id"), "metadata": metadata(s.Form, "metadata")}
	if s.Customer != "" {
		out["customer"] = s.Customer
	}
	if s.Subscription != "" {
		out["subscription"] = s.Subscription
	}
	answer(w, out)
}

func (f *Fake) sub(w http.ResponseWriter, id string) {
	s := f.subs[id]
	if s == nil {
		refuse(w, 404, "resource_missing")
		return
	}
	out := map[string]any{"id": s.ID, "object": "subscription", "status": s.Status, "customer": s.Customer, "metadata": s.Metadata,
		"cancel_at_period_end": s.CancelAtPeriodEnd, "items": map[string]any{"object": "list", "data": []any{
			map[string]any{"id": "si_1", "quantity": 1, "current_period_end": s.PeriodEnd, "price": map[string]any{"id": s.Price}}}}}
	if s.CancelAt != 0 {
		out["cancel_at"] = s.CancelAt
	}
	answer(w, out)
}

func metadata(form url.Values, prefix string) map[string]string {
	out := map[string]string{}
	for k, v := range form {
		if name, ok := strings.CutPrefix(k, prefix+"["); ok {
			out[strings.TrimSuffix(name, "]")] = v[0]
		}
	}
	return out
}

// Complete pays for a session and returns its subscription.
func (f *Fake) Complete(session string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := f.sessions[session]
	f.n++
	if s.Customer == "" {
		s.Customer = fmt.Sprintf("cus_%d", f.n)
	}
	s.Status, s.Subscription = "complete", fmt.Sprintf("sub_%d", f.n)
	f.subs[s.Subscription] = &Subscription{ID: s.Subscription, Customer: s.Customer, Status: "active", Price: s.Form.Get("line_items[0][price]"),
		PeriodEnd: time.Date(2027, 1, 10, 0, 0, 0, 0, time.UTC).Unix(), Metadata: metadata(s.Form, "subscription_data[metadata]")}
	return s.Subscription
}

// Change edits a subscription, as Stripe or its customer pages would.
func (f *Fake) Change(sub string, fn func(*Subscription)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(f.subs[sub])
}

// Expire ends a session nobody paid for.
func (f *Fake) Expire(session string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sessions[session].Status = "expired"
}

// SetDown makes every request fail, or work again.
func (f *Fake) SetDown(down bool) { f.mu.Lock(); f.down = down; f.mu.Unlock() }

// RefuseFlows makes the billing page refuse deep links, as a portal
// configuration without that feature does.
func (f *Fake) RefuseFlows(refuse bool) { f.mu.Lock(); f.noFlows = refuse; f.mu.Unlock() }

// LoseAnswers drops the connection after the next n sessions are created.
func (f *Fake) LoseAnswers(n int) { f.mu.Lock(); f.lose = n; f.mu.Unlock() }

// Sessions returns copies of the sessions with a status, or all of them.
func (f *Fake) Sessions(status string) (out []Session) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, s := range f.sessions {
		if status == "" || s.Status == status {
			out = append(out, *s)
		}
	}
	return out
}

func (f *Fake) Subscription(id string) Subscription {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := *f.subs[id]
	s.Metadata = maps.Clone(s.Metadata)
	return s
}

// Requests returns what was asked since the last call.
func (f *Fake) Requests() []Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.requests
	f.requests = nil
	return out
}

// Event is a signed notification about an object. Its payload holds only what
// the server may use: the id and the metadata.
func (f *Fake) Event(id, typ, object string) (body []byte, signature string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	meta := map[string]string{}
	if s := f.subs[object]; s != nil {
		meta = s.Metadata
	} else if s := f.sessions[object]; s != nil {
		meta = metadata(s.Form, "metadata")
	}
	body, _ = json.Marshal(map[string]any{"id": id, "object": "event", "type": typ, "api_version": "2020-01-01",
		"data": map[string]any{"object": map[string]any{"id": object, "metadata": meta}}})
	return body, Sign(body, Secret, time.Now())
}

func Sign(body []byte, secret string, at time.Time) string {
	return stripe.GenerateTestSignedPayload(&stripe.UnsignedPayload{Payload: body, Secret: secret, Timestamp: at}).Header
}
