package migrations_test

import (
	"errors"
	"io/fs"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"lykeion/server/internal/testutil"
	"lykeion/server/migrations"
)

func TestAccountDeletionRollsBackAndAppliesAgain(t *testing.T) {
	env := testutil.Setup(t)
	for _, name := range []string{"0109_account_deletion.down.sql", "0109_account_deletion.up.sql"} {
		b, err := fs.ReadFile(migrations.FS, name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := env.Owner.Exec(t.Context(), string(b)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

// delete_account deletes what cascades from "user" and clears what is set
// null. Either fails if a later table restricts a row on that path, or a
// set-null column is NOT NULL: give such a table an explicit step in
// delete_account, then allow it here.
func TestAccountDeletionCannotBeRestricted(t *testing.T) {
	env := testutil.Setup(t)
	rows, err := env.Owner.Query(t.Context(), `
WITH RECURSIVE gone(rel) AS (
  SELECT c.conrelid FROM pg_constraint c WHERE c.contype='f' AND c.confrelid='public."user"'::regclass AND c.confdeltype='c'
  UNION SELECT k.conrelid FROM gone g JOIN pg_constraint k ON k.confrelid=g.rel AND k.contype='f' AND k.confdeltype='c')
SELECT k.conname FROM gone g JOIN pg_constraint k ON k.confrelid=g.rel AND k.contype='f' AND k.confdeltype IN ('a','r')
UNION ALL
SELECT c.conname FROM pg_constraint c JOIN pg_attribute a ON a.attrelid=c.conrelid AND a.attnum=ANY(c.conkey)
WHERE c.contype='f' AND c.confrelid='public."user"'::regclass AND c.confdeltype='n' AND a.attnotnull
UNION ALL
SELECT c.conname FROM pg_constraint c WHERE c.contype='f' AND c.confrelid='public."user"'::regclass AND array_length(c.conkey, 1)>1`)
	if err != nil {
		t.Fatal(err)
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	if len(names) > 0 {
		t.Errorf("delete_account can't handle these constraints (restricting, NOT NULL set-null, or composite): %v", names)
	}
}

func TestOnlyTheLonePersonDeletesTheirAccount(t *testing.T) {
	env := testutil.Setup(t)
	ctx := t.Context()
	var me, other, ws uuid.UUID
	for _, q := range []struct {
		sql  string
		into *uuid.UUID
	}{{`INSERT INTO "user"(email) VALUES ('me@lab.test') RETURNING id`, &me}, {`INSERT INTO "user"(email) VALUES ('other@lab.test') RETURNING id`, &other},
		{`INSERT INTO workspace(id,slug,name) VALUES (gen_random_uuid(),'lab','Lab') RETURNING id`, &ws}} {
		if err := env.Owner.QueryRow(ctx, q.sql).Scan(q.into); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := env.Owner.Exec(ctx, `INSERT INTO member(workspace_id,user_id,role) VALUES ($1,$2,'owner')`, ws, me); err != nil {
		t.Fatal(err)
	}
	try := func(as uuid.UUID) error {
		tx, err := env.App.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(ctx)
		if _, err := tx.Exec(ctx, `SELECT set_config('app.user_id', $1, true)`, as.String()); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, `SELECT delete_account($1)`, me); err != nil {
			return err
		}
		return tx.Commit(ctx)
	}
	code := func(err error) string {
		var e *pgconn.PgError
		if errors.As(err, &e) {
			return e.Code
		}
		return ""
	}
	if err := try(other); code(err) != "42501" {
		t.Errorf("someone else: %v", err)
	}
	if err := try(me); code(err) != "55000" {
		t.Errorf("still a member: %v", err)
	}
	if _, err := env.Owner.Exec(ctx, `DELETE FROM member WHERE user_id=$1`, me); err != nil {
		t.Fatal(err)
	}
	if err := try(me); err != nil {
		t.Fatalf("alone: %v", err)
	}
	if err := try(me); code(err) != "P0002" {
		t.Errorf("twice: %v", err)
	}
}
