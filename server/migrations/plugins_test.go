package migrations_test

import (
	"testing"

	"github.com/google/uuid"
	"lykeion/server/internal/testutil"
)

func TestPluginColumnsDefaultAndStayUnique(t *testing.T) {
	env := testutil.Setup(t)
	user, ws, _ := seedWorkspace(t, env)
	insert := func(name string, slug *string) error {
		_, err := env.Owner.Exec(t.Context(), `INSERT INTO workspace_mcp_server (workspace_id, id, name, transport, config_ciphertext, created_by, plugin_slug)
			VALUES ($1, $2, $3, 'url', decode(repeat('ab', 40), 'hex'), $4, $5)`, ws, uuid.New(), name, user, slug)
		return err
	}
	notion := "notion"
	if err := insert("custom", nil); err != nil {
		t.Fatal(err)
	}
	if err := insert("notion", &notion); err != nil {
		t.Fatal(err)
	}
	if err := insert("notion-again", &notion); err == nil {
		t.Fatal("one server per plugin and workspace")
	}
	var kind, status string
	if err := env.Owner.QueryRow(t.Context(), `SELECT auth_kind, connection_status FROM workspace_mcp_server WHERE name = 'custom'`).Scan(&kind, &status); err != nil || kind != "manual" || status != "connected" {
		t.Fatalf("defaults %q %q %v", kind, status, err)
	}
	bad := "Not A Slug"
	if err := insert("bad", &bad); err == nil {
		t.Fatal("a slug must be lowercase letters, digits and dashes")
	}
}

func TestPluginOAuthStateIsPerWorkspaceAndSealed(t *testing.T) {
	env := testutil.Setup(t)
	user, a, _ := seedWorkspace(t, env)
	if _, err := env.Owner.Exec(t.Context(), `INSERT INTO plugin_oauth_state (workspace_id, user_id, plugin_slug, pending_ciphertext, expires_at)
		VALUES ($1, $2, 'notion', '\x00', now())`, a, user); err == nil {
		t.Fatal("a one-byte value is not a sealed bundle")
	}
	if _, err := env.Owner.Exec(t.Context(), `INSERT INTO plugin_oauth_state (workspace_id, user_id, plugin_slug, pending_ciphertext, expires_at)
		VALUES ($1, $2, 'notion', decode(repeat('ab', 40), 'hex'), now() + interval '10 minutes')`, a, user); err != nil {
		t.Fatal(err)
	}
	if _, err := env.App.Exec(t.Context(), `SELECT 1 FROM plugin_oauth_state`); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := env.App.QueryRow(t.Context(), `SELECT count(*) FROM plugin_oauth_state`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("without a workspace set, the app role sees %d rows (%v)", n, err)
	}
}
