package migrations_test

import (
	"io/fs"
	"testing"

	"github.com/google/uuid"

	"lykeion/server/internal/testutil"
	"lykeion/server/migrations"
)

func TestProofsRollBackAndApplyAgain(t *testing.T) {
	env := testutil.Setup(t)
	ctx := t.Context()
	user, ws, study, proof := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := env.Owner.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	refuse := func(sql string, args ...any) {
		t.Helper()
		if _, err := env.Owner.Exec(ctx, sql, args...); err == nil {
			t.Errorf("accepted: %s", sql)
		}
	}
	exec(`INSERT INTO "user"(id,email) VALUES($1,'proofs@lab.test')`, user)
	exec(`INSERT INTO workspace(id,slug,name) VALUES($1,'proofs','p')`, ws)
	seed := func() {
		t.Helper()
		exec(`INSERT INTO card(id,workspace_id,number,title,question,owner_id,board_column,kind) VALUES($1,$2,2,'t','q',$3,'grounding','proof')`, proof, ws, user)
		exec(`INSERT INTO proof(card_id,workspace_id,asked_in,lean_version,mathlib_revision,mathlib_commit,source_card_id) VALUES($1,$2,'lean','l','r','c',$3)`, proof, ws, study)
		exec(`INSERT INTO agent(workspace_id,owner_id,harness,name,stage) VALUES($1,$2,'claude','Prover','proof')`, ws, user)
		exec(`INSERT INTO field_pack(workspace_id,name,version,sha256,manifest,blob_key,source,stage) VALUES($1,'Proof Team','1','s','{}','b','shipped','proof')`, ws)
	}
	// An older server names no kind: its card is a study.
	exec(`INSERT INTO card(id,workspace_id,number,title,question,owner_id,board_column) VALUES($1,$2,1,'t','q',$3,'grounding')`, study, ws, user)
	seed()
	if n := count(t, env.Owner, `SELECT count(*) FROM card WHERE id=$1 AND kind='study'`, study); n != 1 {
		t.Fatal("the default kind isn't study")
	}
	refuse(`UPDATE card SET kind='study' WHERE id=$1`, proof)
	refuse(`UPDATE card SET kind='proof' WHERE id=$1`, study)
	refuse(`UPDATE proof SET result='proved' WHERE card_id=$1`, proof)
	refuse(`UPDATE proof SET statement='s' WHERE card_id=$1`, proof)
	exec(`UPDATE proof SET result='not_settled' WHERE card_id=$1`, proof)
	exec(`UPDATE proof SET statement='s', statement_sha256='h', approved_by=$2, approved_at=now(), result='proved' WHERE card_id=$1`, proof, user)

	for _, name := range []string{"0113_proofs.down.sql", "0113_proofs.up.sql"} {
		b, err := fs.ReadFile(migrations.FS, name)
		if err != nil {
			t.Fatal(err)
		}
		exec(string(b))
		if n := count(t, env.Owner, `SELECT count(*) FROM card`); n != 1 {
			t.Fatalf("%s left %d cards, want only the study", name, n)
		}
	}
	exec(`DELETE FROM agent WHERE name='Prover'`)
	exec(`DELETE FROM field_pack WHERE name='Proof Team'`)
	seed()
	// The study a proof came from can go, and a proof goes with its card.
	exec(`DELETE FROM card WHERE id=$1`, study)
	if n := count(t, env.Owner, `SELECT count(*) FROM proof WHERE card_id=$1 AND source_card_id IS NULL`, proof); n != 1 {
		t.Fatal("deleting the source study changed more than the link")
	}
	exec(`DELETE FROM card WHERE id=$1`, proof)
	if n := count(t, env.Owner, `SELECT count(*) FROM proof`); n != 0 {
		t.Fatal("the proof outlived its card")
	}
}
