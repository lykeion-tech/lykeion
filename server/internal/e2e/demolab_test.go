//go:build unix

package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"lykeion/server/internal/board"
	"lykeion/server/internal/storage"
	"lykeion/server/internal/store"
	"lykeion/server/internal/testutil"
	db "lykeion/server/pkg/db/generated"
)

// TestDemoDirectorWalksTheStudy plays every beat of the hero demo and checks
// the study ends done with one completed run and one output per stage, while
// each supporting study, already working when the video starts, advances once.
func TestDemoDirectorWalksTheStudy(t *testing.T) {
	env := testutil.Setup(t)
	st := &store.Store{Pool: env.App}
	ctx := context.Background()
	blobs := storage.Local{Dir: t.TempDir()}
	f, err := seedDemoLab(ctx, st)
	must(t, err)
	running := demoRunning(t, ctx, st, f)
	if len(running) != 4 {
		t.Fatalf("%d supporting studies have a running agent at the start, want 4", len(running))
	}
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
		// The dashboard refreshes Generated files on record events, as for a real upload.
		events, err := tx.Q.CardEventsAfter(ctx, db.CardEventsAfterParams{WorkspaceID: f.WorkspaceID, CardID: f.StudyID})
		if err != nil {
			return err
		}
		created := 0
		for _, e := range events {
			var p struct{ Kind string }
			if e.Type == "record.created" && json.Unmarshal(e.Payload, &p) == nil && p.Kind == "output" {
				created++
			}
		}
		if created != len(board.Stages) {
			t.Errorf("%d output record.created events, want %d", created, len(board.Stages))
		}
		return nil
	})
	must(t, err)
	want := map[string]string{
		"Which controls matter in urban air quality comparisons?": "hypotheses/working",
		"Does reflective paving cool nearby sidewalks?":           "experimentation/working",
		"How sensitive is trail erosion to rainfall intensity?":   "validation/working",
		"Does a cooling estimate survive a held-out block?":       "validation/done",
		"How does tree shade change street temperatures?":         "validation/done",
	}
	got := demoColumns(t, ctx, st, f)
	for title, end := range want {
		if got[title] != end {
			t.Errorf("%q ended %q, want %q", title, got[title], end)
		}
	}
}

func demoCardParams(f demoFixture) db.GetCardParams {
	return db.GetCardParams{WorkspaceID: f.WorkspaceID, ID: f.StudyID}
}

func demoColumns(t *testing.T, ctx context.Context, st *store.Store, f demoFixture) map[string]string {
	t.Helper()
	cols := map[string]string{}
	must(t, st.InWorkspace(ctx, f.WorkspaceID, f.OwnerID, func(tx *store.Tx) error {
		cards, err := tx.Q.ListCards(ctx, f.WorkspaceID)
		for _, c := range cards {
			cols[c.Title] = c.BoardColumn + "/" + c.State
		}
		return err
	}))
	return cols
}

// demoRunning names the studies whose agent is running.
func demoRunning(t *testing.T, ctx context.Context, st *store.Store, f demoFixture) []string {
	t.Helper()
	var titles []string
	must(t, st.InWorkspace(ctx, f.WorkspaceID, f.OwnerID, func(tx *store.Tx) error {
		cards, err := tx.Q.ListCards(ctx, f.WorkspaceID)
		if err != nil {
			return err
		}
		for _, c := range cards {
			runs, err := tx.Q.CardAgentRuns(ctx, db.CardAgentRunsParams{WorkspaceID: f.WorkspaceID, CardID: &c.ID})
			if err != nil {
				return err
			}
			for _, r := range runs {
				if r.Status == "running" {
					titles = append(titles, c.Title)
				}
			}
		}
		return nil
	}))
	return titles
}

func demoStageCounts(t *testing.T, ctx context.Context, tx *store.Tx, f demoFixture, stage string) (runs, outputs int) {
	t.Helper()
	rs, err := tx.Q.CardAgentRuns(ctx, db.CardAgentRunsParams{WorkspaceID: f.WorkspaceID, CardID: &f.StudyID})
	must(t, err)
	for _, r := range rs {
		if r.BoardColumn != stage || r.Status != "completed" {
			continue
		}
		runs++
		// The run card shows a Claude run's answer from its final-output status.
		msgs, err := tx.Q.AgentRunMessagesAll(ctx, db.AgentRunMessagesAllParams{WorkspaceID: f.WorkspaceID, AgentRunID: r.ID})
		must(t, err)
		final := false
		for _, m := range msgs {
			var body struct{ Text string }
			if m.Type == "status" && m.Tool == "lykeion.final_output" && json.Unmarshal(m.Content, &body) == nil && body.Text != "" {
				final = true
			}
		}
		if !final {
			t.Errorf("%s run %s has no final output message", stage, r.ID)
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

// TestDemoLabRoutes checks the recorder's two lab routes: only the lab owner
// reads the fixture or plays a beat, and a beat past the last one is refused.
func TestDemoLabRoutes(t *testing.T) {
	env := testutil.Setup(t)
	lab := newDemoLab(t, env, "http://127.0.0.1:0")
	srv := httptest.NewServer(lab.mux)
	t.Cleanup(srv.Close)
	call := func(method, path string, signedIn bool) *http.Response {
		req, err := http.NewRequest(method, srv.URL+path, nil)
		must(t, err)
		if signedIn {
			jwt, err := lab.iss.Issue(lab.fixture.OwnerID, labEmail)
			must(t, err)
			req.AddCookie(&http.Cookie{Name: "lyk_session", Value: jwt})
		}
		res, err := http.DefaultClient.Do(req)
		must(t, err)
		t.Cleanup(func() { res.Body.Close() })
		return res
	}
	if res := call("GET", "/lab/demo-fixture", false); res.StatusCode != 401 {
		t.Fatalf("fixture without a session: %d, want 401", res.StatusCode)
	}
	if res := call("POST", "/lab/demo/step?beat=0", false); res.StatusCode != 401 {
		t.Fatalf("beat without a session: %d, want 401", res.StatusCode)
	}
	res := call("GET", "/lab/demo-fixture", true)
	var got demoFixture
	must(t, json.NewDecoder(res.Body).Decode(&got))
	if res.StatusCode != 200 || got.StudyID != lab.fixture.StudyID {
		t.Fatalf("fixture: %d %+v", res.StatusCode, got)
	}
	for beat := range demoBeats() {
		if res := call("POST", fmt.Sprintf("/lab/demo/step?beat=%d", beat), true); res.StatusCode != 204 {
			t.Fatalf("beat %d: %d, want 204", beat, res.StatusCode)
		}
	}
	if res := call("POST", fmt.Sprintf("/lab/demo/step?beat=%d", len(demoBeats())), true); res.StatusCode != 400 {
		t.Fatalf("beat past the end: %d, want 400", res.StatusCode)
	}
	if res := call("GET", "/health", false); res.StatusCode/100 != 2 {
		t.Fatalf("health: %d", res.StatusCode)
	}
}
