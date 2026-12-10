package plan

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"lykeion/server/internal/jev"
	"lykeion/server/internal/store"
	db "lykeion/server/pkg/db/generated"
)

// typesafe answers yes to everything and counts the requests that reach it.
func (l *lab) typesafe(limit int) *atomic.Int32 {
	l.t.Helper()
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		if r.Header.Get("Authorization") != "Bearer ours" {
			l.t.Errorf("asked with %q", r.Header.Get("Authorization"))
		}
		json.NewEncoder(w).Encode(map[string]any{"model": jev.Model, "answers": map[string]any{"q": map[string]any{"noul": 0.9}}})
	}))
	l.t.Cleanup(srv.Close)
	l.JevKey, l.JevURL, l.JevLimit = "ours", srv.URL, limit
	return &n
}

func (l *lab) has(ws uuid.UUID, name string, jevOn bool) {
	l.t.Helper()
	l.exec(`INSERT INTO workspace_plan (workspace_id, plan, seats, jev_on_at) VALUES ($1, $2, 10, CASE WHEN $3 THEN now() END)
		ON CONFLICT (workspace_id) DO UPDATE SET plan = excluded.plan, jev_on_at = excluded.jev_on_at`, ws, name, jevOn)
}

func (l *lab) client(ws uuid.UUID) *jev.Client {
	l.t.Helper()
	c, err := l.Jev(l.t.Context(), ws)
	if err != nil {
		l.t.Fatal(err)
	}
	return c
}

func (l *lab) ask(c *jev.Client) error {
	_, err := c.Noul(l.t.Context(), "s", map[string]string{"q": "?"})
	return err
}

func TestIncludedJevIsOffByDefault(t *testing.T) {
	l := setup(t)
	l.typesafe(5)
	ws, _ := l.workspace(1)
	for _, tc := range []struct {
		plan string
		on   bool
		want bool
	}{{"", false, false}, {Lab, false, false}, {Group, true, false}, {Enterprise, true, true}} {
		if tc.plan != "" {
			l.has(ws, tc.plan, tc.on)
		}
		if got := l.client(ws) != nil; got != tc.want {
			t.Errorf("%q, on %v: client %v", tc.plan, tc.on, got)
		}
	}
	l.JevKey = ""
	if l.client(ws) != nil {
		t.Error("a client without a server key")
	}
	if c, err := (*Service)(nil).Jev(t.Context(), ws); c != nil || err != nil {
		t.Errorf("plans off: %v %v", c, err)
	}
}

func TestAllowance(t *testing.T) {
	l := setup(t)
	sent := l.typesafe(3)
	ws, _ := l.workspace(1)
	other, _ := l.workspace(1)
	l.has(ws, Lab, true)
	l.has(other, Lab, true)
	l.clock = time.Date(2026, 12, 31, 23, 59, 0, 0, time.UTC)
	c := l.client(ws)
	for i := range 3 {
		if err := l.ask(c); err != nil {
			t.Fatalf("request %d: %v", i+1, err)
		}
	}
	if err := l.ask(c); !errors.Is(err, jev.ErrAllowance) {
		t.Errorf("over the limit: %v", err)
	}
	if n := sent.Load(); n != 3 {
		t.Errorf("%d requests reached TypeSafe", n)
	}
	if c, err := l.Jev(t.Context(), ws); c != nil || !errors.Is(err, jev.ErrAllowance) {
		t.Errorf("used up: %v %v", c, err)
	}
	if err := l.ask(l.client(other)); err != nil {
		t.Errorf("another workspace: %v", err)
	}
	l.clock = l.clock.Add(2 * time.Minute)
	if err := l.ask(l.client(ws)); err != nil {
		t.Errorf("next month: %v", err)
	}
}

// Only answered requests count; a refusal costs the lab nothing.
func TestRefusedRequestsAreGivenBack(t *testing.T) {
	l := setup(t)
	status := http.StatusUnauthorized
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "no", status) }))
	t.Cleanup(srv.Close)
	l.JevKey, l.JevURL, l.JevLimit = "ours", srv.URL, 1
	ws, _ := l.workspace(1)
	l.has(ws, Lab, true)
	c := l.client(ws)
	for _, status = range []int{401, 400, 429, 503} {
		if err := l.ask(c); err == nil || errors.Is(err, jev.ErrAllowance) {
			t.Errorf("%d: %v", status, err)
		}
	}
	var used int
	if err := l.Store.InWorkspace(t.Context(), ws, uuid.Nil, func(tx *store.Tx) (err error) {
		used, err = l.JevUsed(t.Context(), tx)
		return err
	}); err != nil || used != 0 {
		t.Errorf("refusals used %d: %v", used, err)
	}
}

func TestAllowanceInParallel(t *testing.T) {
	l := setup(t)
	sent := l.typesafe(5)
	ws, _ := l.workspace(1)
	l.has(ws, Lab, true)
	c := l.client(ws)
	var wg sync.WaitGroup
	var refused atomic.Int32
	for range 20 {
		wg.Go(func() {
			if err := l.ask(c); errors.Is(err, jev.ErrAllowance) {
				refused.Add(1)
			} else if err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if sent.Load() != 5 || refused.Load() != 15 {
		t.Errorf("%d sent, %d refused", sent.Load(), refused.Load())
	}
}

func TestTurningOffStopsNextRequest(t *testing.T) {
	l := setup(t)
	sent := l.typesafe(5)
	ws, users := l.workspace(1)
	l.has(ws, Lab, false)
	l.in(ws, func(tx *store.Tx) error { return l.SetJev(t.Context(), tx, users[0], true) })
	c := l.client(ws)
	if err := l.ask(c); err != nil {
		t.Fatal(err)
	}
	l.in(ws, func(tx *store.Tx) error { return l.SetJev(t.Context(), tx, users[0], false) })
	if err := l.ask(c); !errors.Is(err, jev.ErrOff) {
		t.Errorf("after turning off: %v", err)
	}
	if sent.Load() != 1 {
		t.Errorf("%d requests reached TypeSafe", sent.Load())
	}
}

func TestBuyingAgainLeavesJevOff(t *testing.T) {
	l := setup(t)
	l.typesafe(5)
	ws, users := l.workspace(1)
	save := func(name string) {
		l.in(ws, func(tx *store.Tx) error {
			return l.Save(t.Context(), tx, db.SavePlanParams{WorkspaceID: ws, Plan: name, Seats: 10})
		})
	}
	on := func() error {
		return l.Store.InWorkspace(t.Context(), ws, users[0], func(tx *store.Tx) error { return l.SetJev(t.Context(), tx, users[0], true) })
	}
	if err := on(); !errors.Is(err, ErrNoIncludedJev) {
		t.Errorf("turned on without the plan: %v", err)
	}
	save(Lab)
	if err := on(); err != nil {
		t.Fatal(err)
	}
	save(Lab) // renewed
	if l.client(ws) == nil {
		t.Error("renewing turned Jev off")
	}
	save(Researcher)
	save(Lab)
	if st := l.state(l.Service, ws); st.JevOnAt != nil || l.client(ws) != nil {
		t.Errorf("Jev is on after buying again: %+v", st)
	}
}
