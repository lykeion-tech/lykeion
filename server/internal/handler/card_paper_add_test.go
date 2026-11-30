package handler

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/google/uuid"

	"lykeion/server/internal/coresearch"
	"lykeion/server/internal/review"
	"lykeion/server/internal/store"
	db "lykeion/server/pkg/db/generated"
)

// paperAddFixture drafts a paper from one study and answers a second study
// that cites one more paper, with its card number.
func (s *server) paperAddFixture(t *testing.T, tok, wsID string) (paperCreated, string, int) {
	t.Helper()
	first, _ := s.paperStudy(t, tok, wsID)
	created := s.draftPaper(t, tok, wsID, first)
	second, _ := s.paperStudy(t, tok, wsID)
	err := s.H.Store.InWorkspace(t.Context(), uuid.MustParse(wsID), uuid.Nil, func(tx *store.Tx) error {
		paper, _ := json.Marshal(review.PaperBody{ID: "doi:10.2/y", Text: "t"})
		_, err := tx.Q.InsertRecord(t.Context(), db.InsertRecordParams{WorkspaceID: tx.WS, CardID: uuid.MustParse(second),
			BoardColumn: "grounding", Round: 1, Kind: "paper", Key: "p3", Role: "server", Body: paper})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return created, second, s.count(t, `SELECT number FROM card WHERE id = $1`, second)
}

func (s *server) addToPaper(t *testing.T, tok, wsID, card, project string, want int) paperCreated {
	t.Helper()
	var out paperCreated
	if code := s.call(t, "POST", "/api/cards/"+card+"/paper/"+project, tok, wsID, nil, &out); code != want {
		t.Fatalf("add: %d want %d %+v", code, want, out)
	}
	return out
}

var bibKeys = regexp.MustCompile(`(?m)^@\w+\{([^,]+),`)

func TestPaperAddWritesFiles(t *testing.T) {
	s := newServer(t)
	s.builtIns(t)
	a := s.signIn(t, "a@lab.org")
	w := s.workspace(t, a, "lab-a")
	created, second, n := s.paperAddFixture(t, a, w.ID)
	before := s.paperFiles(t, a, w.ID, created.ProjectID)["references.bib"]
	out := s.addToPaper(t, a, w.ID, second, created.ProjectID, 200)
	if out.ProjectID != created.ProjectID || out.ConversationID != created.ConversationID {
		t.Fatalf("out %+v, created %+v", out, created)
	}
	files := s.paperFiles(t, a, w.ID, created.ProjectID)
	report := files[fmt.Sprintf("reports/study-%d.md", n)]
	if !strings.Contains(report, "does x cause y?") || !strings.Contains(report, fmt.Sprintf("figures/study-%d/plot.png", n)) {
		t.Fatalf("report: %q", report)
	}
	if files[fmt.Sprintf("figures/study-%d/plot.png", n)] != string(pngBytes) {
		t.Fatalf("files: %v", files)
	}
	bib := files["references.bib"]
	if !strings.HasPrefix(bib, before) || !strings.Contains(bib, "10.2/y") || strings.Count(bib, "10.1/x") != strings.Count(before, "10.1/x") {
		t.Fatalf("bib before %q after %q", before, bib)
	}
}

func TestPaperAddTwiceReplaces(t *testing.T) {
	s := newServer(t)
	s.builtIns(t)
	a := s.signIn(t, "a@lab.org")
	w := s.workspace(t, a, "lab-a")
	created, second, n := s.paperAddFixture(t, a, w.ID)
	s.addToPaper(t, a, w.ID, second, created.ProjectID, 200)
	s.addToPaper(t, a, w.ID, second, created.ProjectID, 200)
	if v := s.count(t, `SELECT count(*) FROM coresearch_file_version v JOIN coresearch_file f ON f.id = v.file_id WHERE f.project_id = $1 AND f.path = $2`,
		created.ProjectID, fmt.Sprintf("reports/study-%d.md", n)); v != 2 {
		t.Fatalf("%d report versions", v)
	}
	bib := s.paperFiles(t, a, w.ID, created.ProjectID)["references.bib"]
	seen := map[string]bool{}
	for _, m := range bibKeys.FindAllStringSubmatch(bib, -1) {
		if seen[m[1]] {
			t.Fatalf("duplicate key %s in %q", m[1], bib)
		}
		seen[m[1]] = true
	}
	if len(seen) != 2 {
		t.Fatalf("keys %v", seen)
	}
}

func TestPaperAddCreatesViewerConversation(t *testing.T) {
	s := newServer(t)
	s.builtIns(t)
	a := s.signIn(t, "a@lab.org")
	w := s.workspace(t, a, "lab-a")
	b := s.member(t, a, w.ID, "b@lab.org", "member")
	created, second, _ := s.paperAddFixture(t, a, w.ID)
	if code := csAdd(t, s, a, b, w.ID, created.ProjectID, "member"); code != 201 {
		t.Fatalf("add member: %d", code)
	}
	out := s.addToPaper(t, b, w.ID, second, created.ProjectID, 200)
	if out.ConversationID == created.ConversationID {
		t.Fatal("got the creator's conversation")
	}
	bid := s.userID(t, b)
	if n := s.count(t, `SELECT count(*) FROM coresearch_conversation c JOIN coresearch_chat ch ON ch.id = c.chat_id
		WHERE c.id = $1 AND c.owner_id = $2 AND ch.owner_id = $2 AND ch.mode = 'cowrite' AND c.project_id = $3`, out.ConversationID, bid, created.ProjectID); n != 1 {
		t.Fatalf("viewer conversation: %d", n)
	}
	// A second add reuses it.
	if again := s.addToPaper(t, b, w.ID, second, created.ProjectID, 200); again.ConversationID != out.ConversationID {
		t.Fatalf("second add %s, first %s", again.ConversationID, out.ConversationID)
	}
	// An archived conversation is skipped: a fresh one is created.
	s.mustUpdate(t, `UPDATE coresearch_conversation SET archived_at = now() WHERE id = $1`, out.ConversationID)
	if fresh := s.addToPaper(t, b, w.ID, second, created.ProjectID, 200); fresh.ConversationID == out.ConversationID || fresh.ConversationID == created.ConversationID {
		t.Fatalf("archived conversation reused: %s", fresh.ConversationID)
	}
}

func TestPaperAddPrivateProject404(t *testing.T) {
	s := newServer(t)
	s.builtIns(t)
	a := s.signIn(t, "a@lab.org")
	w := s.workspace(t, a, "lab-a")
	b := s.member(t, a, w.ID, "b@lab.org", "member")
	created, second, _ := s.paperAddFixture(t, a, w.ID)
	s.mustUpdate(t, `UPDATE coresearch_project SET conversation_owner_id = $2 WHERE id = $1`, created.ProjectID, s.userID(t, b))
	s.addToPaper(t, a, w.ID, second, created.ProjectID, 404)
}

func TestPaperAddNonMember404(t *testing.T) {
	s := newServer(t)
	s.builtIns(t)
	a := s.signIn(t, "a@lab.org")
	w := s.workspace(t, a, "lab-a")
	b := s.member(t, a, w.ID, "b@lab.org", "member")
	created, second, _ := s.paperAddFixture(t, a, w.ID)
	s.addToPaper(t, b, w.ID, second, created.ProjectID, 404)
	if n := s.count(t, `SELECT count(*) FROM coresearch_file WHERE project_id = $1 AND path LIKE 'reports/%'`, created.ProjectID); n != 0 {
		t.Fatalf("%d reports", n)
	}
}

func TestPaperAddOtherWorkspace404(t *testing.T) {
	s := newServer(t)
	s.builtIns(t)
	a := s.signIn(t, "a@lab.org")
	w := s.workspace(t, a, "lab-a")
	w2 := s.workspace(t, a, "lab-b")
	created, _, _ := s.paperAddFixture(t, a, w.ID)
	other, _ := s.paperStudy(t, a, w2.ID)
	s.addToPaper(t, a, w2.ID, other, created.ProjectID, 404)
}

func TestPaperAddExperiment404(t *testing.T) {
	s := newServer(t)
	s.builtIns(t)
	a := s.signIn(t, "a@lab.org")
	w := s.workspace(t, a, "lab-a")
	id, _ := s.paperStudy(t, a, w.ID)
	var p csProject
	if code := s.call(t, "POST", csProjects, a, w.ID, map[string]string{"name": "Experiment"}, &p); code != 201 {
		t.Fatalf("create %d", code)
	}
	s.addToPaper(t, a, w.ID, id, p.ID, 404)
}

func TestPaperAddArchived409(t *testing.T) {
	s := newServer(t)
	s.builtIns(t)
	a := s.signIn(t, "a@lab.org")
	w := s.workspace(t, a, "lab-a")
	created, second, _ := s.paperAddFixture(t, a, w.ID)
	s.mustUpdate(t, `UPDATE coresearch_project SET archived_at = now() WHERE id = $1`, created.ProjectID)
	s.addToPaper(t, a, w.ID, second, created.ProjectID, 409)
}

func TestPaperAddNoReport409(t *testing.T) {
	s := newServer(t)
	s.builtIns(t)
	a := s.signIn(t, "a@lab.org")
	w := s.workspace(t, a, "lab-a")
	created, second, _ := s.paperAddFixture(t, a, w.ID)
	s.mustUpdate(t, `DELETE FROM inbox_item WHERE card_id = $1 AND kind = 'study_report'`, second)
	var out map[string]any
	if code := s.call(t, "POST", "/api/cards/"+second+"/paper/"+created.ProjectID, a, w.ID, nil, &out); code != 409 || out["error"] != "this study has no report" {
		t.Fatalf("%d %v", code, out)
	}
}

func TestPaperAddStaleBibRetries(t *testing.T) {
	s := newServer(t)
	s.builtIns(t)
	a := s.signIn(t, "a@lab.org")
	w := s.workspace(t, a, "lab-a")
	created, second, _ := s.paperAddFixture(t, a, w.ID)
	before := s.paperFiles(t, a, w.ID, created.ProjectID)["references.bib"]
	edited := before + "@misc{mine,\n  title={{Hand edit}},\n}\n"
	ws, who := uuid.MustParse(w.ID), uuid.MustParse(s.userID(t, a))
	calls := 0
	paperAddBeforeSave = func() {
		calls++
		if calls > 1 {
			return
		}
		sha := fmt.Sprintf("%x", sha256.Sum256([]byte(edited)))
		if err := s.H.Blobs.Put(t.Context(), coresearch.BlobKey(ws, sha), strings.NewReader(edited), int64(len(edited))); err != nil {
			t.Error(err)
			return
		}
		err := s.H.Store.InWorkspace(t.Context(), ws, who, func(tx *store.Tx) error {
			_, err := coresearch.SaveVersion(t.Context(), tx, coresearch.SaveIn{Workspace: ws, Project: uuid.MustParse(created.ProjectID), Author: &who,
				Path: "references.bib", Sha256: sha, Size: int64(len(edited)), Base: 1})
			return err
		})
		if err != nil {
			t.Error(err)
		}
	}
	t.Cleanup(func() { paperAddBeforeSave = nil })
	s.addToPaper(t, a, w.ID, second, created.ProjectID, 200)
	if calls != 2 {
		t.Fatalf("%d attempts", calls)
	}
	bib := s.paperFiles(t, a, w.ID, created.ProjectID)["references.bib"]
	if !strings.Contains(bib, "Hand edit") || !strings.Contains(bib, "10.2/y") {
		t.Fatalf("bib %q", bib)
	}
}

func TestPaperAddStaleBibGivesUp(t *testing.T) {
	s := newServer(t)
	s.builtIns(t)
	a := s.signIn(t, "a@lab.org")
	w := s.workspace(t, a, "lab-a")
	created, second, _ := s.paperAddFixture(t, a, w.ID)
	before := s.paperFiles(t, a, w.ID, created.ProjectID)["references.bib"]
	ws, who := uuid.MustParse(w.ID), uuid.MustParse(s.userID(t, a))
	calls := 0
	paperAddBeforeSave = func() {
		calls++
		edited := fmt.Sprintf("%s%% edit %d\n", before, calls)
		sha := fmt.Sprintf("%x", sha256.Sum256([]byte(edited)))
		if err := s.H.Blobs.Put(t.Context(), coresearch.BlobKey(ws, sha), strings.NewReader(edited), int64(len(edited))); err != nil {
			t.Error(err)
			return
		}
		err := s.H.Store.InWorkspace(t.Context(), ws, who, func(tx *store.Tx) error {
			_, err := coresearch.SaveVersion(t.Context(), tx, coresearch.SaveIn{Workspace: ws, Project: uuid.MustParse(created.ProjectID), Author: &who,
				Path: "references.bib", Sha256: sha, Size: int64(len(edited)), Base: calls})
			return err
		})
		if err != nil {
			t.Error(err)
		}
	}
	t.Cleanup(func() { paperAddBeforeSave = nil })
	var out map[string]any
	code := s.call(t, "POST", "/api/cards/"+second+"/paper/"+created.ProjectID, a, w.ID, nil, &out)
	if code != 409 || out["error"] != "the paper's references changed; try again" {
		t.Fatalf("%d %v", code, out)
	}
}
