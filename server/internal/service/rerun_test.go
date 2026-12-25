package service

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"lykeion/server/internal/store"
	db "lykeion/server/pkg/db/generated"
)

func TestRerunInputsComeFromCitedProducers(t *testing.T) {
	producer, other := uuid.New(), uuid.New()
	output := func(key, name, digest string, owner uuid.UUID) db.Record {
		body, err := json.Marshal(SavedOutput{Name: name, Sha256: digest})
		if err != nil {
			t.Fatal(err)
		}
		return db.Record{Key: key, Kind: "output", AgentRunID: &owner, Body: body}
	}
	st := Standing{Records: []db.Record{
		{Key: "x1", Kind: "run", AgentRunID: &producer},
		output("o1", "outputs/helper.py", "a", producer),
		output("o2", "outputs/predictions.json", "b", producer),
		output("o3", "outputs/metric.json", "c", producer),
		output("o4", "outputs/score.py", "d", producer),
		output("o5", "outputs/unrelated.py", "e", other),
		output("o6", "outputs/ambiguous.py", "f", producer),
		output("o7", "outputs/ambiguous.py", "g", producer),
		output("o8", "outside.txt", "h", producer),
	}}
	got := st.ReplayInputs([]RerunStep{{Key: "x1", Path: "outputs/score.py", OutputPaths: []string{"outputs/metric.json"}}})
	if len(got) != 2 || got[0].Key != "o1" || got[1].Key != "o2" {
		t.Fatalf("replay inputs %+v", got)
	}
}

func (f *fixture) enqueueRerun(t *testing.T, owner uuid.UUID) uuid.UUID {
	t.Helper()
	var run db.AgentRun
	if err := f.T.Store.InWorkspace(context.Background(), f.WS, owner, func(tx *store.Tx) (err error) {
		run, err = f.T.EnqueueRerun(context.Background(), tx, owner, f.Card, 1, false, false, false)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return run.ID
}

func (f *fixture) status(t *testing.T, run uuid.UUID) string {
	t.Helper()
	var s string
	if err := f.Env.Owner.QueryRow(context.Background(), "SELECT status FROM agent_run WHERE id = $1", run).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestAQueuedRerunWaitsOnlyForAMachine(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	ref := f.runtime(t, f.Owner, "m1", "codex")
	run := f.enqueueRerun(t, f.Owner)
	reason := func() *string {
		if err := f.T.Store.Global().MarkQueueOffline(ctx); err != nil {
			t.Fatal(err)
		}
		var r *string
		if err := f.Env.Owner.QueryRow(ctx, "SELECT queue_reason FROM agent_run WHERE id = $1", run).Scan(&r); err != nil {
			t.Fatal(err)
		}
		return r
	}
	if r := reason(); r != nil {
		t.Fatalf("a rerun with the owner's machine online waits for %q", *r)
	}
	if _, err := f.Env.Owner.Exec(ctx, "UPDATE runtime SET status = 'offline' WHERE id = $1", ref.RuntimeID); err != nil {
		t.Fatal(err)
	}
	if r := reason(); r == nil || *r != "runtime_offline" {
		t.Fatalf("a rerun with no machine online: %v", r)
	}
}

// colleagueRerun is a rerun queued for a colleague's study on the owner's
// machine, shared with the whole workspace.
func colleagueRerun(t *testing.T, f *fixture) (RuntimeRef, uuid.UUID, uuid.UUID) {
	t.Helper()
	ctx := context.Background()
	ref := f.runtime(t, f.Owner, "shared-machine", "claude")
	colleague := f.member(t, "colleague@lab.org")
	if _, err := f.Env.Owner.Exec(ctx, "UPDATE card SET owner_id = $1, machine = 'shared-machine' WHERE id = $2", colleague, f.Card); err != nil {
		t.Fatal(err)
	}
	if _, err := f.T.SetSharing(ctx, f.Owner, f.WS, ref.RuntimeID, SharingChange{Visibility: "workspace"}); err != nil {
		t.Fatal(err)
	}
	return ref, colleague, f.enqueueRerun(t, colleague)
}

func TestUnsharingAMachineCancelsAQueuedRerun(t *testing.T) {
	f := setup(t)
	ref, _, run := colleagueRerun(t, f)
	affected, err := f.T.SetSharing(context.Background(), f.Owner, f.WS, ref.RuntimeID, SharingChange{Visibility: "private"})
	if len(affected) != 1 || affected[0].RunID != run {
		t.Fatalf("affected %+v %v", affected, err)
	}
	if _, err := f.T.SetSharing(context.Background(), f.Owner, f.WS, ref.RuntimeID, SharingChange{Visibility: "private", Confirm: []uuid.UUID{run}}); err != nil {
		t.Fatal(err)
	}
	if s := f.status(t, run); s != "cancelled" {
		t.Fatalf("the rerun is %s", s)
	}
}

func TestADepartingMemberLosesQueuedReruns(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	_, colleague, run := colleagueRerun(t, f)
	if err := f.T.Store.InWorkspace(ctx, f.WS, f.Owner, func(tx *store.Tx) error {
		if _, err := tx.Q.LockWorkspaceExecution(ctx, f.WS); err != nil {
			return err
		}
		return f.T.RemoveMemberSharing(ctx, tx, f.Owner, colleague)
	}); err != nil {
		t.Fatal(err)
	}
	if s := f.status(t, run); s != "cancelled" {
		t.Fatalf("the rerun is %s", s)
	}
}

func leanRun(key string, exit int) db.Record {
	return db.Record{BoardColumn: "experimentation", Round: 1, Kind: "run", Key: key,
		Body: fmt.Appendf(nil, `{"tool":"check_lean","language":"lean","path":"outputs/Proof.lean","script":"theorem t : True := trivial","exit_status":%d,"packages_sha256":"abc"}`, exit)}
}

func TestLeanEvidenceIsReplayed(t *testing.T) {
	observation := func(round int32, refs string) db.Record {
		return db.Record{BoardColumn: "experimentation", Round: round, Kind: "observation", Body: []byte(`{"refs":[` + refs + `]}`)}
	}
	script := db.Record{BoardColumn: "experimentation", Round: 1, Kind: "run", Key: "x2",
		Body: []byte(`{"tool":"run_script","language":"python","path":"fit.py","script":"print(1)","exit_status":0}`)}
	keys := func(recs ...db.Record) []string {
		out := []string{}
		for _, s := range NewStanding(append([]db.Record{leanRun("x1", 0), script, leanRun("x3", 1)}, recs...)).RerunSteps() {
			out = append(out, s.Key)
		}
		return out
	}
	steps := NewStanding([]db.Record{leanRun("x1", 0), script, observation(1, `"run:x1","run:x2"`)}).RerunSteps()
	if len(steps) != 1 || !reflect.DeepEqual(steps[0], RerunStep{Key: "x1", Path: "outputs/Proof.lean", Language: "lean", Script: "theorem t : True := trivial", packagesSHA: "abc"}) {
		t.Fatalf("steps %+v", steps)
	}
	if got := keys(observation(1, `"run:x3"`)); len(got) != 0 {
		t.Errorf("a rejected check is replayed: %v", got)
	}
	// Only the evidence that stands counts.
	if got := keys(observation(1, `"run:x1"`), observation(2, `"run:x2"`)); len(got) != 0 {
		t.Errorf("a later hand-in's evidence did not replace the earlier: %v", got)
	}
	old := observation(1, `"run:x1"`)
	now := time.Now()
	old.SupersededAt = &now
	if got := keys(old); len(got) != 0 {
		t.Errorf("superseded evidence is replayed: %v", got)
	}
	// A value may name the checked file itself; the file is not the check's output.
	value := db.Record{BoardColumn: "experimentation", Round: 1, Kind: "value", Key: "r1", Body: []byte(`{"name":"proof","value":"accepted","file":"outputs/Proof.lean","cites":["run:x1"]}`)}
	if steps := NewStanding([]db.Record{leanRun("x1", 0), value}).RerunSteps(); len(steps) != 1 || steps[0].OutputPaths != nil {
		t.Errorf("a value's check: %+v", steps)
	}
	if got := ScriptRuns([]db.Record{leanRun("x1", 0)}, "outputs/Proof.lean"); !slices.Equal(got, []string{"run:x1"}) {
		t.Errorf("runs behind the checked file: %v", got)
	}
}

func TestLeanChecksDoNotChangeReplayInputs(t *testing.T) {
	scripts, lean := uuid.New(), uuid.New()
	output := func(key, name, digest string, by uuid.UUID) db.Record {
		return db.Record{Key: key, Kind: "output", AgentRunID: &by, Body: []byte(`{"name":"` + name + `","sha256":"` + digest + `"}`)}
	}
	check := leanRun("x2", 0)
	check.AgentRunID = &lean
	st := Standing{Records: []db.Record{
		{Key: "x1", Kind: "run", AgentRunID: &scripts}, check,
		output("o1", "outputs/data.csv", "a", scripts),
		output("o2", "outputs/Proof.lean", "b", scripts),
		output("o3", "outputs/data.csv", "changed", lean),
		output("o4", "outputs/notes.txt", "c", lean),
	}}
	script := RerunStep{Key: "x1", Path: "fit.py", Language: "python"}
	want := st.ReplayInputs([]RerunStep{script})
	got := st.ReplayInputs([]RerunStep{script, {Key: "x2", Path: "outputs/Proof.lean", Language: "lean"}})
	if len(want) != 2 || !reflect.DeepEqual(got, want) {
		t.Fatalf("inputs %+v, want %+v", got, want)
	}
}

func TestCitedLeanChecksAreNeverDropped(t *testing.T) {
	record := func(round int32, column, kind, key, body string) db.Record {
		return db.Record{BoardColumn: column, Round: round, Kind: kind, Key: key, Body: []byte(body)}
	}
	back := record(2, "validation", "route_back", "b1", `{}`)
	evidence := record(3, "experimentation", "observation", "r1", `{"refs":["run:x1"]}`)
	value := func(cites string) db.Record {
		return record(3, "experimentation", "value", "r2", `{"name":"proof","value":"accepted","file":"outputs/Proof.lean","cites":[`+cites+`]}`)
	}
	for _, tc := range []struct {
		name          string
		study         []db.Record
		steps, checks []string
	}{
		{"evidence from before the send-back", []db.Record{leanRun("x1", 0), back, evidence}, []string{"x1"}, []string{"x1"}},
		{"a value from before it", []db.Record{leanRun("x1", 0), back, value(`"run:x1"`)}, []string{"x1"}, []string{"x1"}},
		{"not cited again", []db.Record{leanRun("x1", 0), back}, nil, nil},
		{"recorded as rejected", []db.Record{leanRun("x1", 1), evidence}, nil, []string{"x1"}},
		{"a path accepted, then rejected", []db.Record{leanRun("x1", 0), leanRun("x2", 1), value(``)}, nil, []string{"x2"}},
		{"a path rejected, then accepted", []db.Record{leanRun("x1", 1), leanRun("x2", 0), value(``)}, []string{"x2"}, []string{"x2"}},
		{"both runs recorded as cited", []db.Record{leanRun("x1", 0), leanRun("x2", 1), value(`"run:x1","run:x2"`)}, []string{"x1"}, []string{"x1", "x2"}},
		{"an older run named exactly", []db.Record{leanRun("x1", 0), leanRun("x2", 0), value(`"run:x1"`)}, []string{"x1"}, []string{"x1"}},
	} {
		st := NewStanding(tc.study)
		var steps []string
		for _, s := range st.RerunSteps() {
			steps = append(steps, s.Key)
		}
		if checks := st.LeanChecks(); !slices.Equal(steps, tc.steps) || !slices.Equal(checks, tc.checks) {
			t.Errorf("%s: steps %v checks %v, want %v and %v", tc.name, steps, checks, tc.steps, tc.checks)
		}
	}
}

func TestAPathNamesOnlyItsNewestLeanCheck(t *testing.T) {
	script := func(key string) db.Record {
		return db.Record{Kind: "run", Key: key, Body: []byte(`{"tool":"run_script","path":"fit.py","exit_status":0}`)}
	}
	exp := []db.Record{leanRun("x1", 0), script("x2"), leanRun("x3", 1), script("x4")}
	if got := ScriptRuns(exp, "outputs/Proof.lean"); !slices.Equal(got, []string{"run:x3"}) {
		t.Errorf("Lean checks %v", got)
	}
	// Records are ordered by when their transactions began, not by key.
	for _, tc := range []struct{ first, second, want string }{{"x2", "x1", "x2"}, {"x10", "x9", "x10"}, {"x9", "x10", "x10"}} {
		exp := []db.Record{leanRun(tc.first, 0), leanRun(tc.second, 0)}
		if got := ScriptRuns(exp, "outputs/Proof.lean"); !slices.Equal(got, []string{"run:" + tc.want}) {
			t.Errorf("%s then %s: %v, want %s", tc.first, tc.second, got, tc.want)
		}
	}
	if got := ScriptRuns(exp, "fit.py"); !slices.Equal(got, []string{"run:x2", "run:x4"}) {
		t.Errorf("script runs %v", got)
	}
}
