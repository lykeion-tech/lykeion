package availability_test

import (
	"testing"

	"github.com/google/uuid"
	"lykeion/server/internal/availability"
	"lykeion/server/internal/store"
	"lykeion/server/internal/testutil"
)

func TestManagedPluginAvailabilityTogglePersists(t *testing.T) {
	env := testutil.Setup(t)
	ctx := t.Context()
	st := &store.Store{Pool: env.App}
	ws, user, pluginID, customID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	for _, seed := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO "user"(id,email) VALUES($1,'avail-plugin@lab.org')`, []any{user}},
		{`INSERT INTO workspace(id,slug,name) VALUES($1,'avail-plugin','avail-plugin')`, []any{ws}},
		{`INSERT INTO member(workspace_id,user_id,role) VALUES($1,$2,'owner')`, []any{ws, user}},
		{`INSERT INTO workspace_mcp_server(workspace_id,id,name,transport,config_ciphertext,created_by,plugin_slug,auth_kind) VALUES($1,$2,'google-docs','url',$3,$4,'google-docs','oauth')`, []any{ws, pluginID, []byte("sealed"), user}},
		{`INSERT INTO workspace_mcp_server(workspace_id,id,name,transport,config_ciphertext,created_by) VALUES($1,$2,'custom-srv','url',$3,$4)`, []any{ws, customID, []byte("sealed"), user}},
	} {
		if _, err := env.Owner.Exec(ctx, seed.sql, seed.args...); err != nil {
			t.Fatal(err)
		}
	}

	// Managed plugin: Set(..., false) must be observed by Get(...) as Enabled == false.
	saved, err := availability.Set(ctx, st, ws, user, "mcp", pluginID.String(), 0, false)
	if err != nil || saved.Enabled || saved.Revision != 1 {
		t.Fatalf("disable plugin: got %+v, err=%v", saved, err)
	}
	var got availability.Policy
	if err := st.InWorkspace(ctx, ws, user, func(tx *store.Tx) error {
		var err error
		got, err = availability.Get(ctx, tx, "mcp", pluginID.String())
		return err
	}); err != nil {
		t.Fatalf("get disabled plugin: %v", err)
	}
	if got.Enabled || got.Revision != 1 {
		t.Fatalf("expected disabled plugin policy {false 1}, got %+v", got)
	}

	// Re-enabling managed plugin persists Enabled == true.
	saved, err = availability.Set(ctx, st, ws, user, "mcp", pluginID.String(), 1, true)
	if err != nil || !saved.Enabled || saved.Revision != 2 {
		t.Fatalf("re-enable plugin: got %+v, err=%v", saved, err)
	}
	if err := st.InWorkspace(ctx, ws, user, func(tx *store.Tx) error {
		var err error
		got, err = availability.Get(ctx, tx, "mcp", pluginID.String())
		return err
	}); err != nil {
		t.Fatalf("get re-enabled plugin: %v", err)
	}
	if !got.Enabled || got.Revision != 2 {
		t.Fatalf("expected re-enabled plugin policy {true 2}, got %+v", got)
	}

	// Custom MCP server keeps legacy availability behavior (Enabled == true).
	if _, err := availability.Set(ctx, st, ws, user, "mcp", customID.String(), 0, false); err != nil {
		t.Fatalf("disable custom: %v", err)
	}
	if err := st.InWorkspace(ctx, ws, user, func(tx *store.Tx) error {
		var err error
		got, err = availability.Get(ctx, tx, "mcp", customID.String())
		return err
	}); err != nil {
		t.Fatalf("get custom: %v", err)
	}
	if !got.Enabled || got.Revision != 1 {
		t.Fatalf("expected legacy custom policy {true 1}, got %+v", got)
	}
}
