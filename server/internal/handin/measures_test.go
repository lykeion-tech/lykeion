package handin

import (
	"slices"
	"testing"

	"lykeion/server/internal/board"
	"lykeion/server/internal/review"
	db "lykeion/server/pkg/db/generated"
)

func TestAcceptedMeasuresUseTheCarriedDeclaration(t *testing.T) {
	original := rec(board.Hypotheses, review.KindHypothesis, "h1", map[string]any{
		"text":    "Treatment improves accuracy",
		"measure": review.Measure{ID: "accuracy", Name: "Accuracy", Unit: "percent"},
	})
	original.Role, original.Round = "leader", 1
	edit := rec(board.Hypotheses, review.KindHypothesis, "h2", map[string]any{
		"text":    "Treatment  improves accuracy",
		"measure": review.Measure{ID: "accuracy", Name: "Edited accuracy", Unit: "fraction"},
	})
	edit.Role, edit.Round = "leader", 2
	result := rec(board.Hypotheses, "review", "review", map[string]any{
		"decision": review.DecideCarry,
		"items":    []review.Item{{Kind: review.KindHypothesis, Key: original.Key, Status: review.Unclear, Carried: true}},
	})
	result.Role, result.Round = "server", 2
	outcome := rec(board.Hypotheses, "outcome", "outcome", map[string]any{"verdict": review.DecideCarry})
	outcome.Role, outcome.Round = "server", 2

	study := []db.Record{original, edit, result, outcome}
	want := review.Measure{ID: "accuracy", Name: "Accuracy", Unit: "percent"}
	if got := AcceptedMeasures(study); len(got) != 1 || got[want.ID] != want {
		t.Fatalf("accepted measures = %+v, want %+v", got, want)
	}
}

func TestMissingValidationMeasurementsUseTheProposedStandingValues(t *testing.T) {
	var study []db.Record
	var items []review.Item
	for _, id := range []string{"height", "width"} {
		r := rec(board.Hypotheses, review.KindHypothesis, id, map[string]any{
			"text": id, "measure": review.Measure{ID: id, Name: id, Unit: "cm"}, "prediction": review.Prediction{Shape: "estimate"},
		})
		r.Role, r.Round = "agent", 1
		study = append(study, r)
		items = append(items, review.Item{Key: id, Kind: review.KindHypothesis, Status: review.Pass})
	}
	result := rec(board.Hypotheses, "review", "review", map[string]any{"items": items})
	result.Role, result.Round = "server", 1
	outcome := rec(board.Hypotheses, "outcome", "outcome", map[string]any{"verdict": review.DecidePass})
	outcome.Role, outcome.Round = "server", 1
	prior := rec(board.Experimentation, "value", "r1", map[string]any{"name": "Measured height", "value": "3", "field": "/height", "measure": "height"})
	prior.Round = 1
	study = append(study, result, outcome, prior)
	width, field := "width", "/width"
	boundWidth := NewRecord{Kind: "value", Body: review.ValueBody{Name: "Measured width", Value: "1", Field: &field, Measure: &width}}
	unboundHeight := NewRecord{Kind: "value", Body: review.ValueBody{Name: "Measured height", Value: "3"}}
	withdrawHeight := NewRecord{Kind: review.KindWithdrawn, Body: review.WithdrawnBody{Item: prior.Key}}
	for _, tc := range []struct {
		name      string
		converted []NewRecord
		want      []string
	}{
		{name: "partial", want: []string{"width"}},
		{name: "new width and standing height", converted: []NewRecord{boundWidth}},
		{name: "height replaced by unbound value", converted: []NewRecord{boundWidth, unboundHeight}, want: []string{"height"}},
		{name: "height withdrawn", converted: []NewRecord{boundWidth, withdrawHeight}, want: []string{"height"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := missingValidationMeasurements(study, tc.converted, 2)
			if err != nil || !slices.Equal(got, tc.want) {
				t.Fatalf("missing measurements = %v, %v, want %v", got, err, tc.want)
			}
		})
	}
}

func TestAcceptedMeasuresExcludeWithdrawnDeclaration(t *testing.T) {
	hypothesis := rec(board.Hypotheses, review.KindHypothesis, "h1", map[string]any{
		"text":    "Treatment improves accuracy",
		"measure": review.Measure{ID: "accuracy", Name: "Accuracy", Unit: "percent"},
	})
	hypothesis.Role, hypothesis.Round = "leader", 1
	result := rec(board.Hypotheses, "review", "review", map[string]any{
		"decision": review.DecidePass,
		"items":    []review.Item{{Kind: review.KindHypothesis, Key: hypothesis.Key, Status: review.Pass}},
	})
	result.Role, result.Round = "server", 1
	outcome := rec(board.Hypotheses, "outcome", "outcome", map[string]any{"verdict": review.DecidePass})
	outcome.Role, outcome.Round = "server", 1
	withdrawal := rec(board.Hypotheses, review.KindWithdrawn, "w1", map[string]any{"item": hypothesis.Key})
	withdrawal.Role, withdrawal.Round = "leader", 2
	if got := AcceptedMeasures([]db.Record{hypothesis, result, outcome, withdrawal}); len(got) != 0 {
		t.Fatalf("accepted measures after withdrawal = %+v", got)
	}
}
