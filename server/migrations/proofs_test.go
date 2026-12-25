package migrations_test

import (
	"io/fs"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"lykeion/server/internal/testutil"
	"lykeion/server/migrations"
)

func TestProofsRollBackAndApplyAgain(t *testing.T) {
	env := testutil.Setup(t)
	ctx := t.Context()
	user, ws, study, proof, machine := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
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
	exec(`INSERT INTO runtime(id,workspace_id,owner_id,daemon_id,harness) VALUES($1,$2,$3,'d','claude')`, machine, ws, user)
	seed := func() {
		t.Helper()
		exec(`INSERT INTO card(id,workspace_id,number,title,question,owner_id,board_column,kind) VALUES($1,$2,2,'t','q',$3,'grounding','proof')`, proof, ws, user)
		exec(`INSERT INTO proof(card_id,workspace_id,asked_in,lean_version,mathlib_revision,mathlib_commit,source_card_id) VALUES($1,$2,'lean','l','r','c',$3)`, proof, ws, study)
		exec(`INSERT INTO agent(workspace_id,owner_id,harness,name,stage) VALUES($1,$2,'claude','Prover','proof')`, ws, user)
		exec(`INSERT INTO agent(workspace_id,owner_id,harness,name,stage,visibility,laboratory,runtime_id) VALUES($1,$2,'claude','Shared prover','proof','workspace','built-in',$3)`, ws, user, machine)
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

	const failed = `INSERT INTO agent_run(workspace_id,card_id,responsible_user_id,board_column,round,role,harness,prompt,failure_reason) VALUES($1,$2,$3,'grounding',1,'agent','claude','p','lean_setup')`
	exec(failed, ws, proof, user)
	exec(failed, ws, study, user)
	for _, name := range []string{"0113_proofs.down.sql", "0113_proofs.up.sql"} {
		b, err := fs.ReadFile(migrations.FS, name)
		if err != nil {
			t.Fatal(err)
		}
		exec(string(b))
		if n := count(t, env.Owner, `SELECT count(*) FROM card`); n != 1 {
			t.Fatalf("%s left %d cards, want only the study", name, n)
		}
		if n := count(t, env.Owner, `SELECT count(*) FROM agent_run WHERE failure_reason='runtime_offline'`); n != 1 {
			t.Fatalf("%s: the run's reason was lost", name)
		}
		// 0100's and 0067's functions come back, and go again.
		if n := count(t, env.Owner, `SELECT count(*) FROM pg_proc WHERE proname='mark_queue_offline' AND prosrc LIKE '%agent_run_laboratory%' OR proname='agent_run_laboratory' AND prosrc LIKE '%proof%'`); n != map[string]int{"0113_proofs.up.sql": 2}[name] {
			t.Fatalf("%s: %d of its functions", name, n)
		}
	}
	if n := count(t, env.Owner, `SELECT count(*) FROM agent WHERE stage='' AND laboratory='' AND runtime_id IS NULL`); n != 2 {
		t.Fatalf("%d of 2 proof agents left without a stage, laboratory or machine", n)
	}
	exec(`DELETE FROM agent`)
	exec(`DELETE FROM field_pack WHERE name='Proof Team'`)
	seed()
	// The approver's account can go: the proof keeps what they approved.
	exec(`UPDATE proof SET statement='s', statement_sha256='h', approved_by=$2, approved_at=now(), result='proved' WHERE card_id=$1`, proof, user)
	asApp(t, env, map[string]string{"app.workspace_id": ws.String(), "app.user_id": user.String()}, func(tx pgx.Tx) {
		if _, err := tx.Exec(ctx, `SELECT delete_account($1)`, user); err != nil {
			t.Fatal(err)
		}
		if n := count(t, tx, `SELECT count(*) FROM proof p JOIN "user" u ON u.id=p.approved_by
			WHERE p.card_id=$1 AND p.statement='s' AND p.statement_sha256='h' AND p.result='proved' AND u.deleted_at IS NOT NULL AND u.name='Deleted user'`, proof); n != 1 {
			t.Error("deleting the approver's account changed the proof")
		}
	})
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
