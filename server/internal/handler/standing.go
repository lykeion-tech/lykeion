package handler

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"lykeion/server/internal/board"
	"lykeion/server/internal/flow"
	"lykeion/server/internal/records"
	"lykeion/server/internal/review"
	"lykeion/server/internal/store"
	db "lykeion/server/pkg/db/generated"
)

// cardStanding answers what a stage stands on as of a round, with paper titles
// and years taken from recorded call results only.
func (h *H) cardStanding(w http.ResponseWriter, r *http.Request) {
	id, ok := cardID(w, r)
	if !ok {
		return
	}
	column := r.URL.Query().Get("column")
	round, err := strconv.Atoi(r.URL.Query().Get("round"))
	if !slices.Contains(board.Stages, column) || err != nil || round < 1 || round > 1<<30 {
		writeErr(w, http.StatusBadRequest, "column must be a stage and round at least 1")
		return
	}
	var items []flow.SourceItem
	var grounding, own []db.Record
	err = h.inWS(r, func(tx *store.Tx, ws, _ uuid.UUID) error {
		if _, err := tx.Q.GetCard(r.Context(), db.GetCardParams{WorkspaceID: ws, ID: id}); err != nil {
			return err
		}
		list := func(col string) ([]db.Record, error) {
			return tx.Q.ListRecords(r.Context(), db.ListRecordsParams{WorkspaceID: ws, CardID: id, BoardColumn: col})
		}
		recs := []db.Record{}
		if column != board.Grounding {
			if recs, err = list(column); err != nil {
				return err
			}
		}
		if grounding, err = list(board.Grounding); err != nil {
			return err
		}
		if column == board.Grounding {
			recs = grounding
		} else {
			own = recs
		}
		items = flow.StandingSources(column, int32(round), recs, grounding)
		return nil
	})
	if err != nil {
		fail(w, r, err)
		return
	}
	h.fillStandingTitles(r.Context(), items, grounding, own)
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// fillStandingTitles sets Title and Year from recorded call results: the
// calls a Grounding paper cites, then the requested column's own calls (own).
// A load failure leaves the items as they are.
func (h *H) fillStandingTitles(ctx context.Context, items []flow.SourceItem, grounding, own []db.Record) {
	want := map[string]bool{}
	for _, it := range items {
		if it.Kind == "paper" || it.Kind == "source" {
			want[it.ID] = true
		}
	}
	if len(want) == 0 {
		return
	}
	papers := map[string][]string{} // paper ID -> cited call keys
	cited := map[string]bool{}
	for _, rec := range grounding {
		if rec.Kind != review.KindPaper {
			continue
		}
		p := records.Body[review.PaperBody](rec)
		if !want[p.ID] {
			continue
		}
		for _, c := range p.Cites {
			if k, ok := strings.CutPrefix(c, "call:"); ok {
				papers[p.ID] = append(papers[p.ID], k)
				cited[k] = true
			}
		}
	}
	var calls, ownCalls []db.Record
	for _, rec := range grounding {
		if rec.Kind == "call" && cited[rec.Key] {
			calls = append(calls, rec)
		}
	}
	for _, rec := range own {
		if rec.Kind == "call" {
			ownCalls = append(ownCalls, rec)
		}
	}
	if len(calls) == 0 && len(ownCalls) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	// Keys are unique within a column only, so each column has its own index.
	cites := map[string]map[string]paperTitle{}
	for k, c := range h.recordedCalls(ctx, calls) {
		cites[k] = recordedTitles(c.Answer)
	}
	ownAnswers := h.recordedCalls(ctx, ownCalls)
	columnTitles := map[string]paperTitle{}
	for _, rec := range ownCalls {
		for id, t := range recordedTitles(ownAnswers[rec.Key].Answer) {
			if _, seen := columnTitles[id]; !seen {
				columnTitles[id] = t
			}
		}
	}
	for i := range items {
		it := &items[i]
		if it.Kind != "paper" && it.Kind != "source" {
			continue
		}
		key := paperKey(it.ID)
		t, ok := paperTitle{}, false
		for _, k := range papers[it.ID] {
			if t, ok = cites[k][key]; ok {
				break
			}
		}
		if !ok {
			t, ok = columnTitles[key]
		}
		if ok {
			it.Title, it.Year = t.title, t.year
		}
	}
}
