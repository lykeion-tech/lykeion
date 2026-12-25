package handin

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"lykeion/server/internal/board"
	"lykeion/server/internal/records"
	"lykeion/server/internal/review"
	"lykeion/server/internal/service"
	db "lykeion/server/pkg/db/generated"
)

// NormID is an id in the one spelling the index compares: lower case, a
// doi.org URL reduced to its DOI, a bare DOI written doi:10.…; arXiv ids keep
// their arxiv: prefix.
func NormID(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	for _, p := range []string{"https://doi.org/", "http://doi.org/", "https://dx.doi.org/", "http://dx.doi.org/"} {
		if rest, ok := strings.CutPrefix(s, p); ok {
			rest, _, _ = strings.Cut(rest, "?")
			rest, _, _ = strings.Cut(rest, "#")
			return "doi:" + rest
		}
	}
	for _, p := range []string{"https://arxiv.org/abs/", "http://arxiv.org/abs/", "https://arxiv.org/pdf/", "http://arxiv.org/pdf/"} {
		if rest, ok := strings.CutPrefix(s, p); ok {
			rest, _, _ = strings.Cut(rest, "?")
			rest, _, _ = strings.Cut(rest, "#")
			s = "arxiv:" + strings.TrimSuffix(rest, ".pdf")
			break
		}
	}
	if strings.HasPrefix(s, "arxiv:") {
		s = arxivVersion.ReplaceAllString(s, "")
	}
	if strings.HasPrefix(s, "10.") {
		return "doi:" + s
	}
	return s
}

// pmidField is a "pmid" field of a sources hit in a call's answer. Its number
// is indexed as pmid:N only there, so a bare number elsewhere in an answer
// never counts as a PubMed id.
var pmidField = regexp.MustCompile(`"pmid"\s*:\s*"?(\d{1,9})\b`)
var pmidNumber = regexp.MustCompile(`^[1-9][0-9]{0,8}$`)

// arxivVersion is the vN a hand-in may add to an arXiv id.
var arxivVersion = regexp.MustCompile(`v[0-9]+$`)

// forms are the spellings one id answers to: its own, and for an arXiv id
// the arXiv DOI, so a hand-in naming either finds a record holding the other.
func forms(id string) []string {
	n := NormID(id)
	if ref, ok := strings.CutPrefix(n, "arxiv:"); ok {
		return []string{n, "doi:10.48550/arxiv." + ref}
	}
	if ref, ok := strings.CutPrefix(n, "doi:10.48550/arxiv."); ok {
		return []string{n, "arxiv:" + ref}
	}
	return []string{n}
}

// Evidence is what a study's sources server recorded: which ids came back,
// and from which records. Only those records count; an agent's own text is
// never read.
type Evidence struct {
	found       map[string][]string
	grounding   map[string]string
	outputByKey map[string]string   // live record key to output name, empty for ambiguous or non-output keys
	saved       map[string]bool     // names of the study's output files
	exp         []db.Record         // the Experimentation column's live records
	attached    map[string][]string // a study's attached file's name → the calls that read it, call:KEY
	hyps        map[string]bool     // the Hypotheses column's hypothesis texts, trimmed
	estimates   map[string]bool     // the texts of those that are estimates
	values      map[string]bool     // names of the Experimentation column's values
	expSaved    map[string]bool     // names of the files Experimentation saved
	standing    []db.Record         // the hypotheses that still stand
	steps       []db.Record         // the study's live call and run records, from every column
	// Mode is how Validation checks the study, set by the caller: "runs" when
	// Experimentation's lead handed in, else "claims".
	Mode string
}

// ModeOf is how Validation checks a study, from its records in every
// column: "runs" when it has standing hypotheses and Experimentation's lead
// handed in, else "claims".
func ModeOf(study []db.Record) string {
	if len(StandingHypotheses(study)) == 0 {
		return "claims"
	}
	for _, r := range study {
		if r.BoardColumn == board.Experimentation && r.Kind == "summary" && Leads(r.Role) && r.SupersededAt == nil {
			return "runs"
		}
	}
	return "claims"
}

// StandingHypotheses keeps accepted declarations for structured measurements
// and comparisons. Legacy hypotheses use the last live declaration unless
// it was withdrawn.
func StandingHypotheses(study []db.Record) []db.Record {
	gone := map[string]bool{}
	for _, r := range study {
		if r.BoardColumn == board.Hypotheses && r.Kind == review.KindWithdrawn && r.SupersededAt == nil {
			gone[records.Body[review.WithdrawnBody](r).Item] = true
		}
	}
	last := map[string]db.Record{}
	var order []string
	for _, r := range study {
		if r.BoardColumn != board.Hypotheses || r.Kind != review.KindHypothesis || r.SupersededAt != nil {
			continue
		}
		id := review.IdentityOf(r)
		if _, ok := last[id]; !ok {
			order = append(order, id)
		}
		last[id] = r
	}
	accepted := map[string]db.Record{}
	for _, r := range AcceptedHypotheses(study) {
		accepted[review.IdentityOf(r)] = r
	}
	var out []db.Record
	for _, id := range order {
		r := last[id]
		latest := records.Body[review.HypothesisBody](r)
		if decided, ok := accepted[id]; ok {
			frozen := records.Body[review.HypothesisBody](decided)
			if latest.Measure != nil || latest.Comparison != nil || frozen.Measure != nil || frozen.Comparison != nil {
				out = append(out, decided)
				continue
			}
		}
		if !gone[r.Key] && latest.Measure == nil && latest.Comparison == nil {
			out = append(out, r)
		}
	}
	return out
}

// NewEvidence indexes the live records among recs, from every column.
// A call's answer is searched as stored, which is cut at records.MaxCallAnswer.
func NewEvidence(recs []db.Record) Evidence {
	e := Evidence{found: map[string][]string{}, grounding: map[string]string{}, saved: map[string]bool{}, outputByKey: map[string]string{},
		attached: map[string][]string{}, hyps: map[string]bool{}, estimates: map[string]bool{}, values: map[string]bool{}, expSaved: map[string]bool{},
		standing: StandingHypotheses(recs)}
	fetches := make(map[string][]db.Record)
	for _, r := range recs {
		if r.Kind == "fetch" && r.SupersededAt == nil {
			fetches[r.Key] = append(fetches[r.Key], r)
		}
	}
	for _, r := range recs {
		if r.SupersededAt != nil {
			continue
		}
		if r.BoardColumn == board.Experimentation {
			e.exp = append(e.exp, r)
		}
		if r.Kind == "call" || r.Kind == "run" {
			e.steps = append(e.steps, r)
		}
		if review.GroundingSource(r) {
			if id := review.IdentityOf(r); id != "" {
				for _, f := range forms(id) {
					if _, ok := e.grounding[f]; !ok {
						e.grounding[f] = r.Key
					}
				}
			}
		}
		var b struct {
			Answer     string   `json:"answer"`
			AnswerSHA  string   `json:"answer_sha256"`
			Truncated  bool     `json:"truncated"`
			Error      string   `json:"error"`
			Results    []string `json:"results"`
			SourceID   string   `json:"source_id"`
			DOI        string   `json:"doi"`
			Accession  string   `json:"accession"`
			Name       string   `json:"name"`
			Tool       string   `json:"tool"`
			Path       string   `json:"path"`
			Server     string   `json:"server"`
			Text       string   `json:"text"`
			Prediction struct {
				Shape string `json:"shape"`
			} `json:"prediction"`
			Args struct {
				Name     string `json:"name"`
				SourceID string `json:"source_id"`
			} `json:"args"`
		}
		decoded := json.Unmarshal(r.Body, &b) == nil
		if r.Key != "" {
			if _, exists := e.outputByKey[r.Key]; !exists && r.Kind == "output" && decoded {
				e.outputByKey[r.Key] = b.Name
			} else {
				e.outputByKey[r.Key] = ""
			}
		}
		switch r.Kind {
		case "call":
			if b.Error != "" {
				continue
			}
			ref := "call:" + r.Key
			if b.Server != "sources" || !e.hostedSources(r, b.Tool, b.Answer, b.Args.SourceID, b.AnswerSHA, b.Truncated, fetches[b.Args.SourceID]) {
				for _, t := range tokens(b.Answer) {
					e.add(t, ref)
				}
				for _, m := range pmidField.FindAllStringSubmatch(b.Answer, -1) {
					e.add("pmid:"+m[1], ref)
				}
			}
			if b.Server == records.AttachmentServer && b.Args.Name != "" {
				e.attached[b.Args.Name] = append(e.attached[b.Args.Name], ref)
			}
		case review.KindHypothesis:
			if r.BoardColumn == board.Hypotheses {
				e.hyps[strings.TrimSpace(b.Text)] = true
				if b.Prediction.Shape == "estimate" {
					e.estimates[strings.TrimSpace(b.Text)] = true
				}
			}
		case "value":
			if r.BoardColumn == board.Experimentation {
				e.values[b.Name] = true
			}
		case "search":
			for _, id := range b.Results {
				e.add(id, "search:"+r.Key)
			}
		case "fetch":
			e.add(b.SourceID, "fetch:"+r.Key)
			e.add(b.DOI, "fetch:"+r.Key)
		case "open_dataset":
			e.add(b.Accession, "open_dataset:"+r.Key)
		case "output":
			e.saved[b.Name] = true
			if r.BoardColumn == board.Experimentation {
				e.expSaved[b.Name] = true
			}
		}
	}
	return e
}

func (e Evidence) hostedSources(r db.Record, tool, answer, requestedID, answerSHA string, truncated bool, fetches []db.Record) bool {
	ref := "call:" + r.Key
	switch tool {
	case "search_literature":
		e.literatureHits(answer, ref, truncated && hasSourceBlob(r, answerSHA))
	case "fetch_text":
		if strings.HasPrefix(NormID(requestedID), "geo:") {
			return false
		}
		var out struct {
			SourceID string `json:"source_id"`
			Text     string
		}
		var digest string
		if json.Unmarshal([]byte(answer), &out) == nil {
			if out.Text == "" {
				return true
			}
			digest = fmt.Sprintf("%x", sha256.Sum256([]byte(out.Text)))
		} else if truncated && hasSourceBlob(r, answerSHA) {
			out.SourceID = cutFetchSourceID(answer)
		} else {
			return true
		}
		if strings.HasPrefix(NormID(out.SourceID), "geo:") {
			return false
		}
		if out.SourceID == "" || (requestedID != "" && out.SourceID != requestedID) {
			return true
		}
		e.addSourceID(out.SourceID, ref)
		if digest != "" {
			e.add(pairedFetchDOI(r, out.SourceID, digest, fetches), ref)
		}
	default:
		// Older sources calls used unstructured answers.
		return false
	}
	return true
}

func (e Evidence) addSourceID(id, ref string) {
	e.add(id, ref)
	n := NormID(id)
	if pmid, ok := strings.CutPrefix(n, "europepmc:med:"); ok && pmidNumber.MatchString(pmid) {
		e.add("pmid:"+pmid, ref)
	}
}

type literatureHit struct{ ID, DOI, PMID string }

func (e Evidence) literatureHits(answer, ref string, storedCut bool) {
	var out struct{ Results []literatureHit }
	if json.Unmarshal([]byte(answer), &out) == nil {
		for _, hit := range out.Results {
			e.addLiteratureHit(hit, ref)
		}
		return
	}
	if !storedCut {
		return
	}
	// The hosted search envelope contains a single top-level results array.
	// A cut may omit its tail. Only complete, structured hits earn credit.
	d := json.NewDecoder(strings.NewReader(answer))
	for _, want := range []any{json.Delim('{'), "results", json.Delim('[')} {
		if token, err := d.Token(); err != nil || token != want {
			return
		}
	}
	for d.More() {
		var hit literatureHit
		if d.Decode(&hit) != nil {
			return
		}
		e.addLiteratureHit(hit, ref)
	}
}

func (e Evidence) addLiteratureHit(hit literatureHit, ref string) {
	e.addSourceID(hit.ID, ref)
	e.add(hit.DOI, ref)
	if pmidNumber.MatchString(hit.PMID) {
		e.add("pmid:"+hit.PMID, ref)
	}
}

func hasSourceBlob(r db.Record, digest string) bool {
	return len(digest) == sha256.Size*2 && r.BlobKey == r.WorkspaceID.String()+"/"+r.CardID.String()+"/"+digest
}

// A stored envelope can be cut inside text. Read the preceding top-level fields,
// never IDs in the text itself.
func cutFetchSourceID(answer string) string {
	d := json.NewDecoder(strings.NewReader(answer))
	if start, err := d.Token(); err != nil || start != json.Delim('{') {
		return ""
	}
	var sourceID string
	for d.More() {
		key, err := d.Token()
		if err != nil {
			break
		}
		switch key {
		case "source_id":
			if d.Decode(&sourceID) != nil {
				return ""
			}
		case "text":
			return sourceID
		default:
			var skip json.RawMessage
			if d.Decode(&skip) != nil {
				return ""
			}
		}
	}
	return ""
}

// Hosted fetch metadata is keyed by the exact requested ID and written separately
// by the provider handler. A generic role record gets a sequential key instead.
func pairedFetchDOI(call db.Record, id, digest string, fetches []db.Record) string {
	var alias string
	var paired bool
	for _, fetch := range fetches {
		if call.AgentRunID == nil || fetch.AgentRunID == nil || *call.AgentRunID != *fetch.AgentRunID ||
			call.WorkspaceID != fetch.WorkspaceID || call.CardID != fetch.CardID ||
			call.BoardColumn != fetch.BoardColumn || call.Round != fetch.Round {
			continue
		}
		var meta struct {
			SourceID string `json:"source_id"`
			DOI      string
			SHA256   string
		}
		if json.Unmarshal(fetch.Body, &meta) != nil || meta.SourceID != id ||
			meta.SHA256 != digest || !hasSourceBlob(fetch, meta.SHA256) {
			continue
		}
		doi := NormID(meta.DOI)
		native := NormID(id)
		if !strings.HasPrefix(doi, "doi:10.") ||
			(strings.HasPrefix(native, "doi:") && doi != native) ||
			(strings.HasPrefix(native, "arxiv:") && !slices.Contains(forms(id), doi)) {
			doi = ""
		}
		if paired && alias != doi {
			return ""
		}
		paired, alias = true, doi
	}
	return alias
}

func (e Evidence) add(id, ref string) {
	if strings.TrimSpace(id) == "" {
		return
	}
	for _, f := range forms(id) {
		if !slices.Contains(e.found[f], ref) {
			e.found[f] = append(e.found[f], ref)
		}
	}
}

// tokens are the whole words of free text. A word ends at whitespace, quotes,
// angle brackets, commas, square or curly brackets; trailing punctuation
// (. ; : ) ? ! is also tried off its end, so a DOI closing a sentence is found
// while 10.1000/abc is never found inside 10.1000/abcd.
func tokens(s string) []string {
	words := strings.FieldsFunc(s, func(r rune) bool {
		return strings.ContainsRune(" \t\r\n\"'`<>,[]{}", r)
	})
	out := make([]string, 0, 2*len(words))
	for _, w := range words {
		out = append(out, w)
		if t := strings.TrimLeft(strings.TrimRight(w, ".;:)?!"), "("); t != w && t != "" {
			out = append(out, t)
		}
	}
	return out
}

// Sources are the records that returned id. A call record is written
// call:KEY, the form a cite takes; the sources server's own search, fetch and
// open_dataset records are written kind:KEY and are not citable. Nil when no
// record returned it.
func (e Evidence) Sources(id string) []string {
	var out []string
	for _, f := range forms(id) {
		for _, ref := range e.found[f] {
			if !slices.Contains(out, ref) {
				out = append(out, ref)
			}
		}
	}
	return out
}

// Grounding is the key of a Grounding paper or dataset record with id's
// identity.
func (e Evidence) Grounding(id string) (key string, ok bool) {
	for _, f := range forms(id) {
		if key, ok = e.grounding[f]; ok {
			return key, true
		}
	}
	return "", false
}

// Saved says whether an output file named name was saved in the study, by
// any of its runs.
func (e Evidence) Saved(name string) bool { return e.saved[name] }

// Attached says whether a file named name is attached to the study and was
// read through Lykeion's tools.
func (e Evidence) Attached(name string) bool { return len(e.attached[name]) > 0 }

// AttachmentCalls are the calls that read the attached file named name,
// written call:KEY as a cite names them; nil when none did.
func (e Evidence) AttachmentCalls(name string) []string { return e.attached[name] }

// ExperimentationOutput says whether Experimentation saved a file named name.
func (e Evidence) ExperimentationOutput(name string) bool { return e.expSaved[name] }

// Standing are the study's hypotheses that still stand.
func (e Evidence) Standing() []db.Record { return e.standing }

// Hypothesis says whether text, trimmed, is a hypothesis of the study.
func (e Evidence) Hypothesis(text string) bool { return e.hyps[strings.TrimSpace(text)] }

// Value says whether the study recorded a value named name.
func (e Evidence) Value(name string) bool { return e.values[name] }

// Estimate is whether the study's hypothesis with this text is an estimate.
func (e Evidence) Estimate(text string) bool { return e.estimates[strings.TrimSpace(text)] }

// Scripts are the script runs a value shown in file rests on, written run:KEY
// as a value cites them (service.ScriptRuns); nil when none was recorded.
func (e Evidence) Scripts(file string) []string { return service.ScriptRuns(e.exp, file) }

// ScriptPath resolves a recorded script-run reference to its script path.
func (e Evidence) ScriptPath(ref string) (string, bool) {
	key, ok := strings.CutPrefix(ref, "run:")
	if !ok || key == "" {
		return "", false
	}
	for _, r := range e.exp {
		if r.Kind != "run" || r.Key != key {
			continue
		}
		var b struct {
			Tool string `json:"tool"`
			Path string `json:"path"`
		}
		if json.Unmarshal(r.Body, &b) == nil && service.Replayable(b.Tool) && strings.TrimSpace(b.Path) != "" {
			return b.Path, true
		}
	}
	return "", false
}

// KindObservation is an Experimentation record naming recorded connector calls
// and code runs a done hand-in cited as evidence. Review reads it as
// observations, never as reproducible values.
const KindObservation = "observation"

// ObservationBody is the evidence list of one Experimentation hand-in, each
// reference as recorded: call:cN or run:xN.
type ObservationBody struct {
	Refs []string `json:"refs"`
}

// discoveryTools only find tools; their calls are not substantive evidence.
var discoveryTools = []string{"find_tools", "list_connectors", "list_source_tools"}

// Observation resolves one evidence reference to a recorded, successful
// connector call or code run of the Experimentation column. Otherwise it says
// why the reference does not count.
func (e Evidence) Observation(ref string) (string, string) {
	ref = strings.TrimSpace(ref)
	prefix, key, ok := strings.Cut(ref, ":")
	if !ok || key == "" || (prefix != "call" && prefix != "run") || strings.ContainsAny(key, " \t") {
		return "", fmt.Sprintf("%q is not an evidence reference: use call:cN for a recorded connector call or run:xN for a recorded code run, exactly as the tool returned it", ref)
	}
	kind := prefix
	var other string
	for _, r := range e.steps {
		if r.Kind != kind || r.Key != key {
			continue
		}
		if r.BoardColumn != board.Experimentation {
			other = r.BoardColumn
			continue
		}
		var b struct {
			Server     string `json:"server"`
			Tool       string `json:"tool"`
			Error      string `json:"error"`
			ExitStatus *int   `json:"exit_status"`
		}
		if err := json.Unmarshal(r.Body, &b); err != nil {
			return "", fmt.Sprintf("%s has an unreadable record and cannot be used as evidence; cite another recorded connector call or code run", ref)
		}
		if kind == "call" {
			switch {
			case strings.TrimSpace(b.Server) == "":
				return "", fmt.Sprintf("%s names no server, so it is not a recorded connector call; cite a connector call made with call_tool, a code run, a saved output or a script run", ref)
			case b.Error != "":
				return "", fmt.Sprintf("%s is a call that failed; cite a call that succeeded", ref)
			case b.Server == "sources" || b.Server == records.AttachmentServer:
				return "", fmt.Sprintf("%s is a %s call, not a connector call; cite a connector call made with call_tool, a code run, a saved output or a script run", ref, b.Server)
			case slices.Contains(discoveryTools, b.Tool):
				return "", fmt.Sprintf("%s is a %s call, which only discovers tools and is not evidence; cite the connector call that did the check", ref, b.Tool)
			}
			return ref, ""
		}
		if b.Tool != "run_code" && !service.Replayable(b.Tool) {
			return "", fmt.Sprintf("%s is not a recorded run_code, run_script or check_lean run", ref)
		}
		if b.ExitStatus == nil || *b.ExitStatus != 0 {
			return "", fmt.Sprintf("%s is a code run that did not exit 0; cite a run that succeeded", ref)
		}
		return ref, ""
	}
	if other != "" {
		return "", fmt.Sprintf("%s was recorded in %s, not in Experimentation", ref, other)
	}
	return "", fmt.Sprintf("%s matches no recorded %s in this study", ref, kind)
}

// MeasuredStanding says whether a standing hypothesis of the study declares a
// measure, so Experimentation owes Validation a recorded measurement.
func (e Evidence) MeasuredStanding() bool {
	for _, r := range e.standing {
		if records.Body[review.HypothesisBody](r).Measure != nil {
			return true
		}
	}
	return false
}
