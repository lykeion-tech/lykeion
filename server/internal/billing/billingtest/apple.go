package billingtest

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const (
	AppleKeyID    = "KEYID12345"
	AppleIssuerID = "11111111-2222-3333-4444-555555555555"
)

// AppleSub is one subscription as Apple would describe it. Status is Apple's
// own number: 1 active, 2 expired, 3 billing retry, 4 grace, 5 revoked.
type AppleSub struct {
	Product, Token, Bundle string
	Status                 int
	Expires                time.Time
	AutoRenew, Sandbox     bool
}

// Apple is a small App Store Server API: a production and a sandbox server
// holding the same subscriptions, split by AppleSub.Sandbox.
type Apple struct {
	Production, Sandbox string
	Key                 *ecdsa.PrivateKey
	// Roots holds the root that signs notifications, for billing.Apple.Roots.
	Roots *x509.CertPool

	signer, forger chain

	mu       sync.Mutex
	subs     map[string]*AppleSub
	requests []string
	down     bool
	n        int
}

func NewApple(t *testing.T) *Apple {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	f := &Apple{Key: key, subs: map[string]*AppleSub{}, n: 999}
	f.Roots, f.signer = newChain(t)
	_, f.forger = newChain(t)
	serve := func(name string, sandbox bool) string {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.requests = append(f.requests, name+" "+r.URL.Path)
			f.serve(w, r, sandbox)
		}))
		t.Cleanup(srv.Close)
		return srv.URL
	}
	f.Production, f.Sandbox = serve("production", false), serve("sandbox", true)
	return f
}

// Subscribe starts an active subscription that renews and ends in 30 days.
func (f *Apple) Subscribe(product, token string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.n++
	original := fmt.Sprint(f.n)
	f.subs[original] = &AppleSub{Product: product, Token: token, Bundle: "tech.lykeion.mobile", Status: 1, Expires: time.Now().Add(30 * 24 * time.Hour), AutoRenew: true}
	return original
}

func (f *Apple) Change(original string, fn func(*AppleSub)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(f.subs[original])
}

// Forget makes Apple answer that it doesn't know the subscription.
func (f *Apple) Forget(original string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.subs, original)
}

func (f *Apple) SetDown(down bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.down = down
}

// Requests returns what was asked since the last call, like
// "production /inApps/v1/subscriptions/1000".
func (f *Apple) Requests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	r := f.requests
	f.requests = nil
	return r
}

// Notification is a version 2 notification body for the subscription, signed
// like Apple's.
func (f *Apple) Notification(original string) []byte { return f.notification(original, f.signer) }

// Forged is Notification signed by a chain that doesn't lead to Roots.
func (f *Apple) Forged(original string) []byte { return f.notification(original, f.forger) }

func (f *Apple) notification(original string, by chain) []byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := f.subs[original]
	t := jwt.NewWithClaims(jwt.SigningMethodES256, jwt.MapClaims{"notificationType": "DID_RENEW", "data": map[string]any{
		"bundleId": s.Bundle, "environment": environment(s), "signedTransactionInfo": f.transaction(original, s),
	}})
	t.Header["x5c"] = by.x5c
	payload, err := t.SignedString(by.key)
	if err != nil {
		panic(err)
	}
	out, _ := json.Marshal(map[string]string{"signedPayload": payload})
	return out
}

// chain is a leaf key and its x5c: leaf, intermediate, root, marked the way
// Apple marks the certificates that sign App Store data.
type chain struct {
	key *ecdsa.PrivateKey
	x5c []string
}

func newChain(t *testing.T) (*x509.CertPool, chain) {
	t.Helper()
	marked := func(oid asn1.ObjectIdentifier) []pkix.Extension {
		return []pkix.Extension{{Id: oid, Value: []byte{5, 0}}}
	}
	var c chain
	var parent *x509.Certificate
	var parentKey *ecdsa.PrivateKey
	pool := x509.NewCertPool()
	for i, ext := range [][]pkix.Extension{nil, marked(asn1.ObjectIdentifier{1, 2, 840, 113635, 100, 6, 2, 1}), marked(asn1.ObjectIdentifier{1, 2, 840, 113635, 100, 6, 11, 1})} {
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		tmpl := &x509.Certificate{SerialNumber: big.NewInt(int64(i + 1)), Subject: pkix.Name{CommonName: fmt.Sprint("test ", i)},
			NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), ExtraExtensions: ext,
			BasicConstraintsValid: true, IsCA: i < 2, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature}
		if parent == nil {
			parent, parentKey = tmpl, key
		}
		der, err := x509.CreateCertificate(rand.Reader, tmpl, parent, &key.PublicKey, parentKey)
		if err != nil {
			t.Fatal(err)
		}
		cert, _ := x509.ParseCertificate(der)
		if i == 0 {
			pool.AddCert(cert)
		}
		c.x5c = append([]string{base64.StdEncoding.EncodeToString(der)}, c.x5c...)
		parent, parentKey, c.key = cert, key, key
	}
	return pool, c
}

func environment(s *AppleSub) string {
	if s.Sandbox {
		return "Sandbox"
	}
	return "Production"
}

func (f *Apple) sign(claims jwt.MapClaims) string {
	t := jwt.NewWithClaims(jwt.SigningMethodES256, claims)
	s, err := t.SignedString(f.Key)
	if err != nil {
		panic(err)
	}
	return s
}

func (f *Apple) transaction(original string, s *AppleSub) string {
	return f.sign(jwt.MapClaims{
		"originalTransactionId": original, "transactionId": original, "bundleId": s.Bundle, "productId": s.Product,
		"expiresDate": s.Expires.UnixMilli(), "appAccountToken": s.Token, "environment": environment(s),
	})
}

func (f *Apple) serve(w http.ResponseWriter, r *http.Request, sandbox bool) {
	fail := func(status, code int, message string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]any{"errorCode": code, "errorMessage": message})
	}
	token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	parsed, err := jwt.Parse(token, func(*jwt.Token) (any, error) { return &f.Key.PublicKey, nil },
		jwt.WithValidMethods([]string{"ES256"}), jwt.WithExpirationRequired(),
		jwt.WithIssuer(AppleIssuerID), jwt.WithAudience("appstoreconnect-v1"))
	if err != nil || parsed.Header["kid"] != AppleKeyID {
		fail(401, 4010001, "Unauthorized")
		return
	}
	claims := parsed.Claims.(jwt.MapClaims)
	if exp, _ := claims.GetExpirationTime(); claims["bid"] != "tech.lykeion.mobile" || exp == nil || time.Until(exp.Time) > time.Hour {
		fail(401, 4010001, "Unauthorized")
		return
	}
	if f.down {
		fail(500, 5000000, "General internal error.")
		return
	}
	id, ok := strings.CutPrefix(r.URL.Path, "/inApps/v1/subscriptions/")
	s := f.subs[id]
	if !ok || s == nil || s.Sandbox != sandbox {
		fail(404, 4040010, "Transaction id not found.")
		return
	}
	renewal := 0
	if s.AutoRenew {
		renewal = 1
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"environment": environment(s), "bundleId": s.Bundle, "appAppleId": 1,
		"data": []any{map[string]any{"subscriptionGroupIdentifier": "1", "lastTransactions": []any{map[string]any{
			"status": s.Status, "originalTransactionId": id,
			"signedTransactionInfo": f.transaction(id, s),
			"signedRenewalInfo":     f.sign(jwt.MapClaims{"autoRenewStatus": renewal, "productId": s.Product}),
		}}}},
	})
}
