package labmemory

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"lykeion/server/internal/store"
)

// proof files one with an approved statement, a check, a comment and a question.
func (f *fixture) proof() (id, record, comment, decision uuid.UUID) {
	id, record, comment, decision = uuid.New(), uuid.New(), uuid.New(), uuid.New()
	f.exec(`INSERT INTO card(id,workspace_id,number,title,question,owner_id,board_column,kind) VALUES($1,$2,2,'Primes','Are there infinitely many primes?',$3,'experimentation','proof')`, id, f.ws, f.user)
	f.exec(`INSERT INTO proof(workspace_id,card_id,asked_in,lean_version,mathlib_revision,mathlib_commit,statement,statement_sha256,statement_check,approved_by,approved_at)
		VALUES($1,$2,'words','leanprover/lean4:v4.37.1','v4.37.1','58f6e1abecd1dd1ec62c854c5c1d0aa266502bcf','def Statement : Prop := True',repeat('a',64),'check:1',$3,now())`, f.ws, id, f.user)
	f.exec(`INSERT INTO record(id,workspace_id,card_id,board_column,round,kind,role,key,body) VALUES($1,$2,$3,'hypotheses',1,'proof_check','leader','check:1','{"tool":"check_statement"}')`, record, f.ws, id)
	f.exec(`INSERT INTO comment(id,workspace_id,card_id,author_id,body) VALUES($1,$2,$3,$4,'Try Euclid')`, comment, f.ws, id, f.user)
	f.exec(`INSERT INTO inbox_item(id,workspace_id,card_id,user_id,kind,text,options) VALUES($1,$2,$3,$4,'agent_decision','Which lemma?','[{"id":"a"}]')`, decision, f.ws, id, f.user)
	return id, record, comment, decision
}

func (f *fixture) links(ref Ref, in refInput) (refs []Ref) {
	f.t.Helper()
	if err := (&store.Store{Pool: f.env.App}).InWorkspace(context.Background(), f.ws, f.user, func(tx *store.Tx) error {
		var version string
		var err error
		refs, _, err = linkPage(context.Background(), tx, f.user, ref, in, &version)
		return err
	}); err != nil {
		f.t.Fatal(err)
	}
	return refs
}

func TestAristotleReadsProofs(t *testing.T) {
	f := setup(t)
	id, record, comment, decision := f.proof()
	ref := Ref{Kind: "proof", ID: id}
	read := func() (fact Fact, body struct {
		Status string
		Study  json.RawMessage
		Proof  map[string]any
	}) {
		t.Helper()
		fact, err := f.read(ref)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(fact.Text), &body); err != nil {
			t.Fatal(err)
		}
		return fact, body
	}
	fact, body := read()
	if fact.Title != "Primes" || body.Study != nil || body.Status != "waiting" || body.Proof["question"] != "Are there infinitely many primes?" ||
		body.Proof["statement"] != "def Statement : Prop := True" || body.Proof["result"] != "" || body.Proof["lean_version"] != "leanprover/lean4:v4.37.1" {
		t.Fatalf("%s", fact.Text)
	}
	parts := []Ref{{Kind: "record", ID: record}, {Kind: "comment", ID: comment}, {Kind: "decision", ID: decision}}
	for _, part := range parts {
		if !slices.Contains(fact.Links, part) || !slices.Contains(f.links(ref, refInput{}), part) {
			t.Errorf("the proof doesn't link %s", part)
		}
		p, err := f.read(part)
		if err != nil || !slices.Equal(p.Links, []Ref{ref}) {
			t.Errorf("%s: links %v, %v", part, p.Links, err)
		}
		if d := displayRef(&p); d.ProofID == nil || *d.ProofID != id || d.StudyID != nil {
			t.Errorf("%s shows as %+v", part, d)
		}
		if part.Kind == "record" && p.Title != "Lean check" || part.Kind == "comment" && p.Title != "Proof comment" {
			t.Errorf("%s is called %q", part, p.Title)
		}
	}

	// Its status is the one its page shows, and a change isn't a withdrawal.
	seen, shown := pin(fact), exposure(fact)
	f.exec(`UPDATE inbox_item SET status='decided', resolved_at=now() WHERE id=$1`, decision)
	if _, body := read(); body.Status != "proving" {
		t.Errorf("status %q", body.Status)
	}
	f.exec(`UPDATE proof SET result='proved' WHERE card_id=$1`, id)
	f.exec(`UPDATE card SET board_column='done', title='There are infinitely many primes' WHERE id=$1`, id)
	fact, body = read()
	if body.Status != "proved" || body.Proof["result"] != "proved" {
		t.Errorf("status %q: %v", body.Status, body.Proof)
	}
	if err := (&store.Store{Pool: f.env.App}).InWorkspace(t.Context(), f.ws, f.user, func(tx *store.Tx) error {
		if ok, changed, err := stands(t.Context(), tx, fact, answerEvidence{answerCite: seen, Shown: shown}); !ok || !changed || err != nil {
			t.Errorf("an answer from before: ok %v, changed %v, %v", ok, changed, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// Neither is found under the other's name.
	for _, wrong := range []Ref{{Kind: "study", ID: id}, {Kind: "proof", ID: f.study}, {Kind: "report", ID: id}} {
		if _, err := f.read(wrong); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: %v", wrong, err)
		}
	}
	root := Ref{Kind: "workspace"}
	if got := f.links(root, refInput{}); !slices.Equal(got, []Ref{{Kind: "study", ID: f.study}}) {
		t.Errorf("studies: %v", got)
	}
	if got := f.links(root, refInput{Directory: "proofs"}); !slices.Equal(got, []Ref{ref}) {
		t.Errorf("proofs: %v", got)
	}
	var refs []string
	if err := (&store.Store{Pool: f.env.App}).Maintenance(t.Context(), func(tx *store.Tx) (err error) {
		if err = tx.Workspace(t.Context(), f.ws); err == nil {
			refs, err = tx.LabFactRefs(t.Context(), "", 33)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if !slices.IsSorted(refs) || !slices.Contains(refs, ref.String()) || slices.Contains(refs, "study:"+id.String()) || !slices.Contains(refs, "study:"+f.study.String()) {
		t.Errorf("indexed: %v", refs)
	}

	// Another workspace, and someone outside this one, find nothing.
	stranger, theirs := uuid.New(), uuid.New()
	f.exec(`INSERT INTO "user"(id,email,name) VALUES($1,'other@example.org','Other')`, stranger)
	f.exec(`INSERT INTO workspace(id,slug,name) VALUES($1,'theirs','Theirs')`, theirs)
	f.exec(`INSERT INTO member(workspace_id,user_id,role) VALUES($1,$2,'owner')`, theirs, stranger)
	for _, ws := range []uuid.UUID{f.ws, theirs} {
		f := *f
		f.ws, f.user = ws, stranger
		if _, err := f.read(ref); !errors.Is(err, ErrNotFound) {
			t.Errorf("a stranger: %v", err)
		}
	}

	if p := Protocol(); !strings.Contains(p, `directory="proofs"`) || !strings.Contains(p, "You can't start a proof or approve its statement") {
		t.Errorf("%s", p)
	}
}
