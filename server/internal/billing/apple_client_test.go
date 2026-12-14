package billing

import (
	"bytes"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"lykeion/server/internal/billing/billingtest"
	"lykeion/server/internal/plan"
)

func newApple(t *testing.T) (*Apple, *billingtest.Apple) {
	f := billingtest.NewApple(t)
	return &Apple{Key: f.Key, KeyID: billingtest.AppleKeyID, IssuerID: billingtest.AppleIssuerID, Production: f.Production, Sandbox: f.Sandbox, AllowSandbox: true, Roots: f.Roots}, f
}

const labYearly = "tech.lykeion.mobile.lab.yearly"

func TestAppleStatuses(t *testing.T) {
	a, f := newApple(t)
	token := uuid.New()
	for status, want := range map[int]string{1: "active", 2: "canceled", 3: "past_due", 4: "past_due", 5: "canceled"} {
		id := f.Subscribe(labYearly, strings.ToUpper(token.String()))
		var expires time.Time
		f.Change(id, func(s *billingtest.AppleSub) { s.Status = status; expires = s.Expires })
		got, err := a.subscription(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		if got.Status != want || got.Original != id || got.Workspace != token || got.Price != (Price{plan.Lab, "year"}) ||
			!got.AutoRenew || got.Sandbox || got.Expires == nil || !got.Expires.Equal(expires.Truncate(time.Millisecond)) {
			t.Errorf("status %d: %+v", status, got)
		}
	}
}

func TestAppleFallsBackToSandbox(t *testing.T) {
	a, f := newApple(t)
	id := f.Subscribe(labYearly, "")
	f.Change(id, func(s *billingtest.AppleSub) { s.Sandbox = true })
	f.Requests()
	got, err := a.subscription(t.Context(), id)
	if err != nil || !got.Sandbox || got.Workspace != uuid.Nil {
		t.Fatalf("%+v %v", got, err)
	}
	if r := f.Requests(); len(r) != 2 || !strings.HasPrefix(r[0], "production ") || !strings.HasPrefix(r[1], "sandbox ") {
		t.Errorf("requests %v", r)
	}
	if _, err := a.subscription(t.Context(), "5"); !errors.Is(err, ErrAppleUnknown) {
		t.Errorf("unknown: %v", err)
	}

	// Production without APPLE_IAP_SANDBOX=allow never asks the sandbox.
	a.AllowSandbox = false
	f.Requests()
	if _, err := a.subscription(t.Context(), id); !errors.Is(err, ErrAppleUnknown) {
		t.Errorf("sandbox not allowed: %v", err)
	}
	if r := f.Requests(); len(r) != 1 || !strings.HasPrefix(r[0], "production ") {
		t.Errorf("requests %v", r)
	}
}

// Before launch Apple's production API answers 401; the sandbox still counts.
func TestAppleSandboxWhenProductionRefuses(t *testing.T) {
	a, f := newApple(t)
	id := f.Subscribe(labYearly, "")
	f.Change(id, func(s *billingtest.AppleSub) { s.Sandbox = true })
	refuses := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(401) }))
	t.Cleanup(refuses.Close)
	a.Production = refuses.URL
	if got, err := a.subscription(t.Context(), id); err != nil || !got.Sandbox {
		t.Fatalf("%+v %v", got, err)
	}
	a.AllowSandbox = false
	if _, err := a.subscription(t.Context(), id); !errors.Is(err, ErrAppleUnavailable) {
		t.Errorf("sandbox not allowed: %v", err)
	}
}

// A production 401 says nothing about a production purchase: the sandbox's 404
// must stay transient, or callers release paying labs' plans.
func TestAppleProductionRefusedSandboxUnknown(t *testing.T) {
	a, f := newApple(t)
	id := f.Subscribe(labYearly, "")
	refuses := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(401) }))
	t.Cleanup(refuses.Close)
	a.Production = refuses.URL
	_, err := a.subscription(t.Context(), id)
	if !errors.Is(err, ErrAppleUnavailable) || errors.Is(err, ErrAppleUnknown) {
		t.Errorf("want unavailable, got %v", err)
	}
}

// Notifications must come from Apple's root. The real one is built in.
func TestAppleRoot(t *testing.T) {
	a, f := newApple(t)
	id := f.Subscribe(labYearly, "")
	if _, err := a.notified(f.Notification(id)); err != nil {
		t.Errorf("test root: %v", err)
	}
	a.Roots = nil
	if _, err := a.notified(f.Notification(id)); err == nil {
		t.Error("Apple's root accepted a test chain")
	}
	if len(appleRoots.Subjects()) != 1 { //nolint:staticcheck // only counts
		t.Error("no Apple root")
	}
}

func TestAppleRefusesOddTransactions(t *testing.T) {
	a, f := newApple(t)
	for _, id := range []string{"", "../1", "1/2", "abc", strings.Repeat("1", 40)} {
		if _, err := a.subscription(t.Context(), id); !errors.Is(err, ErrAppleUnknown) {
			t.Errorf("%q: %v", id, err)
		}
	}
	if r := f.Requests(); len(r) != 0 {
		t.Errorf("requests %v", r)
	}
}

func TestAppleOtherBundle(t *testing.T) {
	a, f := newApple(t)
	id := f.Subscribe(labYearly, "")
	f.Change(id, func(s *billingtest.AppleSub) { s.Bundle = "com.else" })
	if _, err := a.subscription(t.Context(), id); !errors.Is(err, ErrAppleUnknown) {
		t.Errorf("got %v", err)
	}
}

func TestAppleUnknownProduct(t *testing.T) {
	a, f := newApple(t)
	got, err := a.subscription(t.Context(), f.Subscribe("tech.lykeion.mobile.other", ""))
	if err != nil || got.Price != (Price{}) {
		t.Errorf("%+v %v", got, err)
	}
}

func TestAppleDown(t *testing.T) {
	a, f := newApple(t)
	id := f.Subscribe(labYearly, "")
	f.SetDown(true)
	f.Requests()
	old := slog.Default()
	slog.SetDefault(slog.New(slog.DiscardHandler))
	t.Cleanup(func() { slog.SetDefault(old) })
	if _, err := a.subscription(t.Context(), id); !errors.Is(err, ErrAppleUnavailable) {
		t.Errorf("got %v", err)
	}
	if r := f.Requests(); len(r) != 1 || !strings.HasPrefix(r[0], "production ") {
		t.Errorf("requests %v", r)
	}
}

func TestAppleSecretsStayOutOfLogs(t *testing.T) {
	a, f := newApple(t)
	id := f.Subscribe(labYearly, "")
	a.KeyID = "other" // the fake refuses it
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	if _, err := a.subscription(t.Context(), id); !errors.Is(err, ErrAppleUnavailable) {
		t.Fatalf("got %v", err)
	}
	der, _ := x509.MarshalPKCS8PrivateKey(a.Key)
	for _, secret := range []string{"eyJ", "Bearer", base64.StdEncoding.EncodeToString(der), a.Key.D.Text(16)} {
		if strings.Contains(logs.String(), secret) {
			t.Errorf("logs hold %q", secret)
		}
	}
	if logs.Len() == 0 {
		t.Error("nothing logged")
	}
}

func TestParseAppleKey(t *testing.T) {
	_, f := newApple(t)
	der, _ := x509.MarshalPKCS8PrivateKey(f.Key)
	encoded := base64.StdEncoding.EncodeToString(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	if k, err := ParseAppleKey(encoded); err != nil || !k.Equal(f.Key) {
		t.Errorf("%v", err)
	}
	if _, err := ParseAppleKey("nope"); err == nil {
		t.Error("accepted junk")
	}
}
