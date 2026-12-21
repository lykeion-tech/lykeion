package workspacemcp

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"lykeion/server/internal/connectors"
	"lykeion/server/internal/store"
	"lykeion/server/internal/testutil"
)

type pluginFixture struct {
	t                        *testing.T
	env                      *testutil.Env
	s                        Service
	ws, owner, admin, member uuid.UUID
}

func newPluginFixture(t *testing.T) *pluginFixture {
	t.Helper()
	env := testutil.Setup(t)
	ctx := context.Background()
	f := &pluginFixture{t: t, env: env, ws: uuid.New(), owner: uuid.New(), admin: uuid.New(), member: uuid.New()}
	for _, seed := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO "user" (id,email) VALUES ($1,'owner@lab.org'),($2,'admin@lab.org'),($3,'member@lab.org')`, []any{f.owner, f.admin, f.member}},
		{`INSERT INTO workspace (id,slug,name) VALUES ($1,'lab','Lab')`, []any{f.ws}},
		{`INSERT INTO member (workspace_id,user_id,role) VALUES ($1,$2,'owner'),($1,$3,'admin'),($1,$4,'member')`, []any{f.ws, f.owner, f.admin, f.member}},
	} {
		if _, err := env.Owner.Exec(ctx, seed.sql, seed.args...); err != nil {
			t.Fatal(err)
		}
	}
	f.s = Service{Store: &store.Store{Pool: env.App}, Secrets: &connectors.Client{Secret: bytes.Repeat([]byte{7}, 32)}}
	return f
}

func (f *pluginFixture) events(typ string) int {
	f.t.Helper()
	var n int
	if err := f.env.Owner.QueryRow(context.Background(), `SELECT count(*) FROM event WHERE type=$1`, typ).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

func oauthConfig(access string) Config {
	return bundle("https://as.example.org", access, time.Now().Add(time.Hour))
}

func keyConfig() Config {
	return Config{URL: "https://mcp.example.org/mcp", Headers: map[string]string{"Authorization": "Bearer key-1"}}
}

func TestSavePluginConnectsUpdatesAndRejectsStaleRevisions(t *testing.T) {
	f := newPluginFixture(t)
	ctx := context.Background()
	row, created, err := f.s.SavePlugin(ctx, f.ws, f.owner, "notion", "oauth", 0, oauthConfig("access-1"))
	if err != nil || !created || row.Revision != 1 || row.Slug != "notion" || row.AuthKind != "oauth" || row.Status != "connected" || row.ConnectedBy != f.owner {
		t.Fatalf("connect: %+v %v %v", row, created, err)
	}
	if f.events("plugin.connected") != 1 {
		t.Fatalf("connect event: %d", f.events("plugin.connected"))
	}
	var plaintext int
	if err := f.env.Owner.QueryRow(ctx, `SELECT count(*) FROM workspace_mcp_server WHERE position('access-1'::bytea in config_ciphertext) > 0`).Scan(&plaintext); err != nil || plaintext != 0 {
		t.Fatalf("plaintext in storage: %d %v", plaintext, err)
	}

	if _, _, err := f.s.SavePlugin(ctx, f.ws, f.owner, "notion", "oauth", 0, oauthConfig("x")); err == nil {
		t.Fatal("expected 0 on a connected plugin must be stale")
	} else if stale := new(StaleRevision); !errors.As(err, &stale) || stale.Revision != 1 {
		t.Fatalf("expected 0 on a connected plugin: %v", err)
	}

	row, created, err = f.s.SavePlugin(ctx, f.ws, f.admin, "notion", "key", AnyRevision, keyConfig())
	if err != nil || created || row.Revision != 2 || row.AuthKind != "key" || row.ConnectedBy != f.admin {
		t.Fatalf("AnyRevision update: %+v %v %v", row, created, err)
	}
	if f.events("plugin.updated") != 1 {
		t.Fatalf("update event: %d", f.events("plugin.updated"))
	}

	row, _, err = f.s.SavePlugin(ctx, f.ws, f.owner, "notion", "key", 2, keyConfig())
	if err != nil || row.Revision != 3 {
		t.Fatalf("matching revision update: %+v %v", row, err)
	}

	_, _, err = f.s.SavePlugin(ctx, f.ws, f.owner, "notion", "key", 2, keyConfig())
	var stale *StaleRevision
	if !errors.As(err, &stale) || stale.Revision != 3 {
		t.Fatalf("stale revision: %v", err)
	}
	if got, _, err := f.s.PluginConfig(ctx, f.ws, f.owner, "notion"); err != nil || got.Revision != 3 {
		t.Fatalf("a stale save must not change the row: %+v %v", got, err)
	}

	_, _, err = f.s.SavePlugin(ctx, f.ws, f.owner, "benchling", "key", 4, keyConfig())
	if !errors.As(err, &stale) || stale.Revision != 0 {
		t.Fatalf("expected revision for a missing plugin: %v", err)
	}
}

func TestSavePluginReconnectAfterNeedsReconnectResetsStatusAndReportsConnected(t *testing.T) {
	f := newPluginFixture(t)
	ctx := context.Background()
	if _, _, err := f.s.SavePlugin(ctx, f.ws, f.owner, "notion", "key", 0, keyConfig()); err != nil {
		t.Fatal(err)
	}
	if _, err := f.env.Owner.Exec(ctx, `UPDATE workspace_mcp_server SET connection_status='needs_reconnect' WHERE workspace_id=$1`, f.ws); err != nil {
		t.Fatal(err)
	}
	rows, err := f.s.Plugins(ctx, f.ws, f.member)
	if err != nil || len(rows) != 1 || rows[0].Status != "needs_reconnect" {
		t.Fatalf("%+v %v", rows, err)
	}
	row, _, err := f.s.SavePlugin(ctx, f.ws, f.owner, "notion", "key", AnyRevision, keyConfig())
	if err != nil || row.Status != "connected" {
		t.Fatalf("%+v %v", row, err)
	}
	if f.events("plugin.connected") != 2 || f.events("plugin.updated") != 0 {
		t.Fatalf("events connected=%d updated=%d", f.events("plugin.connected"), f.events("plugin.updated"))
	}
}

func TestSavePluginPermissionsConflictsAndValidation(t *testing.T) {
	f := newPluginFixture(t)
	ctx := context.Background()
	if _, _, err := f.s.SavePlugin(ctx, f.ws, f.member, "notion", "key", 0, keyConfig()); !errors.Is(err, ErrForbidden) {
		t.Fatalf("member save: %v", err)
	}
	if _, _, err := f.s.SavePlugin(ctx, f.ws, f.owner, "notion", "oauth", 0, Config{URL: "https://mcp.example.org/mcp", Headers: map[string]string{"Authorization": "x"}, OAuth: oauthConfig("a").OAuth}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("oauth with an Authorization header: %v", err)
	}
	if _, err := f.s.Create(ctx, f.ws, f.owner, "linear", Config{URL: "https://example.org/mcp"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.s.SavePlugin(ctx, f.ws, f.owner, "linear", "key", 0, keyConfig()); !errors.Is(err, ErrConflict) {
		t.Fatalf("slug equal to a custom connector name: %v", err)
	}
}

func TestPluginsAndPluginConfig(t *testing.T) {
	f := newPluginFixture(t)
	ctx := context.Background()
	if _, err := f.s.Create(ctx, f.ws, f.owner, "custom", Config{URL: "https://example.org/mcp"}); err != nil {
		t.Fatal(err)
	}
	if rows, err := f.s.Plugins(ctx, f.ws, f.member); err != nil || len(rows) != 0 {
		t.Fatalf("no plugins yet: %+v %v", rows, err)
	}
	oauth := oauthConfig("access-secret")
	oauth.Tenant = "acme"
	if _, _, err := f.s.SavePlugin(ctx, f.ws, f.owner, "notion", "oauth", 0, oauth); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.s.SavePlugin(ctx, f.ws, f.admin, "benchling", "key", 0, keyConfig()); err != nil {
		t.Fatal(err)
	}
	rows, err := f.s.Plugins(ctx, f.ws, f.member)
	if err != nil || len(rows) != 2 || rows[0].Slug != "benchling" || rows[1].Slug != "notion" {
		t.Fatalf("plugins sorted by slug, custom connectors excluded: %+v %v", rows, err)
	}
	if rows[1].ConnectedByName != "owner@lab.org" || rows[1].Tenant != "acme" || len(rows[1].SavedHeaders) != 0 || len(rows[0].SavedHeaders) != 1 || rows[0].SavedHeaders[0] != "Authorization" {
		t.Fatalf("listed rows: %+v", rows)
	}
	if listed := fmt.Sprintf("%+v", rows); strings.Contains(listed, "access-secret") || strings.Contains(listed, "refresh-1") || strings.Contains(listed, "key-1") {
		t.Fatalf("the list carries secrets: %s", listed)
	}
	if _, err := f.s.Plugins(ctx, f.ws, uuid.New()); err == nil {
		t.Fatal("a stranger must not list plugins")
	}

	got, cfg, err := f.s.PluginConfig(ctx, f.ws, f.admin, "notion")
	if err != nil || cfg.OAuth == nil || cfg.OAuth.RefreshToken != "refresh-1" || got.Revision != 1 {
		t.Fatalf("%+v %v", got, err)
	}
	if _, _, err := f.s.PluginConfig(ctx, f.ws, f.member, "notion"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("member config read: %v", err)
	}
	if _, _, err := f.s.PluginConfig(ctx, f.ws, f.owner, "figma"); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("not connected: %v", err)
	}
	summaries, err := f.s.List(ctx, f.ws, f.member)
	if err != nil {
		t.Fatal(err)
	}
	slugs := map[string]string{}
	for _, s := range summaries {
		slugs[s.Name] = s.PluginSlug
	}
	if len(slugs) != 3 || slugs["notion"] != "notion" || slugs["custom"] != "" {
		t.Fatalf("connector list plugin_slug: %v", slugs)
	}
}

func TestDeletePlugin(t *testing.T) {
	f := newPluginFixture(t)
	ctx := context.Background()
	saved, _, err := f.s.SavePlugin(ctx, f.ws, f.owner, "notion", "oauth", 0, oauthConfig("access-1"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.DeletePlugin(ctx, f.ws, f.owner, "notion", 0); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected 0: %v", err)
	}
	if _, err := f.s.DeletePlugin(ctx, f.ws, f.member, "notion", 1); !errors.Is(err, ErrForbidden) {
		t.Fatalf("member delete: %v", err)
	}
	gone, err := f.s.DeletePlugin(ctx, f.ws, f.owner, "notion", 9)
	var stale *StaleRevision
	if !errors.As(err, &stale) || stale.Revision != 1 || gone.OAuth != nil {
		t.Fatalf("stale: %v, returned sign-in %+v", err, gone.OAuth)
	}
	gone, err = f.s.DeletePlugin(ctx, f.ws, f.admin, "notion", 1)
	if err != nil || gone.ID != saved.ID || gone.OAuth == nil || gone.OAuth.RefreshToken != "refresh-1" {
		t.Fatalf("the deleted row's sign-in comes back for revocation: %+v %v", gone, err)
	}
	if f.events("plugin.disconnected") != 1 {
		t.Fatalf("disconnect event: %d", f.events("plugin.disconnected"))
	}
	if _, err := f.s.DeletePlugin(ctx, f.ws, f.owner, "notion", 1); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("already gone: %v", err)
	}
	if rows, err := f.s.Plugins(ctx, f.ws, f.owner); err != nil || len(rows) != 0 {
		t.Fatalf("%+v %v", rows, err)
	}
}

func TestCustomConnectorCallsRefusePluginOwnedRows(t *testing.T) {
	f := newPluginFixture(t)
	ctx := context.Background()
	row, _, err := f.s.SavePlugin(ctx, f.ws, f.owner, "notion", "key", 0, keyConfig())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.Update(ctx, f.ws, f.owner, row.ID, 1, "notion", Config{URL: "https://example.org/mcp"}); !errors.Is(err, ErrManagedByPlugin) {
		t.Fatalf("update: %v", err)
	}
	if err := f.s.Delete(ctx, f.ws, f.owner, row.ID, 1); !errors.Is(err, ErrManagedByPlugin) {
		t.Fatalf("delete: %v", err)
	}
	if got, cfg, err := f.s.PluginConfig(ctx, f.ws, f.owner, "notion"); err != nil || got.Revision != 1 || cfg.Headers["Authorization"] != "Bearer key-1" {
		t.Fatalf("the row must be untouched: %+v %v", got, err)
	}
}

func TestCustomConnectorsCannotCarryOAuthOrTenant(t *testing.T) {
	f := newPluginFixture(t)
	ctx := context.Background()
	custom, err := f.s.Create(ctx, f.ws, f.owner, "custom", Config{URL: "https://example.org/mcp"})
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]Config{
		"oauth":  oauthConfig("a"),
		"tenant": {URL: "https://example.org/mcp", Tenant: "acme"},
	} {
		_, createErr := f.s.Create(ctx, f.ws, f.owner, "other-"+name, c)
		_, updateErr := f.s.Update(ctx, f.ws, f.owner, custom.ID, 1, "custom", c)
		if !errors.Is(createErr, ErrInvalid) || !errors.Is(updateErr, ErrInvalid) {
			t.Errorf("%s: create %v, update %v", name, createErr, updateErr)
		}
	}
	rows, err := f.s.List(ctx, f.ws, f.owner)
	if err != nil || len(rows) != 1 || rows[0].Revision != 1 {
		t.Fatalf("a refused call must not store anything: %+v %v", rows, err)
	}
}

func TestSavePluginAutoEnablesAvailabilityOnConnectAndPreservesExplicitDisable(t *testing.T) {
	f := newPluginFixture(t)
	ctx := context.Background()

	// Initial connect (OAuth) auto-enables workspace availability.
	oauthRow, created, err := f.s.SavePlugin(ctx, f.ws, f.owner, "google-docs", "oauth", AnyRevision, oauthConfig("access-1"))
	if err != nil || !created {
		t.Fatalf("oauth connect: %+v %v %v", oauthRow, created, err)
	}
	var enabled bool
	var rev int64
	if err := f.env.Owner.QueryRow(ctx, `SELECT enabled, revision FROM workspace_availability WHERE workspace_id=$1 AND kind='mcp' AND resource_id=$2`, f.ws, oauthRow.ID.String()).Scan(&enabled, &rev); err != nil {
		t.Fatalf("oauth availability row: %v", err)
	}
	if !enabled || rev != 1 {
		t.Fatalf("oauth availability: enabled=%v rev=%d, want true, 1", enabled, rev)
	}

	// Initial connect (credentials save) also auto-enables workspace availability.
	keyRow, created, err := f.s.SavePlugin(ctx, f.ws, f.admin, "wandb", "key", 0, keyConfig())
	if err != nil || !created {
		t.Fatalf("key connect: %+v %v %v", keyRow, created, err)
	}
	if err := f.env.Owner.QueryRow(ctx, `SELECT enabled, revision FROM workspace_availability WHERE workspace_id=$1 AND kind='mcp' AND resource_id=$2`, f.ws, keyRow.ID.String()).Scan(&enabled, &rev); err != nil {
		t.Fatalf("key availability row: %v", err)
	}
	if !enabled || rev != 1 {
		t.Fatalf("key availability: enabled=%v rev=%d, want true, 1", enabled, rev)
	}

	// Explicitly disabling availability is preserved when credentials are later updated.
	if _, err := f.env.Owner.Exec(ctx, `UPDATE workspace_availability SET enabled=false, revision=revision+1 WHERE workspace_id=$1 AND kind='mcp' AND resource_id=$2`, f.ws, keyRow.ID.String()); err != nil {
		t.Fatal(err)
	}
	if _, created, err := f.s.SavePlugin(ctx, f.ws, f.owner, "wandb", "key", keyRow.Revision, keyConfig()); err != nil || created {
		t.Fatalf("key update: created=%v err=%v", created, err)
	}
	if err := f.env.Owner.QueryRow(ctx, `SELECT enabled, revision FROM workspace_availability WHERE workspace_id=$1 AND kind='mcp' AND resource_id=$2`, f.ws, keyRow.ID.String()).Scan(&enabled, &rev); err != nil {
		t.Fatalf("key availability after update: %v", err)
	}
	if enabled || rev != 2 {
		t.Fatalf("explicit disable overwritten: enabled=%v rev=%d, want false, 2", enabled, rev)
	}
}
