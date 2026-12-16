package handler

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"

	"lykeion/server/internal/store"
	db "lykeion/server/pkg/db/generated"
)

// groundedStudy records a cited paper and the call that found it.
func (s *server) groundedStudy(t *testing.T, tok, wsID string, call map[string]any, blobKey string) string {
	t.Helper()
	c := s.seedCard(t, tok, wsID, "does x cause y?", nil, "grounding", "validation")
	err := s.H.Store.InWorkspace(t.Context(), uuid.MustParse(wsID), uuid.Nil, func(tx *store.Tx) error {
		for _, r := range []struct {
			kind, key, blob string
			body            map[string]any
		}{
			{"paper", "p1", "", map[string]any{"id": "doi:10.1/a", "text": "w", "cites": []string{"call:c1"}}},
			{"call", "c1", blobKey, call},
		} {
			b, _ := json.Marshal(r.body)
			if _, err := tx.Q.InsertRecord(t.Context(), db.InsertRecordParams{WorkspaceID: tx.WS, CardID: uuid.MustParse(c.ID),
				BoardColumn: "grounding", Round: 1, Kind: r.kind, Key: r.key, Role: "server", Body: b, BlobKey: r.blob}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return c.ID
}

type standingOut struct {
	Items []struct {
		Kind, ID, Title string
		Year            int
	}
}

func TestStandingAnswersGroundingWithTitles(t *testing.T) {
	s := newServer(t)
	a := s.signIn(t, "a@lab.org")
	w := s.workspace(t, a, "lab-a")
	id := s.groundedStudy(t, a, w.ID, map[string]any{"answer": `[{"id":"openalex:W1","title":"A title","doi":"10.1/a","year":2013}]`}, "")
	var out standingOut
	if code := s.call(t, "GET", "/api/cards/"+id+"/standing?column=grounding&round=1", a, w.ID, nil, &out); code != 200 {
		t.Fatalf("code %d", code)
	}
	if len(out.Items) != 1 || out.Items[0].Kind != "paper" || out.Items[0].ID != "doi:10.1/a" || out.Items[0].Title != "A title" || out.Items[0].Year != 2013 {
		t.Fatalf("items %+v", out.Items)
	}
}

func TestStandingIsWorkspaceScoped(t *testing.T) {
	s := newServer(t)
	a := s.signIn(t, "a@lab.org")
	wa := s.workspace(t, a, "lab-a")
	b := s.signIn(t, "b@lab.org")
	wb := s.workspace(t, b, "lab-b")
	id := s.groundedStudy(t, a, wa.ID, map[string]any{"answer": "[]"}, "")
	if code := s.call(t, "GET", "/api/cards/"+id+"/standing?column=grounding&round=1", b, wb.ID, nil, nil); code != 404 {
		t.Fatalf("code %d", code)
	}
}

func TestStandingRejectsBadQuery(t *testing.T) {
	s := newServer(t)
	a := s.signIn(t, "a@lab.org")
	w := s.workspace(t, a, "lab-a")
	id := s.groundedStudy(t, a, w.ID, map[string]any{"answer": "[]"}, "")
	for _, q := range []string{"column=reporting&round=1", "column=grounding&round=0", "column=grounding"} {
		if code := s.call(t, "GET", "/api/cards/"+id+"/standing?"+q, a, w.ID, nil, nil); code != 400 {
			t.Errorf("%s: code %d", q, code)
		}
	}
}

func TestStandingFallsBackToIDsWhenCallsFail(t *testing.T) {
	s := newServer(t)
	a := s.signIn(t, "a@lab.org")
	w := s.workspace(t, a, "lab-a")
	id := s.groundedStudy(t, a, w.ID, map[string]any{}, "missing/blob")
	var out standingOut
	if code := s.call(t, "GET", "/api/cards/"+id+"/standing?column=grounding&round=1", a, w.ID, nil, &out); code != 200 {
		t.Fatalf("code %d", code)
	}
	if len(out.Items) != 1 || out.Items[0].ID != "doi:10.1/a" || out.Items[0].Title != "" {
		t.Fatalf("items %+v", out.Items)
	}
}

func TestStandingTitlesFromTheColumnsOwnCalls(t *testing.T) {
	s := newServer(t)
	a := s.signIn(t, "a@lab.org")
	w := s.workspace(t, a, "lab-a")
	id := s.groundedStudy(t, a, w.ID, map[string]any{"answer": `[{"id":"openalex:W1","title":"A title","doi":"10.1/a","year":2013}]`}, "")
	// The Hypotheses call shares the Grounding call's key.
	err := s.H.Store.InWorkspace(t.Context(), uuid.MustParse(w.ID), uuid.Nil, func(tx *store.Tx) error {
		for _, r := range []struct {
			kind, key string
			body      map[string]any
		}{
			{"hypothesis", "h1", map[string]any{"text": "x raises y", "prediction": map[string]any{"shape": "direction", "direction": "increase"},
				"cites": []string{"p1"}, "reported": map[string]any{"value": 1, "source": "doi:10.2/b", "key": "c1"}}},
			{"call", "c1", map[string]any{"answer": `[{"id":"openalex:W2","title":"B title","doi":"10.2/b","year":2020}]`}},
		} {
			b, _ := json.Marshal(r.body)
			if _, err := tx.Q.InsertRecord(t.Context(), db.InsertRecordParams{WorkspaceID: tx.WS, CardID: uuid.MustParse(id),
				BoardColumn: "hypotheses", Round: 1, Kind: r.kind, Key: r.key, Role: "server", Body: b}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var out standingOut
	if code := s.call(t, "GET", "/api/cards/"+id+"/standing?column=hypotheses&round=1", a, w.ID, nil, &out); code != 200 {
		t.Fatalf("code %d", code)
	}
	if len(out.Items) != 2 || out.Items[0].Title != "A title" || out.Items[1].ID != "doi:10.2/b" || out.Items[1].Title != "B title" || out.Items[1].Year != 2020 {
		t.Fatalf("items %+v", out.Items)
	}
}
