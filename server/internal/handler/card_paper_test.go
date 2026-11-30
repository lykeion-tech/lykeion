package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"

	"github.com/google/uuid"

	"lykeion/server/internal/review"
	"lykeion/server/internal/sources"
	"lykeion/server/internal/storage"
	"lykeion/server/internal/store"
	db "lykeion/server/pkg/db/generated"
)

var pngBytes = []byte("\x89PNG\r\n\x1a\nfake figure")

// paperStudy is finishedStudy plus a paper with a DOI and a stored PNG
// output. It answers the card id and the output's blob key.
func (s *server) paperStudy(t *testing.T, tok, wsID string) (string, string) {
	t.Helper()
	id := s.finishedStudy(t, tok, wsID)
	key := wsID + "/outputs/" + uuid.NewString()
	if err := s.H.Blobs.Put(t.Context(), key, bytes.NewReader(pngBytes), int64(len(pngBytes))); err != nil {
		t.Fatal(err)
	}
	err := s.H.Store.InWorkspace(t.Context(), uuid.MustParse(wsID), uuid.Nil, func(tx *store.Tx) error {
		paper, _ := json.Marshal(review.PaperBody{ID: "doi:10.1/x", Text: "t"})
		if _, err := tx.Q.InsertRecord(t.Context(), db.InsertRecordParams{WorkspaceID: tx.WS, CardID: uuid.MustParse(id),
			BoardColumn: "grounding", Round: 1, Kind: "paper", Key: "p2", Role: "server", Body: paper}); err != nil {
			return err
		}
		out, _ := json.Marshal(map[string]any{"name": "plot.png", "content_type": "image/png", "size_bytes": len(pngBytes)})
		_, err := tx.Q.InsertRecord(t.Context(), db.InsertRecordParams{WorkspaceID: tx.WS, CardID: uuid.MustParse(id),
			BoardColumn: "experimentation", Round: 1, Kind: "output", Key: "o1", Role: "server", Body: out, BlobKey: key})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return id, key
}

type paperCreated struct {
	ProjectID      string `json:"project_id"`
	ConversationID string `json:"conversation_id"`
}

func (s *server) draftPaper(t *testing.T, tok, wsID, card string) paperCreated {
	t.Helper()
	var out paperCreated
	if code := s.call(t, "POST", "/api/cards/"+card+"/paper", tok, wsID, map[string]string{}, &out); code != 201 || out.ProjectID == "" || out.ConversationID == "" {
		t.Fatalf("paper: %d %+v", code, out)
	}
	return out
}

// paperFiles answers the project's files by path with the head content.
func (s *server) paperFiles(t *testing.T, tok, wsID, project string) map[string]string {
	t.Helper()
	var files []coresearchFileView
	if code := s.call(t, "GET", "/api/coresearch/projects/"+project+"/files", tok, wsID, nil, &files); code != 200 {
		t.Fatalf("files: %d", code)
	}
	out := map[string]string{}
	for _, f := range files {
		rc, err := s.H.Blobs.Get(t.Context(), f.Head.BlobKey)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(rc)
		rc.Close()
		out[f.Path] = string(b)
	}
	return out
}

func TestPaperFromFinishedStudy(t *testing.T) {
	s := newServer(t)
	s.builtIns(t)
	a := s.signIn(t, "a@lab.org")
	w := s.workspace(t, a, "lab-a")
	id, _ := s.paperStudy(t, a, w.ID)
	out := s.draftPaper(t, a, w.ID, id)
	var p struct {
		Mode         string  `json:"mode"`
		SourceCardID *string `json:"source_card_id"`
		Role         string  `json:"role"`
	}
	if code := s.call(t, "GET", "/api/coresearch/projects/"+out.ProjectID, a, w.ID, nil, &p); code != 200 || p.Mode != "cowrite" || p.SourceCardID == nil || *p.SourceCardID != id || p.Role != "owner" {
		t.Fatalf("project: %d %+v", code, p)
	}
	files := s.paperFiles(t, a, w.ID, out.ProjectID)
	if !strings.Contains(files["main.tex"], "does x cause y?") {
		t.Fatalf("main.tex: %q", files["main.tex"])
	}
	if !strings.Contains(files["references.bib"], "10.1/x") {
		t.Fatalf("references.bib: %q", files["references.bib"])
	}
	if files["figures/plot.png"] != string(pngBytes) {
		t.Fatalf("files: %v", files)
	}
	var convs []map[string]any
	if code := s.call(t, "GET", "/api/coresearch/conversations", a, w.ID, nil, &convs); code != 200 {
		t.Fatalf("conversations: %d", code)
	}
	found := false
	for _, c := range convs {
		found = found || c["id"] == out.ConversationID
	}
	if !found {
		t.Fatalf("conversation %s not in %v", out.ConversationID, convs)
	}
}

func TestPaperNeedsReport(t *testing.T) {
	s := newServer(t)
	s.builtIns(t)
	a := s.signIn(t, "a@lab.org")
	w := s.workspace(t, a, "lab-a")
	id, _ := s.paperStudy(t, a, w.ID)
	s.mustUpdate(t, `DELETE FROM inbox_item WHERE card_id = $1 AND kind = 'study_report'`, id)
	var out map[string]any
	if code := s.call(t, "POST", "/api/cards/"+id+"/paper", a, w.ID, map[string]string{}, &out); code != 409 || out["error"] != "this study has no report" {
		t.Fatalf("%d %v", code, out)
	}
}

func TestPaperWaitsForProcessing(t *testing.T) {
	s := newServer(t)
	s.builtIns(t)
	a := s.signIn(t, "a@lab.org")
	w := s.workspace(t, a, "lab-a")
	id, _ := s.paperStudy(t, a, w.ID)
	s.mustUpdate(t, `INSERT INTO report_build (workspace_id, card_id, status, checks_status) SELECT workspace_id, id, 'queued', 'pending' FROM card WHERE id = $1`, id)
	var out map[string]any
	if code := s.call(t, "POST", "/api/cards/"+id+"/paper", a, w.ID, map[string]string{}, &out); code != 409 || out["error"] != "the report is still processing" {
		t.Fatalf("%d %v", code, out)
	}
}

func TestPaperUnknownTemplate(t *testing.T) {
	s := newServer(t)
	s.builtIns(t)
	a := s.signIn(t, "a@lab.org")
	w := s.workspace(t, a, "lab-a")
	id, _ := s.paperStudy(t, a, w.ID)
	if code := s.call(t, "POST", "/api/cards/"+id+"/paper", a, w.ID, map[string]string{"template": "nope"}, nil); code != 422 {
		t.Fatalf("code %d", code)
	}
	if n := s.count(t, `SELECT count(*) FROM coresearch_project WHERE source_card_id = $1`, id); n != 0 {
		t.Fatalf("%d projects", n)
	}
}

func TestPaperOtherWorkspace(t *testing.T) {
	s := newServer(t)
	s.builtIns(t)
	a := s.signIn(t, "a@lab.org")
	w := s.workspace(t, a, "lab-a")
	id, _ := s.paperStudy(t, a, w.ID)
	b := s.signIn(t, "b@lab.org")
	wb := s.workspace(t, b, "lab-b")
	if code := s.call(t, "POST", "/api/cards/"+id+"/paper", b, wb.ID, map[string]string{}, nil); code != 404 {
		t.Fatalf("code %d", code)
	}
	// b is not a member of A's workspace: A's header must be refused too.
	if code := s.call(t, "POST", "/api/cards/"+id+"/paper", b, w.ID, map[string]string{}, nil); code != 404 {
		t.Fatalf("foreign workspace header: code %d", code)
	}
	if n := s.count(t, `SELECT count(*) FROM coresearch_project WHERE source_card_id = $1`, id); n != 0 {
		t.Fatalf("%d projects", n)
	}
}

func TestPaperCreatorIsSoleMember(t *testing.T) {
	s := newServer(t)
	s.builtIns(t)
	a := s.signIn(t, "a@lab.org")
	w := s.workspace(t, a, "lab-a")
	b := s.member(t, a, w.ID, "b@lab.org", "member")
	id, _ := s.paperStudy(t, a, w.ID)
	if code := s.call(t, "POST", "/api/cards/"+id+"/comments", b, w.ID, map[string]string{"body": "nice"}, nil); code != 201 {
		t.Fatalf("comment: %d", code)
	}
	out := s.draftPaper(t, a, w.ID, id)
	if code := s.call(t, "GET", "/api/coresearch/projects/"+out.ProjectID, b, w.ID, nil, nil); code != 404 {
		t.Fatalf("member sees project: %d", code)
	}
	if n := s.count(t, `SELECT count(*) FROM coresearch_member WHERE project_id = $1`, out.ProjectID); n != 1 {
		t.Fatalf("%d members", n)
	}
}

func TestPaperSkipsMissingFigure(t *testing.T) {
	s := newServer(t)
	s.builtIns(t)
	a := s.signIn(t, "a@lab.org")
	w := s.workspace(t, a, "lab-a")
	id, key := s.paperStudy(t, a, w.ID)
	if err := s.H.Blobs.Delete(t.Context(), key); err != nil {
		t.Fatal(err)
	}
	out := s.draftPaper(t, a, w.ID, id)
	files := s.paperFiles(t, a, w.ID, out.ProjectID)
	for p := range files {
		if strings.HasPrefix(p, "figures/") {
			t.Fatalf("figure copied: %v", files)
		}
	}
	if !strings.Contains(files["main.tex"], "% TODO: figure") {
		t.Fatalf("main.tex: %q", files["main.tex"])
	}
}

// paperGets counts reads of one blob key.
type paperGets struct {
	storage.Storage
	key string
	n   int
}

func (g *paperGets) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	if key == g.key {
		g.n++
	}
	return g.Storage.Get(ctx, key)
}

// A figure is hashed in one streaming pass and copied by reopening its blob,
// so its bytes are never held for the whole request.
func TestPaperStreamsFigures(t *testing.T) {
	s := newServer(t)
	s.builtIns(t)
	a := s.signIn(t, "a@lab.org")
	w := s.workspace(t, a, "lab-a")
	id, key := s.paperStudy(t, a, w.ID)
	gets := &paperGets{Storage: s.H.Blobs, key: key}
	s.H.Blobs = gets
	out := s.draftPaper(t, a, w.ID, id)
	if gets.n != 2 {
		t.Fatalf("%d reads of the figure, want hash + copy", gets.n)
	}
	if files := s.paperFiles(t, a, w.ID, out.ProjectID); files["figures/plot.png"] != string(pngBytes) {
		t.Fatalf("files: %v", files)
	}
}

// citingSources answers lookups like sources.Lookup, including Cite.
type citingSources struct{}

func (citingSources) Paper(context.Context, string) (sources.Hit, error) {
	return sources.Hit{Title: "About Sleep's Role in Memory"}, nil
}
func (citingSources) Dataset(context.Context, string) (sources.Hit, error)  { return sources.Hit{}, nil }
func (citingSources) Search(context.Context, string) ([]sources.Hit, error) { return nil, nil }
func (citingSources) Cite(_ context.Context, id string) (sources.Doc, error) {
	return sources.Doc{Hit: sources.Hit{Title: "About Sleep's Role in Memory", Year: 2013},
		Biblio: sources.Biblio{Authors: []string{"Björn Rasch", "Jan Born"}, Venue: "Physiological Reviews",
			Volume: "93", Issue: "2", Pages: "681--766"}}, nil
}

func TestPaperReferencesCarryBibliography(t *testing.T) {
	s := newServer(t)
	s.builtIns(t)
	s.H.Engine.Sources = citingSources{}
	a := s.signIn(t, "a@lab.org")
	w := s.workspace(t, a, "lab-a")
	id, _ := s.paperStudy(t, a, w.ID)
	out := s.draftPaper(t, a, w.ID, id)
	files := s.paperFiles(t, a, w.ID, out.ProjectID)
	for _, want := range []string{"@article{doi_10_1_x,", "author={Björn Rasch and Jan Born}", "title={{About Sleep's Role in Memory}}",
		"journal={Physiological Reviews}", "year={2013}", "pages={681--766}", "note={https://doi.org/10.1/x}"} {
		if !strings.Contains(files["references.bib"], want) {
			t.Fatalf("references.bib lacks %q:\n%s", want, files["references.bib"])
		}
	}
	// arXiv, the default template, uses the APA-like style.
	if !strings.Contains(files["main.tex"], `\bibliographystyle{apalike}`) {
		t.Fatalf("main.tex style:\n%s", files["main.tex"])
	}
}

func TestPaperReportFile(t *testing.T) {
	s := newServer(t)
	s.builtIns(t)
	a := s.signIn(t, "a@lab.org")
	w := s.workspace(t, a, "lab-a")
	id, _ := s.paperStudy(t, a, w.ID)
	var out paperCreated
	if code := s.call(t, "POST", "/api/cards/"+id+"/paper", a, w.ID, map[string]any{"template": "arxiv", "report_file": true}, &out); code != 201 {
		t.Fatalf("paper: %d", code)
	}
	var num int
	for p, body := range s.paperFiles(t, a, w.ID, out.ProjectID) {
		if strings.HasPrefix(p, "reports/study-") && strings.HasSuffix(p, ".md") {
			num++
			if !strings.Contains(body, "## Sources") || !strings.Contains(body, "figures/plot.png") {
				t.Fatalf("%s: %q", p, body)
			}
		}
	}
	if num != 1 {
		t.Fatalf("report files: %d", num)
	}
}

func TestPaperNoReportFileByDefault(t *testing.T) {
	s := newServer(t)
	s.builtIns(t)
	a := s.signIn(t, "a@lab.org")
	w := s.workspace(t, a, "lab-a")
	id, _ := s.paperStudy(t, a, w.ID)
	out := s.draftPaper(t, a, w.ID, id)
	for p := range s.paperFiles(t, a, w.ID, out.ProjectID) {
		if strings.HasPrefix(p, "reports/") {
			t.Fatalf("unexpected %s", p)
		}
	}
}
