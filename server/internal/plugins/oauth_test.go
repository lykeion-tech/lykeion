package plugins

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// vendor is a TLS server that behaves like a remote MCP server plus its authorization server.
type vendor struct {
	*httptest.Server
	registrations  []map[string]any
	tokenForms     []url.Values
	revoked        []url.Values
	s256           bool
	openIDOnly     bool
	noRegistration bool
	refreshError   string
}

func newVendor(t *testing.T) *vendor {
	v := &vendor{s256: true}
	mux := http.NewServeMux()
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="`+v.URL+`/.well-known/oauth-protected-resource"`)
			w.WriteHeader(401)
			return
		}
		w.WriteHeader(200)
	})
	mux.HandleFunc("/.well-known/oauth-protected-resource", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"resource": v.URL + "/mcp", "authorization_servers": []string{v.URL}, "scopes_supported": []string{"read", "write"}})
	})
	meta := func(w http.ResponseWriter, r *http.Request) {
		if v.openIDOnly && strings.Contains(r.URL.Path, "oauth-authorization-server") {
			w.WriteHeader(404)
			return
		}
		methods := []string{"plain"}
		if v.s256 {
			methods = []string{"S256"}
		}
		m := map[string]any{"issuer": v.URL, "authorization_endpoint": v.URL + "/authorize", "token_endpoint": v.URL + "/token", "revocation_endpoint": v.URL + "/revoke",
			"response_types_supported": []string{"code"}, "code_challenge_methods_supported": methods, "token_endpoint_auth_methods_supported": []string{"none"}}
		if !v.noRegistration {
			m["registration_endpoint"] = v.URL + "/register"
		}
		json.NewEncoder(w).Encode(m)
	}
	mux.HandleFunc("/.well-known/oauth-authorization-server", meta)
	mux.HandleFunc("/.well-known/openid-configuration", meta)
	mux.HandleFunc("/register", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		v.registrations = append(v.registrations, body)
		w.WriteHeader(201)
		json.NewEncoder(w).Encode(map[string]any{"client_id": "client-1"})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		v.tokenForms = append(v.tokenForms, r.PostForm)
		if r.PostForm.Get("grant_type") == "refresh_token" && v.refreshError != "" {
			w.WriteHeader(400)
			json.NewEncoder(w).Encode(map[string]any{"error": v.refreshError})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"access_token": "at-1", "refresh_token": "rt-1", "token_type": "Bearer", "expires_in": 3600})
	})
	mux.HandleFunc("/revoke", func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		v.revoked = append(v.revoked, r.PostForm)
	})
	v.Server = httptest.NewTLSServer(mux)
	t.Cleanup(v.Close)
	return v
}

func TestDiscoverFollowsProtectedResourceThenAuthorizationServerMetadata(t *testing.T) {
	v := newVendor(t)
	d, err := Discover(context.Background(), v.Client(), v.URL+"/mcp")
	if err != nil {
		t.Fatal(err)
	}
	if d.TokenEndpoint != v.URL+"/token" || d.RegistrationEndpoint == "" || strings.Join(d.Scopes, " ") != "read write" || d.Resource != v.URL+"/mcp" {
		t.Fatalf("%+v", d)
	}
}

func TestDiscoverFallsBackToOpenIDMetadata(t *testing.T) {
	v := newVendor(t)
	v.openIDOnly = true
	if _, err := Discover(context.Background(), v.Client(), v.URL+"/mcp"); err != nil {
		t.Fatal(err)
	}
}

func TestDiscoverRefusesServersWithoutS256(t *testing.T) {
	v := newVendor(t)
	v.s256 = false
	if _, err := Discover(context.Background(), v.Client(), v.URL+"/mcp"); err != ErrUnsupportedAuthServer {
		t.Fatalf("got %v", err)
	}
}

func TestDiscoverRefusesServersThatNeedNoSignIn(t *testing.T) {
	open := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
	defer open.Close()
	if _, err := Discover(context.Background(), open.Client(), open.URL); err != ErrNotOAuth {
		t.Fatalf("got %v", err)
	}
}

func TestDiscoverRefusesPlainHTTP(t *testing.T) {
	if _, err := Discover(context.Background(), http.DefaultClient, "http://example.com/mcp"); err == nil {
		t.Fatal("http accepted")
	}
}

func TestRegisterSendsLykeionRedirectAndPublicClientMethod(t *testing.T) {
	v := newVendor(t)
	d, _ := Discover(context.Background(), v.Client(), v.URL+"/mcp")
	c, err := Register(context.Background(), v.Client(), d, "https://app.example/api/plugins/oauth/callback")
	if err != nil || c.ID != "client-1" {
		t.Fatalf("%+v %v", c, err)
	}
	body := v.registrations[0]
	if body["client_name"] != "Lykeion" || body["token_endpoint_auth_method"] != "none" || body["redirect_uris"].([]any)[0] != "https://app.example/api/plugins/oauth/callback" {
		t.Fatalf("%v", body)
	}
	v.noRegistration = true
	d, _ = Discover(context.Background(), v.Client(), v.URL+"/mcp")
	if _, err := Register(context.Background(), v.Client(), d, "https://x/cb"); err != ErrRegistrationUnsupported {
		t.Fatalf("got %v", err)
	}
}

func TestPKCEChallengeIsS256OfTheVerifier(t *testing.T) {
	verifier, challenge := NewPKCE()
	if len(verifier) < 43 || Challenge(verifier) != challenge {
		t.Fatal("challenge does not match")
	}
	// RFC 7636 appendix B
	if got := Challenge("dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"); got != "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM" {
		t.Fatal(got)
	}
}

func TestStateRoundTripAndTamper(t *testing.T) {
	secret := []byte("0123456789abcdef0123456789abcdef")
	ws, id := uuid.New(), uuid.New()
	state, err := SignState(secret, ws, id)
	if err != nil {
		t.Fatal(err)
	}
	gotWS, gotID, err := VerifyState(secret, state)
	if err != nil || gotWS != ws || gotID != id {
		t.Fatalf("%v %v %v", gotWS, gotID, err)
	}
	for _, bad := range []string{"", "a.b", state + "x", strings.Replace(state, ".", "A.", 1)} {
		if _, _, err := VerifyState(secret, bad); err != ErrInvalidState {
			t.Fatalf("accepted %q", bad)
		}
	}
	if _, _, err := VerifyState([]byte("another secret another secret!!!"), state); err != ErrInvalidState {
		t.Fatal("accepted a state signed with another secret")
	}
}

func TestAuthorizeURLCarriesPKCEResourceAndGoogleOfflineAccess(t *testing.T) {
	u := AuthorizeURL(AuthorizeParams{Endpoint: "https://as.example/authorize", ClientID: "c", RedirectURI: "https://app/cb", Scope: "read write", State: "s", Challenge: "ch", Resource: "https://mcp.example/mcp"})
	q, _ := url.Parse(u)
	for k, want := range map[string]string{"response_type": "code", "client_id": "c", "code_challenge": "ch", "code_challenge_method": "S256", "resource": "https://mcp.example/mcp", "scope": "read write", "state": "s"} {
		if q.Query().Get(k) != want {
			t.Fatalf("%s=%q", k, q.Query().Get(k))
		}
	}
	if q.Query().Get("access_type") != "" {
		t.Fatal("offline access only for Google")
	}
	g, _ := url.Parse(AuthorizeURL(AuthorizeParams{Endpoint: "https://as.example/authorize", Google: true}))
	if g.Query().Get("access_type") != "offline" || g.Query().Get("prompt") != "consent" {
		t.Fatal("Google needs access_type=offline and prompt=consent")
	}
	if _, ok := g.Query()["scope"]; ok {
		t.Fatal("no scope parameter when none is known")
	}
}

func TestExchangeRefreshAndRevoke(t *testing.T) {
	v := newVendor(t)
	ctx := context.Background()
	d, _ := Discover(ctx, v.Client(), v.URL+"/mcp")
	c := Client{ID: "client-1"}
	tok, err := Exchange(ctx, v.Client(), d, c, "code-1", "verifier-1", "https://app/cb")
	if err != nil || tok.AccessToken != "at-1" || tok.RefreshToken != "rt-1" {
		t.Fatalf("%+v %v", tok, err)
	}
	f := v.tokenForms[0]
	if f.Get("grant_type") != "authorization_code" || f.Get("code_verifier") != "verifier-1" || f.Get("resource") != v.URL+"/mcp" || f.Get("client_id") != "client-1" {
		t.Fatalf("%v", f)
	}
	if _, err := Refresh(ctx, v.Client(), d.TokenEndpoint, d.Resource, c, "rt-1"); err != nil {
		t.Fatal(err)
	}
	v.refreshError = "invalid_grant"
	if _, err := Refresh(ctx, v.Client(), d.TokenEndpoint, d.Resource, c, "rt-1"); err != ErrInvalidGrant {
		t.Fatalf("got %v", err)
	}
	if err := Revoke(ctx, v.Client(), d.RevocationEndpoint, c, "rt-1", "refresh_token"); err != nil || v.revoked[0].Get("token") != "rt-1" || v.revoked[0].Get("token_type_hint") != "refresh_token" {
		t.Fatalf("%v %v", err, v.revoked)
	}
}
