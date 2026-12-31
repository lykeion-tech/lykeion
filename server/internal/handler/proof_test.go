package handler

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"lykeion/server/internal/board"
	"lykeion/server/internal/jev"
	"lykeion/server/internal/pack"
	"lykeion/server/internal/proof"
	"lykeion/server/internal/records"
	"lykeion/server/internal/service"
	"lykeion/server/internal/store"
	db "lykeion/server/pkg/db/generated"
)

const proofCommit = "56a005855ea17e0b0958f73ec801ae140b0a1679"

func (s *server) newProof(t *testing.T, tok, ws string, in map[string]any) (int, proof.View, string) {
	t.Helper()
	var raw json.RawMessage
	code := s.call(t, "POST", "/api/proofs", tok, ws, in, &raw)
	var v proof.View
	var e struct{ Error string }
	if code == 201 {
		if err := json.Unmarshal(raw, &v); err != nil {
			t.Fatal(err)
		}
	} else {
		_ = json.Unmarshal(raw, &e)
	}
	return code, v, e.Error
}

func (s *server) proofView(t *testing.T, tok, ws, id string) proof.View {
	t.Helper()
	var v proof.View
	if code := s.call(t, "GET", "/api/proofs/"+id, tok, ws, nil, &v); code != 200 {
		t.Fatalf("proof: %d", code)
	}
	return v
}

// prover registers a machine and has its daemon report pairs.
func (s *server) prover(t *testing.T, tok, ws, daemon, os string, pairs ...proof.Version) service.RuntimeRef {
	t.Helper()
	personal := s.personalToken(t, tok)
	var rts []struct{ ID uuid.UUID }
	if code := s.call(t, "POST", "/api/daemon/register", personal, "", map[string]any{"workspace_id": ws, "daemon_id": daemon, "device_name": daemon,
		"harnesses": []string{"claude"}, "platform": map[string]string{"os": os}}, &rts); code != 200 || len(rts) != 1 {
		t.Fatalf("register: %d", code)
	}
	ref := service.RuntimeRef{WorkspaceID: uuid.MustParse(ws), RuntimeID: rts[0].ID}
	if code := s.call(t, "POST", "/api/daemon/heartbeat", personal, "", map[string]any{"runtimes": []any{ref}, "lean_pairs": pairs}, nil); code != 200 {
		t.Fatalf("heartbeat: %d", code)
	}
	return ref
}

func leanPair(v string) proof.Version {
	return proof.Version{LeanVersion: "leanprover/lean4:" + v, MathlibRevision: v, MathlibCommit: proofCommit}
}

func TestCreateProof(t *testing.T) {
	s := newServer(t)
	s.H.Shipped = pack.Shipped()
	a := s.signIn(t, "a@lab.org")
	w := s.workspace(t, a, "lab")
	foreign := s.workspace(t, a, "foreign")
	s.prover(t, a, w.ID, "mac", "darwin", leanPair("v4.36.0"))
	ws := uuid.MustParse(w.ID)

	var project, foreignProject struct{ ID string }
	s.call(t, "POST", "/api/researches", a, w.ID, map[string]any{"name": "Primes"}, &project)
	s.call(t, "POST", "/api/researches", a, foreign.ID, map[string]any{"name": "Theirs"}, &foreignProject)
	source := s.idleCard(t, a, w.ID, "Which statements hold?")
	foreignStudy := s.idleCard(t, a, foreign.ID, "Elsewhere")
	file := s.uploadData(t, a, w.ID, "notes.txt", []byte("n"))
	foreignFile := s.uploadData(t, a, foreign.ID, "theirs.txt", []byte("n"))
	agent := s.stagedAgent(t, a, w.ID, "proof")
	studyAgent := s.stagedAgent(t, a, w.ID, "hypotheses")

	// In words, on the defaults: the built-in Proof Team and the default pair.
	words := "Prove  that\nthere are infinitely many primes " + strings.Repeat("and more ", 12)
	code, v, e := s.newProof(t, a, w.ID, map[string]any{"asked": words, "asked_in": "words", "research_id": project.ID, "attachment_ids": []string{file}, "source_card_id": source.ID})
	if code != 201 {
		t.Fatalf("in words: %d %s", code, e)
	}
	proofTeam := s.builtInID(t, w.ID, "proof")
	if int(v.Number) != source.Number+1 || len([]rune(v.Title)) != 80 || !strings.HasPrefix(v.Title, "Prove that there are") || v.Asked != words || v.AskedIn != "words" ||
		v.Status != "background" || v.Stage != "grounding" || v.OwnerID.String() != s.userID(t, a) || v.OwnerName == "" || !v.MayApprove ||
		v.ResearchID == nil || v.ResearchID.String() != project.ID || v.SourceCardID == nil || v.SourceCardID.String() != source.ID ||
		v.LeanVersion != proof.Default.LeanVersion || v.MathlibRevision != proof.Default.MathlibRevision || v.MathlibCommit != proof.Default.MathlibCommit {
		t.Fatalf("in words: %+v", v)
	}
	if v.Assignee == nil || v.Assignee.Type != "team" || v.Assignee.ID.String() != proofTeam || v.Assignee.Name != "Proof Team" {
		t.Fatalf("assignee: %+v", v.Assignee)
	}
	var kind, from, to, teams string
	var report bool
	if err := s.Env.Owner.QueryRow(t.Context(), `SELECT kind, scope_from, scope_to, report, (SELECT string_agg(board_column, ',' ORDER BY board_column) FROM card_team t WHERE t.card_id = c.id AND t.pack_id = $2)
		FROM card c WHERE id = $1`, v.ID, proofTeam).Scan(&kind, &from, &to, &report, &teams); err != nil {
		t.Fatal(err)
	}
	if kind != "proof" || from != "grounding" || to != "validation" || report || teams != "experimentation,grounding,hypotheses" {
		t.Fatalf("card: %s %s %s report %v teams %s", kind, from, to, report, teams)
	}
	if n := s.count(t, `SELECT count(*) FROM attachment WHERE card_id = $1`, v.ID); n != 1 {
		t.Fatalf("%d files", n)
	}

	// In Lean, with a version a machine of theirs has, worked by one agent.
	code, v, e = s.newProof(t, a, w.ID, map[string]any{"asked": "theorem t : 1 < 2 := sorry", "asked_in": "lean", "lean_version": "leanprover/lean4:v4.36.0",
		"assignee": map[string]any{"type": "agent", "id": agent}})
	if code != 201 || v.AskedIn != "lean" || v.LeanVersion != "leanprover/lean4:v4.36.0" || v.MathlibRevision != "v4.36.0" || v.MathlibCommit != proofCommit ||
		v.Assignee == nil || v.Assignee.Type != "agent" || v.Assignee.ID.String() != agent {
		t.Fatalf("in Lean: %d %s %+v", code, e, v)
	}
	// The default can be named, and a proof Team chosen.
	code, v, e = s.newProof(t, a, w.ID, map[string]any{"asked": "x", "asked_in": "words", "lean_version": proof.Default.LeanVersion,
		"assignee": map[string]any{"type": "team", "teams": map[string]string{"proof": proofTeam}}})
	if code != 201 || v.MathlibCommit != proof.Default.MathlibCommit || v.Assignee.ID.String() != proofTeam {
		t.Fatalf("named default: %d %s %+v", code, e, v)
	}

	before := s.count(t, `SELECT count(*) FROM card WHERE workspace_id = $1`, ws)
	good := func(k string, val any) map[string]any {
		in := map[string]any{"asked": "x", "asked_in": "words"}
		in[k] = val
		return in
	}
	for name, tc := range map[string]struct {
		in   map[string]any
		want int
	}{
		"nothing asked":            {good("asked", " \n"), 400},
		"neither words nor Lean":   {good("asked_in", "latex"), 400},
		"a version nobody has":     {good("lean_version", "leanprover/lean4:v4.36.1"), 400},
		"an empty version":         {good("lean_version", ""), 400},
		"an old version":           {good("lean_version", "leanprover/lean4:v4.34.0"), 400},
		"an unknown field":         {good("report", true), 400},
		"a study Team":             {good("assignee", map[string]any{"type": "team", "teams": map[string]string{"proof": s.builtInID(t, w.ID, "grounding")}}), 400},
		"a Team for a study stage": {good("assignee", map[string]any{"type": "team", "teams": map[string]string{"grounding": proofTeam}}), 400},
		"a study agent":            {good("assignee", map[string]any{"type": "agent", "id": studyAgent}), 400},
		"a person":                 {good("assignee", map[string]any{"type": "member", "id": s.userID(t, a)}), 400},
		"a foreign project":        {good("research_id", foreignProject.ID), 404},
		"a foreign file":           {good("attachment_ids", []string{foreignFile}), 404},
		"a foreign source study":   {good("source_card_id", foreignStudy.ID), 404},
		"a proof as source study":  {good("source_card_id", v.ID), 404},
	} {
		if code, _, e := s.newProof(t, a, w.ID, tc.in); code != tc.want {
			t.Errorf("%s: %d %s, want %d", name, code, e, tc.want)
		}
	}
	if n := s.count(t, `SELECT count(*) FROM card WHERE workspace_id = $1`, ws); n != before {
		t.Fatalf("a refused proof left %d cards", n-before)
	}
	// A study is never made a proof through its own route.
	if code := s.call(t, "POST", "/api/cards", a, w.ID, map[string]any{"question": "q", "kind": "proof"}, nil); code != 400 {
		t.Fatalf("kind on a study: %d", code)
	}
}

func TestProofVersionsAreOnesThePersonMayUse(t *testing.T) {
	s := newServer(t)
	s.H.Shipped = pack.Shipped()
	a := s.signIn(t, "a@lab.org")
	w := s.workspace(t, a, "lab")
	b := s.member(t, a, w.ID, "b@lab.org", "member")
	versions := func(tok string) []proof.Version {
		t.Helper()
		var got []proof.Version
		if code := s.call(t, "GET", "/api/proofs/versions", tok, w.ID, nil, &got); code != 200 {
			t.Fatalf("versions: %d", code)
		}
		return got
	}
	if got := versions(a); len(got) != 1 || got[0] != proof.Default || got[0].Ready {
		t.Fatalf("no machine: %+v", got)
	}
	s.prover(t, a, w.ID, "mac", "darwin", leanPair("v4.36.0"), leanPair("v4.34.0"))
	linux := s.prover(t, a, w.ID, "server", "linux", proof.Default, leanPair("v4.35.0"))
	ready, old := proof.Default, func(v string) proof.Version { p := leanPair(v); p.Ready = true; return p }
	ready.Ready = true
	if got := versions(a); !slices.Equal(got, []proof.Version{ready, old("v4.36.0"), old("v4.35.0")}) {
		t.Fatalf("owner: %+v", got)
	}
	if got := versions(b); !slices.Equal(got, []proof.Version{proof.Default}) {
		t.Fatalf("nothing shared: %+v", got)
	}
	if code, _, _ := s.newProof(t, b, w.ID, map[string]any{"asked": "x", "asked_in": "words", "lean_version": "leanprover/lean4:v4.35.0"}); code != 400 {
		t.Fatalf("a version on someone else's machine: %d", code)
	}
	s.mustUpdate(t, `UPDATE runtime SET visibility = 'workspace' WHERE id = $1`, linux.RuntimeID)
	if got := versions(b); !slices.Equal(got, []proof.Version{ready, old("v4.35.0")}) {
		t.Fatalf("shared: %+v", got)
	}
	// After a restart it hasn't read its pairs yet: the server keeps them.
	if code := s.call(t, "POST", "/api/daemon/heartbeat", s.personalToken(t, a), "", map[string]any{"runtimes": []any{linux}, "proofs": "proof-v1"}, nil); code != 200 {
		t.Fatal(code)
	}
	if got := versions(b); !slices.Equal(got, []proof.Version{ready, old("v4.35.0")}) {
		t.Fatalf("after a restart: %+v", got)
	}
	// An older daemon on the same machine reports none and works no proof.
	if code := s.call(t, "POST", "/api/daemon/heartbeat", s.personalToken(t, a), "", map[string]any{"runtimes": []any{linux}}, nil); code != 200 {
		t.Fatal(code)
	}
	if got := versions(b); !slices.Equal(got, []proof.Version{proof.Default}) {
		t.Fatalf("after a downgrade: %+v", got)
	}
	// A broken report never stops the heartbeat.
	if code := s.call(t, "POST", "/api/daemon/heartbeat", s.personalToken(t, a), "", map[string]any{"runtimes": []any{linux}, "lean_pairs": "x"}, nil); code != 200 {
		t.Fatal(code)
	}
}

// Nobody else's machine chooses the Mathlib of a version the person has, and
// what they get is what the menu showed.
func TestAPersonsOwnPairComesFirst(t *testing.T) {
	s := newServer(t)
	s.H.Shipped = pack.Shipped()
	a := s.signIn(t, "a@lab.org")
	w := s.workspace(t, a, "lab")
	b := s.member(t, a, w.ID, "b@lab.org", "member")
	theirs := leanPair("v4.36.0")
	theirs.MathlibCommit = strings.Repeat("f", 40)
	linux := s.prover(t, b, w.ID, "server", "linux", theirs, leanPair("v4.99.0"), leanPair("v4.100.0-rc1"), leanPair("v4.100.0"))
	s.mustUpdate(t, `UPDATE runtime SET visibility = 'workspace' WHERE id = $1`, linux.RuntimeID)
	mine := leanPair("v4.36.0")
	mine.MathlibRevision = proofCommit // installed by its commit: still before a colleague's release
	s.prover(t, a, w.ID, "mac", "darwin", mine)
	var got []proof.Version
	if code := s.call(t, "GET", "/api/proofs/versions", a, w.ID, nil, &got); code != 200 {
		t.Fatal(code)
	}
	var names []string
	for _, v := range got[1:] {
		names = append(names, v.LeanVersion[len("leanprover/lean4:"):])
	}
	if !slices.Equal(names, []string{"v4.100.0", "v4.100.0-rc1", "v4.99.0", "v4.36.0"}) || got[4].MathlibCommit != proofCommit {
		t.Fatalf("%+v", got)
	}
	in := map[string]any{"asked": "x", "asked_in": "words", "lean_version": mine.LeanVersion}
	if code, v, e := s.newProof(t, a, w.ID, in); code != 201 || v.MathlibCommit != proofCommit || v.MathlibRevision != proofCommit {
		t.Fatalf("%d %s %+v", code, e, v)
	}
	in["mathlib_commit"] = proofCommit
	if code, _, e := s.newProof(t, a, w.ID, in); code != 201 {
		t.Fatalf("the pair shown: %d %s", code, e)
	}
	before := s.count(t, `SELECT count(*) FROM card`)
	in["mathlib_commit"] = theirs.MathlibCommit
	if code, _, e := s.newProof(t, a, w.ID, in); code != 409 || !strings.Contains(e, "Mathlib") {
		t.Fatalf("another pair: %d %s", code, e)
	}
	delete(in, "lean_version")
	if code, _, _ := s.newProof(t, a, w.ID, in); code != 409 {
		t.Fatalf("not the default's: %d", code)
	}
	if n := s.count(t, `SELECT count(*) FROM card`); n != before {
		t.Fatalf("%d cards left behind", n-before)
	}
}

// A recheck with no machine online says so everywhere, and never looks at work.
func TestAWaitingRecheckSaysWhy(t *testing.T) {
	s := newServer(t)
	a := s.signIn(t, "a@lab.org")
	w := s.workspace(t, a, "lab")
	p := s.seedProof(t, a, w.ID, "Primes")
	ref := s.prover(t, a, w.ID, "mac", "darwin")
	s.mustUpdate(t, `UPDATE card SET board_column = 'validation' WHERE id = $1`, p.ID)
	ws, owner, card := uuid.MustParse(w.ID), uuid.MustParse(s.userID(t, a)), uuid.MustParse(p.ID)
	if err := s.H.Store.InWorkspace(t.Context(), ws, owner, func(tx *store.Tx) error {
		_, err := s.H.AgentRuns.EnqueueRerun(t.Context(), tx, owner, card, 1, false, false, false)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	s.mustUpdate(t, `UPDATE runtime SET status = 'offline' WHERE id = $1`, ref.RuntimeID)
	if _, err := s.Env.Owner.Exec(t.Context(), `SELECT mark_queue_offline()`); err != nil {
		t.Fatal(err)
	}
	v := s.proofView(t, a, w.ID, p.ID)
	if v.Status != "waiting" || v.Waiting == "" {
		t.Fatalf("status %q, waiting %q", v.Status, v.Waiting)
	}
	var runs []struct{ Waiting string }
	if code := s.call(t, "GET", "/api/cards/"+p.ID+"/runs", a, w.ID, nil, &runs); code != 200 || len(runs) != 1 || runs[0].Waiting != v.Waiting {
		t.Fatalf("%d %+v, want %q", code, runs, v.Waiting)
	}
}

func TestProofsAreScopedToTheirWorkspace(t *testing.T) {
	s := newServer(t)
	s.H.Shipped = pack.Shipped()
	a := s.signIn(t, "a@lab.org")
	w, other := s.workspace(t, a, "lab"), s.workspace(t, a, "other")
	outsider := s.signIn(t, "x@else.org")
	p := s.seedProof(t, a, w.ID, "Primes")
	study := s.idleCard(t, a, w.ID, "A study")
	var project struct{ ID string }
	s.call(t, "POST", "/api/researches", a, w.ID, map[string]any{"name": "P"}, &project)
	list := func(ws, query string) []proof.Row {
		t.Helper()
		var rows []proof.Row
		if code := s.call(t, "GET", "/api/proofs"+query, a, ws, nil, &rows); code != 200 {
			t.Fatalf("list: %d", code)
		}
		return rows
	}
	if rows := list(w.ID, ""); len(rows) != 1 || rows[0].ID.String() != p.ID || rows[0].Assignee != nil || rows[0].ResearchID != nil {
		t.Fatalf("%+v", rows)
	}
	if rows := list(other.ID, ""); rows == nil || len(rows) != 0 {
		t.Fatalf("another workspace: %+v", rows)
	}
	if rows := list(w.ID, "?research_id="+project.ID); len(rows) != 0 {
		t.Fatalf("another project: %+v", rows)
	}
	s.mustUpdate(t, `UPDATE card SET research_id = $2 WHERE id = $1`, p.ID, project.ID)
	if rows := list(w.ID, "?research_id="+project.ID); len(rows) != 1 {
		t.Fatalf("its project: %+v", rows)
	}
	if code := s.call(t, "GET", "/api/proofs?research_id=x", a, w.ID, nil, nil); code != 400 {
		t.Fatalf("a bad project: %d", code)
	}
	for _, path := range []string{"", "/runs", "/runs/grounding/1", "/runs/grounding/1/outputs/" + uuid.NewString()} {
		for name, x := range map[string][3]string{"another workspace": {a, other.ID, p.ID}, "an outsider": {outsider, w.ID, p.ID}, "a study": {a, w.ID, study.ID}, "no id": {a, w.ID, "x"}} {
			if code := s.call(t, "GET", "/api/proofs/"+x[2]+path, x[0], x[1], nil, nil); code != 404 {
				t.Errorf("%s%s: %d", name, path, code)
			}
		}
	}
}

// proofRecord files a record as the daemon's route will.
func (s *server) proofRecord(t *testing.T, ws, card, column, kind string, body any) string {
	t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	key := fmt.Sprintf("r%d", s.count(t, `SELECT count(*) FROM record WHERE card_id = $1`, card)+1)
	s.mustUpdate(t, `INSERT INTO record (workspace_id, card_id, board_column, round, kind, role, key, body) VALUES ($1, $2, $3, 1, $4, 'server', $5, $6)`, ws, card, column, kind, key, b)
	return key
}

func TestProofViewReadsItsRecords(t *testing.T) {
	s := newServer(t)
	s.H.Shipped = pack.Shipped()
	a := s.signIn(t, "a@lab.org")
	w := s.workspace(t, a, "lab")
	b := s.member(t, a, w.ID, "b@lab.org", "admin")
	p := s.seedProof(t, a, w.ID, "Primes")

	// Nothing yet: every key is there, null or empty.
	var raw map[string]json.RawMessage
	s.call(t, "GET", "/api/proofs/"+p.ID, a, w.ID, nil, &raw)
	for key, want := range map[string]string{"check": "null", "approval": "null", "recheck": "null", "open_decision": "null", "assignee": "null", "research_id": "null", "source_card_id": "null",
		"refused": "null", "steps": "[]", "goals": "[]", "history": "[]", "status": `"background"`, "waiting": `""`, "may_approve": "true", "stage": `"grounding"`} {
		if string(raw[key]) != want {
			t.Errorf("%s: %s, want %s", key, raw[key], want)
		}
	}

	const statement = "/-- Primes go on. -/\ndef Statement : Prop := True\n"
	hash := records.StatementSHA256(statement)
	s.proofRecord(t, w.ID, p.ID, "hypotheses", "proof_check", records.ProofCheck{Tool: "check_statement", Statement: "old", Accepted: true})
	check := s.proofRecord(t, w.ID, p.ID, "hypotheses", "proof_check", records.ProofCheck{Tool: "check_statement", Statement: statement, StatementSHA256: hash, Accepted: true,
		Entries: []records.ProofEntry{{Kind: "open", Source: "open Nat"}, {Kind: "def", Name: "Statement", Doc: "Primes go on.", Source: "def Statement : Prop := True"}},
		Close:   []records.MathlibMatch{{Name: "Nat.exists_infinite_primes", Statement: "∀ n, ∃ p"}}, LeanVersion: proof.Default.LeanVersion, MathlibCommit: proof.Default.MathlibCommit})
	v := s.proofView(t, a, w.ID, p.ID)
	if v.Check == nil || v.Check.Key != check || !v.Check.Accepted || v.Check.Statement != statement || len(v.Check.Entries) != 2 || v.Check.Entries[1].Words != "Primes go on." ||
		v.Check.Entries[1].Lean != "def Statement : Prop := True" || v.Check.Examples == nil || len(v.Check.Close) != 1 || v.Approval != nil {
		t.Fatalf("check: %+v", v.Check)
	}
	// Its lead's hand-in of that very check says whether the assumptions can hold.
	if v.Check.Assumptions != "" || v.Check.AssumptionsExample != "" {
		t.Fatalf("assumptions before a hand-in: %+v", v.Check)
	}
	handIn := func(key, assumptions, example string) {
		s.proofRecord(t, w.ID, p.ID, "hypotheses", "hand_in", map[string]any{"hand_in": map[string]any{"status": "done", "check": key, "assumptions": assumptions, "assumptions_example": example}})
	}
	handIn("another", "none", "")
	if v = s.proofView(t, a, w.ID, p.ID); v.Check.Assumptions != "" {
		t.Fatalf("assumptions of another check: %+v", v.Check)
	}
	handIn(check, "none", "")
	if v = s.proofView(t, a, w.ID, p.ID); v.Check.Assumptions != "" {
		t.Fatalf("a hand-in that isn't the lead's counts: %+v", v.Check)
	}
	handIn(check, "shown", "two_is_prime")
	s.mustUpdate(t, `UPDATE record SET role = 'leader' WHERE card_id = $1 AND body->'hand_in'->>'assumptions' = 'shown'`, p.ID)
	if v = s.proofView(t, a, w.ID, p.ID); v.Check.Assumptions != "shown" || v.Check.AssumptionsExample != "two_is_prime" {
		t.Fatalf("assumptions: %+v", v.Check)
	}
	s.proofRecord(t, w.ID, p.ID, "hypotheses", "hand_in", map[string]any{"hand_in": map[string]any{"status": "could_not_do", "check": check, "assumptions": "none"}})
	s.mustUpdate(t, `UPDATE record SET role = 'leader' WHERE card_id = $1 AND body->'hand_in'->>'status' = 'could_not_do'`, p.ID)
	if v = s.proofView(t, a, w.ID, p.ID); v.Check.Assumptions != "shown" {
		t.Fatalf("a hand-in that isn't done counts: %+v", v.Check)
	}

	// A check of a solution counts only against the approved statement.
	solution := func(hash string, steps ...records.ProofStep) {
		s.proofRecord(t, w.ID, p.ID, "experimentation", "proof_check", records.ProofCheck{Tool: "check_proof", Statement: statement, StatementSHA256: hash, Solution: "theorem result", Steps: steps, Finished: "proved"})
	}
	solution(hash, records.ProofStep{Key: "a", Name: "a", Done: true})
	if v := s.proofView(t, a, w.ID, p.ID); len(v.Steps) != 0 || v.Check.Key != check {
		t.Fatalf("steps before an approval: %+v", v.Steps)
	}
	s.mustUpdate(t, `UPDATE proof SET statement = $2, statement_sha256 = $3, statement_check = $4, approved_by = $5, approved_at = now() WHERE card_id = $1`, p.ID, statement, hash, check, s.userID(t, a))
	s.mustUpdate(t, `UPDATE card SET board_column = 'experimentation' WHERE id = $1`, p.ID)
	s.proofRecord(t, w.ID, p.ID, "hypotheses", "proof_approval", records.ProofApproval{Statement: statement, StatementSHA256: hash, Check: check, ApprovedBy: uuid.MustParse(s.userID(t, a))})
	solution(hash, records.ProofStep{Key: "Lykeion.a", Name: "a", Doc: "First.", Source: "theorem a", Done: true, Used: true}, records.ProofStep{Key: "b", Name: "b", Goals: []string{"⊢ 1 < 2"}})
	solution("another", records.ProofStep{Key: "c", Name: "c", Done: true})
	v = s.proofView(t, a, w.ID, p.ID)
	if v.Status != "proving" || v.Approval == nil || v.Approval.Statement != statement || v.Approval.Check != check || v.Approval.ApprovedByName == "" || len(v.History) != 1 || v.History[0].StatementSHA256 != hash ||
		len(v.Steps) != 2 || v.Steps[0].Words != "First." || v.Steps[0].Lean != "theorem a" || v.Steps[0].Used || !v.Steps[0].Done || v.Steps[0].Goals == nil || v.Steps[1].Done ||
		!slices.Equal(v.Goals, []string{"⊢ 1 < 2"}) || v.Recheck != nil || v.SolutionSHA256 != records.StatementSHA256("theorem result") {
		t.Fatalf("%+v", v)
	}
	var rows []proof.Row
	s.call(t, "GET", "/api/proofs", a, w.ID, nil, &rows)
	if len(rows) != 1 || rows[0].Steps != (proof.StepCount{Done: 1, Total: 2}) || rows[0].Status != "proving" {
		t.Fatalf("%+v", rows)
	}

	// A version that doesn't build hides no step, and one with no steps yet is no failure.
	broken := s.proofRecord(t, w.ID, p.ID, "experimentation", "proof_check", records.ProofCheck{Tool: "check_proof", Statement: statement, StatementSHA256: hash, Solution: "theorem", Messages: "expected token"})
	if v = s.proofView(t, a, w.ID, p.ID); len(v.Steps) != 2 || v.Refused == nil || v.Refused.Key != broken || v.Refused.Messages != "expected token" || v.Refused.At.IsZero() {
		t.Fatalf("after a failed check: %+v %+v", v.Steps, v.Refused)
	}
	s.call(t, "GET", "/api/proofs", a, w.ID, nil, &rows)
	if rows[0].Steps != (proof.StepCount{Done: 1, Total: 2}) {
		t.Fatalf("the list after a failed check: %+v", rows)
	}
	s.proofRecord(t, w.ID, p.ID, "experimentation", "proof_check", records.ProofCheck{Tool: "check_proof", Statement: statement, StatementSHA256: hash, Solution: "import Statement", Steps: []records.ProofStep{}})
	if v = s.proofView(t, a, w.ID, p.ID); len(v.Steps) != 0 || v.Refused != nil || v.SolutionSHA256 != records.StatementSHA256("import Statement") {
		t.Fatalf("after a version with no steps: %+v %+v", v.Steps, v.Refused)
	}
	solution(hash, records.ProofStep{Key: "Lykeion.a", Name: "a", Doc: "First.", Source: "theorem a", Done: true, Used: true}, records.ProofStep{Key: "b", Name: "b", Goals: []string{"⊢ 1 < 2"}})
	if v = s.proofView(t, a, w.ID, p.ID); len(v.Steps) != 2 || v.Refused != nil {
		t.Fatalf("after a version that builds: %+v %+v", v.Steps, v.Refused)
	}

	// Used means something only once an accepted recheck settled the proof.
	recheck := records.ProofRecheck{Verdict: "accepted", Used: []string{"Lykeion.a"}, StatementSHA256: hash, SolutionSHA256: records.StatementSHA256("theorem result")}
	s.proofRecord(t, w.ID, p.ID, "validation", "proof_recheck", recheck)
	if v = s.proofView(t, a, w.ID, p.ID); v.Recheck == nil || v.Recheck.Verdict != "accepted" || v.Steps[0].Used {
		t.Fatalf("before the result: %+v %+v", v.Recheck, v.Steps)
	}
	s.mustUpdate(t, `UPDATE proof SET result = 'proved' WHERE card_id = $1`, p.ID)
	if v = s.proofView(t, a, w.ID, p.ID); v.Status != "proved" || !v.Steps[0].Used || v.Steps[1].Used {
		t.Fatalf("proved: %+v", v)
	}

	// An open Decision, and who may approve.
	s.mustUpdate(t, `UPDATE proof SET result = '' WHERE card_id = $1`, p.ID)
	s.mustUpdate(t, `UPDATE card SET board_column = 'hypotheses', state = 'blocked' WHERE id = $1`, p.ID)
	s.mustUpdate(t, `INSERT INTO inbox_item (workspace_id, card_id, user_id, kind, text, options, cause) VALUES ($1, $2, $3, 'needs_decision', 'Approve?', '[{"id":"approve","label":"Approve statement"}]', 'statement_approval')`, w.ID, p.ID, s.userID(t, a))
	mine, theirs := s.proofView(t, a, w.ID, p.ID), s.proofView(t, b, w.ID, p.ID)
	if mine.Status != "approval" || !mine.MayApprove || theirs.Status != "approval" || theirs.MayApprove || theirs.OwnerName != mine.OwnerName || mine.OwnerName == "" {
		t.Fatalf("mine %+v, theirs %+v", mine, theirs)
	}
	var open struct {
		ID        string
		Cause     string
		CanAnswer bool `json:"can_answer"`
	}
	if err := json.Unmarshal(mine.OpenDecision, &open); err != nil || open.Cause != "statement_approval" || !open.CanAnswer {
		t.Fatalf("open decision %s: %v", mine.OpenDecision, err)
	}
	if err := json.Unmarshal(theirs.OpenDecision, &open); err != nil || open.CanAnswer {
		t.Fatalf("an admin may answer for the owner: %s %v", theirs.OpenDecision, err)
	}
	// The list says who may approve as the page does, for every proof in it.
	listed := func(tok string, want bool) {
		t.Helper()
		var rows []proof.Row
		s.call(t, "GET", "/api/proofs", tok, w.ID, nil, &rows)
		if len(rows) != 1 || rows[0].Status != "approval" || rows[0].MayApprove != want {
			t.Fatalf("may_approve in the list, want %v: %+v", want, rows)
		}
	}
	// Only once the owner has left may an admin step in; a member never.
	c := s.member(t, a, w.ID, "c@lab.org", "member")
	listed(a, true)
	listed(b, false)
	listed(c, false)
	s.mustUpdate(t, `DELETE FROM member WHERE workspace_id = $1 AND user_id = $2`, w.ID, s.userID(t, a))
	if v := s.proofView(t, b, w.ID, p.ID); !v.MayApprove || v.OwnerName == "" {
		t.Fatalf("an admin after the owner left: %+v", v)
	}
	if v := s.proofView(t, c, w.ID, p.ID); v.MayApprove {
		t.Fatal("a member may approve")
	}
	listed(b, true)
	listed(c, false)
}

// The proof's owner names it, and no agent's title replaces that one.
func TestRenameProof(t *testing.T) {
	s := newServer(t)
	s.H.Shipped = pack.Shipped()
	a := s.signIn(t, "a@lab.org")
	w := s.workspace(t, a, "lab")
	b := s.member(t, a, w.ID, "b@lab.org", "admin")
	p, study := s.seedProof(t, a, w.ID, "Primes"), s.idleCard(t, a, w.ID, "A study")
	path := func(id string) string { return "/api/cards/" + id + "/properties" }
	for name, tc := range map[string]struct {
		id, tok string
		in      map[string]any
		want    int
	}{
		"empty":          {p.ID, a, map[string]any{"title": "  "}, 400},
		"NUL":            {p.ID, a, map[string]any{"title": "a\x00"}, 400},
		"too long":       {p.ID, a, map[string]any{"title": strings.Repeat("é", 201)}, 400},
		"with a project": {p.ID, a, map[string]any{"title": "x", "research_id": nil}, 400},
		"a colleague":    {p.ID, b, map[string]any{"title": "x"}, 403},
		"a study":        {study.ID, a, map[string]any{"title": "x"}, 400},
	} {
		if code := s.call(t, "PATCH", path(tc.id), tc.tok, w.ID, tc.in, nil); code != tc.want {
			t.Errorf("%s: %d, want %d", name, code, tc.want)
		}
	}
	// Even a name that repeats the one it had is the person's now.
	for _, title := range []string{"Primes", " Euclid "} {
		if code := s.call(t, "PATCH", path(p.ID), a, w.ID, map[string]any{"title": title}, nil); code != 200 {
			t.Fatalf("rename: %d", code)
		}
		if err := s.H.Store.InWorkspace(t.Context(), uuid.MustParse(w.ID), uuid.MustParse(s.userID(t, a)), func(tx *store.Tx) error {
			return tx.Q.GiveProofTitle(t.Context(), db.GiveProofTitleParams{WorkspaceID: tx.WS, CardID: uuid.MustParse(p.ID), Title: "An agent's"})
		}); err != nil {
			t.Fatal(err)
		}
		if v := s.proofView(t, a, w.ID, p.ID); v.Title != strings.TrimSpace(title) {
			t.Fatalf("%q became %q", title, v.Title)
		}
	}
}

func TestProofRunHistory(t *testing.T) {
	s := newServer(t)
	s.H.Shipped = pack.Shipped()
	s.H.Engine = nil
	a := s.signIn(t, "a@lab.org")
	w := s.workspace(t, a, "lab")
	p, study := s.seedProof(t, a, w.ID, "Primes"), s.idleCard(t, a, w.ID, "A study")
	agent := s.stagedAgent(t, a, w.ID, "proof")
	for i, id := range []string{p.ID, study.ID} {
		for round := 1; round <= 2; round++ {
			s.mustUpdate(t, `INSERT INTO agent_run (workspace_id, card_id, responsible_user_id, board_column, round, role, harness, prompt, status, agent_id, created_at)
				VALUES ($1, $2, $3, 'grounding', $4, 'agent', 'claude', 'p', 'queued', $5, now() + make_interval(secs => $6))`, w.ID, id, s.userID(t, a), round, agent, float64(i*10+round))
		}
	}
	type page struct {
		Items      []store.StudyRunRow
		NextCursor *string `json:"next_cursor"`
	}
	var first, second page
	if code := s.call(t, "GET", "/api/proofs/"+p.ID+"/runs?limit=1", a, w.ID, nil, &first); code != 200 || len(first.Items) != 1 || first.Items[0].CardID.String() != p.ID || first.Items[0].Round != 2 || first.NextCursor == nil {
		t.Fatalf("%d %+v", code, first)
	}
	if code := s.call(t, "GET", "/api/proofs/"+p.ID+"/runs?limit=1&cursor="+*first.NextCursor, a, w.ID, nil, &second); code != 200 || len(second.Items) != 1 || second.Items[0].Round != 1 || second.NextCursor != nil {
		t.Fatalf("%d %+v", code, second)
	}
	var detail studyRunDetail
	if code := s.call(t, "GET", "/api/proofs/"+p.ID+"/runs/grounding/1", a, w.ID, nil, &detail); code != 200 || detail.CardID.String() != p.ID || len(detail.Participants) != 1 {
		t.Fatalf("%d %+v", code, detail)
	}
	// A machine whose daemon doesn't know proofs: the run says so everywhere.
	if code := s.call(t, "POST", "/api/daemon/register", s.personalToken(t, a), "", map[string]any{"workspace_id": w.ID, "daemon_id": "mac", "device_name": "mac", "harnesses": []string{"claude"}}, nil); code != 200 {
		t.Fatal(code)
	}
	const update = "Update Lykeion on this machine"
	s.call(t, "GET", "/api/proofs/"+p.ID+"/runs/grounding/1", a, w.ID, nil, &detail)
	var runs []struct{ Waiting string }
	s.call(t, "GET", "/api/cards/"+p.ID+"/runs", a, w.ID, nil, &runs)
	if v := s.proofView(t, a, w.ID, p.ID); v.Waiting != update || v.Status != "waiting" || detail.Progress != update || len(runs) != 2 || runs[0].Waiting != update {
		t.Fatalf("%q %q %q %+v", v.Status, v.Waiting, detail.Progress, runs)
	}
	// The study routes know no proof, with or without files.
	output := uuid.NewString()
	s.mustUpdate(t, `INSERT INTO record (id, workspace_id, card_id, board_column, round, kind, role, key, body, blob_key, agent_run_id)
		SELECT $2, workspace_id, card_id, board_column, round, 'output', role, 'o1', '{"name":"a.txt"}', 'blob', id FROM agent_run WHERE card_id = $1 AND round = 1`, p.ID, output)
	if err := s.H.Blobs.Put(t.Context(), "blob", strings.NewReader("hi"), 2); err != nil {
		t.Fatal(err)
	}
	var preview struct{ Text string }
	if code := s.call(t, "GET", "/api/proofs/"+p.ID+"/runs/grounding/1/outputs/"+output, a, w.ID, nil, &preview); code != 200 || preview.Text != "hi" {
		t.Fatalf("preview: %d %+v", code, preview)
	}
	for _, path := range []string{"/api/study-runs/" + p.ID + "/grounding/1", "/api/study-runs/" + p.ID + "/grounding/1/outputs/" + output, "/api/mobile/study-runs/" + p.ID + "/grounding/1/steps"} {
		if code := s.call(t, "GET", path, a, w.ID, nil, nil); code != 404 {
			t.Errorf("%s: %d", path, code)
		}
	}
}

// Whichever way the engine is called, a proof's stages run its own lead alone:
// no Jev, auditor, score, reply or report, and no agent in Recheck.
func TestOnlyItsLeadRunsOnAProof(t *testing.T) {
	s := newServer(t)
	s.H.Shipped = pack.Shipped()
	s.H.Engine.Inline = true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("Jev was asked about a proof")
		w.WriteHeader(500)
	}))
	defer srv.Close()
	s.H.Engine.Jev = &jev.Client{BaseURL: srv.URL, Key: "k", Model: jev.Model}
	a := s.signIn(t, "a@lab.org")
	w := s.workspace(t, a, "lab")
	s.prover(t, a, w.ID, "mac", "darwin")
	code, v, e := s.newProof(t, a, w.ID, map[string]any{"asked": "x", "asked_in": "words"})
	if code != 201 {
		t.Fatalf("%d %s", code, e)
	}
	path, ws := "/api/cards/"+v.ID.String(), uuid.MustParse(w.ID)
	for i, column := range board.Stages {
		s.mustUpdate(t, `UPDATE card SET board_column = $2 WHERE id = $1`, v.ID, column)
		if code := s.call(t, "POST", path+"/comments", a, w.ID, map[string]string{"body": "Hello"}, nil); code != 201 {
			t.Fatalf("comment: %d", code)
		}
		if code := s.call(t, "PATCH", path+"/machine", a, w.ID, map[string]any{"machine": "mac"}, nil); code != 200 {
			t.Fatalf("machine: %d", code)
		}
		s.H.Engine.Kick(ws, v.ID)
		if err := s.H.Engine.Audit(t.Context(), ws, v.ID); err != nil {
			t.Fatal(err)
		}
		if err := s.H.Engine.Score(t.Context(), ws, v.ID); err != nil {
			t.Fatal(err)
		}
		if err := s.H.Engine.Tick(t.Context()); err != nil {
			t.Fatal(err)
		}
		if n := s.count(t, `SELECT count(*) FROM agent_run WHERE role = 'leader' AND kind = 'role'`); n != min(i+1, 3) {
			t.Fatalf("%s: %d lead runs", column, n)
		}
	}
	if n := s.count(t, `SELECT (SELECT count(*) FROM agent_run WHERE role <> 'leader' AND kind <> 'rerun') + (SELECT count(*) FROM record) + (SELECT count(*) FROM inbox_item) + (SELECT count(*) FROM report_build)`); n != 0 {
		t.Fatalf("%d other runs, records, Decisions or reports", n)
	}
	s.mustUpdate(t, `UPDATE card SET board_column = 'grounding' WHERE id = $1`, v.ID)
	if v := s.proofView(t, a, w.ID, v.ID.String()); v.Status != "background" && v.Status != "waiting" {
		t.Fatalf("status %q", v.Status)
	}
}

// Each card route that takes an id is right for a proof or says why not.
func TestCardRoutesOnAProof(t *testing.T) {
	s := newServer(t)
	s.H.Shipped = pack.Shipped()
	a := s.signIn(t, "a@lab.org")
	w := s.workspace(t, a, "lab")
	code, v, e := s.newProof(t, a, w.ID, map[string]any{"asked": "x", "asked_in": "words"})
	if code != 201 {
		t.Fatalf("%d %s", code, e)
	}
	study := s.idleCard(t, a, w.ID, "A study")
	path := "/api/cards/" + v.ID.String()
	s.mustUpdate(t, `UPDATE card SET state = 'blocked' WHERE id = $1`, v.ID)
	share := map[string]string{"source_kind": "study", "source_id": v.ID.String()}
	for _, tc := range []struct {
		method, path string
		in           any
		want         int
	}{
		{"PATCH", path + "/teams", map[string]string{"hypotheses": s.builtInID(t, w.ID, "proof")}, 409},
		{"POST", path + "/reopen", map[string]string{"guidance": "g"}, 409},
		{"POST", path + "/redo", map[string]string{"guidance": "g"}, 200},
		{"POST", path + "/redo", map[string]string{"guidance": "g"}, 409},
		{"GET", path + "/report", nil, 409},
		{"POST", path + "/paper", nil, 409},
		{"POST", path + "/pull-requests", map[string]string{"url": "https://github.com/o/r/pull/1"}, 400},
		{"PUT", "/api/shares", share, 409},
		{"POST", path + "/stop", map[string]any{"duplicate_of": study.Number}, 409},
		{"GET", path + "/review", nil, 200},
		{"GET", path + "/standing?column=grounding&round=1", nil, 200},
		{"GET", path + "/records", nil, 200},
		{"GET", path + "/events", nil, 200},
		{"GET", path + "/comments", nil, 200},
		{"GET", path + "/pull-requests", nil, 200},
		{"PUT", path + "/reactions", map[string]string{"emoji": "👍"}, 200},
		{"PATCH", path + "/properties", map[string]any{"new_project_name": "Numbers"}, 200},
		{"POST", path + "/attachments", map[string]any{"attachment_ids": []string{s.uploadData(t, a, w.ID, "n.txt", []byte("n"))}}, 200},
	} {
		var out json.RawMessage
		code := s.call(t, tc.method, tc.path, a, w.ID, tc.in, &out)
		var e struct{ Error string }
		_ = json.Unmarshal(out, &e)
		if code != tc.want || tc.want >= 400 && !strings.Contains(strings.ToLower(e.Error), "proof") {
			t.Errorf("%s %s: %d %q, want %d", tc.method, tc.path, code, e.Error, tc.want)
		}
	}
	// What an installed dashboard reads: a study's shape, with a kind it ignores.
	var c studyView
	if code := s.call(t, "GET", path, a, w.ID, nil, &c); code != 200 || c.Kind != "proof" || c.BoardColumn != "grounding" || len(c.Teams) != 3 || c.Teams["hypotheses"].Name != "Proof Team" || len(c.OffLabel) != 0 || c.HasReport || c.Report {
		t.Fatalf("%d %+v", code, c)
	}
	if code := s.call(t, "POST", path+"/stop", a, w.ID, map[string]string{"reason": "enough"}, nil); code != 200 {
		t.Fatalf("stop: %d", code)
	}
	if v := s.proofView(t, a, w.ID, v.ID.String()); v.Status != "stopped" {
		t.Fatalf("status %q", v.Status)
	}
	if code := s.call(t, "DELETE", path, a, w.ID, nil, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	if n := s.count(t, `SELECT count(*) FROM proof`); n != 0 {
		t.Fatalf("%d proofs left", n)
	}
}

func TestUsesNameProofs(t *testing.T) {
	s := newServer(t)
	s.H.Shipped = pack.Shipped()
	a := s.signIn(t, "a@lab.org")
	w := s.workspace(t, a, "lab")
	agent := s.stagedAgent(t, a, w.ID, "proof")
	if code, _, e := s.newProof(t, a, w.ID, map[string]any{"asked": "x", "asked_in": "words", "assignee": map[string]any{"type": "agent", "id": agent}}); code != 201 {
		t.Fatalf("%d %s", code, e)
	}
	if code, e := s.rename(t, a, w.ID, agent); code != 409 || !strings.HasPrefix(e, "Used by proof #1 (") {
		t.Fatalf("%d %q", code, e)
	}
	team := s.addedTeam(t, a, w.ID, "Provers", "proof")
	if code, _, e := s.newProof(t, a, w.ID, map[string]any{"asked": "x", "asked_in": "words", "assignee": map[string]any{"type": "team", "teams": map[string]string{"proof": team}}}); code != 201 {
		t.Fatalf("%d %s", code, e)
	}
	if code, e := s.saveSkills(t, a, w.ID, team); code != 409 || e != "Used by 1 proof. It can change once they finish or their owners delete them." {
		t.Fatalf("%d %q", code, e)
	}
}

// An agent's search for a skill goes to Jev in a study, never in a proof.
func TestAProofRoutesToolsWithoutJev(t *testing.T) {
	l := newAgentLab(t)
	j, asked := noulJev(t, 0.9)
	l.s.H.Engine.Jev = j
	importRoutingSkill(t, l, "imported-method", []byte{1})
	route := func(token string) {
		t.Helper()
		if code := l.s.call(t, "POST", "/api/role/tools", token, "", map[string]any{"need": "use the imported method"}, nil); code != 200 {
			t.Fatalf("route: %d", code)
		}
	}
	route(l.claim(t).token)
	before := len(asked())
	if before == 0 {
		t.Fatal("a study's search didn't reach Jev")
	}

	var prover struct{ ID string }
	if code := l.s.call(t, "POST", "/api/agents", l.jwt, l.ws, map[string]any{"stage": "proof", "name": "Noether", "harness": "claude", "visibility": "private"}, &prover); code != 201 {
		t.Fatalf("agent: %d", code)
	}
	code, v, e := l.s.newProof(t, l.jwt, l.ws, map[string]any{"asked": "x", "asked_in": "words", "assignee": map[string]string{"type": "agent", "id": prover.ID}})
	if code != 201 {
		t.Fatalf("%d %s", code, e)
	}
	l.s.queue(t, l.ws, v.ID.String(), l.s.userID(t, l.jwt), "claude")
	ref := map[string]any{"workspace_id": l.ws, "runtime_id": l.rts}
	var claims []struct {
		AgentRun struct {
			ID      string
			Attempt int32
		} `json:"agent_run"`
		Token string
	}
	if code := l.s.call(t, "POST", "/api/daemon/agent-runs/claim?proofs=proof-v1", l.personal, "", map[string]any{"runtimes": []any{ref}, "slots": 1}, &claims); code != 200 || len(claims) != 1 {
		t.Fatalf("claim: %d %+v", code, claims)
	}
	ref["attempt"] = claims[0].AgentRun.Attempt
	if code := l.s.call(t, "POST", "/api/daemon/agent-runs/"+claims[0].AgentRun.ID+"/start", l.personal, "", ref, nil); code != 204 {
		t.Fatalf("start: %d", code)
	}
	route(claims[0].Token)
	if n := len(asked()); n != before {
		t.Fatalf("a proof asked Jev %d questions", n-before)
	}
}

// What the dashboard says before a proof is deleted: its runs and messages go,
// and a study keeps the files that were added to it, even the same bytes.
func TestADeletedProofLeavesAStudysFiles(t *testing.T) {
	s := newServer(t)
	s.H.Shipped = pack.Shipped()
	a := s.signIn(t, "a@lab.org")
	w := s.workspace(t, a, "lab")
	data := []byte("theorem x : True := trivial\n")
	code, v, e := s.newProof(t, a, w.ID, map[string]any{"asked": "x", "asked_in": "words", "attachment_ids": []string{s.uploadData(t, a, w.ID, "p.lean", data)}})
	if code != 201 {
		t.Fatalf("%d %s", code, e)
	}
	study, file := s.idleCard(t, a, w.ID, "A study"), s.uploadData(t, a, w.ID, "p.lean", data)
	if code := s.call(t, "POST", "/api/cards/"+study.ID+"/attachments", a, w.ID, map[string]any{"attachment_ids": []string{file}}, nil); code != 200 {
		t.Fatalf("attach: %d", code)
	}
	path := "/api/cards/" + v.ID.String()
	if code := s.call(t, "POST", path+"/comments", a, w.ID, map[string]string{"body": "Try induction."}, nil); code != 201 {
		t.Fatalf("comment: %d", code)
	}
	left := func(table string) int {
		return s.count(t, `SELECT count(*) FROM `+table+` WHERE card_id = $1`, v.ID)
	}
	tables := []string{"proof", "agent_run", "comment", "attachment"}
	for _, table := range tables {
		if left(table) == 0 {
			t.Fatalf("no %s to delete", table)
		}
	}
	if code := s.call(t, "DELETE", path, a, w.ID, nil, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	for _, table := range tables {
		if n := left(table); n != 0 {
			t.Errorf("%d %s left", n, table)
		}
	}
	req, _ := http.NewRequest("GET", s.URL+"/api/cards/"+study.ID+"/attachments/"+file, nil)
	req.Header.Set("Authorization", "Bearer "+a)
	req.Header.Set("X-Workspace-ID", w.ID)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if got, err := io.ReadAll(resp.Body); err != nil || resp.StatusCode != 200 || string(got) != string(data) {
		t.Fatalf("the study's file: %d %q %v", resp.StatusCode, got, err)
	}
}

func TestAProofListsTheFilesAttachedWhenItWasCreated(t *testing.T) {
	s := newServer(t)
	s.H.Shipped = pack.Shipped()
	a := s.signIn(t, "a@lab.org")
	w := s.workspace(t, a, "lab")
	pdf := s.uploadData(t, a, w.ID, "remark.pdf", []byte("%PDF-1.4 remark"))
	notes := s.uploadData(t, a, w.ID, "notes.txt", []byte("notes"))
	var created json.RawMessage
	if code := s.call(t, "POST", "/api/proofs", a, w.ID, map[string]any{"asked": "Are there infinitely many primes?", "asked_in": "words",
		"attachment_ids": []string{pdf, notes}}, &created); code != 201 {
		t.Fatalf("create: %d %s", code, created)
	}
	var v proof.View
	if err := json.Unmarshal(created, &v); err != nil {
		t.Fatal(err)
	}
	check := func(name string, got []proof.Attachment) {
		t.Helper()
		if len(got) != 2 {
			t.Fatalf("%s: %+v", name, got)
		}
		byID := map[string]proof.Attachment{}
		for _, f := range got {
			byID[f.ID.String()] = f
		}
		if f := byID[pdf]; f.Name != "remark.pdf" || f.SizeBytes != int64(len("%PDF-1.4 remark")) || f.ContentType != "application/pdf" {
			t.Errorf("%s: remark.pdf listed as %+v", name, f)
		}
		if f := byID[notes]; f.Name != "notes.txt" || f.SizeBytes != 5 || f.ContentType != "text/plain" {
			t.Errorf("%s: notes.txt listed as %+v", name, f)
		}
	}
	check("creating", v.Attachments)
	id := v.ID.String()
	check("reading", s.proofView(t, a, w.ID, id).Attachments)

	resp, body := s.download(t, a, w.ID, id, pdf)
	if resp.StatusCode != 200 || string(body) != "%PDF-1.4 remark" {
		t.Fatalf("download %d %q", resp.StatusCode, body)
	}

	// A proof without files lists none, as an empty list.
	code, plain, e := s.newProof(t, a, w.ID, map[string]any{"asked": "x", "asked_in": "words"})
	if code != 201 {
		t.Fatalf("%d %s", code, e)
	}
	var raw map[string]json.RawMessage
	s.call(t, "GET", "/api/proofs/"+plain.ID.String(), a, w.ID, nil, &raw)
	if string(raw["attachments"]) != "[]" {
		t.Fatalf("no files should be an empty list: %s", raw["attachments"])
	}

	// Another workspace's proof, and so its files, is not found.
	outsider := s.signIn(t, "x@else.org")
	other := s.workspace(t, outsider, "other")
	for _, ws := range []string{other.ID, w.ID} {
		if code := s.call(t, "GET", "/api/proofs/"+id, outsider, ws, nil, nil); code != 404 {
			t.Errorf("outsider reading under %s: %d", ws, code)
		}
		if resp, _ := s.download(t, outsider, ws, id, pdf); resp.StatusCode != 404 {
			t.Errorf("outsider downloading under %s: %d", ws, resp.StatusCode)
		}
	}
}
