package handin

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"lykeion/server/internal/board"
	"lykeion/server/internal/records"
	"lykeion/server/internal/review"
	db "lykeion/server/pkg/db/generated"
)

func rec(col, kind, key string, body map[string]any) db.Record {
	b, _ := json.Marshal(body)
	return db.Record{BoardColumn: col, Kind: kind, Key: key, Body: b}
}

func TestStandingHypothesesKeepTheAcceptedTypedDeclaration(t *testing.T) {
	original := rec(board.Hypotheses, review.KindHypothesis, "h1", map[string]any{
		"text": "Accuracy exceeds the target", "measure": review.Measure{ID: "accuracy", Name: "Accuracy", Unit: "fraction"},
		"comparison": map[string]any{"threshold": 0.5},
	})
	original.Role, original.Round = "leader", 1
	replacement := rec(board.Hypotheses, review.KindHypothesis, "h2", map[string]any{
		"text": "Accuracy  exceeds the target", "comparison": map[string]any{"threshold": 0.4},
	})
	replacement.Role, replacement.Round = "leader", 2
	newTyped := rec(board.Hypotheses, review.KindHypothesis, "h3", map[string]any{
		"text": "Recall exceeds the target", "comparison": map[string]any{"threshold": 0.5},
	})
	newTyped.Role, newTyped.Round = "leader", 2
	legacy := rec(board.Hypotheses, review.KindHypothesis, "h4", map[string]any{"text": "Accuracy increases"})
	legacy.Role, legacy.Round = "leader", 2
	result := rec(board.Hypotheses, "review", "review", map[string]any{
		"items": []review.Item{{Kind: review.KindHypothesis, Key: original.Key, Status: review.Pass, Carried: true}},
	})
	result.Role, result.Round = "server", 2
	outcome := rec(board.Hypotheses, "outcome", "outcome", map[string]any{"verdict": review.DecidePass})
	outcome.Role, outcome.Round = "server", 2
	study := []db.Record{original, replacement, newTyped, legacy, result, outcome}
	var keys []string
	for _, r := range NewEvidence(study).Standing() {
		keys = append(keys, r.Key)
	}
	if !slices.Equal(keys, []string{original.Key, legacy.Key}) {
		t.Fatalf("standing hypotheses = %v, want the accepted typed and legacy records", keys)
	}
}

func TestEvidenceMatchesSpellings(t *testing.T) {
	gone := time.Now()
	old := rec(board.Grounding, "call", "c9", map[string]any{"answer": "doi:10.9999/old"})
	old.SupersededAt = &gone
	e := NewEvidence([]db.Record{
		rec(board.Grounding, "search", "", map[string]any{"results": []string{"doi:10.1000/abc", "arxiv:2101.00001"}}),
		rec(board.Grounding, "call", "c1", map[string]any{"answer": `{"doi":"10.2000/xyz"} see (https://doi.org/10.3000/q-1).`}),
		rec(board.Grounding, "call", "c2", map[string]any{"server": records.AttachmentServer, "answer": "ref 10.4000/att;"}),
		rec(board.Grounding, "open_dataset", "GSE1", map[string]any{"accession": "GSE1"}),
		old,
	})
	for _, id := range []string{"https://doi.org/10.1000/ABC", "10.1000/abc", "DOI:10.1000/abc"} {
		if len(e.Sources(id)) == 0 {
			t.Errorf("%s not found", id)
		}
	}
	for _, id := range []string{"doi:10.1000/abd", "doi:10.1000/ab", "doi:10.2000/xy", "doi:10.9999/old"} {
		if s := e.Sources(id); s != nil {
			t.Errorf("%s found in %v", id, s)
		}
	}
	if s := e.Sources("doi:10.48550/arXiv.2101.00001"); len(s) != 1 {
		t.Errorf("arxiv doi form: %v", s)
	}
	if s := e.Sources("doi:10.2000/xyz"); len(s) != 1 || s[0] != "call:c1" {
		t.Errorf("call answer: %v", s)
	}
	if s := e.Sources("10.3000/q-1"); len(s) != 1 || s[0] != "call:c1" {
		t.Errorf("url in parens: %v", s)
	}
	if s := e.Sources("10.4000/att"); len(s) != 1 || s[0] != "call:c2" {
		t.Errorf("attachment: %v", s)
	}
	if len(e.Sources("gse1")) == 0 {
		t.Error("accession not found")
	}
}

func TestEvidenceIgnoresAgentWrittenText(t *testing.T) {
	e := NewEvidence([]db.Record{
		rec(board.Grounding, "paper", "r1", map[string]any{"id": "doi:10.1000/p", "text": "see doi:10.5000/own"}),
	})
	if s := e.Sources("doi:10.5000/own"); s != nil {
		t.Errorf("agent text counted: %v", s)
	}
	if s := e.Sources("doi:10.1000/p"); s != nil {
		t.Errorf("paper id counted as source: %v", s)
	}
	if k, ok := e.Grounding("https://doi.org/10.1000/P"); !ok || k != "r1" {
		t.Errorf("grounding: %q %v", k, ok)
	}
}

func TestEvidenceRealSpellings(t *testing.T) {
	e := NewEvidence([]db.Record{
		rec(board.Grounding, "search", "", map[string]any{"results": []string{"doi:10.1/abc", "arxiv:2101.00001"}}),
		rec(board.Grounding, "call", "c1", map[string]any{"answer": "is it 10.2/def? yes! also 10.3/ghi."}),
	})
	for _, id := range []string{"https://arxiv.org/abs/2101.00001", "https://arxiv.org/pdf/2101.00001v2.pdf", "arXiv:2101.00001v2",
		"https://doi.org/10.1/abc?x=1", "https://doi.org/10.1/ABC#frag", "10.2/def", "10.3/ghi"} {
		if len(e.Sources(id)) == 0 {
			t.Errorf("%s not found", id)
		}
	}
	if e.Sources("arxiv:2101.0000") != nil {
		t.Error("arxiv prefix matched")
	}
}

func TestEvidenceCountsEarlierColumn(t *testing.T) {
	e := NewEvidence([]db.Record{
		rec(board.Grounding, "call", "c1", map[string]any{"answer": "doi:10.7/early"}),
		rec(board.Hypotheses, "paper", "r2", map[string]any{"id": "doi:10.7/other"}),
	})
	if s := e.Sources("doi:10.7/early"); len(s) != 1 || s[0] != "call:c1" {
		t.Errorf("earlier column: %v", s)
	}
	if _, ok := e.Grounding("doi:10.7/other"); ok {
		t.Error("a Hypotheses paper is not Grounding")
	}
}

// A sources answer names a paper's PubMed id in its pmid field; a hand-in
// names it pmid:N. Neither a shorter number nor a bare number in an answer
// counts.
func TestEvidenceFindsPubMedIdsInCallAnswers(t *testing.T) {
	e := NewEvidence([]db.Record{
		rec(board.Grounding, "call", "c1", map[string]any{"answer": `{"results":[{"id":"europepmc:MED:35872898","pmid":"35872898","title":"x"}]}`}),
		rec(board.Grounding, "call", "c2", map[string]any{"answer": `cohort of 4242 mice`}),
	})
	for _, id := range []string{"pmid:35872898", "PMID:35872898"} {
		if s := e.Sources(id); len(s) != 1 || s[0] != "call:c1" {
			t.Errorf("%s: %v", id, s)
		}
	}
	for _, id := range []string{"pmid:3587289", "pmid:4242"} {
		if s := e.Sources(id); s != nil {
			t.Errorf("%s found in %v", id, s)
		}
	}
}

func TestHostedFetchDoesNotCreditBibliography(t *testing.T) {
	const source = "europepmc:PMC41"
	answer := `{"source_id":"europepmc:PMC41","full_text":true,"text":"References: https://doi.org/10.1001/beta"}`
	call, _ := records.CallBody("sources", "fetch_text", map[string]string{"source_id": source}, answer, false)
	evidence := NewEvidence([]db.Record{rec(board.Grounding, "call", "c1", call)})
	if refs := evidence.Sources("10.1001/beta"); len(refs) != 0 {
		t.Fatalf("bibliography DOI was credited to hosted fetch: %v", refs)
	}
	if refs := evidence.Sources(source); !slices.Contains(refs, "call:c1") {
		t.Fatalf("returned source not credited: %v", refs)
	}
}

func TestHostedFetchCreditsOnlyScopedProviderAliases(t *testing.T) {
	const source = "europepmc:MED:241"
	const doi = "10.1001/alpha"
	for _, tc := range []struct {
		name   string
		change func(*db.Record, *db.Record)
		cited  bool
	}{
		{name: "same work", cited: true},
		{name: "stored envelope", change: func(call, _ *db.Record) {
			body := hostedFetchBody(t, source, strings.Repeat("x", records.MaxCallAnswer))
			call.Body, _ = json.Marshal(body)
			call.BlobKey = testSourceBlob(*call, body["answer_sha256"].(string))
		}},
		{name: "wrong producer", change: func(_, fetched *db.Record) {
			run := uuid.New()
			fetched.AgentRunID = &run
		}},
		{name: "wrong card", change: func(_, fetched *db.Record) {
			fetched.CardID = uuid.New()
		}},
		{name: "wrong text digest", change: func(_, fetched *db.Record) {
			digest := fmt.Sprintf("%x", sha256.Sum256([]byte("Different text.")))
			fetched.Body, _ = json.Marshal(map[string]string{"source_id": source, "doi": doi, "sha256": digest})
			fetched.BlobKey = testSourceBlob(*fetched, digest)
		}},
		{name: "generic record key", change: func(_, fetched *db.Record) {
			fetched.Key = "r7"
		}},
		{name: "superseded", change: func(_, fetched *db.Record) {
			now := time.Now()
			fetched.SupersededAt = &now
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := "Study observations."
			if tc.name == "stored envelope" {
				doc = strings.Repeat("x", records.MaxCallAnswer)
			}
			call := rec(board.Grounding, "call", "c1", hostedFetchBody(t, source, doc))
			ws, card, run := uuid.New(), uuid.New(), uuid.New()
			call.WorkspaceID, call.CardID, call.AgentRunID = ws, card, &run
			digest := fmt.Sprintf("%x", sha256.Sum256([]byte(doc)))
			fetched := rec(board.Grounding, "fetch", source, map[string]any{"source_id": source, "doi": doi, "sha256": digest})
			fetched.WorkspaceID, fetched.CardID, fetched.AgentRunID = ws, card, &run
			fetched.BlobKey = testSourceBlob(fetched, digest)
			if tc.change != nil {
				tc.change(&call, &fetched)
			}
			evidence := NewEvidence([]db.Record{call, fetched})
			if refs := evidence.Sources(doi); slices.Contains(refs, "call:c1") != tc.cited {
				t.Fatalf("credit for provider DOI = %v, want citable = %v", refs, tc.cited)
			}
			if refs := evidence.Sources("pmid:241"); !slices.Contains(refs, "call:c1") {
				t.Fatalf("MED source should be citable as its PMID: %v", refs)
			}
		})
	}
}

func hostedFetchBody(t *testing.T, id, doc string) map[string]any {
	t.Helper()
	answer, err := json.Marshal(map[string]any{"source_id": id, "full_text": true, "text": doc})
	if err != nil {
		t.Fatal(err)
	}
	body, _ := records.CallBody("sources", "fetch_text", map[string]string{"source_id": id}, string(answer), false)
	return body
}

func testSourceBlob(r db.Record, digest string) string {
	return r.WorkspaceID.String() + "/" + r.CardID.String() + "/" + digest
}

func TestHostedDiscoveryUsesStructuredIdentities(t *testing.T) {
	const search = `{"results":[{"id":"europepmc:MED:241","doi":"10.1001/alpha","pmid":"241","abstract":"Cites doi:10.1001/beta"}]}`
	evidence := NewEvidence([]db.Record{
		rec(board.Grounding, "call", "search", map[string]any{"server": "sources", "tool": "search_literature", "answer": search}),
	})
	for id, want := range map[string]string{
		"europepmc:MED:241": "call:search", "10.1001/alpha": "call:search", "pmid:241": "call:search",
	} {
		if refs := evidence.Sources(id); !slices.Equal(refs, []string{want}) {
			t.Errorf("%s sources = %v, want [%s]", id, refs, want)
		}
	}
	for _, id := range []string{"10.1001/beta"} {
		if refs := evidence.Sources(id); len(refs) != 0 {
			t.Errorf("unrelated %s was credited: %v", id, refs)
		}
	}
}

func TestHostedDatasetStillUsesLegacyEvidence(t *testing.T) {
	doc := strings.Repeat("long metadata ", records.MaxCallAnswer)
	cut, _ := records.CallBody("sources", "open_dataset", nil, `{"accession":"GDS40","structure":"Sample GSM41 `+doc+`"}`, false)
	evidence := NewEvidence([]db.Record{
		rec(board.Grounding, "call", "open", cut),
		rec(board.Grounding, "call", "dataset", map[string]any{"server": "sources", "tool": "search_datasets", "answer": `{"results":[{"id":"GDS42"}]}`}),
		rec(board.Grounding, "call", "metadata", hostedFetchBody(t, "geo:GSM41", "Parent GSE43 identified in metadata.")),
	})
	for id, ref := range map[string]string{"GDS40": "call:open", "GSM41": "call:open", "GDS42": "call:dataset", "GSE43": "call:metadata"} {
		if refs := evidence.Sources(id); !slices.Contains(refs, ref) {
			t.Errorf("%s evidence = %v, want %s", id, refs, ref)
		}
	}
}

func TestHostedCutLiteratureSearchKeepsCompleteHits(t *testing.T) {
	body, _ := records.CallBody("sources", "search_literature", nil, `{"results":[{"id":"europepmc:MED:241","doi":"10.1001/alpha"},{"id":"europepmc:MED:242","abstract":"doi:10.1001/beta `+strings.Repeat("x", records.MaxCallAnswer)+`"}]}`, false)
	call := rec(board.Grounding, "call", "c1", body)
	call.BlobKey = testSourceBlob(call, body["answer_sha256"].(string))
	evidence := NewEvidence([]db.Record{call})
	if refs := evidence.Sources("10.1001/alpha"); !slices.Contains(refs, "call:c1") {
		t.Errorf("complete hit missing: %v", refs)
	}
	for _, id := range []string{"europepmc:MED:242", "10.1001/beta"} {
		if refs := evidence.Sources(id); len(refs) > 0 {
			t.Errorf("unverified hit %s credited: %v", id, refs)
		}
	}
}

func TestHostedArxivSearchAndFetchHaveDifferentPublicationEvidence(t *testing.T) {
	const preprint = "arxiv:2301.12345"
	const journal = "10.1001/journal"
	const text = "Preprint content."
	ws, card, run := uuid.New(), uuid.New(), uuid.New()
	call := rec(board.Grounding, "call", "c1", hostedFetchBody(t, preprint+"v1", text))
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(text)))
	fetched := rec(board.Grounding, "fetch", preprint+"v1", map[string]any{"source_id": preprint + "v1", "doi": journal, "sha256": digest})
	call.WorkspaceID, call.CardID, call.AgentRunID = ws, card, &run
	fetched.WorkspaceID, fetched.CardID, fetched.AgentRunID = ws, card, &run
	fetched.BlobKey = testSourceBlob(fetched, digest)
	search := rec(board.Grounding, "call", "c2", map[string]any{"server": "sources", "tool": "search_literature", "answer": `{"results":[{"id":"arxiv:2301.12345","doi":"10.1001/journal"}]}`})
	evidence := NewEvidence([]db.Record{call, fetched, search})
	if refs := evidence.Sources(preprint); !slices.Contains(refs, "call:c1") {
		t.Errorf("latest preprint access missing: %v", refs)
	}
	if refs := evidence.Sources(journal); slices.Contains(refs, "call:c1") || !slices.Contains(refs, "call:c2") {
		t.Errorf("journal identifier should be discovered only by search: %v", refs)
	}
}

func TestALeanCheckIsEvidence(t *testing.T) {
	ev := NewEvidence([]db.Record{
		rec(board.Experimentation, "run", "x1", map[string]any{"tool": "check_lean", "language": "lean", "path": "outputs/Proof.lean", "exit_status": 0}),
		rec(board.Experimentation, "run", "x2", map[string]any{"tool": "check_lean", "language": "lean", "path": "outputs/Wrong.lean", "exit_status": 1}),
	})
	if ref, why := ev.Observation("run:x1"); ref != "run:x1" || why != "" {
		t.Errorf("accepted check: %q %q", ref, why)
	}
	if ref, why := ev.Observation("run:x2"); ref != "" || !strings.Contains(why, "did not exit 0") {
		t.Errorf("rejected check: %q %q", ref, why)
	}
	if path, ok := ev.ScriptPath("run:x1"); !ok || path != "outputs/Proof.lean" {
		t.Errorf("a value cannot name the check: %q %v", path, ok)
	}
}

func TestAValueNamingALeanFileCitesItsNewestCheck(t *testing.T) {
	check := func(key string, exit int) db.Record {
		return rec(board.Experimentation, "run", key, map[string]any{"tool": "check_lean", "language": "lean", "path": "outputs/Proof.lean", "exit_status": exit})
	}
	ev := NewEvidence([]db.Record{check("x1", 0), check("x2", 1), rec(board.Experimentation, "output", "o1", map[string]any{"name": "outputs/Proof.lean"})})
	for _, tc := range []struct{ file, run, want string }{
		{"outputs/Proof.lean", `null`, "run:x2"},
		{"outputs/Proof.lean", `"run:x1"`, "run:x1"}, // named exactly
		{"run:x1", `null`, "run:x1"},
	} {
		h := parsed(t, Experimentation, `{"status":"done","answer":"a","reason":null,"replies":[],"outputs":[],"values":[{"name":"proof","value":"accepted","file":"`+tc.file+`","run":`+tc.run+`}],"evidence":[]}`)
		recs, probs := Convert(Experimentation, true, h, ev, Review{})
		if len(probs) > 0 || len(recs) == 0 {
			t.Errorf("%s %s: %v", tc.file, tc.run, probs)
			continue
		}
		if cites := body(t, recs[0])["cites"].([]any); len(cites) != 1 || cites[0] != tc.want {
			t.Errorf("%s %s cites %v, want %s", tc.file, tc.run, cites, tc.want)
		}
	}
}
