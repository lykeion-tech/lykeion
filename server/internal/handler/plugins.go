package handler

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"lykeion/server/internal/connectors"
	"lykeion/server/internal/middleware"
	"lykeion/server/internal/plugins"
	"lykeion/server/internal/store"
	"lykeion/server/internal/workspacemcp"
	db "lykeion/server/pkg/db/generated"
)

const (
	pluginCallbackPath = "/api/plugins/oauth/callback"
	revokeBudget       = 10 * time.Second
)

func (h *H) pluginHTTP() *http.Client {
	if h.Connectors != nil && h.Connectors.HTTP != nil {
		return h.Connectors.HTTP
	}
	return connectors.Guarded()
}

func (h *H) pluginSecret(w http.ResponseWriter) bool {
	if h.Connectors == nil || len(h.Connectors.Secret) == 0 {
		writeJSON(w, 503, map[string]string{"error": "plugins require the server's LYK_SECRET_KEY", "code": "secret_missing"})
		return false
	}
	return true
}

// pluginAnswer is workspaceMCPAnswer plus the plugin-specific name_conflict code.
func pluginAnswer(w http.ResponseWriter, r *http.Request, err error) bool {
	if errors.Is(err, workspacemcp.ErrConflict) {
		writeJSON(w, 409, map[string]string{"error": err.Error(), "code": "name_conflict"})
		return false
	}
	return workspaceMCPAnswer(w, r, err)
}

type pluginOut struct {
	Slug        string     `json:"slug"`
	Status      string     `json:"status"`              // not_connected | connected | needs_reconnect
	ServerID    string     `json:"server_id,omitempty"` // the workspace_mcp_server row, for the availability switch
	AuthKind    string     `json:"auth_kind"`
	Revision    int64      `json:"revision"`
	ConnectedBy string     `json:"connected_by,omitempty"`
	ConnectedAt *time.Time `json:"connected_at,omitempty"`
	Tenant      string     `json:"tenant,omitempty"`
	SavedFields []string   `json:"saved_fields,omitempty"` // field ids only, never values
}

func headerValue(headers map[string]string, name string) string {
	for k, v := range headers {
		if strings.EqualFold(k, name) {
			return v
		}
	}
	return ""
}

func pluginView(app plugins.App, row workspacemcp.PluginRow) pluginOut {
	at := row.ConnectedAt
	out := pluginOut{Slug: row.Slug, ServerID: row.ID.String(), Status: row.Status, AuthKind: row.AuthKind, Revision: row.Revision, ConnectedBy: row.ConnectedByName, ConnectedAt: &at, Tenant: row.Tenant}
	for _, f := range app.Connection.Fields {
		if slices.ContainsFunc(row.SavedHeaders, func(h string) bool { return strings.EqualFold(h, f.Header) }) {
			out.SavedFields = append(out.SavedFields, f.ID)
		}
	}
	for _, f := range app.Connection.SecretFields {
		if slices.Contains(row.SavedEnv, f.Env) {
			out.SavedFields = append(out.SavedFields, f.ID)
		}
	}
	return out
}

func (h *H) googleMCPConfigured() bool { return h.GoogleMCP.ID != "" && h.GoogleMCP.Secret != "" }

// listPlugins answers any member with every non-native catalog app (13), connected or not, and whether Google sign-in for plugins is set up here.
// The cli-guided app is listed too and is always not_connected, since Lykeion never connects it.
func (h *H) listPlugins(w http.ResponseWriter, r *http.Request) {
	ws, ok := h.workspaceMCPScope(w, r, false)
	if !ok {
		return
	}
	rows, err := h.workspaceMCPService().Plugins(r.Context(), ws, user(r))
	if !workspaceMCPAnswer(w, r, err) {
		return
	}
	apps, err := plugins.Apps()
	if err != nil {
		fail(w, r, err)
		return
	}
	connected := map[string]workspacemcp.PluginRow{}
	for _, row := range rows {
		connected[row.Slug] = row
	}
	out := []pluginOut{}
	for _, app := range apps {
		if app.Connection.Kind == "native" {
			continue
		}
		if row, ok := connected[app.Slug]; ok {
			out = append(out, pluginView(app, row))
		} else {
			out = append(out, pluginOut{Slug: app.Slug, Status: "not_connected"})
		}
	}
	writeJSON(w, 200, map[string]any{"google_configured": h.googleMCPConfigured(), "plugins": out})
}

// pluginPending is what the callback needs from start; it is sealed in plugin_oauth_state and never leaves the server.
type pluginPending struct {
	Discovery plugins.Discovery `json:"discovery"`
	Client    plugins.Client    `json:"client"`
	Verifier  string            `json:"verifier"`
	Redirect  string            `json:"redirect"`
	Tenant    string            `json:"tenant,omitempty"`
	Google    bool              `json:"google,omitempty"`
}

func pendingAAD(id uuid.UUID) string { return "plugin-oauth/" + id.String() }

func (h *H) startPluginOAuth(w http.ResponseWriter, r *http.Request) {
	ws, ok := h.workspaceMCPScope(w, r, true)
	if !ok || !h.pluginSecret(w) {
		return
	}
	app, err := plugins.Lookup(chi.URLParam(r, "slug"))
	if err != nil {
		writeJSON(w, 404, map[string]string{"error": "unknown plugin", "code": "unknown_plugin"})
		return
	}
	if app.Connection.Kind != "oauth" {
		writeJSON(w, 400, map[string]string{"error": "this plugin does not sign in with OAuth", "code": "not_oauth"})
		return
	}
	var in struct {
		Tenant string `json:"tenant"`
	}
	_ = readJSON(r, &in)
	serverURL, err := app.ServerURL(in.Tenant)
	if err != nil {
		writeJSON(w, 400, map[string]string{"error": "enter the workspace name from your " + app.Name + " address", "code": "invalid_tenant"})
		return
	}
	google := app.Connection.Client == "google"
	if google && !h.googleMCPConfigured() {
		writeJSON(w, 503, map[string]string{"error": "Google sign-in is not configured on this Lykeion server", "code": "google_not_configured"})
		return
	}
	ctx := r.Context()
	hc := h.pluginHTTP()
	d, err := plugins.Discover(ctx, hc, serverURL)
	if err != nil {
		slog.Warn("plugin discovery failed", "slug", app.Slug, "err", err)
		if errors.Is(err, plugins.ErrNotOAuth) || errors.Is(err, plugins.ErrUnsupportedAuthServer) {
			writeJSON(w, 422, map[string]string{"error": app.Name + "'s sign-in does not support Lykeion yet", "code": "unsupported_authorization_server"})
			return
		}
		writeJSON(w, 502, map[string]string{"error": app.Name + " did not answer the sign-in discovery", "code": "discovery_failed"})
		return
	}
	redirect := h.PublicURL + pluginCallbackPath
	client := h.GoogleMCP
	if !google {
		if client, err = plugins.Register(ctx, hc, d, redirect); err != nil {
			slog.Warn("plugin registration failed", "slug", app.Slug, "err", err)
			if errors.Is(err, plugins.ErrRegistrationUnsupported) {
				writeJSON(w, 422, map[string]string{"error": app.Name + "'s sign-in does not support Lykeion yet", "code": "registration_unsupported"})
				return
			}
			writeJSON(w, 502, map[string]string{"error": app.Name + " did not accept Lykeion as a client", "code": "registration_failed"})
			return
		}
	}
	verifier, challenge := plugins.NewPKCE()
	id := uuid.New()
	raw, _ := json.Marshal(pluginPending{Discovery: d, Client: client, Verifier: verifier, Redirect: redirect, Tenant: in.Tenant, Google: google})
	sealed, err := h.Connectors.Seal(ws, pendingAAD(id), string(raw))
	if err != nil {
		fail(w, r, err)
		return
	}
	err = h.memberTx(r, ws, true, func(tx *store.Tx) error {
		if err := tx.Q.DeleteExpiredPluginOAuthStates(ctx, ws); err != nil {
			return err
		}
		_, err := tx.Q.InsertPluginOAuthState(ctx, db.InsertPluginOAuthStateParams{WorkspaceID: ws, ID: id, UserID: user(r), PluginSlug: app.Slug, PendingCiphertext: sealed})
		return err
	})
	if err != nil {
		fail(w, r, err)
		return
	}
	state, err := plugins.SignState(h.Connectors.Secret, ws, id)
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]string{"authorize_url": plugins.AuthorizeURL(plugins.AuthorizeParams{
		Endpoint: d.AuthorizationEndpoint, ClientID: client.ID, RedirectURI: redirect, Scope: strings.Join(d.Scopes, " "),
		State: state, Challenge: challenge, Resource: d.Resource, Google: google})})
}

// pluginOAuthCallback finishes sign-in and sends the browser back to the plugin's page with ?connected=1 or ?error=<code>.
func (h *H) pluginOAuthCallback(w http.ResponseWriter, r *http.Request) {
	back := func(slug, query string) {
		path := "/app/#/settings?tab=plugins"
		if slug != "" {
			path = "/app/#/settings/connections/plugins/" + url.PathEscape(slug)
		}
		sep := "?"
		if strings.Contains(path, "?") {
			sep = "&"
		}
		http.Redirect(w, r, h.PublicURL+path+sep+query, http.StatusFound)
	}
	if !h.pluginSecret(w) {
		return
	}
	ws, id, err := plugins.VerifyState(h.Connectors.Secret, r.URL.Query().Get("state"))
	if err != nil {
		back("", "error=invalid_state")
		return
	}
	ctx := r.Context()
	var slug string
	var sealed []byte
	err = h.memberTx(r, ws, true, func(tx *store.Tx) error {
		row, err := tx.Q.ConsumePluginOAuthState(ctx, db.ConsumePluginOAuthStateParams{WorkspaceID: ws, ID: id, UserID: user(r)})
		slug, sealed = row.PluginSlug, row.PendingCiphertext
		return err
	})
	switch {
	case errors.Is(err, middleware.ErrForbidden):
		back("", "error=forbidden")
		return
	case err != nil:
		back("", "error=invalid_state")
		return
	}
	raw, err := h.Connectors.Open(ws, pendingAAD(id), sealed)
	var p pluginPending
	if err != nil || json.Unmarshal([]byte(raw), &p) != nil {
		back(slug, "error=invalid_state")
		return
	}
	code := r.URL.Query().Get("code")
	if r.URL.Query().Get("error") != "" || code == "" {
		back(slug, "error=denied")
		return
	}
	now := time.Now()
	token, err := plugins.Exchange(ctx, h.pluginHTTP(), p.Discovery, p.Client, code, p.Verifier, p.Redirect)
	if err != nil {
		slog.Warn("plugin token exchange failed", "slug", slug, "err", err)
		back(slug, "error=token_exchange_failed")
		return
	}
	revocation := p.Discovery.RevocationEndpoint
	if p.Google && revocation == "" {
		revocation = "https://oauth2.googleapis.com/revoke"
	}
	cfg := workspacemcp.Config{URL: p.Discovery.Resource, Tenant: p.Tenant, OAuth: &workspacemcp.OAuthBundle{
		Issuer: p.Discovery.Issuer, TokenEndpoint: p.Discovery.TokenEndpoint, RevocationEndpoint: revocation,
		ClientID: p.Client.ID, ClientSecret: p.Client.Secret, TokenEndpointAuthMethod: p.Client.TokenEndpointAuthMethod, Resource: p.Discovery.Resource, Scope: token.Scope,
		AccessToken: token.AccessToken, RefreshToken: token.RefreshToken, ExpiresAt: token.ExpiresAt(now)}}
	row, _, err := h.workspaceMCPService().SavePlugin(ctx, ws, user(r), slug, "oauth", workspacemcp.AnyRevision, cfg)
	switch {
	case errors.Is(err, workspacemcp.ErrConflict):
		back(slug, "error=name_conflict")
	case errors.Is(err, workspacemcp.ErrForbidden):
		back(slug, "error=forbidden")
	case err != nil:
		slog.Error("plugin save failed", "slug", slug, "err", err)
		back(slug, "error=save_failed")
	default:
		h.MCPBroker.CloseConnector(ws, row.ID)
		back(slug, "connected=1")
	}
}

// savePluginCredentials stores the keys of a key plugin or the secrets of a local one. A field left out keeps its saved
// value, unless the tenant changes: a key belongs to its tenant, so a new tenant needs every required field again.
func (h *H) savePluginCredentials(w http.ResponseWriter, r *http.Request) {
	ws, ok := h.workspaceMCPScope(w, r, true)
	if !ok || !h.pluginSecret(w) {
		return
	}
	app, err := plugins.Lookup(chi.URLParam(r, "slug"))
	if err != nil {
		writeJSON(w, 404, map[string]string{"error": "unknown plugin", "code": "unknown_plugin"})
		return
	}
	kind := app.Connection.Kind
	if kind != "key" && kind != "local" {
		writeJSON(w, 400, map[string]string{"error": "this plugin does not take saved credentials", "code": "not_credentials"})
		return
	}
	var in struct {
		ExpectedRevision int64             `json:"expected_revision"`
		Tenant           string            `json:"tenant"`
		Fields           map[string]string `json:"fields"`
	}
	if err := readJSON(r, &in); err != nil || in.ExpectedRevision < 0 {
		writeErr(w, 400, "fields and expected_revision are required")
		return
	}
	svc := h.workspaceMCPService()
	saved := workspacemcp.Config{}
	if _, existing, err := svc.PluginConfig(r.Context(), ws, user(r), app.Slug); err == nil {
		if existing.Tenant == in.Tenant {
			saved = existing
		}
	} else if !errors.Is(err, pgx.ErrNoRows) {
		pluginAnswer(w, r, err)
		return
	}
	missing := func(id string) {
		writeJSON(w, 400, map[string]string{"error": "a value is required", "code": "missing_field", "field": id})
	}
	cfg := workspacemcp.Config{}
	if kind == "key" {
		if cfg.URL, err = app.ServerURL(in.Tenant); err != nil {
			writeJSON(w, 400, map[string]string{"error": "enter a valid workspace name", "code": "invalid_tenant"})
			return
		}
		cfg.Headers = map[string]string{}
		for _, f := range app.Connection.Fields {
			switch v := in.Fields[f.ID]; {
			case v != "":
				cfg.Headers[f.Header] = f.Prefix + v
			case headerValue(saved.Headers, f.Header) != "":
				cfg.Headers[f.Header] = headerValue(saved.Headers, f.Header)
			case !f.Optional:
				missing(f.ID)
				return
			}
		}
		cfg.Keyless = len(cfg.Headers) == 0 // every field is optional and none was given: connect without a token
	} else {
		cfg.Command, cfg.Args, cfg.Env = app.Connection.Command, app.Connection.Args, map[string]string{}
		for k, v := range app.Connection.Env {
			cfg.Env[k] = v
		}
		for _, f := range app.Connection.SecretFields {
			switch v := in.Fields[f.ID]; {
			case v != "":
				cfg.Env[f.Env] = v
			case saved.Env[f.Env] != "":
				cfg.Env[f.Env] = saved.Env[f.Env]
			default:
				missing(f.ID)
				return
			}
		}
	}
	cfg.Tenant = in.Tenant
	row, created, err := svc.SavePlugin(r.Context(), ws, user(r), app.Slug, kind, in.ExpectedRevision, cfg)
	if !pluginAnswer(w, r, err) {
		return
	}
	h.MCPBroker.CloseConnector(ws, row.ID)
	status := 200
	if created {
		status = 201
	}
	writeJSON(w, status, pluginView(app, row))
}

// deletePlugin disconnects a plugin. The vendor revocation is best effort: a failure is logged without secrets and
// never keeps the plugin connected.
func (h *H) deletePlugin(w http.ResponseWriter, r *http.Request) {
	ws, ok := h.workspaceMCPScope(w, r, true)
	if !ok {
		return
	}
	slug := chi.URLParam(r, "slug")
	revision, err := strconv.ParseInt(r.URL.Query().Get("revision"), 10, 64)
	if err != nil || revision < 1 {
		writeErr(w, 400, "revision is required")
		return
	}
	// Delete first: only a plugin that is really gone has its tokens revoked, never one a concurrent change kept.
	gone, err := h.workspaceMCPService().DeletePlugin(r.Context(), ws, user(r), slug, revision)
	if !pluginAnswer(w, r, err) {
		return
	}
	h.MCPBroker.CloseConnector(ws, gone.ID)
	if b := gone.OAuth; b != nil && b.RevocationEndpoint != "" {
		ctx, cancel := context.WithTimeout(r.Context(), revokeBudget)
		client := b.Client()
		for _, t := range []struct{ token, hint string }{{b.RefreshToken, "refresh_token"}, {b.AccessToken, "access_token"}} {
			if t.token == "" {
				continue
			}
			if err := plugins.Revoke(ctx, h.pluginHTTP(), b.RevocationEndpoint, client, t.token, t.hint); err != nil {
				slog.Warn("plugin token revocation failed", "slug", slug, "hint", t.hint)
			}
		}
		cancel()
	}
	w.WriteHeader(204)
}
