package workspacemcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"lykeion/server/internal/connectors"
)

// fakeStore keeps the sealed bundle of one plugin server in memory, with the revision rule of the real query.
type fakeStore struct {
	mu        sync.Mutex
	config    Config
	revision  int64
	reconnect bool
	expired   atomic.Int32
}

func (f *fakeStore) refresher(hc *http.Client, now time.Time) *refresher {
	return &refresher{
		mu: &sync.Mutex{}, hc: hc, now: func() time.Time { return now }, name: "Notion",
		load: func(context.Context) (Config, int64, bool, error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			return f.config, f.revision, f.reconnect, nil
		},
		save: func(_ context.Context, c Config, revision int64) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			if revision == f.revision {
				f.config = c
			}
			return nil
		},
		expire: func(context.Context) error {
			f.expired.Add(1)
			f.mu.Lock()
			f.reconnect = true
			f.mu.Unlock()
			return nil
		},
	}
}

func bundle(server string, access string, expires time.Time) Config {
	return Config{URL: "https://mcp.example.org/mcp", OAuth: &OAuthBundle{
		TokenEndpoint: server + "/token", ClientID: "client", Resource: "https://mcp.example.org/mcp",
		AccessToken: access, RefreshToken: "refresh-1", ExpiresAt: expires,
	}}
}

func tokenServer(t *testing.T, calls *atomic.Int32, status int) *httptest.Server {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if status == http.StatusOK {
			json.NewEncoder(w).Encode(map[string]any{"access_token": "access-2", "refresh_token": "refresh-2", "expires_in": 3600, "token_type": "Bearer"})
			return
		}
		json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant"})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestTokenIsReusedUntilSixtySecondsBeforeExpiry(t *testing.T) {
	var calls atomic.Int32
	srv := tokenServer(t, &calls, 200)
	now := time.Now()
	f := &fakeStore{config: bundle(srv.URL, "access-1", now.Add(5*time.Minute)), revision: 3}
	r := f.refresher(srv.Client(), now)
	got, err := r.token(t.Context(), "")
	if err != nil || got != "access-1" || calls.Load() != 0 {
		t.Fatalf("valid token: %q %v, %d refreshes", got, err, calls.Load())
	}
	f.config = bundle(srv.URL, "access-1", now.Add(59*time.Second))
	if got, err = r.token(t.Context(), ""); err != nil || got != "access-2" || calls.Load() != 1 {
		t.Fatalf("expiring token: %q %v, %d refreshes", got, err, calls.Load())
	}
	if f.config.OAuth.RefreshToken != "refresh-2" || f.revision != 3 {
		t.Fatalf("the rotated refresh token is stored without a revision bump: %+v rev %d", f.config.OAuth, f.revision)
	}
}

func TestTwentyConcurrentRunsRefreshExactlyOnce(t *testing.T) {
	var calls atomic.Int32
	srv := tokenServer(t, &calls, 200)
	now := time.Now()
	f := &fakeStore{config: bundle(srv.URL, "access-1", now.Add(10*time.Second)), revision: 1}
	r := f.refresher(srv.Client(), now)
	var wg sync.WaitGroup
	tokens := make([]string, 20)
	for i := range tokens {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tokens[i], _ = r.token(t.Context(), "")
		}()
	}
	wg.Wait()
	for _, tok := range tokens {
		if tok != "access-2" {
			t.Fatalf("token %q", tok)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("%d refreshes, want 1", calls.Load())
	}
}

func TestRefreshWriteIsConditionalOnTheRevisionItRead(t *testing.T) {
	var calls atomic.Int32
	srv := tokenServer(t, &calls, 200)
	now := time.Now()
	f := &fakeStore{config: bundle(srv.URL, "access-1", now.Add(10*time.Second)), revision: 4}
	r := f.refresher(srv.Client(), now)
	r.save = func(_ context.Context, c Config, revision int64) error {
		f.mu.Lock()
		defer f.mu.Unlock()
		if revision != 4 {
			t.Errorf("saved at revision %d, read 4", revision)
		}
		f.revision = 5 // the owner reconnected while the refresh was in flight
		return nil
	}
	if _, err := r.token(t.Context(), ""); err != nil {
		t.Fatal(err)
	}
}

func TestInvalidGrantMarksNeedsReconnect(t *testing.T) {
	var calls atomic.Int32
	srv := tokenServer(t, &calls, 400)
	now := time.Now()
	f := &fakeStore{config: bundle(srv.URL, "access-1", now.Add(-time.Minute)), revision: 1}
	r := f.refresher(srv.Client(), now)
	_, err := r.token(t.Context(), "")
	var nr *NeedsReconnect
	if !errors.As(err, &nr) || nr.Error() != "Notion needs to be reconnected by a workspace owner or admin." || f.expired.Load() != 1 {
		t.Fatalf("%v, expired %d", err, f.expired.Load())
	}
	if _, err = r.token(t.Context(), ""); !errors.As(err, &nr) || calls.Load() != 1 {
		t.Fatalf("a marked server is not refreshed again: %v, %d refreshes", err, calls.Load())
	}
}

func TestExpiredTokenWithoutRefreshTokenNeedsReconnect(t *testing.T) {
	now := time.Now()
	c := bundle("https://as.example.org", "access-1", now.Add(-time.Minute))
	c.OAuth.RefreshToken = ""
	f := &fakeStore{config: c, revision: 1}
	if _, err := f.refresher(http.DefaultClient, now).token(t.Context(), ""); err == nil || f.expired.Load() != 1 {
		t.Fatalf("%v, expired %d", err, f.expired.Load())
	}
}

func TestTransportAddsTheBearerAndRetriesOneUnauthorizedRequest(t *testing.T) {
	var calls atomic.Int32
	as := tokenServer(t, &calls, 200)
	var seen []string
	var mu sync.Mutex
	mcp := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Header.Get("Authorization"))
		mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer access-2" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(mcp.Close)
	now := time.Now()
	f := &fakeStore{config: bundle(as.URL, "access-1", now.Add(time.Hour)), revision: 1}
	client := &http.Client{Transport: oauthTransport{mcp.Client().Transport, f.refresher(as.Client(), now)}}
	res, err := client.Post(mcp.URL, "application/json", bytes.NewReader([]byte("{}")))
	if err != nil || res.StatusCode != 200 {
		t.Fatalf("%v %v", res, err)
	}
	if len(seen) != 2 || seen[0] != "Bearer access-1" || seen[1] != "Bearer access-2" || calls.Load() != 1 {
		t.Fatalf("requests %v, %d refreshes", seen, calls.Load())
	}
}

func TestSecondUnauthorizedAnswerNeedsReconnect(t *testing.T) {
	var calls atomic.Int32
	as := tokenServer(t, &calls, 200)
	mcp := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusUnauthorized) }))
	t.Cleanup(mcp.Close)
	now := time.Now()
	f := &fakeStore{config: bundle(as.URL, "access-1", now.Add(time.Hour)), revision: 1}
	r := f.refresher(as.Client(), now)
	client := &http.Client{Transport: oauthTransport{mcp.Client().Transport, r}}
	_, err := client.Post(mcp.URL, "application/json", bytes.NewReader([]byte("{}")))
	var nr *NeedsReconnect
	if !errors.As(err, &nr) || f.expired.Load() != 1 || calls.Load() != 1 || r.explain(ErrBroker) == ErrBroker {
		t.Fatalf("%v, expired %d, %d refreshes", err, f.expired.Load(), calls.Load())
	}
}

func TestValidateAcceptsOAuthOnlyForAURLWithoutAnAuthorizationHeader(t *testing.T) {
	ok := bundle("https://as.example.org", "a", time.Now())
	if transport, err := Validate("notion", ok); err != nil || transport != "url" {
		t.Fatalf("%q %v", transport, err)
	}
	withHeader := ok
	withHeader.Headers = map[string]string{"authorization": "Bearer x"}
	command := Config{Command: "npx", Args: []string{"-y", "server"}, OAuth: ok.OAuth}
	missing := bundle("https://as.example.org", "", time.Now())
	for name, c := range map[string]Config{"header": withHeader, "command": command, "no token": missing} {
		if _, err := Validate("notion", c); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestSealedOAuthBundleRoundTripsWithoutPlaintext(t *testing.T) {
	ws, id := uuid.New(), uuid.New()
	s := Service{Secrets: &connectors.Client{Secret: bytes.Repeat([]byte{7}, 32)}}
	c := bundle("https://as.example.org", "access-secret", time.Now().Add(time.Hour))
	sealed, err := s.seal(ws, id, c)
	if err != nil || bytes.Contains(sealed, []byte("access-secret")) || bytes.Contains(sealed, []byte("refresh-1")) {
		t.Fatalf("plaintext in storage: %v", err)
	}
	got, err := s.open(ws, id, sealed)
	if err != nil || got.OAuth == nil || got.OAuth.AccessToken != "access-secret" || got.OAuth.RefreshToken != "refresh-1" {
		t.Fatalf("round trip: %+v %v", got, err)
	}
}

func TestSaveFailureAfterOwnerReconnectUsesTheReconnectedToken(t *testing.T) {
	var calls atomic.Int32
	srv := tokenServer(t, &calls, 200)
	now := time.Now()
	f := &fakeStore{config: bundle(srv.URL, "access-1", now.Add(10*time.Second)), revision: 1}
	r := f.refresher(srv.Client(), now)
	var loads int
	r.load = func(context.Context) (Config, int64, bool, error) {
		loads++
		if loads == 1 {
			return f.config, 1, false, nil
		}
		return bundle(srv.URL, "access-owner", now.Add(time.Hour)), 2, false, nil
	}
	r.save = func(context.Context, Config, int64) error { return errors.New("database unavailable") }
	got, err := r.token(t.Context(), "")
	if err != nil || got != "access-owner" || calls.Load() != 1 {
		t.Fatalf("%q %v, %d refreshes", got, err, calls.Load())
	}
}

func TestSaveFailureWithoutANewRevisionIsAnError(t *testing.T) {
	var calls atomic.Int32
	srv := tokenServer(t, &calls, 200)
	now := time.Now()
	f := &fakeStore{config: bundle(srv.URL, "access-1", now.Add(10*time.Second)), revision: 1}
	r := f.refresher(srv.Client(), now)
	r.save = func(context.Context, Config, int64) error { return errors.New("database unavailable") }
	got, err := r.token(t.Context(), "")
	if !errors.Is(err, ErrBroker) || got != "" {
		t.Fatalf("%q %v", got, err)
	}
	var nr *NeedsReconnect
	if errors.As(err, &nr) || f.expired.Load() != 0 {
		t.Fatalf("a transient save failure must not mark the plugin: %v, expired %d", err, f.expired.Load())
	}
}

func TestSaveFailureWithAnExpiringReconnectedTokenIsAnError(t *testing.T) {
	var calls atomic.Int32
	srv := tokenServer(t, &calls, 200)
	now := time.Now()
	f := &fakeStore{config: bundle(srv.URL, "access-1", now.Add(10*time.Second)), revision: 1}
	r := f.refresher(srv.Client(), now)
	var loads int
	r.load = func(context.Context) (Config, int64, bool, error) {
		loads++
		if loads == 1 {
			return f.config, 1, false, nil
		}
		return bundle(srv.URL, "access-owner", now.Add(30*time.Second)), 2, false, nil
	}
	r.save = func(context.Context, Config, int64) error { return errors.New("database unavailable") }
	if got, err := r.token(t.Context(), ""); !errors.Is(err, ErrBroker) || got != "" {
		t.Fatalf("%q %v", got, err)
	}
}

func TestValidateRequiresHTTPSOAuthEndpoints(t *testing.T) {
	for name, mutate := range map[string]func(*OAuthBundle){
		"http token endpoint": func(o *OAuthBundle) { o.TokenEndpoint = "http://as.example.org/token" },
		"relative endpoint":   func(o *OAuthBundle) { o.TokenEndpoint = "/token" },
		"no host":             func(o *OAuthBundle) { o.TokenEndpoint = "https:///token" },
		"http resource":       func(o *OAuthBundle) { o.Resource = "http://mcp.example.org/mcp" },
		"resource no host":    func(o *OAuthBundle) { o.Resource = "https:///mcp" },
	} {
		c := bundle("https://as.example.org", "a", time.Now())
		mutate(c.OAuth)
		if _, err := Validate("notion", c); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	c := bundle("https://as.example.org", "a", time.Now())
	c.OAuth.Resource = ""
	if _, err := Validate("notion", c); err != nil {
		t.Errorf("an empty resource is allowed: %v", err)
	}
}

// rotatingAS accepts each refresh token once: a refresh rotates it and invalidates the one that was sent.
type rotatingAS struct {
	mu      sync.Mutex
	current int
	calls   atomic.Int32
	stale   func() // runs before a stale refresh token is refused
}

func (a *rotatingAS) handler(w http.ResponseWriter, r *http.Request) {
	a.calls.Add(1)
	r.ParseForm()
	a.mu.Lock()
	want := fmt.Sprintf("refresh-%d", a.current)
	if r.PostForm.Get("refresh_token") != want {
		a.mu.Unlock()
		if a.stale != nil {
			a.stale()
		}
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant"})
		return
	}
	a.current++
	n := a.current
	a.mu.Unlock()
	json.NewEncoder(w).Encode(map[string]any{"access_token": fmt.Sprintf("access-%d", n), "refresh_token": fmt.Sprintf("refresh-%d", n), "expires_in": 3600, "token_type": "Bearer"})
}

// Two server processes share the stored bundle but not a mutex. A refreshes first and rotates the refresh token;
// B read the bundle before A saved, so the vendor refuses B's (now old) refresh token. B must pick up A's sign-in
// instead of marking the plugin as needing a reconnect.
func TestRefreshLosingARaceWithAnotherProcessUsesItsRotatedToken(t *testing.T) {
	as := &rotatingAS{current: 1}
	srv := httptest.NewTLSServer(http.HandlerFunc(as.handler))
	t.Cleanup(srv.Close)
	now := time.Now()
	f := &fakeStore{config: bundle(srv.URL, "access-1", now.Add(10*time.Second)), revision: 2}
	a, b := f.refresher(srv.Client(), now), f.refresher(srv.Client(), now)
	if a.mu == b.mu {
		t.Fatal("the two processes must not share a mutex")
	}
	bLoaded, aSaved := make(chan struct{}), make(chan struct{})
	rotated := make(chan struct{})
	var once sync.Once
	baseLoad := b.load
	b.load = func(ctx context.Context) (Config, int64, bool, error) {
		c, rev, rc, err := baseLoad(ctx)
		once.Do(func() { close(bLoaded) })
		return c, rev, rc, err
	}
	baseSave := a.save
	a.save = func(ctx context.Context, c Config, revision int64) error {
		close(rotated)
		<-bLoaded // B read the old bundle before A stored the new one
		err := baseSave(ctx, c, revision)
		close(aSaved)
		return err
	}
	as.stale = func() { <-aSaved } // B's stale refresh is refused after A saved
	var wg sync.WaitGroup
	var ta, tb string
	var ea, eb error
	wg.Add(2)
	go func() { defer wg.Done(); ta, ea = a.token(t.Context(), "") }()
	go func() { defer wg.Done(); <-rotated; tb, eb = b.token(t.Context(), "") }()
	wg.Wait()
	if ea != nil || eb != nil || ta != "access-2" || tb != "access-2" {
		t.Fatalf("A %q %v, B %q %v", ta, ea, tb, eb)
	}
	if f.expired.Load() != 0 || f.reconnect || as.calls.Load() != 2 || f.config.OAuth.RefreshToken != "refresh-2" {
		t.Fatalf("expired %d reconnect %v, %d refreshes, stored %+v", f.expired.Load(), f.reconnect, as.calls.Load(), f.config.OAuth)
	}
}

// If the bundle the other process stored is itself about to expire, the loser refreshes once with its refresh token.
func TestRefreshLosingARaceRefreshesOnceWithTheStoredTokenWhenItIsExpiring(t *testing.T) {
	as := &rotatingAS{current: 2}
	srv := httptest.NewTLSServer(http.HandlerFunc(as.handler))
	t.Cleanup(srv.Close)
	now := time.Now()
	f := &fakeStore{config: bundle(srv.URL, "access-1", now.Add(10*time.Second)), revision: 2} // holds refresh-1, already rotated away
	r := f.refresher(srv.Client(), now)
	as.stale = func() {
		f.mu.Lock()
		c := bundle(srv.URL, "access-2", now.Add(30*time.Second))
		c.OAuth.RefreshToken = "refresh-2"
		f.config = c
		f.mu.Unlock()
	}
	got, err := r.token(t.Context(), "")
	if err != nil || got != "access-3" || f.expired.Load() != 0 || as.calls.Load() != 2 || f.config.OAuth.RefreshToken != "refresh-3" {
		t.Fatalf("%q %v, expired %d, %d refreshes, stored %+v", got, err, f.expired.Load(), as.calls.Load(), f.config.OAuth)
	}
}
