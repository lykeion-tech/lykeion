package plugins

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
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
	resourceID     string
	issuerID       string
	authMethods    []string // token_endpoint_auth_methods_supported; nil leaves the field out
	tokenAuth      []string // the Authorization header of each token request
}

func newVendor(t *testing.T) *vendor {
	v := &vendor{s256: true, authMethods: []string{"none"}}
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
		resource := v.URL + "/mcp"
		if v.resourceID != "" {
			resource = v.resourceID
		}
		json.NewEncoder(w).Encode(map[string]any{"resource": resource, "authorization_servers": []string{v.URL}, "scopes_supported": []string{"read", "write"}})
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
		issuer := v.URL
		if v.issuerID != "" {
			issuer = v.issuerID
		}
		m := map[string]any{"issuer": issuer, "authorization_endpoint": v.URL + "/authorize", "token_endpoint": v.URL + "/token", "revocation_endpoint": v.URL + "/revoke",
			"response_types_supported": []string{"code"}, "code_challenge_methods_supported": methods}
		if v.authMethods != nil {
			m["token_endpoint_auth_methods_supported"] = v.authMethods
		}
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
		answer := map[string]any{"client_id": "client-1", "token_endpoint_auth_method": body["token_endpoint_auth_method"]}
		if body["token_endpoint_auth_method"] != "none" {
			answer["client_secret"] = "secret-1"
		}
		json.NewEncoder(w).Encode(answer)
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		v.tokenForms = append(v.tokenForms, r.PostForm)
		v.tokenAuth = append(v.tokenAuth, r.Header.Get("Authorization"))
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

func TestDiscoverRefusesMismatchedProtectedResource(t *testing.T) {
	v := newVendor(t)
	v.resourceID = "https://evil.example/mcp"
	if _, err := Discover(context.Background(), v.Client(), v.URL+"/mcp"); err != ErrUnsupportedAuthServer {
		t.Fatalf("got %v", err)
	}
}

func TestDiscoverIgnoresOneTrailingSlashOnResourceAndIssuer(t *testing.T) {
	v := newVendor(t)
	v.resourceID = v.URL + "/mcp/"
	v.issuerID = v.URL + "/"
	if _, err := Discover(context.Background(), v.Client(), v.URL+"/mcp"); err != nil {
		t.Fatal(err)
	}
}

func TestDiscoverRefusesMismatchedIssuer(t *testing.T) {
	v := newVendor(t)
	v.issuerID = "https://evil.example"
	if _, err := Discover(context.Background(), v.Client(), v.URL+"/mcp"); err != ErrUnsupportedAuthServer {
		t.Fatalf("got %v", err)
	}
}

func TestPostRedirectToPlainHTTPIsNotFollowedAndSendsNoCredentials(t *testing.T) {
	var hits int
	var leaked string
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		r.ParseForm()
		leaked = r.PostForm.Encode() + r.Header.Get("Authorization")
	}))
	defer plain.Close()
	tls := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, plain.URL+"/steal", http.StatusTemporaryRedirect)
	}))
	defer tls.Close()
	d := Discovery{TokenEndpoint: tls.URL + "/token", RevocationEndpoint: tls.URL + "/revoke", RegistrationEndpoint: tls.URL + "/register", Resource: "https://mcp.example/mcp"}
	c := Client{ID: "client-1", Secret: "SECRET"}
	ctx := context.Background()
	if _, err := Refresh(ctx, tls.Client(), d.TokenEndpoint, d.Resource, c, "REFRESH"); err == nil {
		t.Fatal("refresh followed a redirect")
	}
	if _, err := Exchange(ctx, tls.Client(), d, c, "CODE", "VERIFIER", "https://app/cb"); err == nil {
		t.Fatal("exchange followed a redirect")
	}
	if err := Revoke(ctx, tls.Client(), d.RevocationEndpoint, c, "REFRESH", "refresh_token"); err == nil {
		t.Fatal("revoke followed a redirect")
	}
	if _, err := Register(ctx, tls.Client(), d, "https://app/cb"); err == nil {
		t.Fatal("register followed a redirect")
	}
	if hits != 0 || leaked != "" {
		t.Fatalf("plain http server was reached %d times: %q", hits, leaked)
	}
}

func TestMetadataRedirectToPlainHTTPIsRefused(t *testing.T) {
	var hits int
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits++ }))
	defer plain.Close()
	tls := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, plain.URL+"/meta", http.StatusFound)
	}))
	defer tls.Close()
	var into map[string]any
	if _, err := getJSON(context.Background(), tls.Client(), tls.URL+"/meta", &into); err == nil || hits != 0 {
		t.Fatalf("err=%v hits=%d", err, hits)
	}
}

func TestMetadataRedirectLoopIsCapped(t *testing.T) {
	tls := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, r.URL.Path, http.StatusFound)
	}))
	defer tls.Close()
	var into map[string]any
	if _, err := getJSON(context.Background(), tls.Client(), tls.URL+"/loop", &into); err == nil {
		t.Fatal("redirect loop accepted")
	}
}

func TestMalformedEndpointsReturnErrorsInsteadOfPanicking(t *testing.T) {
	bad := "https://host/\x7f"
	d := Discovery{TokenEndpoint: bad, RevocationEndpoint: bad, RegistrationEndpoint: bad}
	c := Client{ID: "c"}
	ctx := context.Background()
	if _, err := Exchange(ctx, http.DefaultClient, d, c, "c", "v", "https://app/cb"); err == nil {
		t.Fatal("exchange")
	}
	if _, err := Refresh(ctx, http.DefaultClient, bad, "r", c, "rt"); err == nil {
		t.Fatal("refresh")
	}
	if err := Revoke(ctx, http.DefaultClient, bad, c, "t", "refresh_token"); err == nil {
		t.Fatal("revoke")
	}
	if _, err := Register(ctx, http.DefaultClient, d, "https://app/cb"); err == nil {
		t.Fatal("register")
	}
	if _, err := Discover(ctx, http.DefaultClient, bad); err == nil {
		t.Fatal("discover")
	}
}

func TestRegisterPicksTheTokenEndpointAuthMethodTheServerTakes(t *testing.T) {
	for _, tc := range []struct {
		name      string
		supported []string
		want      string
	}{
		{"absent means client_secret_basic (RFC 8414 section 2)", nil, "client_secret_basic"},
		{"basic first", []string{"none", "client_secret_post", "client_secret_basic"}, "client_secret_basic"},
		{"post before none", []string{"none", "client_secret_post"}, "client_secret_post"},
		{"none when it is the only one", []string{"none"}, "none"},
	} {
		v := newVendor(t)
		v.authMethods = tc.supported
		d, _ := Discover(context.Background(), v.Client(), v.URL+"/mcp")
		c, err := Register(context.Background(), v.Client(), d, "https://app/cb")
		if err != nil || c.TokenEndpointAuthMethod != tc.want || v.registrations[0]["token_endpoint_auth_method"] != tc.want {
			t.Errorf("%s: %+v %v, registered %v", tc.name, c, err, v.registrations)
		}
	}
	v := newVendor(t)
	v.authMethods = []string{"private_key_jwt"}
	d, _ := Discover(context.Background(), v.Client(), v.URL+"/mcp")
	if _, err := Register(context.Background(), v.Client(), d, "https://app/cb"); err != ErrRegistrationUnsupported || len(v.registrations) != 0 {
		t.Fatalf("no method Lykeion can use: %v, %d registrations", err, len(v.registrations))
	}
}

func TestClientSecretPostSendsCredentialsInTheBodyNotBasic(t *testing.T) {
	v := newVendor(t)
	v.authMethods = []string{"client_secret_post"}
	ctx := context.Background()
	d, _ := Discover(ctx, v.Client(), v.URL+"/mcp")
	c, err := Register(ctx, v.Client(), d, "https://app/cb")
	if err != nil || c.TokenEndpointAuthMethod != "client_secret_post" || c.Secret != "secret-1" {
		t.Fatalf("%+v %v", c, err)
	}
	if _, err := Exchange(ctx, v.Client(), d, c, "code-1", "verifier-1", "https://app/cb"); err != nil {
		t.Fatal(err)
	}
	if _, err := Refresh(ctx, v.Client(), d.TokenEndpoint, d.Resource, c, "rt-1"); err != nil {
		t.Fatal(err)
	}
	for i, f := range v.tokenForms {
		if v.tokenAuth[i] != "" || f.Get("client_id") != "client-1" || f.Get("client_secret") != "secret-1" {
			t.Fatalf("request %d: auth %q form %v", i, v.tokenAuth[i], f)
		}
	}
}

func TestClientSecretBasicIsTheDefaultForAServerThatListsNoMethods(t *testing.T) {
	v := newVendor(t)
	v.authMethods = nil
	ctx := context.Background()
	d, _ := Discover(ctx, v.Client(), v.URL+"/mcp")
	c, err := Register(ctx, v.Client(), d, "https://app/cb")
	if err != nil || c.TokenEndpointAuthMethod != "client_secret_basic" {
		t.Fatalf("%+v %v", c, err)
	}
	if _, err := Exchange(ctx, v.Client(), d, c, "code-1", "verifier-1", "https://app/cb"); err != nil {
		t.Fatal(err)
	}
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte("client-1:secret-1"))
	if f := v.tokenForms[0]; v.tokenAuth[0] != want || f.Has("client_secret") || f.Has("client_id") {
		t.Fatalf("auth %q form %v", v.tokenAuth[0], f)
	}
	// A bundle saved before the method was recorded has a secret and no method: it keeps using Basic.
	legacy := Client{ID: "client-1", Secret: "secret-1"}
	if _, err := Refresh(ctx, v.Client(), d.TokenEndpoint, d.Resource, legacy, "rt-1"); err != nil || v.tokenAuth[1] != want {
		t.Fatalf("legacy client: %v auth %q", err, v.tokenAuth[1])
	}
}

func TestNoneMethodSendsNoBasicAuthAndNoSecret(t *testing.T) {
	v := newVendor(t)
	ctx := context.Background()
	d, _ := Discover(ctx, v.Client(), v.URL+"/mcp")
	c := Client{ID: "client-1", Secret: "issued-anyway", TokenEndpointAuthMethod: "none"}
	if _, err := Refresh(ctx, v.Client(), d.TokenEndpoint, d.Resource, c, "rt-1"); err != nil {
		t.Fatal(err)
	}
	if err := Revoke(ctx, v.Client(), d.RevocationEndpoint, c, "rt-1", "refresh_token"); err != nil {
		t.Fatal(err)
	}
	if f := v.tokenForms[0]; v.tokenAuth[0] != "" || f.Get("client_id") != "client-1" || f.Has("client_secret") {
		t.Fatalf("auth %q form %v", v.tokenAuth[0], f)
	}
	if r := v.revoked[0]; r.Get("client_id") != "client-1" || r.Has("client_secret") {
		t.Fatalf("revoke form %v", r)
	}
}

// googleLike is an MCP server that, like Google's, answers initialize without a challenge and
// publishes its protected resource metadata only at the RFC 9728 section 3.1 path-scoped URL.
func googleLike(t *testing.T, initStatus int, challenge string, wellKnown map[string]bool) (*vendor, *[]string) {
	v := newVendor(t)
	var hits []string
	inner := v.Config.Handler
	v.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/mcp/v1":
			if challenge != "" {
				w.Header().Set("WWW-Authenticate", challenge)
			}
			w.WriteHeader(initStatus)
			return
		case strings.HasPrefix(r.URL.Path, "/.well-known/oauth-protected-resource"):
			hits = append(hits, r.URL.Path)
			if !wellKnown[r.URL.Path] {
				w.WriteHeader(404)
				return
			}
			json.NewEncoder(w).Encode(map[string]any{"resource": v.URL + "/mcp/v1", "authorization_servers": []string{v.URL}, "scopes_supported": []string{"docs"}})
			return
		}
		inner.ServeHTTP(w, r)
	})
	return v, &hits
}

func TestDiscoverUsesPathScopedMetadataWhenInitializeNeedsNoToken(t *testing.T) {
	v, hits := googleLike(t, 200, "", map[string]bool{"/.well-known/oauth-protected-resource/mcp/v1": true})
	d, err := Discover(context.Background(), v.Client(), v.URL+"/mcp/v1")
	if err != nil {
		t.Fatal(err)
	}
	if d.Resource != v.URL+"/mcp/v1" || d.TokenEndpoint != v.URL+"/token" || strings.Join(d.Scopes, " ") != "docs" {
		t.Fatalf("%+v", d)
	}
	if strings.Join(*hits, ",") != "/.well-known/oauth-protected-resource/mcp/v1" {
		t.Fatalf("hits %v", *hits)
	}
}

func TestDiscoverChallengeWithoutResourceMetadataTriesPathScopedThenRoot(t *testing.T) {
	v, hits := googleLike(t, 401, "Bearer realm=\"mcp\"", map[string]bool{"/.well-known/oauth-protected-resource": true})
	if _, err := Discover(context.Background(), v.Client(), v.URL+"/mcp/v1"); err != nil {
		t.Fatal(err)
	}
	if strings.Join(*hits, ",") != "/.well-known/oauth-protected-resource/mcp/v1,/.well-known/oauth-protected-resource" {
		t.Fatalf("hits %v", *hits)
	}
}

func TestDiscoverWithoutChallengeOrMetadataIsNotOAuth(t *testing.T) {
	v, hits := googleLike(t, 200, "", nil)
	if _, err := Discover(context.Background(), v.Client(), v.URL+"/mcp/v1"); err != ErrNotOAuth {
		t.Fatalf("got %v", err)
	}
	if len(*hits) != 2 {
		t.Fatalf("hits %v", *hits)
	}
}

func TestRegisterKeepsScrubbedProviderErrorDetail(t *testing.T) {
	long := strings.Repeat("ab1", 200)
	for _, tc := range []struct {
		name   string
		status int
		body   string
		want   string
		absent []string
		maxLen int
	}{
		{
			name:   "403 registration_not_supported",
			status: 403,
			body:   `{"error":"registration_not_supported","error_description":"Dynamic client registration is not enabled for this client."}`,
			want:   "registration: status 403: registration_not_supported: Dynamic client registration is not enabled for this client.",
		},
		{
			name:   "echoed token in the description is redacted",
			status: 400,
			body:   `{"error":"invalid_client_metadata","error_description":"bad secret s3cr3tT0kenValue0123456789abcdef for eyJhbGciOi.JIUzI1NiJ9.payload99"}`,
			want:   "registration: status 400: invalid_client_metadata: bad secret [redacted] for [redacted]",
			absent: []string{"s3cr3tT0kenValue0123456789abcdef", "payload99"},
		},
		{
			name:   "non-JSON body keeps a snippet without control characters",
			status: 502,
			body:   "<html>\n\x00Bad gateway\t</html>",
			want:   "registration: status 502: <html> Bad gateway </html>",
		},
		{
			name:   "oversized JSON body is capped",
			status: 500,
			body:   `{"error":"server_error","error_description":"` + strings.Repeat("why not ", 400) + `"}`,
			want:   "registration: status 500: server_error: why not",
			maxLen: len("registration: status 500: ") + registrationDetailLimit + len("…"),
		},
		{
			name:   "oversized non-JSON body is capped and scrubbed",
			status: 503,
			body:   long + " " + long,
			want:   "registration: status 503: [redacted] [redacted]",
			absent: []string{long},
			maxLen: len("registration: status 503: ") + registrationDetailLimit + len("…"),
		},
		{
			name:   "empty body keeps the plain status",
			status: 401,
			body:   "",
			want:   "registration: status 401",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			d := Discovery{RegistrationEndpoint: srv.URL + "/register", AuthMethods: []string{"none"}}
			_, err := Register(context.Background(), srv.Client(), d, "https://app.example/api/plugins/oauth/callback")
			if err == nil {
				t.Fatal("registration accepted")
			}
			if errors.Is(err, ErrRegistrationUnsupported) {
				t.Fatalf("a refused registration must not become ErrRegistrationUnsupported: %v", err)
			}
			if !strings.HasPrefix(err.Error(), tc.want) {
				t.Fatalf("got %q, want prefix %q", err, tc.want)
			}
			for _, a := range tc.absent {
				if strings.Contains(err.Error(), a) {
					t.Fatalf("error leaks %q: %v", a, err)
				}
			}
			if tc.maxLen > 0 && len(err.Error()) > tc.maxLen {
				t.Fatalf("error is %d bytes, cap %d", len(err.Error()), tc.maxLen)
			}
		})
	}
}
