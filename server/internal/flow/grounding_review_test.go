package flow

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/google/uuid"

	"lykeion/server/internal/board"
	"lykeion/server/internal/jev"
	"lykeion/server/internal/records"
	"lykeion/server/internal/review"
	"lykeion/server/internal/sources"
	"lykeion/server/internal/storage"
	db "lykeion/server/pkg/db/generated"
)

type groundingTextAsker struct{ state string }

func (a *groundingTextAsker) Noul(_ context.Context, state string, questions map[string]string) (map[string]float64, error) {
	a.state = state
	answers := make(map[string]float64, len(questions))
	for key := range questions {
		answers[key] = 0.9
	}
	return answers, nil
}

func (*groundingTextAsker) Choice(context.Context, string, string, map[string]string) (jev.Answer, error) {
	return jev.Answer{}, nil
}

func TestGroundingSendsCitedProviderMethodsToJev(t *testing.T) {
	const doi, id, methods = "10.1001/materials", "europepmc:PMC41", "Methods: shear was measured with a calibrated cantilever."
	ws, card, run := uuid.New(), uuid.New(), uuid.New()
	record := func(kind, key string, body any) db.Record {
		t.Helper()
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		return db.Record{WorkspaceID: ws, CardID: card, BoardColumn: board.Grounding, AgentRunID: &run, Kind: kind, Key: key, Body: raw}
	}
	for _, tc := range []struct {
		name string
		want bool
	}{
		{"cited same-work DOI", true},
		{"cited full answer in blob", true},
		{"same-work duplicate aliases", true},
		{"PMID reference", true},
		{"uncited", false},
		{"different DOI", false},
		{"arXiv preprint of journal article", false},
		{"same arXiv DOI", true},
		{"abstract only", false},
		{"failed call", false},
		{"retracted fetch", false},
		{"forged fetch record key", false},
		{"mismatched text digest", false},
		{"ambiguous provider metadata", false},
		{"other study", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text, sourceID, paperID := methods, id, "doi:"+doi
			if tc.name == "cited full answer in blob" {
				text += strings.Repeat(" Additional measurements.", records.MaxCallAnswer/10)
			}
			if tc.name == "PMID reference" {
				sourceID, paperID = "pmid:1480", "pmid:1480"
			}
			if tc.name == "arXiv preprint of journal article" || tc.name == "same arXiv DOI" {
				sourceID = "arxiv:2001.00001"
			}
			if tc.name == "same arXiv DOI" {
				paperID = "doi:10.48550/arxiv.2001.00001"
			}
			full := tc.name != "abstract only"
			answer, _ := json.Marshal(sources.FetchOut{SourceID: sourceID, FullText: full, Text: text})
			callBody, rest := records.CallBody("sources", "fetch_text", map[string]string{"source_id": sourceID}, string(answer), false)
			if tc.name == "failed call" {
				callBody["error"] = "fetch unavailable"
			}
			call := record("call", "c1", callBody)
			e := &Engine{Sources: stubSources{}}
			if rest != "" {
				e.Blobs = storage.Local{Dir: t.TempDir()}
				call.BlobKey = ws.String() + "/" + card.String() + "/" + hashText(rest)
				if err := e.Blobs.Put(t.Context(), call.BlobKey, strings.NewReader(rest), int64(len(rest))); err != nil {
					t.Fatal(err)
				}
			}
			fetchKey := sourceID
			if tc.name == "forged fetch record key" {
				fetchKey = "r8"
			}
			provider := map[string]any{"source_id": sourceID, "doi": doi, "full_text": full, "sha256": hashText(text)}
			switch tc.name {
			case "different DOI":
				provider["doi"] = "10.1001/other"
			case "mismatched text digest":
				provider["sha256"] = hashText("another document")
			case "retracted fetch":
				provider["retracted"] = true
			case "PMID reference":
				provider["doi"] = ""
			}
			fetch := record("fetch", fetchKey, provider)
			if tc.name == "other study" {
				fetch.CardID = uuid.New()
			}
			proof, cites := []db.Record{call, fetch}, []string{"call:c1"}
			switch tc.name {
			case "uncited":
				cites = nil
			case "ambiguous provider metadata":
				provider["doi"] = "10.1001/conflict"
				proof = append(proof, record("fetch", fetchKey, provider))
			case "same-work duplicate aliases":
				const alias = "pmid:1480"
				extra, _ := json.Marshal(sources.FetchOut{SourceID: alias, FullText: true, Text: text})
				b, _ := records.CallBody("sources", "fetch_text", map[string]string{"source_id": alias}, string(extra), false)
				provider["source_id"] = alias
				proof = append(proof, record("call", "c2", b), record("fetch", alias, provider))
				cites = append(cites, "call:c2")
			}
			paper := record(review.KindPaper, "r1", review.PaperBody{ID: paperID, Text: "The measurements pertain to shear.", Cites: cites})
			judge, err := e.prepareReview(t.Context(), ws, scoring{card: db.Card{ID: card, BoardColumn: board.Grounding, Question: "How was shear measured?"}},
				reviewing{items: []db.Record{paper}, work: proof})
			if err != nil {
				t.Fatal(err)
			}
			asker := &groundingTextAsker{}
			if _, err := judge(asker); err != nil {
				t.Fatal(err)
			}
			want := 0
			if tc.want {
				want = 1
			}
			if strings.Count(asker.state, methods) != want || !strings.Contains(asker.state, "Abstract of "+paperID) ||
				!strings.Contains(asker.state, "The measurements pertain to shear.") || len(asker.state) > review.MaxState {
				t.Fatalf("incorrect evidence for Noul: %.32000s", asker.state)
			}
		})
	}
}

type groundingBlobProbe struct {
	storage.Storage
	reads int
	err   error
}

func (b *groundingBlobProbe) Get(context.Context, string) (io.ReadCloser, error) {
	b.reads++
	return nil, b.err
}

func TestGroundingBlobReadsRequireHostedProofAndSurfaceErrors(t *testing.T) {
	const doi, id = "10.1001/materials", "europepmc:PMC41"
	transient := errors.New("temporary storage failure")
	for _, scenario := range []string{"unverified", "wrong work", "wrong producer", "keyless", "transient", "missing"} {
		t.Run(scenario, func(t *testing.T) {
			ws, card, run := uuid.New(), uuid.New(), uuid.New()
			makeRecord := func(kind, key string, body any) db.Record {
				raw, err := json.Marshal(body)
				if err != nil {
					t.Fatal(err)
				}
				return db.Record{WorkspaceID: ws, CardID: card, BoardColumn: board.Grounding, AgentRunID: &run, Kind: kind, Key: key, Body: raw}
			}
			answer, _ := json.Marshal(sources.FetchOut{SourceID: id, FullText: true, Text: "Provider methods."})
			b, _ := records.CallBody("sources", "fetch_text", map[string]string{"source_id": id}, string(answer), false)
			call := makeRecord("call", "c1", b)
			call.BlobKey = ws.String() + "/" + card.String() + "/" + hashText(string(answer))
			paper := makeRecord(review.KindPaper, "r1", review.PaperBody{ID: "doi:" + doi, Text: "Shear was measured.", Cites: []string{"call:c1"}})
			work := []db.Record{call}
			if scenario != "unverified" {
				fetchDOI := doi
				if scenario == "wrong work" {
					fetchDOI = "10.1001/other"
				}
				proof := makeRecord("fetch", id, map[string]any{"source_id": id, "doi": fetchDOI, "full_text": true, "sha256": hashText("Provider methods.")})
				if scenario == "wrong producer" {
					other := uuid.New()
					proof.AgentRunID = &other
				}
				work = append(work, proof)
			}
			blob := &groundingBlobProbe{err: transient}
			if scenario == "missing" {
				blob.err = storage.ErrNotFound
			}
			e := &Engine{Sources: stubSources{}, Blobs: blob}
			judge, err := e.prepareReview(t.Context(), ws, scoring{card: db.Card{ID: card, BoardColumn: board.Grounding, Question: "How was shear measured?"}}, reviewing{items: []db.Record{paper}, work: work})
			if err != nil {
				t.Fatal(err)
			}
			var a review.Asker
			if scenario != "keyless" {
				a = &groundingTextAsker{}
			}
			_, err = judge(a)
			wantReads := 0
			if scenario == "transient" || scenario == "missing" {
				wantReads = 1
			}
			if blob.reads != wantReads || errors.Is(err, transient) != (scenario == "transient") || errors.Is(err, errSourceLookup) != (scenario == "transient") || err != nil && scenario != "transient" {
				t.Fatalf("got %d blob reads and error %v", blob.reads, err)
			}
		})
	}
}

func TestGroundingEuropePMCIdentifiersFenceSharedDOI(t *testing.T) {
	const doi = "10.1001/materials"
	for _, tc := range []struct {
		name, hitID, pmid, sourceID string
		want                        bool
	}{
		{"matching PMCID", "europepmc:PMC41", "", "europepmc:PMC41", true},
		{"conflicting PMCID", "europepmc:PMC41", "", "europepmc:PMC42", false},
		{"matching MED alias", "europepmc:PMC41", "1480", "europepmc:MED:1480", true},
		{"conflicting MED alias", "europepmc:PMC41", "1480", "europepmc:MED:1481", false},
		{"matching PMID alias", "europepmc:MED:1480", "", "pmid:1480", true},
		{"conflicting PMID alias", "europepmc:MED:1480", "", "pmid:1481", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hit := sources.Hit{ID: tc.hitID, DOI: doi, PMID: tc.pmid}
			if got := groundingSourceMatches("doi:"+doi, hit, tc.sourceID, doi); got != tc.want {
				t.Fatalf("same-work match = %t, want %t", got, tc.want)
			}
		})
	}
}
