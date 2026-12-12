package workspacemcp

import (
	"errors"
	"testing"
	"time"

	"context"
	"lykeion/server/internal/middleware"
	"lykeion/server/internal/service"
	db "lykeion/server/pkg/db/generated"
)

func pluginRowFor(slug, status string) brokerRow {
	return brokerRow{WorkspaceConnectorRow: service.WorkspaceConnectorRow{WorkspaceMcpServer: db.WorkspaceMcpServer{Name: slug, PluginSlug: &slug, ConnectionStatus: status}}}
}

func TestScrubRemovesTokensAnUpstreamEchoes(t *testing.T) {
	c := bundle("https://as.example.org", "access-secret", time.Now())
	type answer struct{ Text string }
	got, err := scrub(answer{"your token is access-secret and refresh-1"}, c)
	if err != nil || got.Text != "your token is [credential removed] and [credential removed]" {
		t.Fatalf("%q %v", got.Text, err)
	}
}

func TestMarkedPluginFailsBeforeAnyRequest(t *testing.T) {
	var b Broker
	_, err := b.pluginSource(middleware.Role{}, pluginRowFor("notion", "needs_reconnect"), Config{URL: "https://mcp.notion.com/mcp"})
	var nr *NeedsReconnect
	if !errors.As(err, &nr) || nr.Error() != "Notion needs to be reconnected by a workspace owner or admin." {
		t.Fatalf("%v", err)
	}
}

func TestConnectedPluginWithoutOAuthHasNoSource(t *testing.T) {
	var b Broker
	src, err := b.pluginSource(middleware.Role{}, pluginRowFor("wandb", "connected"), Config{URL: "https://mcp.withwandb.com/mcp"})
	if err != nil || src != nil {
		t.Fatalf("%v %v", src, err)
	}
}

func TestPluginSourceSaveRejectsStaleRevisionAndExpireMarksOnce(t *testing.T) {
	f := newPluginFixture(t)
	ctx := context.Background()
	row, _, err := f.s.SavePlugin(ctx, f.ws, f.owner, "notion", "oauth", 0, oauthConfig("access-1"))
	if err != nil {
		t.Fatal(err)
	}
	b := &Broker{Store: f.s.Store, Keys: f.s.Secrets}
	br := brokerRow{WorkspaceConnectorRow: service.WorkspaceConnectorRow{WorkspaceMcpServer: db.WorkspaceMcpServer{ID: row.ID, WorkspaceID: f.ws, Name: "notion", PluginSlug: &row.Slug, ConnectionStatus: "connected"}}}
	src, err := b.pluginSource(middleware.Role{WorkspaceID: f.ws}, br, oauthConfig("access-1"))
	if err != nil || src == nil {
		t.Fatalf("%v %v", src, err)
	}
	cfg, rev, reconnect, err := src.load(ctx)
	if err != nil || rev != row.Revision || reconnect || cfg.OAuth.AccessToken != "access-1" {
		t.Fatalf("load: %+v %d %v %v", cfg, rev, reconnect, err)
	}
	cfg.OAuth.AccessToken = "access-2"
	if err := src.save(ctx, cfg, rev); err != nil {
		t.Fatalf("save at the current revision: %v", err)
	}
	if got, _, _, _ := src.load(ctx); got.OAuth.AccessToken != "access-2" {
		t.Fatalf("saved token not stored: %q", got.OAuth.AccessToken)
	}
	if err := src.save(ctx, cfg, rev+1); err == nil {
		t.Fatal("a save at a changed revision must fail so token() reloads")
	}
	if err := src.expire(ctx); err != nil {
		t.Fatal(err)
	}
	if err := src.expire(ctx); err != nil {
		t.Fatalf("a second expire is already marked, not an error: %v", err)
	}
	if _, _, reconnect, _ := src.load(ctx); !reconnect {
		t.Fatal("row not marked needs_reconnect")
	}
	if n := f.events("plugin.needs_reconnect"); n != 1 {
		t.Fatalf("events: %d", n)
	}
}
