package auth

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// TestKeys serves a JWKS for one key and signs tokens with it.
type TestKeys struct {
	Key    *rsa.PrivateKey
	Server *httptest.Server
}

func NewTestKeys(t *testing.T) *TestKeys {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	k := &TestKeys{Key: key}
	k.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
			"kid": "k1", "kty": "RSA",
			"n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()),
			"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes()),
		}}})
	}))
	t.Cleanup(k.Server.Close)
	return k
}

func (k *TestKeys) Sign(t *testing.T, claims jwt.MapClaims, kid string) string {
	t.Helper()
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	tok.Header["kid"] = kid
	s, err := tok.SignedString(k.Key)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestIDTokensVerify(t *testing.T) {
	k := NewTestKeys(t)
	v := &IDTokens{JWKSURL: k.Server.URL, Issuers: []string{"https://issuer"}, Audiences: []string{"app"}}
	now := time.Now()
	good := jwt.MapClaims{"iss": "https://issuer", "aud": "app", "sub": "s1", "iat": now.Unix(), "exp": now.Add(time.Hour).Unix()}
	if c, err := v.Verify(context.Background(), k.Sign(t, good, "k1")); err != nil || c["sub"] != "s1" {
		t.Fatal(c, err)
	}
	cases := map[string]jwt.MapClaims{
		"wrong audience": {"iss": "https://issuer", "aud": "other", "sub": "s1", "exp": now.Add(time.Hour).Unix()},
		"wrong issuer":   {"iss": "https://evil", "aud": "app", "sub": "s1", "exp": now.Add(time.Hour).Unix()},
		"expired":        {"iss": "https://issuer", "aud": "app", "sub": "s1", "exp": now.Add(-time.Hour).Unix()},
		"no expiry":      {"iss": "https://issuer", "aud": "app", "sub": "s1"},
		"no subject":     {"iss": "https://issuer", "aud": "app", "exp": now.Add(time.Hour).Unix()},
	}
	for name, claims := range cases {
		if _, err := v.Verify(context.Background(), k.Sign(t, claims, "k1")); !errors.Is(err, ErrIDToken) {
			t.Fatalf("%s accepted: %v", name, err)
		}
	}
	if _, err := v.Verify(context.Background(), k.Sign(t, good, "unknown")); err == nil {
		t.Fatal("unknown key accepted")
	}
	other, _ := rsa.GenerateKey(rand.Reader, 2048)
	forged := jwt.NewWithClaims(jwt.SigningMethodRS256, good)
	forged.Header["kid"] = "k1"
	raw, _ := forged.SignedString(other)
	if _, err := v.Verify(context.Background(), raw); err == nil {
		t.Fatal("forged signature accepted")
	}
	none, _ := jwt.NewWithClaims(jwt.SigningMethodNone, good).SignedString(jwt.UnsafeAllowNoneSignatureType)
	if _, err := v.Verify(context.Background(), none); err == nil {
		t.Fatal("unsigned token accepted")
	}
	if (&IDTokens{}).Enabled() {
		t.Fatal("verifier without audiences is enabled")
	}
}
