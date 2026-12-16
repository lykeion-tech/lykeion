package flow

import (
	"slices"

	"lykeion/server/internal/board"
	"lykeion/server/internal/handin"
	"lykeion/server/internal/records"
	"lykeion/server/internal/review"
	db "lykeion/server/pkg/db/generated"
)

type SourceVerdict struct {
	Claim   string `json:"claim"`
	Verdict string `json:"verdict"`
}

type SourceItem struct {
	Kind     string          `json:"kind"`            // paper | dataset | no_qualifying | source | value | file
	ID       string          `json:"id"`              // paper id, accession, verdict source, value name or file name
	Text     string          `json:"text,omitempty"`  // a paper's or dataset's why; a no_qualifying reason
	Value    string          `json:"value,omitempty"` // a value's value
	File     string          `json:"file,omitempty"`  // the file a value is shown in
	Round    int32           `json:"round"`           // the round of the declaration that stands
	Verdicts []SourceVerdict `json:"verdicts,omitempty"`
	Title    string          `json:"title,omitempty"` // filled by the handler
	Year     int             `json:"year,omitempty"`  // filled by the handler
}

// StandingSources lists what column stands on after round: column's records
// up to round (recs), with the study's Grounding records for resolving cites.
// recs and grounding must be live records, as ListRecords returns them.
func StandingSources(column string, round int32, recs, grounding []db.Record) []SourceItem {
	recs = slices.DeleteFunc(slices.Clone(recs), func(r db.Record) bool { return r.Round > round })
	items := []SourceItem{}
	switch column {
	case board.Grounding:
		for _, r := range standing(recs) {
			switch r.Kind {
			case review.KindPaper:
				b := records.Body[review.PaperBody](r)
				items = append(items, SourceItem{Kind: "paper", ID: b.ID, Text: oneLine(b.Text), Round: r.Round})
			case review.KindDataset:
				b := records.Body[review.DatasetBody](r)
				items = append(items, SourceItem{Kind: "dataset", ID: b.Accession, Text: oneLine(b.Text), Round: r.Round})
			case review.KindNoQualifying:
				items = append(items, SourceItem{Kind: "no_qualifying", Text: oneLine(records.Body[review.NoQualifyingBody](r).Text), Round: r.Round})
			}
		}
	case board.Hypotheses:
		at := map[string]int{}
		for _, r := range handin.StandingHypotheses(recs) {
			b := records.Body[review.HypothesisBody](r)
			ids, ok := handedInCites(recs, r)
			if !ok {
				ids = groundingIDs(b.Cites, grounding)
			}
			if b.Reported != nil {
				ids = append(ids, b.Reported.Source)
			}
			for _, id := range ids {
				if i, seen := at[id]; seen {
					items[i].Round = max(items[i].Round, r.Round)
					continue
				}
				at[id] = len(items)
				items = append(items, SourceItem{Kind: "source", ID: id, Round: r.Round})
			}
		}
	case board.Experimentation:
		shown := map[string]bool{}
		var outputs *db.Record
		for _, r := range standing(recs) {
			switch r.Kind {
			case "value":
				v := valueOf(r)
				shown[v.File] = true
				items = append(items, SourceItem{Kind: "value", ID: v.Name, Value: v.Value, File: v.File, Round: r.Round})
			case review.KindOutputs:
				outputs = &r
			}
		}
		if outputs != nil {
			for _, f := range records.Body[review.OutputsBody](*outputs).Files {
				if !shown[f] {
					items = append(items, SourceItem{Kind: "file", ID: f, Round: outputs.Round})
				}
			}
		}
	case board.Validation:
		at := map[string]int{}
		for _, r := range standing(recs) {
			if r.Kind != review.KindVerdict {
				continue
			}
			b := records.Body[review.VerdictBody](r)
			i, seen := at[b.Source]
			if !seen {
				i = len(items)
				at[b.Source] = i
				items = append(items, SourceItem{Kind: "source", ID: b.Source})
			}
			items[i].Round = max(items[i].Round, r.Round)
			items[i].Verdicts = append(items[i].Verdicts, SourceVerdict{Claim: b.Claim, Verdict: b.Verdict})
		}
	}
	return items
}
