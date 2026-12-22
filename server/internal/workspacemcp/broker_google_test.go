package workspacemcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"lykeion/server/internal/connectors"
	"lykeion/server/internal/middleware"
	"lykeion/server/internal/service"
	"lykeion/server/internal/store"
	"lykeion/server/internal/testutil"
	"lykeion/server/pkg/agent"
)

// TestBrokerConnectAndListToolsStatelessGoogleMCP verifies that Broker.connect + listTools
// work against a Google-style stateless Streamable HTTP MCP server that answers
// server/discover without auth, requires Bearer auth on tools/list, and emits no Mcp-Session-Id.
func TestBrokerConnectAndListToolsStatelessGoogleMCP(t *testing.T) {
	const validToken = "ya29.valid-google-token"
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     any    `json:"id"`
			Method string `json:"method"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=UTF-8")
		switch req.Method {
		case "server/discover":
			json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result": map[string]any{
					"_meta":             map[string]any{"io.modelcontextprotocol/serverInfo": map[string]any{"name": "docsmcp", "version": "ESF"}},
					"capabilities":      map[string]any{"tools": map[string]any{"listChanged": false}},
					"supportedVersions": []string{"2025-06-18", "2026-07-28"},
				},
			})
		case "tools/list":
			if r.Header.Get("Authorization") != "Bearer "+validToken {
				w.Header().Set("WWW-Authenticate", `Bearer realm="https://accounts.google.com/", error="invalid_token"`)
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result": map[string]any{
					"tools": []map[string]any{
						{"name": "read_doc", "description": "Reads a Google Doc", "inputSchema": map[string]any{"type": "object"}},
						{"name": "update_doc", "description": "Updates a Google Doc", "inputSchema": map[string]any{"type": "object"}},
					},
				},
			})
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer srv.Close()

	c := Config{
		URL: srv.URL + "/mcp/v1",
		OAuth: &OAuthBundle{
			TokenEndpoint: srv.URL + "/token",
			ClientID:      "google-client",
			ClientSecret:  "GOCSPX-secret",
			Resource:      srv.URL + "/mcp/v1",
			AccessToken:   validToken,
			RefreshToken:  "1//refresh",
			ExpiresAt:     time.Now().Add(time.Hour),
		},
	}
	f := &fakeStore{config: c, revision: 1}
	src := f.refresher(srv.Client(), time.Now())
	b := &Broker{Keys: &connectors.Client{HTTP: srv.Client()}}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s := &brokerSession{ctx: ctx, cancel: cancel}
	defer s.close()

	if err := b.connect(t.Context(), uuid.New(), uuid.New(), s, c, src); err != nil {
		t.Fatalf("connect: %v", err)
	}
	tools, err := listTools(t.Context(), s.session)
	if err != nil {
		t.Fatalf("listTools: %v", err)
	}
	if len(tools) != 2 || tools[0].Name != "read_doc" || tools[1].Name != "update_doc" {
		t.Fatalf("unexpected tools: %+v", tools)
	}
}

// TestBrokerConnectLogsSanitizedUpstreamError verifies that upstream failures emit a sanitized
// slog.Warn with workspace/connector/operation metadata and never leak tokens or secrets.
func TestBrokerConnectLogsSanitizedUpstreamError(t *testing.T) {
	const (
		secretToken  = "ya29.super-secret-access-token"
		clientSecret = "GOCSPX-super-secret-client"
	)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		json.NewEncoder(w).Encode(map[string]any{
			"jsonrpc": "2.0",
			"id":      1,
			"error": map[string]any{
				"code":    -32000,
				"message": "forbidden for token " + secretToken + " and client " + clientSecret,
			},
		})
	}))
	defer srv.Close()

	var logBuf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelWarn})))
	defer slog.SetDefault(prev)

	ws, connID := uuid.New(), uuid.New()
	c := Config{
		URL: srv.URL + "/mcp/v1?api_key=url-secret-xyz",
		OAuth: &OAuthBundle{
			TokenEndpoint: srv.URL + "/token",
			ClientID:      "google-client",
			ClientSecret:  clientSecret,
			Resource:      srv.URL + "/mcp/v1",
			AccessToken:   secretToken,
			RefreshToken:  "1//refresh-secret",
			ExpiresAt:     time.Now().Add(time.Hour),
		},
	}
	f := &fakeStore{config: c, revision: 1}
	src := f.refresher(srv.Client(), time.Now())
	b := &Broker{Keys: &connectors.Client{HTTP: srv.Client()}}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s := &brokerSession{ctx: ctx, cancel: cancel}
	defer s.close()

	err := b.connect(t.Context(), ws, connID, s, c, src)
	if !errors.Is(err, ErrBroker) {
		t.Fatalf("expected ErrBroker, got %v", err)
	}
	logged := logBuf.String()
	for _, want := range []string{ws.String(), connID.String(), "operation=connect"} {
		if !strings.Contains(logged, want) {
			t.Fatalf("expected log to contain %q, got: %s", want, logged)
		}
	}
	for _, secret := range []string{secretToken, clientSecret, "url-secret-xyz", "1//refresh-secret"} {
		if strings.Contains(logged, secret) {
			t.Fatalf("log leaked secret %q: %s", secret, logged)
		}
	}
}

// TestBrokerToolsEvictsSessionAfterUpstreamListToolsError drives Broker.Tools end to end: a failed
// upstream tools/list must evict the cached session from b.sessions (discard -> b.drop), so the next
// call opens a fresh upstream session instead of reusing the broken one.
func TestBrokerToolsEvictsSessionAfterUpstreamListToolsError(t *testing.T) {
	env := testutil.Setup(t)
	ctx := t.Context()
	st := &store.Store{Pool: env.App}
	ws, user, card := uuid.New(), uuid.New(), uuid.New()
	for _, seed := range []struct {
		sql  string
		args []any
	}{
		{"INSERT INTO \"user\"(id,email) VALUES($1,'evict-broker@lab.org')", []any{user}},
		{"INSERT INTO workspace(id,slug,name) VALUES($1,'evict','evict')", []any{ws}},
		{"INSERT INTO member(workspace_id,user_id,role) VALUES($1,$2,'owner')", []any{ws, user}},
		{"INSERT INTO card(workspace_id,id,number,title,question,owner_id,board_column) VALUES($1,$2,1,'q','q',$3,'grounding')", []any{ws, card, user}},
	} {
		if _, err := env.Owner.Exec(ctx, seed.sql, seed.args...); err != nil {
			t.Fatal(err)
		}
	}
	var opened, listed atomic.Int32
	remote := mcp.NewServer(&mcp.Implementation{Name: "notion", Version: "1"}, nil)
	mcp.AddTool(remote, &mcp.Tool{Name: "search"}, func(context.Context, *mcp.CallToolRequest, map[string]any) (*mcp.CallToolResult, any, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ok"}}}, nil, nil
	})
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return remote }, nil)
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			raw, _ := io.ReadAll(r.Body)
			r.Body = io.NopCloser(bytes.NewReader(raw))
			var rpc struct{ Method string }
			json.Unmarshal(raw, &rpc)
			switch rpc.Method {
			case "initialize", "server/discover":
				opened.Add(1)
			case "tools/list":
				if listed.Add(1) == 1 {
					w.WriteHeader(http.StatusForbidden)
					return
				}
			}
		}
		handler.ServeHTTP(w, r)
	}))
	defer upstream.Close()
	keys := &connectors.Client{Secret: bytes.Repeat([]byte{7}, 32), HTTP: upstream.Client()}
	svc := Service{Store: st, Secrets: keys}
	c := bundle(upstream.URL, "access-1", time.Now().Add(time.Hour))
	c.URL = upstream.URL + "/mcp"
	c.OAuth.Resource = c.URL
	saved, _, err := svc.SavePlugin(ctx, ws, user, "notion", "oauth", 0, c)
	if err != nil {
		t.Fatal(err)
	}
	runs := &service.AgentRuns{Store: st, Keys: keys}
	rts, err := runs.Register(ctx, user, ws, "evict", "laptop", []string{"claude"}, nil, agent.Platform{})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.InWorkspace(ctx, ws, user, func(tx *store.Tx) error {
		_, err := runs.Enqueue(ctx, tx, user, service.NewAgentRun{Card: card, Column: "grounding", Round: 1, Role: "agent", Harness: "claude", Prompt: "q"})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	ref := service.RuntimeRef{WorkspaceID: ws, RuntimeID: rts[0].ID}
	claims, err := runs.Claim(ctx, user, []service.RuntimeRef{ref}, 1)
	if err != nil || len(claims) != 1 {
		t.Fatalf("claim %v %+v", err, claims)
	}
	ref.Attempt = claims[0].AgentRun.Attempt
	if err := runs.Start(ctx, user, ref, claims[0].AgentRun.ID); err != nil {
		t.Fatal(err)
	}
	role := middleware.Role{WorkspaceID: ws, AgentRunID: claims[0].AgentRun.ID, CardID: card, Column: "grounding", Round: 1, Role: "agent", Scopes: []string{service.ScopeCall}}
	callctx := WithRunAuthority(ctx, claims[0].CallToken)
	b := &Broker{Store: st, Keys: keys}
	defer b.Close()

	if _, err := b.Tools(callctx, role, saved.ID); !errors.Is(err, ErrBroker) {
		t.Fatalf("first Tools must fail on upstream 403: %v", err)
	}
	firstOpens := opened.Load()
	b.mu.Lock()
	cached := len(b.sessions)
	b.mu.Unlock()
	if cached != 0 {
		t.Fatalf("failed listTools must evict the session from b.sessions; %d cached", cached)
	}
	tools, err := b.Tools(callctx, role, saved.ID)
	if err != nil || len(tools) != 1 || tools[0].Name != "search" {
		t.Fatalf("second Tools: %+v %v", tools, err)
	}
	if firstOpens == 0 || opened.Load() != 2*firstOpens {
		t.Fatalf("second Tools must open a fresh upstream session: %d opens after first, %d total", firstOpens, opened.Load())
	}
}
