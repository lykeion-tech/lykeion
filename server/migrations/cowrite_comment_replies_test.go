package migrations_test

import (
	"io/fs"
	"testing"

	"github.com/google/uuid"

	"lykeion/server/internal/testutil"
	"lykeion/server/migrations"
)

// Deleting a Cowrite comment must keep its replies, clearing only parent_id,
// and the rollback must keep every comment.
func TestCowriteCommentRepliesMigration(t *testing.T) {
	env := testutil.Setup(t)
	ctx := t.Context()
	apply := func(direction string) {
		t.Helper()
		b, err := fs.ReadFile(migrations.FS, "0119_cowrite_comment_replies."+direction+".sql")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = env.Owner.Exec(ctx, string(b)); err != nil {
			t.Fatal(err)
		}
	}
	owner, ws, _ := seedWorkspace(t, env)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := env.Owner.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	project, file := uuid.New(), uuid.New()
	exec(`INSERT INTO member(workspace_id,user_id,role) VALUES ($1,$2,'owner')`, ws, owner)
	exec(`INSERT INTO coresearch_project(id,workspace_id,name,created_by,mode) VALUES ($1,$2,'paper',$3,'cowrite')`, project, ws, owner)
	exec(`INSERT INTO coresearch_file(id,workspace_id,project_id,path) VALUES ($1,$2,$3,'main.tex')`, file, ws, project)
	root, reply := uuid.New(), uuid.New()
	exec(`INSERT INTO coresearch_comment(id,workspace_id,file_id,from_pos,to_pos,quote,line,author_user_id,body) VALUES ($1,$2,$3,0,1,'p',1,$4,'root')`, root, ws, file, owner)
	exec(`INSERT INTO coresearch_comment(id,workspace_id,file_id,from_pos,to_pos,quote,line,author_user_id,body,parent_id) VALUES ($1,$2,$3,0,1,'p',1,$4,'reply',$5)`, reply, ws, file, owner, root)
	if _, err := env.Owner.Exec(ctx, `UPDATE coresearch_comment SET parent_id=id WHERE id=$1`, reply); err == nil {
		t.Fatal("a comment was allowed to answer itself")
	}
	exec(`DELETE FROM coresearch_comment WHERE id=$1`, root)
	var parent *uuid.UUID
	var workspace uuid.UUID
	if err := env.Owner.QueryRow(ctx, `SELECT parent_id, workspace_id FROM coresearch_comment WHERE id=$1`, reply).Scan(&parent, &workspace); err != nil {
		t.Fatalf("reply was deleted with its parent: %v", err)
	}
	if parent != nil || workspace != ws {
		t.Fatalf("reply after parent deletion: parent %v workspace %v", parent, workspace)
	}
	exec(`UPDATE coresearch_comment SET parent_id=NULL WHERE id=$1`, reply)
	apply("down")
	var has bool
	if err := env.Owner.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM information_schema.columns WHERE table_name='coresearch_comment' AND column_name='parent_id')`).Scan(&has); err != nil || has {
		t.Fatalf("down left parent_id (%v)", err)
	}
	var n int
	if err := env.Owner.QueryRow(ctx, `SELECT count(*) FROM coresearch_comment WHERE id=$1`, reply).Scan(&n); err != nil || n != 1 {
		t.Fatalf("down lost the reply (%v)", err)
	}
	apply("up")
	if err := env.Owner.QueryRow(ctx, `SELECT parent_id FROM coresearch_comment WHERE id=$1`, reply).Scan(&parent); err != nil || parent != nil {
		t.Fatalf("reapply %v %v", parent, err)
	}
}
