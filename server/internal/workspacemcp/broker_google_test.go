package workspacemcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"lykeion/server/internal/connectors"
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

// TestBrokerReconnectsAfterUpstreamListToolsError verifies that a transient upstream failure
// during listTools does not permanently poison the cached session.
func TestBrokerReconnectsAfterUpstreamListToolsError(t *testing.T) {
	var listCalls atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     any    `json:"id"`
			Method string `json:"method"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "application/json")
		switch req.Method {
		case "server/discover":
			json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result": map[string]any{
					"_meta":             map[string]any{"io.modelcontextprotocol/serverInfo": map[string]any{"name": "docsmcp", "version": "ESF"}},
					"capabilities":      map[string]any{"tools": map[string]any{"listChanged": false}},
					"supportedVersions": []string{"2026-07-28"},
				},
			})
		case "tools/list":
			if listCalls.Add(1) == 1 {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result": map[string]any{
					"tools": []map[string]any{
						{"name": "read_doc", "inputSchema": map[string]any{"type": "object"}},
					},
				},
			})
		}
	}))
	defer srv.Close()

	c := Config{URL: srv.URL + "/mcp/v1"}
	b := &Broker{Keys: &connectors.Client{HTTP: srv.Client()}}
	ctx1, cancel1 := context.WithCancel(t.Context())
	defer cancel1()
	s1 := &brokerSession{ctx: ctx1, cancel: cancel1}
	defer s1.close()

	if err := b.connect(t.Context(), uuid.New(), uuid.New(), s1, c, nil); err != nil {
		t.Fatalf("connect 1: %v", err)
	}
	if _, err := listTools(t.Context(), s1.session); err == nil {
		t.Fatal("expected first listTools to fail with 403")
	}
	s1.close()

	ctx2, cancel2 := context.WithCancel(t.Context())
	defer cancel2()
	s2 := &brokerSession{ctx: ctx2, cancel: cancel2}
	defer s2.close()
	if err := b.connect(t.Context(), uuid.New(), uuid.New(), s2, c, nil); err != nil {
		t.Fatalf("connect 2: %v", err)
	}
	tools, err := listTools(t.Context(), s2.session)
	if err != nil || len(tools) != 1 || tools[0].Name != "read_doc" {
		t.Fatalf("second listTools: tools=%+v err=%v", tools, err)
	}
}
