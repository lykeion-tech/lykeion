package auth

import (
	"context"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// IDTokens verifies OpenID Connect identity tokens a phone receives from a
// provider's native sign-in (Google, Apple): RS256 signatures against the
// provider's published keys, the issuer, one of our audiences and expiry.
type IDTokens struct {
	JWKSURL   string
	Issuers   []string
	Audiences []string
	HTTP      *http.Client

	mu      sync.Mutex
	keys    map[string]*rsa.PublicKey
	fetched time.Time
}

// ErrIDToken is any token this verifier refuses.
var ErrIDToken = errors.New("invalid identity token")

// Enabled reports whether any audience is configured; without one no token
// can be accepted.
func (v *IDTokens) Enabled() bool { return v != nil && len(v.Audiences) > 0 }

const (
	keysFresh   = 6 * time.Hour
	keysRetry   = time.Minute
	tokenLeeway = time.Minute
)

// Verify returns the token's claims when it is genuine and meant for us.
func (v *IDTokens) Verify(ctx context.Context, raw string) (jwt.MapClaims, error) {
	if !v.Enabled() {
		return nil, ErrIDToken
	}
	claims := jwt.MapClaims{}
	_, err := jwt.ParseWithClaims(raw, claims, func(t *jwt.Token) (any, error) {
		kid, _ := t.Header["kid"].(string)
		return v.key(ctx, kid)
	}, jwt.WithValidMethods([]string{"RS256"}), jwt.WithExpirationRequired(), jwt.WithIssuedAt(), jwt.WithLeeway(tokenLeeway))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrIDToken, err)
	}
	iss, _ := claims.GetIssuer()
	if !slices.Contains(v.Issuers, iss) {
		return nil, fmt.Errorf("%w: issuer %q", ErrIDToken, iss)
	}
	aud, _ := claims.GetAudience()
	if !slices.ContainsFunc(aud, func(a string) bool { return slices.Contains(v.Audiences, a) }) {
		return nil, fmt.Errorf("%w: audience", ErrIDToken)
	}
	if sub, _ := claims.GetSubject(); sub == "" {
		return nil, fmt.Errorf("%w: subject", ErrIDToken)
	}
	return claims, nil
}

// key finds a signing key by id, refetching the provider's keys when they are
// stale or the id is new (providers rotate keys), at most once a minute.
func (v *IDTokens) key(ctx context.Context, kid string) (*rsa.PublicKey, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if k, ok := v.keys[kid]; ok && time.Since(v.fetched) < keysFresh {
		return k, nil
	}
	if time.Since(v.fetched) >= keysRetry || v.keys == nil {
		if keys, err := v.fetch(ctx); err == nil {
			v.keys, v.fetched = keys, time.Now()
		} else if v.keys == nil {
			return nil, err
		}
	}
	if k, ok := v.keys[kid]; ok {
		return k, nil
	}
	return nil, errors.New("unknown signing key")
}

func (v *IDTokens) fetch(ctx context.Context) (map[string]*rsa.PublicKey, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, v.JWKSURL, nil)
	if err != nil {
		return nil, err
	}
	client := v.HTTP
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("signing keys: status %d", resp.StatusCode)
	}
	var set struct {
		Keys []struct{ Kid, Kty, N, E string } `json:"keys"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&set); err != nil {
		return nil, err
	}
	keys := map[string]*rsa.PublicKey{}
	for _, k := range set.Keys {
		if k.Kty != "RSA" || k.Kid == "" {
			continue
		}
		n, err1 := base64.RawURLEncoding.DecodeString(k.N)
		e, err2 := base64.RawURLEncoding.DecodeString(k.E)
		if err1 != nil || err2 != nil || len(e) == 0 || len(e) > 4 {
			continue
		}
		keys[k.Kid] = &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(new(big.Int).SetBytes(e).Int64())}
	}
	if len(keys) == 0 {
		return nil, errors.New("signing keys: none usable")
	}
	return keys, nil
}

// Provider key sets and issuers.
const (
	GoogleJWKS = "https://www.googleapis.com/oauth2/v3/certs"
	AppleJWKS  = "https://appleid.apple.com/auth/keys"
)

var (
	GoogleIssuers = []string{"https://accounts.google.com", "accounts.google.com"}
	AppleIssuers  = []string{"https://appleid.apple.com"}
)
