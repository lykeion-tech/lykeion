package flow

import (
	"encoding/json"
	"fmt"
	"testing"

	"lykeion/server/internal/board"
	"lykeion/server/internal/review"
	db "lykeion/server/pkg/db/generated"
)

func srec(col, kind, key string, round int32, body map[string]any) db.Record {
	b, _ := json.Marshal(body)
	return db.Record{BoardColumn: col, Kind: kind, Key: key, Round: round, Body: b}
}

func groundingFixture() []db.Record {
	return []db.Record{
		srec(board.Grounding, review.KindPaper, "r1", 1, map[string]any{"id": "doi:10.1/a", "text": "first"}),
		srec(board.Grounding, review.KindPaper, "r2", 1, map[string]any{"id": "doi:10.1/b", "text": "old why"}),
		srec(board.Grounding, review.KindPaper, "r3", 2, map[string]any{"id": "doi:10.1/b", "text": "new why"}),
	}
}

func TestStandingSourcesGrounding(t *testing.T) {
	got := StandingSources(board.Grounding, 2, groundingFixture(), nil)
	if len(got) != 2 || got[1].Round != 2 || got[1].Text != "new why" || got[1].Kind != "paper" {
		t.Fatalf("got %+v", got)
	}
}

func TestStandingSourcesAsOfRound(t *testing.T) {
	got := StandingSources(board.Grounding, 1, groundingFixture(), nil)
	if len(got) != 2 || got[0].Round != 1 || got[1].Round != 1 || got[1].Text != "old why" {
		t.Fatalf("got %+v", got)
	}
}

func TestStandingSourcesDropsWithdrawn(t *testing.T) {
	recs := groundingFixture()
	for _, k := range []string{"r1", "r3"} {
		recs = append(recs, srec(board.Grounding, review.KindWithdrawn, "w"+k, 2, map[string]any{"item": k}))
	}
	got := StandingSources(board.Grounding, 2, recs, nil)
	if got == nil || len(got) != 0 {
		t.Fatalf("got %#v, want empty non-nil", got)
	}
}

func TestStandingSourcesHypothesesDedupesCites(t *testing.T) {
	grounding := []db.Record{
		srec(board.Grounding, review.KindPaper, "r1", 1, map[string]any{"id": "doi:10.1/a"}),
		srec(board.Grounding, review.KindPaper, "r2", 1, map[string]any{"id": "pmid:1"}),
	}
	recs := []db.Record{
		srec(board.Hypotheses, review.KindHypothesis, "h1", 1, map[string]any{"text": "one", "cites": []string{"r1"}}),
		srec(board.Hypotheses, review.KindHypothesis, "h2", 2, map[string]any{"text": "two", "cites": []string{"r1", "r2"}}),
	}
	got := StandingSources(board.Hypotheses, 2, recs, grounding)
	if fmt.Sprint(ids(got)) != "[doi:10.1/a pmid:1]" || got[0].Kind != "source" || got[0].Round != 2 {
		t.Fatalf("got %+v", got)
	}
}

func TestStandingSourcesExperimentation(t *testing.T) {
	recs := []db.Record{
		srec(board.Experimentation, "value", "v1", 1, map[string]any{"name": "slope", "value": "2", "file": "fit.json"}),
		srec(board.Experimentation, "value", "v2", 1, map[string]any{"name": "n", "value": "9", "file": "fit.json"}),
		srec(board.Experimentation, review.KindOutputs, "o1", 1, map[string]any{"files": []string{"fit.json", "plot.png"}}),
	}
	got := StandingSources(board.Experimentation, 1, recs, nil)
	if fmt.Sprint(ids(got)) != "[slope n plot.png]" || got[0].Kind != "value" || got[0].Value != "2" || got[2].Kind != "file" {
		t.Fatalf("got %+v", got)
	}
}

func TestStandingSourcesValidationGroupsBySource(t *testing.T) {
	v := func(key, claim, verdict, src string) db.Record {
		return srec(board.Validation, review.KindVerdict, key, 1, map[string]any{"claim": claim, "verdict": verdict, "source": src})
	}
	recs := []db.Record{
		v("v1", "c1", "supported", "doi:10.1/a"), v("v2", "c2", "refuted", "doi:10.1/a"), v("v3", "c3", "not_enough_info", "data.csv"),
	}
	got := StandingSources(board.Validation, 1, recs, nil)
	if len(got) != 2 || len(got[0].Verdicts) != 2 || got[0].Verdicts[1].Claim != "c2" || got[1].ID != "data.csv" {
		t.Fatalf("got %+v", got)
	}
}

func ids(items []SourceItem) []string {
	var s []string
	for _, i := range items {
		s = append(s, i.ID)
	}
	return s
}
