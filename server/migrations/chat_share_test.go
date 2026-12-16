package migrations_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"lykeion/server/internal/testutil"
	db "lykeion/server/pkg/db/generated"
)

type shareLab struct {
	ws, owner, member, card, conversation uuid.UUID
}

// seedShareLab makes a workspace with an owner and a member, a study owned by
// the owner and the owner's personal Aristotle conversation.
func seedShareLab(t *testing.T, env *testutil.Env, slug string) shareLab {
	t.Helper()
	ctx := t.Context()
	l := shareLab{ws: uuid.New(), owner: uuid.New(), member: uuid.New(), card: uuid.New(), conversation: uuid.New()}
	agent, project, chat := uuid.New(), uuid.New(), uuid.New()
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO "user"(id,email) VALUES ($1,$3||'-owner@lab.test'),($2,$3||'-member@lab.test')`, []any{l.owner, l.member, slug}},
		{`INSERT INTO workspace(id,slug,name) VALUES ($1,$2,$2)`, []any{l.ws, slug}},
		{`INSERT INTO member(workspace_id,user_id,role) VALUES ($1,$2,'owner'),($1,$3,'member')`, []any{l.ws, l.owner, l.member}},
		{`INSERT INTO card(id,workspace_id,number,title,question,owner_id,board_column) VALUES ($1,$2,1,'t','q',$3,'grounding')`, []any{l.card, l.ws, l.owner}},
		{`INSERT INTO agent(id,workspace_id,owner_id,harness,name) VALUES ($1,$2,$3,'claude','Aristotle')`, []any{agent, l.ws, l.owner}},
		{`INSERT INTO coresearch_project(id,workspace_id,name,created_by,conversation_owner_id) VALUES ($1,$2,'p',$3,$3)`, []any{project, l.ws, l.owner}},
		{`INSERT INTO coresearch_member(workspace_id,project_id,user_id,role) VALUES ($1,$2,$3,'owner')`, []any{l.ws, project, l.owner}},
		{`INSERT INTO coresearch_chat(id,workspace_id,project_id,owner_id,mode,cli) VALUES ($1,$2,$3,$4,'experiment','claude')`, []any{chat, l.ws, project, l.owner}},
		{`INSERT INTO coresearch_conversation(id,workspace_id,owner_id,agent_id,project_id,chat_id) VALUES ($1,$2,$3,$4,$5,$6)`, []any{l.conversation, l.ws, l.owner, agent, project, chat}},
	} {
		if _, err := env.Owner.Exec(ctx, q.sql, q.args...); err != nil {
			t.Fatalf("%s: %v", q.sql, err)
		}
	}
	return l
}

// share inserts a share as the owning role, bypassing RLS.
func (l shareLab) share(t *testing.T, env *testutil.Env, card, conversation *uuid.UUID, hash string) {
	t.Helper()
	if _, err := env.Owner.Exec(t.Context(), `INSERT INTO chat_share(workspace_id,owner_id,card_id,conversation_id,token_hash,token_sealed,snapshot,taken_at)
VALUES ($1,$2,$3,$4,$5,'\x00','{"v":1}',now())`, l.ws, l.owner, card, conversation, hash); err != nil {
		t.Fatal(err)
	}
}

// asApp runs fn as lykeion_app with the given app.* settings, then rolls back.
func asApp(t *testing.T, env *testutil.Env, settings map[string]string, fn func(pgx.Tx)) {
	t.Helper()
	ctx := t.Context()
	tx, err := env.App.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(context.Background())
	for k, v := range settings {
		if _, err := tx.Exec(ctx, `SELECT set_config($1, $2, true)`, k, v); err != nil {
			t.Fatal(err)
		}
	}
	fn(tx)
}

func count(t *testing.T, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := q.QueryRow(t.Context(), sql, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return n
}

func TestChatShareOwnerBranch(t *testing.T) {
	env := testutil.Setup(t)
	l := seedShareLab(t, env, "lab")
	asApp(t, env, map[string]string{"app.workspace_id": l.ws.String(), "app.user_id": l.owner.String()}, func(tx pgx.Tx) {
		ctx := t.Context()
		q := db.New(tx)
		row, err := q.UpsertCardShare(ctx, db.UpsertCardShareParams{ID: uuid.New(), CardID: &l.card, TokenHash: "h1", TokenSealed: []byte{1}, Snapshot: []byte(`{"v":1}`), TakenAt: time.Now()})
		if err != nil {
			t.Fatal(err)
		}
		again, err := q.UpsertCardShare(ctx, db.UpsertCardShareParams{ID: uuid.New(), CardID: &l.card, TokenHash: "h2", TokenSealed: []byte{2}, Snapshot: []byte(`{"v":2}`), TakenAt: time.Now()})
		if err != nil {
			t.Fatal(err)
		}
		if again.ID != row.ID || again.TokenHash != "h1" || string(again.Snapshot) != `{"v": 2}` {
			t.Errorf("upsert replaced the token or kept the snapshot: %+v", again)
		}
		if got, err := q.GetCardShare(ctx, &l.card); err != nil || got.ID != row.ID {
			t.Errorf("owner reads %v %v", got.ID, err)
		}
		if _, err := q.UpsertConversationShare(ctx, db.UpsertConversationShareParams{ID: uuid.New(), ConversationID: &l.conversation, TokenHash: "h3", TokenSealed: []byte{3}, Snapshot: []byte(`{}`), TakenAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
		if n := count(t, tx, `SELECT count(*) FROM chat_share`); n != 2 {
			t.Errorf("owner sees %d shares, want 2", n)
		}
		_, err = tx.Exec(ctx, `INSERT INTO chat_share(workspace_id,owner_id,card_id,conversation_id,token_hash,token_sealed,snapshot,taken_at) VALUES ($1,$2,$3,$4,'h4','\x00','{}',now())`, l.ws, l.owner, l.card, l.conversation)
		var e *pgconn.PgError
		if !errors.As(err, &e) || e.Code != "23514" {
			t.Errorf("card and conversation both set: %v", err)
		}
	})
	l.share(t, env, &l.card, nil, "h1")
	asApp(t, env, map[string]string{"app.workspace_id": l.ws.String(), "app.user_id": l.member.String()}, func(tx pgx.Tx) {
		if n := count(t, tx, `SELECT count(*) FROM chat_share`); n != 0 {
			t.Errorf("another member sees %d shares", n)
		}
		if n, err := db.New(tx).DeleteCardShare(t.Context(), &l.card); err != nil || n != 0 {
			t.Errorf("another member deletes %d %v", n, err)
		}
	})
	asApp(t, env, map[string]string{"app.workspace_id": l.ws.String(), "app.user_id": l.owner.String()}, func(tx pgx.Tx) {
		if n, err := db.New(tx).DeleteCardShare(t.Context(), &l.card); err != nil || n != 1 {
			t.Errorf("owner deletes %d %v", n, err)
		}
	})
}

func TestChatShareTokenBranch(t *testing.T) {
	env := testutil.Setup(t)
	l := seedShareLab(t, env, "lab")
	l.share(t, env, &l.card, nil, "right")
	l.share(t, env, nil, &l.conversation, "other")
	reader := uuid.New()
	if _, err := env.Owner.Exec(t.Context(), `INSERT INTO "user"(id,email) VALUES ($1,'reader@else.test')`, reader); err != nil {
		t.Fatal(err)
	}
	asApp(t, env, map[string]string{"app.user_id": reader.String()}, func(tx pgx.Tx) {
		ctx := t.Context()
		q := db.New(tx)
		if err := q.SetShareTokenHash(ctx, "right"); err != nil {
			t.Fatal(err)
		}
		if snap, err := q.SharedSnapshot(ctx, "right"); err != nil || string(snap) != `{"v": 1}` {
			t.Errorf("reader reads %s %v", snap, err)
		}
		if n := count(t, tx, `SELECT count(*) FROM chat_share`); n != 1 {
			t.Errorf("reader sees %d shares, want exactly 1", n)
		}
		for _, sql := range []string{`UPDATE chat_share SET snapshot='{}'`, `DELETE FROM chat_share`} {
			tag, err := tx.Exec(ctx, sql)
			if err != nil || tag.RowsAffected() != 0 {
				t.Errorf("%s: %d rows %v", sql, tag.RowsAffected(), err)
			}
		}
		for _, table := range []string{"card", "coresearch_conversation"} {
			if n := count(t, tx, `SELECT count(*) FROM `+table); n != 0 {
				t.Errorf("reader sees %d rows of %s", n, table)
			}
		}
		if err := q.SetShareTokenHash(ctx, "wrong"); err != nil {
			t.Fatal(err)
		}
		if n := count(t, tx, `SELECT count(*) FROM chat_share`); n != 0 {
			t.Errorf("wrong hash sees %d shares", n)
		}
		if _, err := q.SharedSnapshot(ctx, "wrong"); !errors.Is(err, pgx.ErrNoRows) {
			t.Errorf("wrong hash: %v", err)
		}
	})
}

func TestChatShareCascades(t *testing.T) {
	env := testutil.Setup(t)
	ctx := t.Context()
	for _, c := range []struct {
		name, delete string
		arg          func(shareLab) uuid.UUID
	}{
		{"card", `DELETE FROM card WHERE id=$1`, func(l shareLab) uuid.UUID { return l.card }},
		{"conversation", `DELETE FROM coresearch_conversation WHERE id=$1`, func(l shareLab) uuid.UUID { return l.conversation }},
		{"member", `DELETE FROM member WHERE user_id=$1`, func(l shareLab) uuid.UUID { return l.owner }},
		{"workspace", `DELETE FROM workspace WHERE id=$1`, func(l shareLab) uuid.UUID { return l.ws }},
	} {
		l := seedShareLab(t, env, c.name)
		l.share(t, env, &l.card, nil, c.name+"-card")
		l.share(t, env, nil, &l.conversation, c.name+"-conversation")
		if _, err := env.Owner.Exec(ctx, c.delete, c.arg(l)); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		left := count(t, env.Owner, `SELECT count(*) FROM chat_share WHERE workspace_id=$1`, l.ws)
		want := 1
		if c.name == "member" || c.name == "workspace" {
			want = 0
		}
		if left != want {
			t.Errorf("after deleting the %s, %d shares remain, want %d", c.name, left, want)
		}
	}
}

// A share stays with the person who made it, so it relies on neither a study
// nor a personal conversation ever changing owner. Handing over a departing
// member's projects must leave their personal conversation theirs.
func TestChatShareSourceOwnersDoNotMove(t *testing.T) {
	env := testutil.Setup(t)
	ctx := t.Context()
	l := seedShareLab(t, env, "lab")
	heir := uuid.New()
	if _, err := env.Owner.Exec(ctx, `INSERT INTO "user"(id,email) VALUES ($1,'heir@lab.test')`, heir); err != nil {
		t.Fatal(err)
	}
	if _, err := env.Owner.Exec(ctx, `INSERT INTO member(workspace_id,user_id,role,created_at) VALUES ($1,$2,'owner',now()-interval '1 day')`, l.ws, heir); err != nil {
		t.Fatal(err)
	}
	tx, err := env.App.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(context.Background())
	for k, v := range map[string]string{"app.workspace_id": l.ws.String(), "app.user_id": l.owner.String()} {
		if _, err := tx.Exec(ctx, `SELECT set_config($1, $2, true)`, k, v); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := tx.Exec(ctx, `SELECT coresearch_hand_over($1)`, l.owner); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if n := count(t, env.Owner, `SELECT count(*) FROM coresearch_conversation WHERE id=$1 AND owner_id=$2`, l.conversation, l.owner); n != 1 {
		t.Error("the personal conversation changed owner")
	}
	if n := count(t, env.Owner, `SELECT count(*) FROM coresearch_conversation c JOIN coresearch_member m ON m.project_id=c.project_id WHERE c.id=$1 AND m.user_id=$2`, l.conversation, heir); n != 0 {
		t.Error("the heir joined the personal conversation's project")
	}
	if n := count(t, env.Owner, `SELECT count(*) FROM card WHERE id=$1 AND owner_id=$2`, l.card, l.owner); n != 1 {
		t.Error("the study changed owner")
	}
}
