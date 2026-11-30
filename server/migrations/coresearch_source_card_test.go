package migrations_test

import (
	"io/fs"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"lykeion/server/internal/testutil"
	"lykeion/server/migrations"
)

func TestCoresearchSourceCardMigration(t *testing.T) {
	env := testutil.Setup(t)
	ctx := t.Context()
	owner, ws, card := seedWorkspace(t, env)
	p := uuid.New()
	if _, err := env.Owner.Exec(ctx, `INSERT INTO coresearch_project(id,workspace_id,name,created_by,source_card_id) VALUES ($1,$2,'paper',$3,$4)`, p, ws, owner, card); err != nil {
		t.Fatal(err)
	}
	if _, err := env.Owner.Exec(ctx, `DELETE FROM card WHERE id=$1`, card); err != nil {
		t.Fatal(err)
	}
	var null bool
	if err := env.Owner.QueryRow(ctx, `SELECT source_card_id IS NULL FROM coresearch_project WHERE id=$1`, p).Scan(&null); err != nil || !null {
		t.Fatalf("project must survive with NULL source: %v %v", null, err)
	}
	// A card from another workspace violates the composite FK.
	ws2, card2 := uuid.New(), uuid.New()
	if _, err := env.Owner.Exec(ctx, `INSERT INTO workspace (id, slug, name) VALUES ($1, 's2', 'w2')`, ws2); err != nil {
		t.Fatal(err)
	}
	if _, err := env.Owner.Exec(ctx, `INSERT INTO card (id, workspace_id, number, title, question, owner_id, board_column) VALUES ($1, $2, 1, 't', 'q', $3, 'grounding')`, card2, ws2, owner); err != nil {
		t.Fatal(err)
	}
	_, err := env.Owner.Exec(ctx, `INSERT INTO coresearch_project(workspace_id,name,created_by,source_card_id) VALUES ($1,'x',$2,$3)`, ws, owner, card2)
	if pg, ok := err.(*pgconn.PgError); !ok || pg.Code != "23503" {
		t.Fatalf("want 23503, got %v", err)
	}
}

func TestCoresearchSourceCardRollback(t *testing.T) {
	env := testutil.Setup(t)
	ctx := t.Context()
	down, err := fs.ReadFile(migrations.FS, "0096_coresearch_source_card.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.Owner.Exec(ctx, string(down)); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := env.Owner.QueryRow(ctx, `SELECT count(*) FROM information_schema.columns WHERE table_name='coresearch_project' AND column_name='source_card_id'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("column still present: %d %v", n, err)
	}
}
