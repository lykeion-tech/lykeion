package handler

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"lykeion/server/internal/auth"
)

// providerKeys plays a provider's published signing keys.
type providerKeys struct {
	key *rsa.PrivateKey
	url string
}

func newProviderKeys(t *testing.T) *providerKeys {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{"kid": "k1", "kty": "RSA",
			"n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()),
			"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes())}}})
	}))
	t.Cleanup(srv.Close)
	return &providerKeys{key: key, url: srv.URL}
}

func (p *providerKeys) token(t *testing.T, claims jwt.MapClaims) string {
	t.Helper()
	now := time.Now()
	claims["iat"], claims["exp"] = now.Unix(), now.Add(time.Hour).Unix()
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	tok.Header["kid"] = "k1"
	s, err := tok.SignedString(p.key)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestGoogleNativeSignInAndEmailChanges(t *testing.T) {
	s := newServer(t)
	keys := newProviderKeys(t)
	s.H.GoogleIDTokens = &auth.IDTokens{JWKSURL: keys.url, Issuers: auth.GoogleIssuers, Audiences: []string{"web-client"}}
	signIn := func(claims jwt.MapClaims) (int, string) {
		var out struct{ Token string }
		c := s.call(t, "POST", "/auth/mobile/google/id-token", "", "", map[string]string{"id_token": keys.token(t, claims)}, &out)
		return c, out.Token
	}
	base := func(sub, email string) jwt.MapClaims {
		return jwt.MapClaims{"iss": "https://accounts.google.com", "aud": "web-client", "sub": sub, "email": email, "email_verified": true, "name": "Ada"}
	}
	c, tok := signIn(base("g-1", "Ada@Lab.org"))
	if c != 200 || tok == "" {
		t.Fatal("first sign-in:", c)
	}
	var me struct{ ID, Email string }
	s.call(t, "GET", "/api/me", tok, "", nil, &me)
	first := me.ID
	if me.Email != "ada@lab.org" {
		t.Fatal("email:", me.Email)
	}

	// The same Google account with a new address keeps its Lykeion account and follows the address.
	_, tok = signIn(base("g-1", "ada@newlab.org"))
	s.call(t, "GET", "/api/me", tok, "", nil, &me)
	if me.ID != first || me.Email != "ada@newlab.org" {
		t.Fatal("email change:", me)
	}
	// A new address another account already uses is not taken over.
	s.signIn(t, "taken@lab.org")
	_, tok = signIn(base("g-1", "taken@lab.org"))
	s.call(t, "GET", "/api/me", tok, "", nil, &me)
	if me.ID != first || me.Email != "ada@newlab.org" {
		t.Fatal("collision:", me)
	}
	// An email-code account links to Google by its verified address.
	emailTok := s.signIn(t, "bea@lab.org")
	bea := s.userID(t, emailTok)
	_, tok = signIn(base("g-2", "bea@lab.org"))
	if s.userID(t, tok) != bea {
		t.Fatal("link by email failed")
	}

	unverified := base("g-3", "cy@lab.org")
	unverified["email_verified"] = false
	if c, _ := signIn(unverified); c != 401 {
		t.Fatal("unverified email:", c)
	}
	wrongAud := base("g-3", "cy@lab.org")
	wrongAud["aud"] = "someone-else"
	if c, _ := signIn(wrongAud); c != 401 {
		t.Fatal("wrong audience:", c)
	}
}

func TestAppleSignIn(t *testing.T) {
	s := newServer(t)
	keys := newProviderKeys(t)
	s.H.AppleIDTokens = &auth.IDTokens{JWKSURL: keys.url, Issuers: auth.AppleIssuers, Audiences: []string{"tech.lykeion.mobile"}}
	const nonce = "a-random-nonce-of-enough-length"
	sum := sha256.Sum256([]byte(nonce))
	hashed := hex.EncodeToString(sum[:])
	apple := func(claims jwt.MapClaims, raw string) (int, string) {
		var out struct{ Token string }
		c := s.call(t, "POST", "/auth/mobile/apple", "", "", map[string]string{"identity_token": keys.token(t, claims), "nonce": raw, "name": "Ada Lovelace"}, &out)
		return c, out.Token
	}
	claims := func(email string) jwt.MapClaims {
		c := jwt.MapClaims{"iss": "https://appleid.apple.com", "aud": "tech.lykeion.mobile", "sub": "apple-1", "nonce": hashed}
		if email != "" {
			c["email"] = email
		}
		return c
	}
	// A first sign-in without an email can't create an account.
	if c, _ := apple(jwt.MapClaims{"iss": "https://appleid.apple.com", "aud": "tech.lykeion.mobile", "sub": "apple-0", "nonce": hashed}, nonce); c != 401 {
		t.Fatal("no email:", c)
	}
	c, tok := apple(claims("relay@privaterelay.appleid.com"), nonce)
	if c != 200 {
		t.Fatal("first:", c)
	}
	first := s.userID(t, tok)
	var me struct{ Name string }
	s.call(t, "GET", "/api/me", tok, "", nil, &me)
	if me.Name != "Ada Lovelace" {
		t.Fatal("name:", me.Name)
	}
	// Later sign-ins carry no email and still reach the account.
	if c, tok := apple(claims(""), nonce); c != 200 || s.userID(t, tok) != first {
		t.Fatal("returning:", c)
	}
	// A token with someone else's nonce is refused.
	if c, _ := apple(claims(""), "a-different-nonce-entirely"); c != 401 {
		t.Fatal("nonce:", c)
	}
}

func TestMobileSignInReturnAndAppLinks(t *testing.T) {
	s := googleServer(t, true, "google-subject-return")
	verifier := strings.Repeat("v", 64)
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])

	// A cancelled Google consent goes back to the app with a reason.
	state, c := start(t, s, "?mobile_challenge="+challenge+"&mobile_redirect="+url.QueryEscape("lykeion://auth"))
	req, _ := http.NewRequest(http.MethodGet, s.URL+"/auth/google/callback?"+url.Values{"state": {state}, "error": {"access_denied"}}.Encode(), nil)
	req.AddCookie(c)
	resp, err := noRedirect.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	loc, _ := url.Parse(resp.Header.Get("Location"))
	if resp.StatusCode != http.StatusFound || loc.Scheme != "lykeion" || loc.Query().Get("error") != "cancelled" {
		t.Fatalf("%d %s", resp.StatusCode, resp.Header.Get("Location"))
	}

	// The https return link is allowed only on an https deployment.
	if s.H.mobileRedirectAllowed("http://" + strings.TrimPrefix(s.URL, "http://") + "/auth/app-return") {
		t.Fatal("plain http return link allowed")
	}
	s.H.PublicURL = "https://lab.example"
	if !s.H.mobileRedirectAllowed("https://lab.example/auth/app-return") || s.H.mobileRedirectAllowed("https://evil.example/auth/app-return") {
		t.Fatal("return link allow list")
	}

	get := func(path string) (int, string) {
		resp, err := http.Get(s.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	if c, _ := get("/.well-known/apple-app-site-association"); c != 404 {
		t.Fatal("unconfigured AASA:", c)
	}
	s.H.AppLinks = AppLinks{AppleAppIDs: []string{"TEAM.tech.lykeion.mobile"}, AndroidPackages: []string{"tech.lykeion.mobile"}, AndroidCerts: []string{"AB:CD"}}
	if c, body := get("/.well-known/apple-app-site-association"); c != 200 || !strings.Contains(body, "TEAM.tech.lykeion.mobile") || !strings.Contains(body, "/auth/app-return") {
		t.Fatal("AASA:", c, body)
	}
	if c, body := get("/.well-known/assetlinks.json"); c != 200 || !strings.Contains(body, "AB:CD") {
		t.Fatal("assetlinks:", c, body)
	}
	if c, body := get("/auth/app-return?code=abc%22%3E%3Cscript%3E"); c != 200 || strings.Contains(body, "<script>") || !strings.Contains(body, "lykeion://auth?code=") {
		t.Fatal("return page:", c, body)
	}
}
