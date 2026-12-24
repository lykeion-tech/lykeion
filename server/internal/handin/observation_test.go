package handin

import (
	"slices"
	"strings"
	"testing"

	"lykeion/server/internal/board"
	"lykeion/server/internal/review"
	db "lykeion/server/pkg/db/generated"
)

func observationStudy(measured bool) []db.Record {
	recs := []db.Record{
		rec(board.Experimentation, "call", "c1", map[string]any{"server": "google-calendar", "tool": "list_events", "answer": "[]"}),
		rec(board.Experimentation, "call", "c2", map[string]any{"server": "huggingface", "tool": "find_tools", "answer": "x"}),
		rec(board.Experimentation, "call", "c3", map[string]any{"server": "sources", "tool": "hf", "error": "upstream failed"}),
		rec(board.Experimentation, "call", "c4", map[string]any{"server": "sources", "tool": "search_literature", "answer": "x"}),
		rec(board.Grounding, "call", "c5", map[string]any{"server": "google-drive", "tool": "search_files", "answer": "x"}),
		rec(board.Experimentation, "run", "x1", map[string]any{"tool": "run_script", "path": "fit.py", "exit_status": 0}),
		rec(board.Experimentation, "run", "x2", map[string]any{"tool": "run_code", "exit_status": 0}),
		rec(board.Experimentation, "run", "x3", map[string]any{"tool": "run_code", "exit_status": 1}),
		rec(board.Experimentation, "output", "o1", map[string]any{"name": "fit.txt"}),
	}
	if measured {
		h := rec(board.Hypotheses, review.KindHypothesis, "h1", map[string]any{
			"text": "Accuracy exceeds the target", "measure": review.Measure{ID: "accuracy", Name: "Accuracy", Unit: "fraction"},
			"prediction": review.Prediction{Shape: "estimate"},
		})
		h.Role, h.Round = "leader", 1
		rv := rec(board.Hypotheses, "review", "rv1", map[string]any{"items": []review.Item{{Kind: review.KindHypothesis, Key: "h1", Status: review.Pass}}})
		rv.Role, rv.Round = "server", 1
		out := rec(board.Hypotheses, "outcome", "oc1", map[string]any{"verdict": review.DecidePass})
		out.Role, out.Round = "server", 1
		recs = append(recs, h, rv, out)
	}
	return recs
}

func evidenceHandIn(t *testing.T, evidence string) HandIn {
	return parsed(t, Experimentation, `{"status":"done","answer":"Checked the calendar.","reason":null,"replies":[],"outputs":[],"values":[],"evidence":`+evidence+`}`)
}

func TestEvidenceOnlyExperimentationSucceedsWithoutMeasuredHypotheses(t *testing.T) {
	ev := NewEvidence(observationStudy(false))
	for _, refs := range []string{`["call:c1"]`, `["run:x2"]`, `["call:c1","run:x2","run:x1"]`} {
		recs, probs := Convert(Experimentation, true, evidenceHandIn(t, refs), ev, Review{})
		if len(probs) > 0 {
			t.Fatalf("%s: %v", refs, probs)
		}
		if !slices.Equal(kinds(recs), []string{KindObservation, "summary"}) {
			t.Fatalf("%s: kinds %v", refs, kinds(recs))
		}
		if got := body(t, recs[0])["refs"].([]any); len(got) == 0 {
			t.Fatalf("%s: observation %v", refs, got)
		}
	}
	recs, _ := Convert(Experimentation, true, evidenceHandIn(t, `["call:c1","run:x2"]`), ev, Review{})
	if got := body(t, recs[0])["refs"].([]any); !slices.Equal(got, []any{"call:c1", "run:x2"}) {
		t.Errorf("refs %v", got)
	}
}

func TestEvidenceOnlyExperimentationRejectedWithMeasuredHypotheses(t *testing.T) {
	ev := NewEvidence(observationStudy(true))
	if !ev.MeasuredStanding() {
		t.Fatal("fixture has no standing measured hypothesis")
	}
	recs, probs := Convert(Experimentation, true, evidenceHandIn(t, `["call:c1","run:x2"]`), ev, Review{})
	if recs != nil || len(probs) != 1 || !strings.Contains(probs[0], "declares a measure") {
		t.Fatalf("recs %v probs %v", kinds(recs), probs)
	}
	// With a value from a script run, the measured study still hands in.
	h := parsed(t, Experimentation, `{"status":"done","answer":"a","reason":null,"replies":[],"outputs":[],"values":[{"name":"n","value":"12","file":"fit.py"}],"evidence":["call:c1"]}`)
	if recs, probs := Convert(Experimentation, true, h, ev, Review{}); len(probs) > 0 || !slices.Equal(kinds(recs), []string{KindObservation, "value", "summary"}) {
		t.Fatalf("with value: %v %v", kinds(recs), probs)
	}
}

func TestEvidenceReferencesAreVerified(t *testing.T) {
	ev := NewEvidence(observationStudy(false))
	for _, tc := range []struct{ ref, want string }{
		{"call:c9", "matches no recorded call"},
		{"run:x9", "matches no recorded run"},
		{"call:c3", "failed"},
		{"run:x3", "did not exit 0"},
		{"call:c2", "only discovers tools"},
		{"call:c4", "not a connector call"},
		{"call:c5", "recorded in grounding, not in Experimentation"},
		{"c1", "is not an evidence reference"},
		{"output:o1", "is not an evidence reference"},
		{"run:", "is not an evidence reference"},
	} {
		recs, probs := Convert(Experimentation, true, evidenceHandIn(t, `["`+tc.ref+`"]`), ev, Review{})
		if recs != nil || len(probs) != 1 || !strings.HasPrefix(probs[0], "evidence 1: ") || !strings.Contains(probs[0], tc.want) {
			t.Errorf("%s: recs %v probs %v, want %q", tc.ref, kinds(recs), probs, tc.want)
		}
	}
	// A bad reference is refused even beside outputs.
	h := parsed(t, Experimentation, `{"status":"done","answer":"a","reason":null,"replies":[],"outputs":["fit.txt"],"values":[],"evidence":["call:c9"]}`)
	if _, probs := Convert(Experimentation, true, h, ev, Review{}); len(probs) != 1 {
		t.Errorf("beside outputs: %v", probs)
	}
}

func TestValuesStillNeedSavedOutputOrScriptRun(t *testing.T) {
	ev := NewEvidence(observationStudy(false))
	h := parsed(t, Experimentation, `{"status":"done","answer":"a","reason":null,"replies":[],"outputs":[],"values":[{"name":"n","value":"12","file":"run:x2"}],"evidence":["run:x2"]}`)
	_, probs := Convert(Experimentation, true, h, ev, Review{})
	if len(probs) != 1 || !strings.Contains(probs[0], "names neither a saved output nor a script run") {
		t.Fatalf("run_code value: %v", probs)
	}
}

func TestExperimentationSchemaHasEvidence(t *testing.T) {
	if !strings.Contains(Schema(Experimentation), `"evidence"`) {
		t.Fatal("schema lacks evidence")
	}
	if _, probs := Parse(Experimentation, []byte(`{"status":"done","answer":"a","reason":null,"replies":[],"outputs":[],"values":[],"evidence":[""]}`)); len(probs) != 1 {
		t.Errorf("empty ref: %v", probs)
	}
}

func TestEvidenceFailsClosedOnUnreadableOrServerlessCalls(t *testing.T) {
	recs := observationStudy(false)
	malformed := db.Record{BoardColumn: board.Experimentation, Kind: "call", Key: "c6", Body: []byte(`{"server": "google-calendar", "tool":`)}
	notObject := db.Record{BoardColumn: board.Experimentation, Kind: "call", Key: "c7", Body: []byte(`[]`)}
	recs = append(recs,
		malformed,
		notObject,
		rec(board.Experimentation, "call", "c8", map[string]any{"tool": "list_events", "answer": "[]"}),
		rec(board.Experimentation, "call", "c10", map[string]any{"server": "  ", "tool": "list_events", "answer": "[]"}),
	)
	ev := NewEvidence(recs)
	for _, tc := range []struct{ ref, want string }{
		{"call:c6", "unreadable record"},
		{"call:c7", "unreadable record"},
		{"call:c8", "names no server"},
		{"call:c10", "names no server"},
	} {
		recs, probs := Convert(Experimentation, true, evidenceHandIn(t, `["`+tc.ref+`"]`), ev, Review{})
		if recs != nil || len(probs) != 1 || !strings.HasPrefix(probs[0], "evidence 1: ") || !strings.Contains(probs[0], tc.want) {
			t.Errorf("%s: recs %v probs %v, want %q", tc.ref, kinds(recs), probs, tc.want)
		}
	}
	// A recorded connector call still counts.
	if recs, probs := Convert(Experimentation, true, evidenceHandIn(t, `["call:c1"]`), ev, Review{}); len(probs) > 0 || len(recs) == 0 {
		t.Errorf("call:c1: recs %v probs %v", kinds(recs), probs)
	}
}

func TestEvidenceNestedInTheAnswerIsReported(t *testing.T) {
	ev := NewEvidence(observationStudy(false))
	h := parsed(t, Experimentation, `{"status":"done","answer":"{\"evidence\":[\"call:c9\"]}","reason":null,"replies":[],"outputs":[],"values":[],"evidence":["call:c9"]}`)
	_, probs := Convert(Experimentation, true, h, ev, Review{})
	if !strings.Contains(strings.Join(probs, "\n"), "siblings of answer") {
		t.Errorf("nested evidence not reported: %v", probs)
	}
}
