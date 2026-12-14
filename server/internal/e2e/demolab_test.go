//go:build unix

package e2e

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"lykeion/server/internal/board"
	"lykeion/server/internal/storage"
	"lykeion/server/internal/store"
	"lykeion/server/internal/testutil"
	db "lykeion/server/pkg/db/generated"
)

// TestDemoDirectorWalksTheStudy plays every beat of the hero demo and checks
// the study ends done with one completed run and one output per stage, while
// the board's other studies never move.
func TestDemoDirectorWalksTheStudy(t *testing.T) {
	env := testutil.Setup(t)
	st := &store.Store{Pool: env.App}
	ctx := context.Background()
	blobs := storage.Local{Dir: t.TempDir()}
	f, err := seedDemoLab(ctx, st)
	must(t, err)
	before := demoColumns(t, ctx, st, f)
	for beat := range demoBeats() {
		must(t, demoStep(ctx, st, blobs, f, beat))
	}
	if err := demoStep(ctx, st, blobs, f, len(demoBeats())); err == nil {
		t.Fatal("a beat past the last one must fail")
	}
	err = st.InWorkspace(ctx, f.WorkspaceID, f.OwnerID, func(tx *store.Tx) error {
		c, err := tx.Q.GetCard(ctx, demoCardParams(f))
		if err != nil {
			return err
		}
		if c.State != "done" || c.BoardColumn != board.Validation {
			t.Errorf("study ended %s/%s, want validation/done", c.BoardColumn, c.State)
		}
		for _, stage := range board.Stages {
			runs, outputs := demoStageCounts(t, ctx, tx, f, stage)
			if runs != 1 || outputs != 1 {
				t.Errorf("%s: %d completed runs and %d outputs, want 1 and 1", stage, runs, outputs)
			}
		}
		return nil
	})
	must(t, err)
	after := demoColumns(t, ctx, st, f)
	for id, col := range before {
		if id != f.StudyID && after[id] != col {
			t.Errorf("static study %s moved from %s to %s", id, col, after[id])
		}
	}
}

func demoCardParams(f demoFixture) db.GetCardParams {
	return db.GetCardParams{WorkspaceID: f.WorkspaceID, ID: f.StudyID}
}

func demoColumns(t *testing.T, ctx context.Context, st *store.Store, f demoFixture) map[uuid.UUID]string {
	t.Helper()
	cols := map[uuid.UUID]string{}
	must(t, st.InWorkspace(ctx, f.WorkspaceID, f.OwnerID, func(tx *store.Tx) error {
		cards, err := tx.Q.ListCards(ctx, f.WorkspaceID)
		for _, c := range cards {
			cols[c.ID] = c.BoardColumn + "/" + c.State
		}
		return err
	}))
	if len(cols) < 4 {
		t.Fatalf("demo board has %d studies, want the hero study and at least 3 others", len(cols))
	}
	return cols
}

func demoStageCounts(t *testing.T, ctx context.Context, tx *store.Tx, f demoFixture, stage string) (runs, outputs int) {
	t.Helper()
	rs, err := tx.Q.CardAgentRuns(ctx, db.CardAgentRunsParams{WorkspaceID: f.WorkspaceID, CardID: &f.StudyID})
	must(t, err)
	for _, r := range rs {
		if r.BoardColumn == stage && r.Status == "completed" {
			runs++
		}
	}
	recs, err := tx.Q.ListRecords(ctx, db.ListRecordsParams{WorkspaceID: f.WorkspaceID, CardID: f.StudyID, BoardColumn: stage})
	must(t, err)
	for _, r := range recs {
		if r.Kind == "output" {
			outputs++
		}
	}
	return runs, outputs
}
