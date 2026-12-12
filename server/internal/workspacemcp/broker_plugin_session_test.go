package workspacemcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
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

func TestScrubRemovesATokenTheRefresherIssuedDuringTheCall(t *testing.T) {
	var calls atomic.Int32
	srv := tokenServer(t, &calls, http.StatusOK)
	now := time.Now()
	c := bundle(srv.URL, "access-1", now.Add(-time.Minute))
	f := &fakeStore{config: c, revision: 1}
	r := f.refresher(srv.Client(), now)
	var none *refresher
	if none.lastToken() != "" || r.lastToken() != "" {
		t.Fatal("no token issued yet")
	}
	tok, err := r.token(t.Context(), "")
	if err != nil || tok != "access-2" || r.lastToken() != "access-2" {
		t.Fatalf("%q %q %v", tok, r.lastToken(), err)
	}
	type answer struct{ Text string }
	got, err := scrub(answer{"you sent access-2"}, c, r.lastToken())
	if err != nil || got.Text != "you sent [credential removed]" {
		t.Fatalf("%q %v", got.Text, err)
	}
}

// A refresh that fails on a session opened by an earlier call must still report NeedsReconnect.
func TestReusedSessionReportsNeedsReconnectWhenTheRefreshFails(t *testing.T) {
	env := testutil.Setup(t)
	ctx := t.Context()
	st := &store.Store{Pool: env.App}
	ws, user, card := uuid.New(), uuid.New(), uuid.New()
	for _, seed := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO "user"(id,email) VALUES($1,'plugin-broker@lab.org')`, []any{user}},
		{`INSERT INTO workspace(id,slug,name) VALUES($1,'pbroker','pbroker')`, []any{ws}},
		{`INSERT INTO member(workspace_id,user_id,role) VALUES($1,$2,'owner')`, []any{ws, user}},
		{`INSERT INTO card(workspace_id,id,number,title,question,owner_id,board_column) VALUES($1,$2,1,'q','q',$3,'grounding')`, []any{ws, card, user}},
	} {
		if _, err := env.Owner.Exec(ctx, seed.sql, seed.args...); err != nil {
			t.Fatal(err)
		}
	}
	var revoked atomic.Bool
	var initialized atomic.Int32
	remote := mcp.NewServer(&mcp.Implementation{Name: "notion", Version: "1"}, nil)
	mcp.AddTool(remote, &mcp.Tool{Name: "search"}, func(context.Context, *mcp.CallToolRequest, map[string]any) (*mcp.CallToolResult, any, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ok"}}}, nil, nil
	})
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return remote }, nil)
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant"})
			return
		}
		if revoked.Load() || r.Header.Get("Authorization") != "Bearer access-1" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.Method == http.MethodPost {
			raw, _ := io.ReadAll(r.Body)
			r.Body = io.NopCloser(bytes.NewReader(raw))
			var rpc struct{ Method string }
			json.Unmarshal(raw, &rpc)
			if rpc.Method == "initialize" {
				initialized.Add(1)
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
	rts, err := runs.Register(ctx, user, ws, "pbroker", "laptop", []string{"claude"}, nil, agent.Platform{})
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

	if _, err := b.Call(callctx, role, saved.ID, "search", nil); err != nil {
		t.Fatal(err)
	}
	revoked.Store(true)
	_, err = b.Call(callctx, role, saved.ID, "search", nil)
	var nr *NeedsReconnect
	if !errors.As(err, &nr) || nr.Error() != "Notion needs to be reconnected by a workspace owner or admin." {
		t.Fatalf("second call on the reused session: %v", err)
	}
	if initialized.Load() != 1 {
		t.Fatalf("the second call must reuse the first call's session: %d initializations", initialized.Load())
	}
	var status string
	if err := env.Owner.QueryRow(ctx, `SELECT connection_status FROM workspace_mcp_server WHERE id=$1`, saved.ID).Scan(&status); err != nil || status != "needs_reconnect" {
		t.Fatalf("status %q %v", status, err)
	}
	if _, err := b.Tools(callctx, role, saved.ID); !errors.As(err, &nr) {
		t.Fatalf("a marked plugin fails fast: %v", err)
	}
}
