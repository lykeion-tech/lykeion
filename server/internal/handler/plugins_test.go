package handler

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"lykeion/server/internal/workspacemcp"
)

// vendor is one TLS server that plays an MCP server and its authorization server whatever host name is asked for.
type vendor struct {
	mu       sync.Mutex
	revoked  []string
	client   *http.Client
	onRevoke func() // runs as each revocation arrives
}

func newVendor(t *testing.T) *vendor { return newVendorWith(t, []string{"S256"}) }

// newVendorWith lets a test choose the PKCE methods the authorization server advertises.
func newVendorWith(t *testing.T, challengeMethods []string) *vendor {
	v := &vendor{}
	mux := http.NewServeMux()
	base := func(r *http.Request) string { return "https://" + r.Host }
	mux.HandleFunc("/.well-known/oauth-protected-resource", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"resource": base(r) + "/mcp", "authorization_servers": []string{base(r)}, "scopes_supported": []string{"read"}})
	})
	mux.HandleFunc("/.well-known/oauth-authorization-server", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"issuer": base(r), "authorization_endpoint": base(r) + "/authorize", "token_endpoint": base(r) + "/token",
			"registration_endpoint": base(r) + "/register", "revocation_endpoint": base(r) + "/revoke",
			"response_types_supported": []string{"code"}, "code_challenge_methods_supported": challengeMethods, "token_endpoint_auth_methods_supported": []string{"none"}})
	})
	mux.HandleFunc("/register", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(201)
		json.NewEncoder(w).Encode(map[string]string{"client_id": "lykeion-client"})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		if r.Form.Get("code") != "good-code" || r.Form.Get("code_verifier") == "" {
			w.WriteHeader(400)
			json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant"})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"access_token": "access-secret", "refresh_token": "refresh-secret", "expires_in": 3600, "token_type": "Bearer"})
	})
	mux.HandleFunc("/revoke", func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		v.mu.Lock()
		v.revoked = append(v.revoked, r.Form.Get("token_type_hint"))
		hook := v.onRevoke
		v.mu.Unlock()
		if hook != nil {
			hook()
		}
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("WWW-Authenticate", "Bearer")
		w.WriteHeader(401)
	})
	srv := httptest.NewTLSServer(mux)
	t.Cleanup(srv.Close)
	addr := srv.Listener.Addr().String()
	v.client = &http.Client{Transport: &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, addr)
		},
	}}
	return v
}

func (s *server) navigate(t *testing.T, token, target string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest("GET", s.URL+target, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := (&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { res.Body.Close() })
	return res
}

func TestPluginOAuthConnectsReplaysSafelyAndDisconnects(t *testing.T) {
	s := newServer(t)
	vendor := newVendor(t)
	s.H.Connectors.HTTP = vendor.client
	s.H.PublicURL = "https://lykeion.test"
	owner := s.signIn(t, "owner@lab.org")
	ws := s.workspace(t, owner, "lab")
	member := s.member(t, owner, ws.ID, "member@lab.org", "member")
	if c := s.call(t, "POST", "/api/plugins/notion/oauth/start", member, ws.ID, nil, nil); c != 403 {
		t.Fatalf("a member cannot start: %d", c)
	}
	var started struct {
		AuthorizeURL string `json:"authorize_url"`
	}
	if c := s.call(t, "POST", "/api/plugins/notion/oauth/start", owner, ws.ID, nil, &started); c != 200 {
		t.Fatalf("start: %d", c)
	}
	auth, _ := url.Parse(started.AuthorizeURL)
	q := auth.Query()
	if q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" || q.Get("client_id") != "lykeion-client" || q.Get("resource") != "https://mcp.notion.com/mcp" {
		t.Fatalf("authorize url: %s", started.AuthorizeURL)
	}
	callback := "/api/plugins/oauth/callback?code=good-code&state=" + url.QueryEscape(q.Get("state"))
	if res := s.navigate(t, owner, callback); res.StatusCode != 302 || res.Header.Get("Location") != "https://lykeion.test/app/#/settings/connections/plugins/notion?connected=1" {
		t.Fatalf("callback: %d %s", res.StatusCode, res.Header.Get("Location"))
	}
	if res := s.navigate(t, owner, callback); !strings.Contains(res.Header.Get("Location"), "error=invalid_state") {
		t.Fatalf("a replayed state is refused: %s", res.Header.Get("Location"))
	}
	var raw json.RawMessage
	var list struct {
		GoogleConfigured bool `json:"google_configured"`
		Plugins          []struct {
			Slug     string
			Status   string
			ServerID string `json:"server_id"`
		}
	}
	if c := s.call(t, "GET", "/api/plugins", member, ws.ID, nil, &raw); c != 200 || strings.Contains(string(raw), "secret") {
		t.Fatalf("list: %d %s", c, raw)
	}
	json.Unmarshal(raw, &list)
	notion := 0
	for _, p := range list.Plugins {
		if p.Slug == "notion" && p.Status == "connected" && p.ServerID != "" {
			notion++
		}
	}
	if len(list.Plugins) != 13 || notion != 1 || list.GoogleConfigured || !strings.Contains(string(raw), `"status":"not_connected"`) {
		t.Fatalf("every managed app is listed, one connected: %s", raw)
	}
	var id string
	if err := s.Env.Owner.QueryRow(t.Context(), `SELECT id::text FROM workspace_mcp_server WHERE plugin_slug = 'notion'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	var conflict struct{ Code string }
	if c := s.call(t, "PUT", "/api/mcp-servers/"+id, owner, ws.ID, mcpInput("notion", 1, map[string]any{"url": "https://example.org/mcp"}), &conflict); c != 409 || conflict.Code != "managed_by_plugin" {
		t.Fatalf("custom update of a plugin server: %d %+v", c, conflict)
	}
	if c := s.call(t, "DELETE", "/api/mcp-servers/"+id, owner, ws.ID, map[string]any{"revision": 1}, &conflict); c != 409 || conflict.Code != "managed_by_plugin" {
		t.Fatalf("custom delete of a plugin server: %d %+v", c, conflict)
	}
	if c := s.call(t, "DELETE", "/api/plugins/notion?revision=9", owner, ws.ID, nil, &conflict); c != 409 || conflict.Code != "stale_revision" || len(vendor.revoked) != 0 {
		t.Fatalf("stale disconnect: %d %+v, revoked %v", c, conflict, vendor.revoked)
	}
	// Revocation happens only once the row is gone, so a disconnect that loses to a concurrent change revokes nothing.
	rowsAtRevoke := []int{}
	vendor.onRevoke = func() { rowsAtRevoke = append(rowsAtRevoke, s.count(t, "SELECT count(*) FROM workspace_mcp_server")) }
	if c := s.call(t, "DELETE", "/api/plugins/notion?revision=1", owner, ws.ID, nil, nil); c != 204 {
		t.Fatalf("disconnect: %d", c)
	}
	if got := strings.Join(vendor.revoked, ","); got != "refresh_token,access_token" || s.count(t, `SELECT count(*) FROM workspace_mcp_server`) != 0 {
		t.Fatalf("revoked %q, rows %d", got, s.count(t, `SELECT count(*) FROM workspace_mcp_server`))
	}
	if len(rowsAtRevoke) != 2 || rowsAtRevoke[0] != 0 || rowsAtRevoke[1] != 0 {
		t.Fatalf("tokens were revoked while the plugin was still stored: %v", rowsAtRevoke)
	}
}

func TestPluginStartRefusesWhatItCannotServe(t *testing.T) {
	s := newServer(t)
	s.H.Connectors.HTTP = newVendorWith(t, []string{"plain"}).client // an authorization server without S256
	s.H.PublicURL = "https://lykeion.test"
	owner := s.signIn(t, "owner@lab.org")
	ws := s.workspace(t, owner, "lab")
	for _, tc := range []struct {
		slug, body, code string
		status           int
	}{
		{"nonexistent", "", "unknown_plugin", 404},
		{"wandb", "", "not_oauth", 400},
		{"benchling", `{"tenant":"bad host"}`, "invalid_tenant", 400},
		{"google-docs", "", "google_not_configured", 503},
		{"notion", "", "unsupported_authorization_server", 422},
	} {
		var in any
		if tc.body != "" {
			json.Unmarshal([]byte(tc.body), &in)
		}
		var got struct{ Code string }
		if c := s.call(t, "POST", "/api/plugins/"+tc.slug+"/oauth/start", owner, ws.ID, in, &got); c != tc.status || got.Code != tc.code {
			t.Errorf("%s: %d %+v", tc.slug, c, got)
		}
	}
}

func TestPluginCredentialsKeepOmittedFieldsAndNeverReadBack(t *testing.T) {
	s := newServer(t)
	owner := s.signIn(t, "owner@lab.org")
	ws := s.workspace(t, owner, "lab")
	var raw json.RawMessage
	if c := s.call(t, "PUT", "/api/plugins/zotero/credentials", owner, ws.ID, map[string]any{"fields": map[string]string{"apiKey": "zotero-secret"}}, &raw); c != 400 || !strings.Contains(string(raw), "libraryId") {
		t.Fatalf("a missing field is named: %d %s", c, raw)
	}
	body := map[string]any{"fields": map[string]string{"apiKey": "zotero-secret", "libraryId": "12345"}}
	if c := s.call(t, "PUT", "/api/plugins/zotero/credentials", owner, ws.ID, body, &raw); c != 201 || strings.Contains(string(raw), "zotero-secret") {
		t.Fatalf("create: %d %s", c, raw)
	}
	update := map[string]any{"expected_revision": 1, "fields": map[string]string{"libraryId": "999"}}
	if c := s.call(t, "PUT", "/api/plugins/zotero/credentials", owner, ws.ID, update, &raw); c != 200 || !strings.Contains(string(raw), `"saved_fields":["apiKey","libraryId"]`) || strings.Contains(string(raw), "zotero-secret") {
		t.Fatalf("update keeps the omitted key: %d %s", c, raw)
	}
	stale := map[string]any{"expected_revision": 1, "fields": map[string]string{"libraryId": "1"}}
	var conflict struct{ Code string }
	if c := s.call(t, "PUT", "/api/plugins/zotero/credentials", owner, ws.ID, stale, &conflict); c != 409 || conflict.Code != "stale_revision" {
		t.Fatalf("stale: %d %+v", c, conflict)
	}
	if c := s.call(t, "PUT", "/api/plugins/notion/credentials", owner, ws.ID, body, &conflict); c != 400 || conflict.Code != "not_credentials" {
		t.Fatalf("oauth plugin takes no credentials: %d %+v", c, conflict)
	}
}

func TestPluginNameBelongingToACustomConnectorIsAConflict(t *testing.T) {
	s := newServer(t)
	owner := s.signIn(t, "owner@lab.org")
	ws := s.workspace(t, owner, "lab")
	if c := s.call(t, "POST", "/api/mcp-servers", owner, ws.ID, mcpInput("zotero", 0, map[string]any{"url": "https://example.org/mcp"}), nil); c != 201 {
		t.Fatalf("custom connector: %d", c)
	}
	var got struct{ Code string }
	body := map[string]any{"fields": map[string]string{"apiKey": "k", "libraryId": "1"}}
	if c := s.call(t, "PUT", "/api/plugins/zotero/credentials", owner, ws.ID, body, &got); c != 409 || got.Code != "name_conflict" {
		t.Fatalf("%d %+v", c, got)
	}
}

func TestPluginCallbackAnswersEveryFailureWithARedirect(t *testing.T) {
	s := newServer(t)
	vendor := newVendor(t)
	s.H.Connectors.HTTP = vendor.client
	s.H.PublicURL = "https://lykeion.test"
	owner := s.signIn(t, "owner@lab.org")
	other := s.signIn(t, "other@lab.org")
	ws := s.workspace(t, owner, "lab")
	start := func(tok string) string {
		var started struct {
			AuthorizeURL string `json:"authorize_url"`
		}
		if c := s.call(t, "POST", "/api/plugins/notion/oauth/start", tok, ws.ID, nil, &started); c != 200 {
			t.Fatalf("start: %d", c)
		}
		u, _ := url.Parse(started.AuthorizeURL)
		return u.Query().Get("state")
	}
	location := func(tok, query string) string {
		return s.navigate(t, tok, "/api/plugins/oauth/callback?"+query).Header.Get("Location")
	}
	const base = "https://lykeion.test/app/#/settings/connections/plugins/notion?"
	state := start(owner)
	if got := location(owner, "code=good-code&state="+url.QueryEscape(state+"x")); got != "https://lykeion.test/app/#/settings?tab=plugins&error=invalid_state" {
		t.Fatalf("tampered state: %s", got)
	}
	if got := location(other, "code=good-code&state="+url.QueryEscape(state)); !strings.Contains(got, "error=invalid_state") {
		t.Fatalf("another user: %s", got)
	}
	if got := location(owner, "error=access_denied&state="+url.QueryEscape(state)); got != base+"error=denied" {
		t.Fatalf("denied: %s", got)
	}
	if got := location(owner, "code=bad-code&state="+url.QueryEscape(start(owner))); got != base+"error=token_exchange_failed" {
		t.Fatalf("exchange: %s", got)
	}
	if s.count(t, `SELECT count(*) FROM workspace_mcp_server`) != 0 {
		t.Fatal("a failed sign-in stores nothing")
	}
}

func TestHuggingFaceConnectsWithoutAToken(t *testing.T) {
	s := newServer(t)
	owner := s.signIn(t, "owner@lab.org")
	ws := s.workspace(t, owner, "lab")
	var got struct {
		Status      string
		SavedFields []string `json:"saved_fields"`
	}
	if c := s.call(t, "PUT", "/api/plugins/huggingface/credentials", owner, ws.ID, map[string]any{"fields": map[string]string{}}, &got); c != 201 || got.Status != "connected" || len(got.SavedFields) != 0 {
		t.Fatalf("%d %+v", c, got)
	}
}

func TestBrokerCallOnAMarkedPluginAsksToReconnect(t *testing.T) {
	w := httptest.NewRecorder()
	(&H{}).brokerError(w, httptest.NewRequest("POST", "/api/role/calls", nil), &workspacemcp.NeedsReconnect{Name: "notion"})
	var got struct{ Code string }
	json.NewDecoder(w.Body).Decode(&got)
	if w.Code != 409 || got.Code != "needs_reconnect" {
		t.Fatalf("%d %+v", w.Code, got)
	}
}

func TestPluginCredentialsForANewTenantNeedEveryFieldAgain(t *testing.T) {
	s := newServer(t)
	owner := s.signIn(t, "owner@lab.org")
	ws := s.workspace(t, owner, "lab")
	var raw json.RawMessage
	if c := s.call(t, "PUT", "/api/plugins/wandb/credentials", owner, ws.ID, map[string]any{"tenant": "", "fields": map[string]string{"apiKey": "first-tenant-key"}}, &raw); c != 201 {
		t.Fatalf("create: %d %s", c, raw)
	}
	var missing struct{ Code, Field string }
	moved := map[string]any{"expected_revision": 1, "tenant": "other", "fields": map[string]string{}}
	if c := s.call(t, "PUT", "/api/plugins/wandb/credentials", owner, ws.ID, moved, &missing); c != 400 || missing.Code != "missing_field" || missing.Field != "apiKey" {
		t.Fatalf("a new tenant does not inherit the saved key: %d %+v", c, missing)
	}
	if n := s.count(t, `SELECT revision FROM workspace_mcp_server WHERE plugin_slug = 'wandb'`); n != 1 {
		t.Fatalf("the refused update changed the row: revision %d", n)
	}
	moved["fields"] = map[string]string{"apiKey": "second-tenant-key"}
	if c := s.call(t, "PUT", "/api/plugins/wandb/credentials", owner, ws.ID, moved, &raw); c != 200 || !strings.Contains(string(raw), `"tenant":"other"`) || strings.Contains(string(raw), "tenant-key") {
		t.Fatalf("new tenant with its own key: %d %s", c, raw)
	}
}
