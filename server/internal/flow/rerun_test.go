package flow

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"strings"
	"testing"

	"github.com/google/uuid"

	"lykeion/server/internal/handin"
	"lykeion/server/internal/records"
	"lykeion/server/internal/review"
	"lykeion/server/internal/service"
	"lykeion/server/internal/statcheck"
	"lykeion/server/internal/storage"
	"lykeion/server/internal/store"
	"lykeion/server/pkg/agent"
	db "lykeion/server/pkg/db/generated"
)

func TestRerunPreservesFailedStderr(t *testing.T) {
	result, err := (&Engine{}).rerunRecord(context.Background(), nil, nil, nil, RerunResult{Steps: []RerunStepResult{
		{Key: "failed", ExitStatus: 1, Error: "FileNotFoundError\n" + strings.Repeat("abc", 2000)},
		{Key: "passed", Error: "a warning"},
	}}, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := result.Steps[0]
	if got.ExitStatus != 1 || !strings.HasPrefix(got.Stderr, "FileNotFoundError") || !strings.HasSuffix(got.Stderr, "[stderr truncated]") ||
		len(got.Stderr) >= 5000 || result.Steps[1].Stderr != "" {
		t.Fatalf("unexpected stderr capture, %d bytes for failure and %q for success", len(got.Stderr), result.Steps[1].Stderr)
	}
}

func TestRerunReproducesEachBoundValueAtTheSamePath(t *testing.T) {
	const name = "outputs/metrics.json"
	field, id := "/effect", "effect"
	blobs := storage.Local{Dir: t.TempDir()}
	e := Engine{Blobs: blobs}
	var exp, saved []db.Record
	var in RerunResult
	for _, tc := range []struct{ key, number, upload string }{
		{"x1", "0.12", "outputs/.lyk-replay/04208dc9a15aaf21695f9a0b0efedbb8aafd90600cd62d6321edeef6a377f4bd.json"},
		{"x2", "0.24", "outputs/.lyk-replay/46301a014331ef58250077a2a0095eb0fa221a44c7f24b63b6e2446a1b5d54aa.json"},
	} {
		body, err := json.Marshal(review.ValueBody{Name: tc.key, File: name, Value: tc.number, Field: &field, Measure: &id, Cites: []string{"run:" + tc.key}})
		if err != nil {
			t.Fatal(err)
		}
		exp = append(exp, db.Record{Kind: "value", Key: tc.key, Body: body})
		text := `{"effect":` + tc.number + `}`
		hash := hashText(text)
		if err := blobs.Put(t.Context(), tc.upload, strings.NewReader(text), int64(len(text))); err != nil {
			t.Fatal(err)
		}
		meta, err := json.Marshal(service.SavedOutput{Name: tc.upload, Sha256: hash})
		if err != nil {
			t.Fatal(err)
		}
		saved = append(saved, db.Record{Kind: "rerun_output", Key: "output-" + tc.key, BlobKey: tc.upload, Body: meta})
		in.Outputs = append(in.Outputs, RerunOutput{Name: tc.upload, TextSHA256: hash})
		in.Steps = append(in.Steps, RerunStepResult{Key: tc.key, OutputHashes: map[string]string{name: hash}})
	}
	measures := map[string]review.Measure{id: {ID: id, Unit: "fraction"}}
	body, err := e.rerunRecord(t.Context(), exp, saved, nil, in, 0, measures)
	if err != nil || !body.Reproduced["x1"] || !body.Reproduced["x2"] ||
		body.BoundValues["x1"] != "0.12" || body.BoundValues["x2"] != "0.24" {
		t.Fatalf("both per-execution values should reproduce: %+v, %v", body, err)
	}
	in.Steps[0].OutputHashes[name] = in.Steps[1].OutputHashes[name]
	body, err = e.rerunRecord(t.Context(), exp, saved, nil, in, 0, measures)
	if err != nil || body.Reproduced["x1"] || !body.Reproduced["x2"] {
		t.Fatalf("an execution must not borrow another execution's output: %+v, %v", body, err)
	}
}

func TestLegacyReplayCollisionLeavesOrdinaryAssessmentInconclusive(t *testing.T) {
	const path, early, final = "outputs/result.json", `{"value":0.2}`, `{"value":0.8}`
	pointer, id := "/value", "accuracy"
	blobs := storage.Local{Dir: t.TempDir()}
	if err := blobs.Put(t.Context(), path, strings.NewReader(final), int64(len(final))); err != nil {
		t.Fatal(err)
	}
	meta, err := json.Marshal(service.SavedOutput{Name: path, Sha256: hashText(final)})
	if err != nil {
		t.Fatal(err)
	}
	saved := []db.Record{{Kind: "rerun_output", Key: "o1", BlobKey: path, Body: meta}}
	var exp []db.Record
	for _, v := range []struct{ key, text string }{{"early", "0.2"}, {"later", "0.8"}} {
		body, err := json.Marshal(review.ValueBody{Name: v.key, File: path, Value: v.text, Field: &pointer, Measure: &id, Cites: []string{"run:" + v.key}})
		if err != nil {
			t.Fatal(err)
		}
		exp = append(exp, db.Record{Kind: "value", Key: v.key, Body: body})
	}
	measure := review.Measure{ID: id, Name: "Accuracy", Unit: "fraction"}
	lo, hi := 0.1, 0.3
	hyp := review.HypothesisBody{Text: "Accuracy is between 0.1 and 0.3", Measure: &measure,
		Prediction: review.Prediction{Shape: "range", Low: &lo, High: &hi}, Control: review.Control{Text: "baseline"}}
	plan := []service.RerunStep{{Key: "early", OutputPaths: []string{path}}, {Key: "later", OutputPaths: []string{path}}}
	for _, tc := range []struct {
		name, digest, want, reason string
		exit                       int
		scoped                     bool
	}{
		{"legacy manifest lost earlier file", hashText(early), review.Inconclusive, "saved only the final copy", 0, false},
		{"legacy replay without earlier manifest", "", review.Inconclusive, "saved only the final copy", 0, false},
		{"failed execution", "", review.Invalid, "was not reproduced", 1, false},
		{"own verified final bytes with wrong field value", hashText(final), review.Invalid, "replayed field holds", 0, false},
		{"missing scoped output", hashText(early), review.Invalid, "was not reproduced", 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := RerunResult{Steps: []RerunStepResult{
				{Key: "early", ExitStatus: tc.exit, OutputHashes: map[string]string{path: tc.digest}},
				{Key: "later", OutputHashes: map[string]string{path: hashText(final)}},
			}, Outputs: []RerunOutput{{Name: path, TextSHA256: hashText(final)}}, ScopedOutputs: tc.scoped}
			body, err := (&Engine{Blobs: blobs}).rerunRecord(t.Context(), exp, saved, plan, in, 0, map[string]review.Measure{id: measure})
			if err != nil {
				t.Fatal(err)
			}
			raw, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			r := db.Record{Key: "rerun", Body: raw}
			if tc.want == review.Inconclusive && !strings.Contains(replayEvidence(r), `Measurement "early" could not be checked`) {
				t.Fatalf("replay evidence should describe the missing artifact: %s", replayEvidence(r))
			}
			m := measured(exp, r)
			got := review.Statuses([]review.HypothesisBody{hyp}, []review.Assessment{{Hypothesis: hyp.Text, Measurement: "early"}}, m, nil)[0]
			if got.Status != tc.want || !strings.Contains(strings.Join(got.Reasons, " "), tc.reason) || m["early"].BoundValue != "" || m["later"].BoundValue != "0.8" {
				t.Fatalf("assessment = %+v, measures = %+v", got, m)
			}
		})
	}
}

// rerunStudy is a study that handed in Experimentation round 1 with the given
// runs and a value auc cited to the first, now at Validation round round.
func rerunStudy(t *testing.T, l *lab, round int32, runs ...map[string]any) db.Card {
	t.Helper()
	c := l.study(t, "experimentation", true, nil)
	var cites []string
	for _, r := range runs {
		cites = append(cites, "run:"+l.put(t, c.ID, "experimentation", 1, "run", "leader", r))
	}
	l.put(t, c.ID, "experimentation", 1, "value", "leader", map[string]any{"name": "auc", "value": "0.873", "file": "fit.py", "cites": cites})
	return l.move(t, c.ID, "validation", round)
}

func TestRerunDoesNotMixDifferentAttachmentSnapshots(t *testing.T) {
	l := newLab(t)
	c := rerunStudy(t, l, 1, script(0), script(0))
	var runs []uuid.UUID
	for range 2 {
		l.in(t, func(tx *store.Tx) error {
			r, err := l.e.AgentRuns.Enqueue(context.Background(), tx, l.owner, service.NewAgentRun{Card: c.ID, Column: "experimentation", Round: 1, Role: "leader", Harness: "claude"})
			if err == nil {
				runs = append(runs, r.ID)
			}
			return err
		})
	}
	if _, err := l.env.Owner.Exec(t.Context(), `UPDATE agent_run SET attachment_snapshot=ARRAY[$2::uuid] WHERE id=$1`, runs[1], uuid.New()); err != nil {
		t.Fatal(err)
	}
	rows, err := l.env.Owner.Query(t.Context(), `SELECT id FROM record WHERE card_id=$1 AND kind='run' ORDER BY created_at, key`, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	var ids []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	rows.Close()
	for i, id := range ids {
		if _, err := l.env.Owner.Exec(t.Context(), `UPDATE record SET agent_run_id=$2 WHERE id=$1`, id, runs[i]); err != nil {
			t.Fatal(err)
		}
	}
	l.startRerun(t, c.ID)
	if n := l.count(t, `SELECT count(*) FROM agent_run WHERE card_id=$1 AND kind='rerun'`, c.ID); n != 0 {
		t.Fatalf("queued %d mixed-input reruns", n)
	}
	var body []byte
	if err := l.env.Owner.QueryRow(t.Context(), `SELECT body FROM record WHERE card_id=$1 AND kind='rerun'`, c.ID).Scan(&body); err != nil {
		t.Fatal(err)
	}
	var result rerunBody
	if err := json.Unmarshal(body, &result); err != nil {
		t.Fatal(err)
	}
	if result.Reproduced["auc"] || result.Notes["auc"] != "the scripts used different attached files; they cannot be replayed together" {
		t.Fatalf("result %s", body)
	}
}

func TestRerunKeepsItsScriptAttachmentSnapshot(t *testing.T) {
	l := newLab(t)
	c := rerunStudy(t, l, 1, script(0))
	var source uuid.UUID
	l.in(t, func(tx *store.Tx) error {
		r, err := l.e.AgentRuns.Enqueue(context.Background(), tx, l.owner, service.NewAgentRun{Card: c.ID, Column: "experimentation", Round: 1, Role: "leader", Harness: "claude"})
		source = r.ID
		return err
	})
	file := uuid.New()
	if _, err := l.env.Owner.Exec(t.Context(), `UPDATE agent_run SET attachment_snapshot=ARRAY[$2::uuid] WHERE id=$1`, source, file); err != nil {
		t.Fatal(err)
	}
	if _, err := l.env.Owner.Exec(t.Context(), `UPDATE record SET agent_run_id=$2 WHERE card_id=$1 AND kind='run'`, c.ID, source); err != nil {
		t.Fatal(err)
	}
	l.startRerun(t, c.ID)
	var ids []uuid.UUID
	if err := l.env.Owner.QueryRow(t.Context(), `SELECT attachment_snapshot FROM agent_run WHERE card_id=$1 AND kind='rerun'`, c.ID).Scan(&ids); err != nil {
		t.Fatal(err)
	}
	if len(ids) != 1 || ids[0] != file {
		t.Fatalf("replay snapshot: %v", ids)
	}
}

func (l *lab) startRerun(t *testing.T, id uuid.UUID) {
	t.Helper()
	c := l.card(t, id)
	l.in(t, func(tx *store.Tx) error { return l.e.startRerun(context.Background(), tx, c) })
}

func script(exit int) map[string]any {
	return map[string]any{"tool": "run_script", "language": "python", "path": "fit.py", "script": "print(0.873)", "exit_status": exit, "output": "0.873"}
}

func TestRerunEnqueuedOncePerValidationRound(t *testing.T) {
	l := newLab(t)
	c := rerunStudy(t, l, 1, script(0))
	l.startRerun(t, c.ID)
	l.startRerun(t, c.ID)
	jobs := func() int {
		return l.count(t, "SELECT count(*) FROM agent_run WHERE card_id = $1 AND kind = 'rerun' AND role = 'rerun' AND harness = '' AND board_column = 'validation'", c.ID)
	}
	if n := jobs(); n != 1 {
		t.Fatalf("two starts of one round queued %d rerun jobs", n)
	}
	l.move(t, c.ID, "validation", 2)
	l.startRerun(t, c.ID)
	if n := jobs(); n != 2 {
		t.Fatalf("a new round queued %d rerun jobs in all, want 2", n)
	}
	if n := l.count(t, "SELECT count(*) FROM record WHERE card_id = $1 AND kind = 'rerun'", c.ID); n != 0 {
		t.Fatalf("a queued job wrote %d rerun records", n)
	}
}

func TestRoundWithNoScriptsNeedsNoJob(t *testing.T) {
	l := newLab(t)
	c := rerunStudy(t, l, 1,
		map[string]any{"tool": "run_code", "language": "python", "code": "print(0.873)", "exit_status": 0, "output": "0.873"},
		script(1))
	l.startRerun(t, c.ID)
	l.startRerun(t, c.ID)
	if n := l.count(t, "SELECT count(*) FROM agent_run WHERE card_id = $1 AND kind = 'rerun'", c.ID); n != 0 {
		t.Fatalf("a round with nothing to replay queued %d jobs", n)
	}
	var bodies [][]byte
	rows, err := l.env.Owner.Query(context.Background(), "SELECT body FROM record WHERE card_id = $1 AND kind = 'rerun' AND board_column = 'validation' AND round = 1 AND role = 'server'", c.ID)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var b []byte
		if err := rows.Scan(&b); err != nil {
			t.Fatal(err)
		}
		bodies = append(bodies, b)
	}
	if len(bodies) != 1 {
		t.Fatalf("%d rerun records, want one", len(bodies))
	}
	var body struct {
		Reproduced map[string]bool
		Notes      map[string]string
	}
	if err := json.Unmarshal(bodies[0], &body); err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(body.Reproduced, map[string]bool{"auc": false}) || body.Notes["auc"] != "no recorded script run produced this value" {
		t.Fatalf("record %s", bodies[0])
	}
}

func TestToleranceWidensTheDigitRule(t *testing.T) {
	values := []db.Record{{Kind: "value", Body: []byte(`{"name":"acc","value":"0.912","file":"fit.py","cites":["run:x1"]}`)}}
	steps := map[string]RerunStepResult{"x1": {Key: "x1", Output: "epoch 3 acc 0.874"}}
	if ok, notes, _ := reproduce(values, steps, nil, 0, nil); ok["acc"] || notes["acc"] != "rerun printed 0.874, reported 0.912" {
		t.Fatalf("no tolerance: %v %v", ok, notes)
	}
	if ok, notes, _ := reproduce(values, steps, nil, 0.05, nil); !ok["acc"] || len(notes) != 0 {
		t.Fatalf("5%% tolerance: %v %v", ok, notes)
	}
	if ok, _, _ := reproduce(values, steps, nil, 0.04, nil); ok["acc"] {
		t.Fatalf("4%% tolerance reproduced a value 4.2%% off")
	}
}

// A reported test statistic must be printed, by the digit rule alone: the
// Team's tolerance for values does not apply, so a statistic 2% off is not
// found even with a 50% tolerance.
func TestAReportedTestIsFoundOnlyByTheDigitRule(t *testing.T) {
	steps := map[string]RerunStepResult{"x1": {Key: "x1", Output: "t = 8.698, df = 36.88, p = 1.83e-10"}}
	printed := printedNumbers(steps, map[string]string{"out/summary.txt": "chi2 4.50"})
	test := func(stat float64, digits int) []review.Assessment {
		return []review.Assessment{{Hypothesis: " h ", Test: &statcheck.Test{Kind: "t", Statistic: stat, StatDigits: digits, DF1: 36.88, P: 1.83e-10, PDigits: 12, PBound: "="}}}
	}
	if got := testsPrinted(test(8.698, 3), printed); !got["h"] {
		t.Fatalf("the printed test was not found: %v", got)
	}
	if got := testsPrinted(test(8.7, 1), printed); !got["h"] {
		t.Fatalf("the printed test, reported to fewer digits, was not found: %v", got)
	}
	if got := testsPrinted(test(8.874, 3), printed); got["h"] {
		t.Fatal("a statistic no run printed was found")
	}
	failed := printedNumbers(map[string]RerunStepResult{"x1": {Key: "x1", ExitStatus: 1, Output: "t = 8.698, p = 1.83e-10"}}, nil)
	if got := testsPrinted(test(8.698, 3), failed); got["h"] {
		t.Fatal("a test printed only by a failed step was found")
	}
}

func TestFailedReplayCannotSupplyStatisticsFromSavedFiles(t *testing.T) {
	const path, good, overwritten = "outputs/metrics.json", `{"statistic":12}`, `{"statistic":32}`
	const legacyPath, legacy = "outputs/summary.txt", "statistic 42"
	steps := map[string]RerunStepResult{
		"x1": {Key: "x1", Output: "statistic 22", OutputHashes: map[string]string{path: hashText(good), legacyPath: hashText(legacy)}},
		"x2": {Key: "x2", ExitStatus: 1, Output: "statistic 52", OutputHashes: map[string]string{path: hashText(overwritten)}},
	}
	files := map[string]string{service.ReplayOutputName("x1", path): good, path: overwritten, legacyPath: legacy}
	printed := printedNumbers(steps, files)
	for _, tc := range []struct {
		statistic float64
		want      bool
	}{{12, true}, {22, true}, {32, false}, {42, true}, {52, false}} {
		assessments := []review.Assessment{{Hypothesis: "h", Test: &statcheck.Test{Statistic: tc.statistic, PBound: "<"}}}
		if got := testsPrinted(assessments, printed)["h"]; got != tc.want {
			t.Errorf("statistic %g counted = %t, want %t; printed = %v", tc.statistic, got, tc.want, printed)
		}
	}
}

func TestRerunOnlyUsesTheMeasurementsOwnFile(t *testing.T) {
	values := []db.Record{{Kind: "value", Body: []byte(`{"name":"f1","value":"1.5","file":"out/metrics.txt","cites":["run:x1"]}`)}}
	steps := map[string]RerunStepResult{"x1": {Key: "x1", Output: "done"}}
	if ok, notes, _ := reproduce(values, steps, map[string]string{"out/metrics.txt": "f1 1.50"}, 0, nil); !ok["f1"] {
		t.Fatalf("the matching file from a single-step replay: %v %v", ok, notes)
	}
	if ok, _, _ := reproduce(values, steps, map[string]string{"out/other.txt": "f1 1.50"}, 0, nil); ok["f1"] {
		t.Fatal("a value was found in an unrelated file")
	}
}

func TestRerunDoesNotBorrowMeasurementsAcrossScripts(t *testing.T) {
	values := []db.Record{
		{Kind: "value", Body: []byte(`{"name":"failed","value":"73","file":"outputs/probe.txt","cites":["run:x2"]}`)},
		{Kind: "value", Body: []byte(`{"name":"ambiguous","value":"42","file":"outputs/probe.txt","cites":["run:x1","run:x2"]}`)},
		{Kind: "value", Body: []byte(`{"name":"control","value":"42","file":"control.py","cites":["run:x1"],"script_run":true}`)},
	}
	steps := map[string]RerunStepResult{"x1": {Output: "42"}, "x2": {ExitStatus: 17, Error: "missing marker"}}
	ok, notes, _ := reproduce(values, steps, map[string]string{"outputs/probe.txt": "73"}, 0, nil)
	if ok["failed"] || ok["ambiguous"] || !ok["control"] ||
		!strings.Contains(notes["failed"], "status 17") || !strings.Contains(notes["ambiguous"], "exact script") {
		t.Fatalf("wrong replay attribution: %v %v", ok, notes)
	}
}

func TestRerunMatchesAnArtifactOnlyToItsProducingScript(t *testing.T) {
	const file = "outputs/probe.txt"
	v := valueRecord{Value: "73", File: file, Cites: []string{"run:x2"}}
	files := map[string]string{file: "73"}
	sum := sha256.Sum256([]byte(files[file]))
	hashes := map[string]string{file: hex.EncodeToString(sum[:])}
	steps := map[string]RerunStepResult{"x1": {OutputHashes: hashes}, "x2": {Output: "done"}}
	if ok, _ := reproduced(v, steps, files, 0); ok {
		t.Fatal("an earlier script's artifact reproduced the measurement")
	}
	steps["x2"] = RerunStepResult{Output: "done", OutputHashes: hashes}
	if ok, note := reproduced(v, steps, files, 0); !ok {
		t.Fatalf("the producing script's artifact did not reproduce the measurement: %s", note)
	}
}

func leanCheck(exit int) map[string]any {
	verdict := map[int]string{0: "accepted", 1: "rejected"}[exit]
	return map[string]any{"tool": "check_lean", "language": "lean", "path": "outputs/Proof.lean", "script": "theorem t : True := trivial", "exit_status": exit, "output": "Lean check: " + verdict + "\n"}
}

func TestALeanReplayNeedsACapableMachine(t *testing.T) {
	l := newLab(t)
	for _, lean := range []bool{true, false} {
		c := rerunStudy(t, l, 1, script(0))
		if lean {
			key := l.put(t, c.ID, "experimentation", 1, "run", "leader", leanCheck(0))
			l.put(t, c.ID, "experimentation", 1, "observation", "server", map[string]any{"refs": []string{"run:" + key}})
			l.put(t, c.ID, "hypotheses", 1, review.KindHypothesis, "leader", review.HypothesisBody{Text: supportedText})
			l.put(t, c.ID, "experimentation", 1, "summary", "leader", map[string]any{"text": "Ran it."})
		}
		l.startRerun(t, c.ID)
		if n := l.count(t, "SELECT count(*) FROM agent_run WHERE card_id = $1 AND kind = 'rerun' AND requires_lean_check = $2", c.ID, lean); n != 1 {
			t.Errorf("lean %v: %d reruns queued with that requirement", lean, n)
		}
	}
}

func TestALeanReplayDecidesTheOutcome(t *testing.T) {
	values := []db.Record{{Kind: "value", Body: []byte(`{"name":"proof","value":"accepted","file":"outputs/Proof.lean","cites":["run:x1"],"script_run":true}`)}}
	plan := []service.RerunStep{{Key: "x1", Language: "lean"}, {Key: "x2", Language: "python"}}
	for exit, output := range []string{"Lean check: accepted\n", "Lean check: rejected\n"} {
		body, err := (&Engine{}).rerunRecord(t.Context(), values, nil, plan, RerunResult{Steps: []RerunStepResult{
			{Key: "x1", ExitStatus: exit, Output: output}, {Key: "x2", Output: "0.5"}}}, 0, nil)
		if err != nil || body.Reproduced["proof"] != (exit == 0) {
			t.Errorf("exit %d: reproduced %v, %v", exit, body.Reproduced, err)
		}
	}
}

func TestALeanCheckDoesNotChangeWhatScriptsPrinted(t *testing.T) {
	blobs := storage.Local{Dir: t.TempDir()}
	const name, text = "outputs/fit.txt", "0.873"
	if err := blobs.Put(t.Context(), name, strings.NewReader(text), int64(len(text))); err != nil {
		t.Fatal(err)
	}
	saved := []db.Record{{Kind: "rerun_output", Key: "o1", BlobKey: name, Body: []byte(`{"name":"` + name + `","sha256":"` + hashText(text) + `"}`)}}
	plan := []service.RerunStep{{Key: "x1", Language: "lean"}, {Key: "x2", Language: "python"}}
	body, err := (&Engine{Blobs: blobs}).rerunRecord(t.Context(), nil, saved, plan, RerunResult{
		Steps:   []RerunStepResult{{Key: "x1", ExitStatus: 1, Output: "Lean check: rejected\n"}, {Key: "x2"}},
		Outputs: []RerunOutput{{Name: name, TextSHA256: hashText(text)}}}, 0, nil)
	if err != nil || len(body.Printed) != 1 {
		t.Fatalf("a rejected check hid a script's saved numbers: %v, %v", body.Printed, err)
	}
}

// leanStudy is a study at Validation round 1 citing an accepted Lean check as
// evidence, beside a script and its value: checked against its runs with a
// hypothesis, by its claims without.
func leanStudy(t *testing.T, l *lab, hypotheses bool) (db.Card, string) {
	t.Helper()
	c := modeAStudy(t, l, nil)
	if !hypotheses {
		if _, err := l.env.Owner.Exec(t.Context(), "DELETE FROM record WHERE card_id = $1 AND board_column = 'hypotheses'", c.ID); err != nil {
			t.Fatal(err)
		}
	}
	key := l.put(t, c.ID, "experimentation", 1, "run", "leader", leanCheck(0))
	l.put(t, c.ID, "experimentation", 1, "observation", "server", map[string]any{"refs": []string{"run:" + key}})
	return c, key
}

// leanName is how people read a leanStudy's check.
func leanName(key string) string { return "Lean check of outputs/Proof.lean (run:" + key + ")" }

// leanStep is a replayed check's step, as RerunResult records it.
func leanStep(key string, exit int, output string) rerunStep {
	return rerunStep{Of: key, ExitStatus: exit, OutputSHA256: hashText(output)}
}

// validateLean runs a leanStudy's Validation round: the queued rerun's record,
// the hand-in and its review. It returns the study.
func (l *lab) validateLean(t *testing.T, id uuid.UUID, hypotheses, reproduced bool, steps ...rerunStep) db.Card {
	t.Helper()
	l.e.Kick(l.ws, id)
	round := l.card(t, id).Round
	if n := l.count(t, "SELECT count(*) FROM agent_run WHERE card_id = $1 AND board_column = 'validation' AND round = $2 AND kind <> 'rerun'", id, round); n != 0 {
		t.Fatal("the lead did not wait for the rerun")
	}
	if l.count(t, "SELECT count(*) FROM record WHERE card_id = $1 AND kind = 'rerun' AND round = $2", id, round) == 0 {
		if n := l.count(t, "SELECT count(*) FROM agent_run WHERE card_id = $1 AND kind = 'rerun' AND round = $2 AND requires_lean_check", id, round); n != 1 {
			t.Fatalf("%d reruns with a Lean check queued", n)
		}
		l.put(t, id, "validation", round, "rerun", "server", map[string]any{"steps": steps, "reproduced": map[string]bool{"auc": reproduced}})
	}
	return l.handInValidation(t, id, hypotheses)
}

func (l *lab) handInValidation(t *testing.T, id uuid.UUID, hypotheses bool) db.Card {
	t.Helper()
	if hypotheses {
		l.assess(t, id)
		l.object(t, id)
		return l.card(t, id)
	}
	l.e.Kick(l.ws, id)
	call := l.put(t, id, "grounding", 1, "call", "server", map[string]any{"server": "attachments", "tool": "read", "args": map[string]any{"name": "notes.txt"}, "answer": "The proof holds."})
	l.item(t, id, review.KindVerdict, review.VerdictBody{Claim: "The proof holds.", Verdict: "not_enough_info", Source: "notes.txt", Quote: "The proof holds."})
	l.done(t, id, call)
	l.settleAuditor(t, id)
	return l.card(t, id)
}

// question is the text of the study's one open question with this cause.
func (l *lab) question(t *testing.T, id uuid.UUID, cause string) string {
	t.Helper()
	var text string
	if err := l.env.Owner.QueryRow(t.Context(), "SELECT text FROM inbox_item WHERE card_id = $1 AND kind = 'needs_decision' AND cause = $2 AND resolved_at IS NULL", id, cause).Scan(&text); err != nil {
		t.Fatalf("no %s question: %v", cause, err)
	}
	l.wantStopDecision(t, id)
	return text
}

// leanLab is a lab whose Validation reviews can run.
func leanLab(t *testing.T) *lab {
	t.Helper()
	l := newLab(t)
	l.e.Blobs = storage.Local{Dir: t.TempDir()}
	l.jev(t, 200, levels(nil))
	l.online(t, "d1", "claude", "codex")
	return l
}

func TestARecheckedLeanCheckDecidesValidation(t *testing.T) {
	const accepted, rejected = "Lean check: accepted\n", "Lean check: rejected\n"
	for _, hypotheses := range []bool{true, false} {
		for _, tc := range []struct {
			name, want string
			reproduced bool
			steps      func(key string) []rerunStep
		}{
			{"accepted", "done", true, func(k string) []rerunStep { return []rerunStep{leanStep(k, 0, accepted)} }},
			{"rejected", "rejected", true, func(k string) []rerunStep { return []rerunStep{leanStep(k, 1, rejected)} }},
			{"missing", "unchecked", true, func(string) []rerunStep { return []rerunStep{} }},
			{"nothing ran", "unchecked", false, func(string) []rerunStep { return []rerunStep{} }},
			{"timed out", "unchecked", true, func(k string) []rerunStep { return []rerunStep{leanStep(k, -1, "")} }},
			{"failed without a verdict", "unchecked", true, func(k string) []rerunStep { return []rerunStep{leanStep(k, 1, "")} }},
			{"another verdict's status", "unchecked", true, func(k string) []rerunStep { return []rerunStep{leanStep(k, 0, rejected)} }},
		} {
			t.Run(fmt.Sprintf("hypotheses %v, %s", hypotheses, tc.name), func(t *testing.T) {
				l := leanLab(t)
				c, key := leanStudy(t, l, hypotheses)
				got := l.validateLean(t, c.ID, hypotheses, tc.reproduced, tc.steps(key)...)
				switch tc.want {
				case "done":
					if got.State != "done" {
						t.Fatalf("the study is %s in %s: %s", got.State, got.BoardColumn, got.HandoffNote)
					}
				case "unchecked":
					if got.State != "blocked" || got.BoardColumn != "validation" {
						t.Fatalf("a check that could not be rechecked left the study %s in %s", got.State, got.BoardColumn)
					}
					if text := l.question(t, c.ID, "could_not_do"); !strings.Contains(text, leanName(key)+" could not be rechecked") || strings.Contains(text, "rejected") || !strings.Contains(text, "runs Experimentation again") {
						t.Fatalf("question %q", text)
					}
					if n := l.count(t, "SELECT count(*) FROM inbox_item WHERE card_id = $1 AND options::text LIKE '%Experimentation runs again with your guidance%'", c.ID); n != 1 {
						t.Fatal("the redo's option doesn't say where the study goes")
					}
					l.redo(t, c.ID, l.owner, "Split the file.")
					after := l.card(t, c.ID)
					if after.State != "working" || after.BoardColumn != "experimentation" || after.Round != got.Round+1 || after.Redos != 0 {
						t.Fatalf("after the owner's redo: %+v", after)
					}
					for _, want := range []string{"Split the file.", leanName(key) + " could not be rechecked", "import only the Mathlib modules it uses"} {
						if !strings.Contains(after.HandoffNote, want) {
							t.Errorf("note %q lacks %q", after.HandoffNote, want)
						}
					}
					if n := l.count(t, "SELECT count(*) FROM agent_run WHERE card_id = $1 AND board_column = 'experimentation' AND round = $2 AND role = 'leader' AND status = 'queued'", c.ID, after.Round); n != 1 {
						t.Fatalf("%d leaders queued in the new Experimentation round", n)
					}
				case "rejected":
					if got.BoardColumn != "experimentation" || got.State != "working" ||
						got.HandoffNote != "Validation sent this back: "+leanName(key)+" was rejected when rechecked" {
						t.Fatalf("after a rejected recheck: %s %s %q", got.BoardColumn, got.State, got.HandoffNote)
					}
				}
			})
		}
	}
}

// The run stays live and exit 0 after Validation sent the study back, so a
// new hand-in can cite it again.
func TestALeanCheckCitedAgainAfterASendBackIsRechecked(t *testing.T) {
	for _, hypotheses := range []bool{true, false} {
		for _, as := range []string{"evidence", "value"} {
			t.Run(fmt.Sprintf("hypotheses %v, %s", hypotheses, as), func(t *testing.T) {
				l := leanLab(t)
				c, key := leanStudy(t, l, hypotheses)
				got := l.validateLean(t, c.ID, hypotheses, true, leanStep(key, 1, "Lean check: rejected\n"))
				if got.BoardColumn != "experimentation" {
					t.Fatalf("the rejection left the study in %s", got.BoardColumn)
				}
				run := l.put(t, c.ID, "experimentation", got.Round, "run", "leader", script(0))
				l.put(t, c.ID, "experimentation", got.Round, "value", "leader", map[string]any{"name": "auc", "value": "0.873", "file": "fit.py", "cites": []string{"run:" + run}})
				if as == "evidence" {
					l.put(t, c.ID, "experimentation", got.Round, "observation", "server", map[string]any{"refs": []string{"run:" + key}})
				} else {
					l.put(t, c.ID, "experimentation", got.Round, "value", "leader", map[string]any{"name": "proof", "value": "accepted", "file": "outputs/Proof.lean", "cites": []string{"run:" + key}, "script_run": true})
				}
				l.put(t, c.ID, "experimentation", got.Round, "summary", "leader", map[string]any{"text": "Ran the fit."})
				l.move(t, c.ID, "validation", got.Round+1)
				if got = l.validateLean(t, c.ID, hypotheses, true, leanStep(key, 1, "Lean check: rejected\n")); got.State != "blocked" || got.BoardColumn != "validation" {
					t.Fatalf("after the second rejection: %s %s", got.BoardColumn, got.State)
				}
				if text := l.question(t, c.ID, "validation_invalid"); !strings.Contains(text, leanName(key)+" was rejected when rechecked") {
					t.Fatalf("question %q", text)
				}
				l.redo(t, c.ID, l.owner, "Prove it another way.")
				got = l.card(t, c.ID)
				if got.State != "working" || got.BoardColumn != "experimentation" || !strings.Contains(got.HandoffNote, "Prove it another way.") || !strings.Contains(got.HandoffNote, leanName(key)+" was rejected when rechecked") {
					t.Fatalf("after the owner's redo: %s %s %q", got.BoardColumn, got.State, got.HandoffNote)
				}
				// Validation sends a study back by itself only once.
				l.put(t, c.ID, "experimentation", got.Round, "observation", "server", map[string]any{"refs": []string{"run:" + key}})
				l.put(t, c.ID, "experimentation", got.Round, "summary", "leader", map[string]any{"text": "Tried again."})
				l.move(t, c.ID, "validation", got.Round+1)
				if got = l.validateLean(t, c.ID, hypotheses, true, leanStep(key, 1, "Lean check: rejected\n")); got.State != "blocked" || got.BoardColumn != "validation" {
					t.Fatalf("after the third rejection: %s %s", got.BoardColumn, got.State)
				}
			})
		}
	}
}

// The owner's own send-back leaves Validation its one.
func TestAnOwnersRedoLeavesValidationItsSendBack(t *testing.T) {
	l := leanLab(t)
	c, key := leanStudy(t, l, false)
	got := l.validateLean(t, c.ID, false, true)
	l.redo(t, c.ID, l.owner, "Split the file.")
	got = l.card(t, c.ID)
	l.put(t, c.ID, "experimentation", got.Round, "observation", "server", map[string]any{"refs": []string{"run:" + key}})
	l.put(t, c.ID, "experimentation", got.Round, "summary", "leader", map[string]any{"text": "Split it."})
	l.move(t, c.ID, "validation", got.Round+1)
	if got = l.validateLean(t, c.ID, false, true, leanStep(key, 1, "Lean check: rejected\n")); got.State != "working" || got.BoardColumn != "experimentation" {
		t.Fatalf("the study is %s in %s", got.State, got.BoardColumn)
	}
}

// A cited check that gives no step must not vanish: here, one recorded as
// rejected that a hand-in should never have been allowed to cite.
func TestACitedLeanCheckWithNoStepIsNotRechecked(t *testing.T) {
	for _, hypotheses := range []bool{true, false} {
		l := leanLab(t)
		c := modeAStudy(t, l, nil)
		if !hypotheses {
			if _, err := l.env.Owner.Exec(t.Context(), "DELETE FROM record WHERE card_id = $1 AND board_column = 'hypotheses'", c.ID); err != nil {
				t.Fatal(err)
			}
		}
		key := l.put(t, c.ID, "experimentation", 1, "run", "leader", leanCheck(1))
		l.put(t, c.ID, "experimentation", 1, "observation", "server", map[string]any{"refs": []string{"run:" + key}})
		l.e.Kick(l.ws, c.ID)
		if hypotheses { // the script is still replayed
			l.putRerun(t, c, true)
		}
		got := l.handInValidation(t, c.ID, hypotheses)
		if got.State != "blocked" || got.BoardColumn != "validation" {
			t.Fatalf("hypotheses %v: the study is %s in %s", hypotheses, got.State, got.BoardColumn)
		}
		if text := l.question(t, c.ID, "could_not_do"); !strings.Contains(text, leanName(key)+" could not be rechecked") {
			t.Fatalf("question %q", text)
		}
	}
}

// citesOf are the runs a hand-in cites for a value naming only file.
func (l *lab) citesOf(t *testing.T, id uuid.UUID, file string) []string {
	t.Helper()
	var cites []string
	l.in(t, func(tx *store.Tx) error {
		study, err := studyRecords(t.Context(), tx, id)
		cites = handin.NewEvidence(study).Scripts(file)
		return err
	})
	return cites
}

func TestAValueNamingALeanFileRestsOnItsNewestCheck(t *testing.T) {
	const file = "outputs/Proof.lean"
	proof := func(cites []string) map[string]any {
		return map[string]any{"name": "proof", "value": "accepted", "file": file, "cites": cites}
	}
	for _, hypotheses := range []bool{true, false} {
		t.Run(fmt.Sprintf("accepted then rejected, hypotheses %v", hypotheses), func(t *testing.T) {
			l := leanLab(t)
			c, first := leanStudy(t, l, hypotheses)
			second := l.put(t, c.ID, "experimentation", 1, "run", "leader", leanCheck(1))
			cites := l.citesOf(t, c.ID, file)
			runs := map[string]Run{first: {Tool: "check_lean", Stdout: "Lean check: accepted\n"}, second: {Tool: "check_lean", Stdout: "Lean check: rejected\n", ExitStatus: 1}}
			if ms := MatchValues([]db.Record{valueRec("r1", "value", proof(cites))}, runs); len(ms) != 1 || ms[0].Matched {
				t.Errorf("the replaced check still shows the value: %+v", ms)
			}
			// A record that cites both already stands.
			l.put(t, c.ID, "experimentation", 1, "value", "leader", proof([]string{"run:" + first, "run:" + second}))
			got := l.validateLean(t, c.ID, hypotheses, true, leanStep(first, 0, "Lean check: accepted\n"))
			if got.State != "blocked" || got.BoardColumn != "validation" {
				t.Fatalf("the study is %s in %s", got.State, got.BoardColumn)
			}
			if text := l.question(t, c.ID, "could_not_do"); !strings.Contains(text, leanName(second)+" could not be rechecked") {
				t.Fatalf("question %q", text)
			}
		})
		t.Run(fmt.Sprintf("rejected then fixed, hypotheses %v", hypotheses), func(t *testing.T) {
			l := leanLab(t)
			c, first := leanStudy(t, l, hypotheses)
			got := l.validateLean(t, c.ID, hypotheses, true, leanStep(first, 1, "Lean check: rejected\n"))
			if got.BoardColumn != "experimentation" {
				t.Fatalf("the rejection left the study in %s", got.BoardColumn)
			}
			run := l.put(t, c.ID, "experimentation", got.Round, "run", "leader", script(0))
			l.put(t, c.ID, "experimentation", got.Round, "value", "leader", map[string]any{"name": "auc", "value": "0.873", "file": "fit.py", "cites": []string{"run:" + run}})
			fixed := l.put(t, c.ID, "experimentation", got.Round, "run", "leader", leanCheck(0))
			l.put(t, c.ID, "experimentation", got.Round, "value", "leader", proof(l.citesOf(t, c.ID, file)))
			l.put(t, c.ID, "experimentation", got.Round, "summary", "leader", map[string]any{"text": "Fixed the proof."})
			l.move(t, c.ID, "validation", got.Round+1)
			// The first text would be rejected again, were it replayed.
			got = l.validateLean(t, c.ID, hypotheses, true, leanStep(first, 1, "Lean check: rejected\n"), leanStep(fixed, 0, "Lean check: accepted\n"))
			if got.State != "done" {
				t.Fatalf("the study is %s in %s: %s", got.State, got.BoardColumn, got.HandoffNote)
			}
		})
	}
}

func TestScriptsWithOtherAttachmentsLeaveTheLeanRecheckAlone(t *testing.T) {
	l := leanLab(t)
	ctx := t.Context()
	c, lean := leanStudy(t, l, true)
	other := l.put(t, c.ID, "experimentation", 1, "run", "leader", script(0))
	l.put(t, c.ID, "experimentation", 1, "value", "leader", map[string]any{"name": "auc2", "value": "0.873", "file": "fit.py", "cites": []string{"run:" + other}})
	for _, second := range []bool{false, true} {
		var run db.AgentRun
		l.in(t, func(tx *store.Tx) (err error) {
			run, err = l.e.AgentRuns.Enqueue(ctx, tx, l.owner, service.NewAgentRun{Card: c.ID, Column: "experimentation", Round: 1, Role: "leader", Harness: "claude"})
			return err
		})
		if _, err := l.env.Owner.Exec(ctx, "UPDATE agent_run SET status = 'completed', attachment_snapshot = $2 WHERE id = $1", run.ID, []uuid.UUID{uuid.New()}); err != nil {
			t.Fatal(err)
		}
		if _, err := l.env.Owner.Exec(ctx, "UPDATE record SET agent_run_id = $2 WHERE card_id = $1 AND kind = 'run' AND key <> $3 AND (key = $4) = $5", c.ID, run.ID, lean, other, second); err != nil {
			t.Fatal(err)
		}
	}
	l.e.Kick(l.ws, c.ID)
	var rt uuid.UUID
	if err := l.env.Owner.QueryRow(ctx, "SELECT id FROM runtime WHERE harness = 'claude'").Scan(&rt); err != nil {
		t.Fatal(err)
	}
	ref := service.RuntimeRef{WorkspaceID: l.ws, RuntimeID: rt}
	got, err := l.e.AgentRuns.Claim(ctx, l.owner, []service.RuntimeRef{ref}, 1, service.ClaimOptions{OutputAttestation: agent.OutputAttestationProtocol, LeanCheck: agent.LeanCheckProtocol})
	if err != nil || len(got) != 1 || got[0].Rerun == nil {
		t.Fatalf("claimed %+v, %v", got, err)
	}
	if steps := got[0].Rerun.Steps; len(steps) != 1 || steps[0].Key != lean {
		t.Fatalf("steps %+v, want the Lean check alone", steps)
	}
	ref.Attempt = got[0].AgentRun.Attempt
	id := got[0].AgentRun.ID
	if err := l.e.AgentRuns.Start(ctx, l.owner, ref, id); err != nil {
		t.Fatal(err)
	}
	if err := l.e.RerunResult(ctx, l.owner, ref, id, RerunResult{Steps: []RerunStepResult{{Key: lean, Output: "Lean check: accepted\n"}}}); err != nil {
		t.Fatal(err)
	}
	card := l.handInValidation(t, c.ID, true)
	const note = "the scripts used different attached files; they cannot be replayed together"
	if card.BoardColumn != "experimentation" || !strings.Contains(card.HandoffNote, note) || strings.Contains(card.HandoffNote, "Lean check") {
		t.Fatalf("the study is %s in %s: %q", card.State, card.BoardColumn, card.HandoffNote)
	}
}

func TestReplayEvidenceNamesLeanChecks(t *testing.T) {
	plan := []service.RerunStep{{Key: "x1", Language: "lean"}, {Key: "x2", Language: "python"}}
	body, err := (&Engine{}).rerunRecord(t.Context(), nil, nil, plan, RerunResult{Steps: []RerunStepResult{{Key: "x1"}, {Key: "x2"}}}, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	text := replayEvidence(db.Record{Key: "r1", Body: raw})
	if !strings.Contains(text, "Lean check run:x1: exit status 0") || !strings.Contains(text, "Script run:x2: exit status 0") {
		t.Fatalf("replay text:\n%s", text)
	}
}

func TestALeanCheckWithOtherAttachmentsLeavesScriptReplaysAlone(t *testing.T) {
	l := newLab(t)
	c, lean := leanStudy(t, l, true)
	file := uuid.New()
	for _, key := range []string{lean, ""} {
		var run db.AgentRun
		l.in(t, func(tx *store.Tx) (err error) {
			run, err = l.e.AgentRuns.Enqueue(t.Context(), tx, l.owner, service.NewAgentRun{Card: c.ID, Column: "experimentation", Round: 1, Role: "leader", Harness: "claude"})
			return err
		})
		snapshot := []uuid.UUID{uuid.New()}
		if key == "" {
			snapshot = []uuid.UUID{file}
		}
		if _, err := l.env.Owner.Exec(t.Context(), "UPDATE agent_run SET attachment_snapshot = $2 WHERE id = $1", run.ID, snapshot); err != nil {
			t.Fatal(err)
		}
		if _, err := l.env.Owner.Exec(t.Context(), "UPDATE record SET agent_run_id = $2 WHERE card_id = $1 AND kind = 'run' AND (key = $3) = ($4 <> '')", c.ID, run.ID, lean, key); err != nil {
			t.Fatal(err)
		}
	}
	// The check comes first, so a snapshot taken from it would show.
	if _, err := l.env.Owner.Exec(t.Context(), "UPDATE record SET created_at = created_at - interval '1 hour' WHERE card_id = $1 AND key = $2", c.ID, lean); err != nil {
		t.Fatal(err)
	}
	l.startRerun(t, c.ID)
	var ids []uuid.UUID
	if err := l.env.Owner.QueryRow(t.Context(), "SELECT attachment_snapshot FROM agent_run WHERE card_id = $1 AND kind = 'rerun' AND requires_lean_check", c.ID).Scan(&ids); err != nil {
		t.Fatalf("no rerun was queued: %v", err)
	}
	if len(ids) != 1 || ids[0] != file {
		t.Fatalf("replay snapshot %v, want the script's %v", ids, file)
	}
}

// A value resting on a Lean check stands or falls with that check, whatever
// became of the scripts, which are replayed after it.
func TestAValueRestingOnALeanCheckFollowsItsRecheck(t *testing.T) {
	const accepted, rejected = "Lean check: accepted\n", "Lean check: rejected\n"
	l := leanLab(t)
	for _, tc := range []struct {
		name, value string
		steps       func(key string) []rerunStep
		reproduced  bool
		status      string
	}{
		{"accepted, scripts not rebuilt", "accepted", func(k string) []rerunStep { return []rerunStep{leanStep(k, 0, accepted)} }, true, review.Supported},
		{"accepted, reported otherwise", "rejected", func(k string) []rerunStep { return []rerunStep{leanStep(k, 0, accepted)} }, false, review.Invalid},
		{"no step", "accepted", func(string) []rerunStep { return []rerunStep{} }, false, review.Inconclusive},
		{"timed out", "accepted", func(k string) []rerunStep { return []rerunStep{leanStep(k, -1, "")} }, false, review.Inconclusive},
		{"rejected", "accepted", func(k string) []rerunStep { return []rerunStep{leanStep(k, 1, rejected)} }, false, review.Invalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, key := leanStudy(t, l, true)
			l.put(t, c.ID, "experimentation", 1, "value", "leader", map[string]any{"name": "proof", "value": tc.value, "file": "outputs/Proof.lean", "cites": []string{"run:" + key}, "script_run": true})
			environment := "environment"
			var saved db.Record
			var values []db.Record
			l.in(t, func(tx *store.Tx) error {
				st, err := standingReplay(t.Context(), tx, c.ID)
				if err != nil {
					return err
				}
				values = st.Values
				ok, notes := noneReproduced(values, environmentNote)
				if err := writeRerun(t.Context(), tx, c.ID, "validation", c.Round, nil, rerunBody{Steps: tc.steps(key), Reproduced: ok, Notes: notes, Failure: &environment}); err != nil {
					return err
				}
				rec, err := roundReplay(t.Context(), tx, c)
				saved = *rec
				return err
			})
			body := records.Body[rerunBody](saved)
			if body.Reproduced["proof"] != tc.reproduced || tc.reproduced && body.Notes["proof"] != "" ||
				body.Unavailable["proof"] != (tc.status == review.Inconclusive) || body.Unavailable["proof"] && body.Notes["proof"] != "Lean could not recheck this file" {
				t.Errorf("proof: %+v", body)
			}
			if body.Reproduced["auc"] || body.Unavailable["auc"] || body.Notes["auc"] != environmentNote {
				t.Errorf("the script's value changed: %+v", body)
			}
			observed := "proof"
			h := review.HypothesisBody{Text: "It holds.", Prediction: review.Prediction{Shape: "outcomes", Outcomes: []string{"accepted", "rejected"}, Chosen: "accepted"}}
			got := review.Statuses([]review.HypothesisBody{h}, []review.Assessment{{Hypothesis: h.Text, Measurement: "proof", Observed: &observed}}, measured(values, saved), nil)
			if got[0].Status != tc.status {
				t.Errorf("status %+v, want %s", got[0], tc.status)
			}
		})
	}
}
