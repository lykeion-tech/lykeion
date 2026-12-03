package daemon

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"lykeion/server/internal/store"
	"lykeion/server/pkg/agent"
	db "lykeion/server/pkg/db/generated"
)

// A reply run answers the owner read-only with no tools, takes no comments
// mid-turn, saves no outputs and posts its answer as its hand-in.
func TestDaemonReplyRunHasNoTools(t *testing.T) {
	ctx := context.Background()
	f := fixture(t)
	_, err := f.env.Owner.Exec(ctx, "DELETE FROM agent_run WHERE id=$1", f.id)
	must(t, err)
	id, err := daemonID(f.cfg.StateDir, f.cfg.Server)
	must(t, err)
	rts, err := f.runs.Register(ctx, f.user, f.ws, id, f.cfg.Device, []string{"claude"}, nil, agent.Platform{})
	must(t, err)
	must(t, f.runs.Store.InWorkspace(ctx, f.ws, f.user, func(tx *store.Tx) error {
		r, err := tx.Q.InsertReplyAgentRun(ctx, db.InsertReplyAgentRunParams{WorkspaceID: f.ws, CardID: f.card, BoardColumn: "grounding", Round: 1,
			Harness: "claude", PinnedRuntimeID: &rts[0].ID, Prompt: "The owner asks: why 7?", Skill: "# Replier"})
		f.id = r.ID
		return err
	}))
	f.handInOutput = `{"status":"done","reason":null,"answer":"Because the cohort said so.","needs":"none","cites":[]}`
	calls, paths, failed := handInRun(t, f, func(o agent.ExecOptions) {
		if o.Lab || !o.ReadOnly || !o.NoTools || o.Input != nil || len(o.ReadDirs) != 0 || o.WebSearch {
			t.Errorf("reply run launched with lab %v, read-only %v, no tools %v, input %v, read dirs %v, web %v", o.Lab, o.ReadOnly, o.NoTools, o.Input != nil, o.ReadDirs, o.WebSearch)
		}
		// A file left in outputs is never sent.
		must(t, os.MkdirAll(filepath.Join(o.Dir, "outputs"), 0700))
		must(t, os.WriteFile(filepath.Join(o.Dir, "outputs", "notes.txt"), []byte("x"), 0600))
	}, nil)
	if len(calls) != 1 || f.status(t) != "completed" {
		t.Fatalf("calls %v, status %s, failure %v", calls, f.status(t), failed)
	}
	for _, p := range paths {
		if strings.HasPrefix(p, "/api/role/") {
			t.Fatalf("the reply run reached %s", p)
		}
	}
	var answer string
	must(t, f.env.Owner.QueryRow(ctx, "SELECT body->'hand_in'->>'answer' FROM record WHERE agent_run_id = $1 AND kind = 'hand_in'", f.id).Scan(&answer))
	if answer != "Because the cohort said so." {
		t.Fatalf("hand-in answer %q", answer)
	}
}
