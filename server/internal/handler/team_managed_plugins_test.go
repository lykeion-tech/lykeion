package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"lykeion/server/internal/availability"
)

// A Team member that declares no workspace connector still inherits the
// workspace's enabled managed plugins, never its custom connectors.
func TestTeamRunInheritsEnabledManagedPluginsOnly(t *testing.T) {
	l := newTeamLab(t, 4)
	remote := mcp.NewServer(&mcp.Implementation{Name: "fixture", Version: "1"}, nil)
	mcp.AddTool(remote, &mcp.Tool{Name: "list_events", Description: "List calendar events"}, func(ctx context.Context, _ *mcp.CallToolRequest, in map[string]any) (*mcp.CallToolResult, any, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "events"}}}, nil, nil
	})
	transport := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return remote }, &mcp.StreamableHTTPOptions{Stateless: true})
	upstream := httptest.NewTLSServer(transport)
	t.Cleanup(upstream.Close)
	l.s.H.Connectors.HTTP = upstream.Client()
	var plugin, custom mcpView
	if c := l.s.call(t, "POST", "/api/mcp-servers", l.jwt, l.ws, mcpInput("google-calendar", 0, map[string]any{"url": upstream.URL}), &plugin); c != 201 {
		t.Fatalf("save plugin: %d", c)
	}
	if c := l.s.call(t, "POST", "/api/mcp-servers", l.jwt, l.ws, mcpInput("custom-cal", 0, map[string]any{"url": upstream.URL}), &custom); c != 201 {
		t.Fatalf("save custom: %d", c)
	}
	if _, err := l.s.Env.Owner.Exec(t.Context(), "UPDATE workspace_mcp_server SET plugin_slug = 'google-calendar' WHERE id = $1", plugin.ID); err != nil {
		t.Fatal(err)
	}
	run := l.claim(t)
	if c := l.s.call(t, "POST", "/api/role/mcp-servers/"+plugin.ID+"/tools", run.callToken, "", map[string]any{}, nil); c != 200 {
		t.Fatalf("managed plugin tools: %d", c)
	}
	if c := l.s.call(t, "POST", "/api/role/mcp-servers/"+custom.ID+"/tools", run.callToken, "", map[string]any{}, nil); c != 404 {
		t.Fatalf("undeclared custom connector: %d", c)
	}
	if c := l.s.call(t, "POST", "/api/role/mcp-servers/"+plugin.ID+"/call", run.callToken, "", map[string]any{"tool": "list_events"}, nil); c != 200 {
		t.Fatalf("managed plugin call: %d", c)
	}
	servers := func(out toolsOut) map[string]int {
		m := map[string]int{}
		for _, tl := range out.Tools {
			m[tl.Server]++
		}
		return m
	}
	l.s.H.Engine.Jev = nil
	var fb toolsOut
	if c := l.s.call(t, "POST", "/api/role/tools", run.token, "", map[string]any{"need": "list calendar events"}, &fb); c != 200 {
		t.Fatalf("fallback tools: %d %s", c, fb.Error)
	}
	if got := servers(fb); !fb.Fallback || got["google-calendar"] != 1 || got["custom-cal"] != 0 {
		t.Fatalf("fallback routed %+v", fb)
	}
	j, _ := noulJev(t, 0.9)
	l.s.H.Engine.Jev = j
	var routed toolsOut
	if c := l.s.call(t, "POST", "/api/role/tools", run.token, "", map[string]any{"need": "list calendar events"}, &routed); c != 200 {
		t.Fatalf("Jev tools: %d %s", c, routed.Error)
	}
	if got := servers(routed); routed.Fallback || got["google-calendar"] != 1 || got["custom-cal"] != 0 {
		t.Fatalf("Jev routed %+v", routed)
	}
	user := uuid.MustParse(l.s.userID(t, l.jwt))
	if _, err := availability.Set(t.Context(), l.s.H.Store, uuid.MustParse(l.ws), user, "mcp", plugin.ID, 0, false); err != nil {
		t.Fatal(err)
	}
	if c := l.s.call(t, "POST", "/api/role/mcp-servers/"+plugin.ID+"/call", run.callToken, "", map[string]any{"tool": "list_events"}, nil); c == 200 {
		t.Fatal("disabled managed plugin stayed callable")
	}
	var off toolsOut
	l.s.call(t, "POST", "/api/role/tools", run.token, "", map[string]any{"need": "list calendar events"}, &off)
	if servers(off)["google-calendar"] != 0 {
		t.Fatalf("disabled managed plugin routed: %+v", off)
	}
}
