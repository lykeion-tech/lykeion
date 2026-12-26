package handler

import (
	"encoding/json"
	"maps"
	"strings"
	"testing"

	"github.com/google/uuid"

	"lykeion/server/internal/board"
	"lykeion/server/internal/flow"
	"lykeion/server/internal/pack"
	"lykeion/server/internal/proof"
	"lykeion/server/internal/records"
	"lykeion/server/internal/service"
	"lykeion/server/internal/store"
)

// proofLab is a machine that works a proof's runs.
type proofLab struct {
	s             *server
	jwt, ws, card string
	personal      string
	ref           service.RuntimeRef
}

type proofClaim struct {
	AgentRun struct {
		ID      string
		Attempt int32
	} `json:"agent_run"`
	Token     string
	CallToken string          `json:"call_token"`
	Proof     json.RawMessage `json:"proof"`
}

func newProofLab(t *testing.T) *proofLab {
	t.Helper()
	s := newServer(t)
	s.H.Shipped, s.H.Engine = pack.Shipped(), nil
	l := &proofLab{s: s, jwt: s.signIn(t, "pi@lab.org")}
	l.ws = s.workspace(t, l.jwt, "lab").ID
	l.ref = s.prover(t, l.jwt, l.ws, "mac", "darwin")
	l.personal = s.personalToken(t, l.jwt)
	l.card = s.seedProof(t, l.jwt, l.ws, "Primes").ID
	return l
}

// claim queues a run of the card in column, claims it and starts it.
func (l *proofLab) claim(t *testing.T, card, column string) proofClaim {
	t.Helper()
	owner := uuid.MustParse(l.s.userID(t, l.jwt))
	if _, err := l.s.Env.Owner.Exec(t.Context(), `UPDATE agent_run SET status = 'completed' WHERE status = 'running'`); err != nil {
		t.Fatal(err)
	}
	if err := l.s.H.Store.InWorkspace(t.Context(), uuid.MustParse(l.ws), owner, func(tx *store.Tx) error {
		_, err := l.s.H.AgentRuns.Enqueue(t.Context(), tx, owner, service.NewAgentRun{Card: uuid.MustParse(card), Column: column, Round: 2, Role: "leader", Harness: "claude", Prompt: "p"})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	var claims []proofClaim
	if code := l.s.call(t, "POST", "/api/daemon/agent-runs/claim?proofs=proof-v1", l.personal, "", map[string]any{"runtimes": []any{l.ref}, "slots": 1}, &claims); code != 200 || len(claims) != 1 {
		t.Fatalf("claim: %d, %d runs", code, len(claims))
	}
	ref := map[string]any{"workspace_id": l.ws, "runtime_id": l.ref.RuntimeID, "attempt": claims[0].AgentRun.Attempt}
	if code := l.s.call(t, "POST", "/api/daemon/agent-runs/"+claims[0].AgentRun.ID+"/start", l.personal, "", ref, nil); code != 204 {
		t.Fatalf("start: %d", code)
	}
	return claims[0]
}

func (l *proofLab) approve(t *testing.T, statement, check string) {
	t.Helper()
	l.s.mustUpdate(t, `UPDATE proof SET statement = $2, statement_sha256 = $3, statement_check = $4, approved_at = now() WHERE card_id = $1`, l.card, statement, records.StatementSHA256(statement), check)
}

func (l *proofLab) post(t *testing.T, token string, body any) (int, string, string) {
	t.Helper()
	var out struct{ Key, Error string }
	code := l.s.call(t, "POST", "/api/role/proof-checks", token, "", body, &out)
	return code, out.Key, out.Error
}

const checkedStatement = "/-- Primes go on. -/\ndef Statement : Prop := True\n"

func statementCheck() records.ProofCheck {
	return records.ProofCheck{Tool: "check_statement", Statement: checkedStatement, StatementSHA256: records.StatementSHA256(checkedStatement), Examples: "import Statement\n", Accepted: true,
		Entries: []records.ProofEntry{{Kind: "def", Name: "Statement", Doc: "Primes go on.", Source: "/-- Primes go on. -/\ndef Statement : Prop := True"}}, ExampleEntries: []records.ProofEntry{{Kind: "import", Source: "import Statement"}},
		LeanVersion: proof.Default.LeanVersion, MathlibCommit: proof.Default.MathlibCommit}
}

func proofCheck() records.ProofCheck {
	return records.ProofCheck{Tool: "check_proof", Statement: checkedStatement, StatementSHA256: records.StatementSHA256(checkedStatement), Solution: "import Statement\n", Accepted: true, Finished: "proved",
		Steps: []records.ProofStep{{Key: "a", Name: "a", Done: true}}, LeanVersion: proof.Default.LeanVersion, MathlibCommit: proof.Default.MathlibCommit}
}

func TestProofCheckRecord(t *testing.T) {
	l := newProofLab(t)
	run := l.claim(t, l.card, board.Hypotheses)
	if code, key, e := l.post(t, run.CallToken, statementCheck()); code != 201 || key != "check:1" {
		t.Fatalf("%d %q %s", code, key, e)
	}
	refused := statementCheck()
	refused.Accepted, refused.Entries, refused.Messages = false, nil, "Statement.lean:2:0: error: no\x00"
	if code, key, e := l.post(t, run.CallToken, refused); code != 201 || key != "check:2" {
		t.Fatalf("a refused check: %d %q %s", code, key, e)
	}
	v := l.s.proofView(t, l.jwt, l.ws, l.card)
	if v.Check == nil || v.Check.Key != "check:2" || v.Check.Accepted || v.Check.Messages != "Statement.lean:2:0: error: no\ufffd" {
		t.Fatalf("%+v", v.Check)
	}
	if n := l.s.count(t, `SELECT count(*) FROM record WHERE card_id = $1 AND kind = 'proof_check' AND board_column = 'hypotheses' AND round = 2 AND role = 'leader' AND agent_run_id = $2`, l.card, run.AgentRun.ID); n != 2 {
		t.Fatalf("%d records of the run", n)
	}

	// The agent's own token posts nothing, nor does a person's.
	if code, _, _ := l.post(t, run.Token, statementCheck()); code != 403 {
		t.Errorf("an agent's own token: %d", code)
	}
	for _, kind := range []string{"proof_check", "proof_approval", "proof_recheck"} {
		if code := l.s.call(t, "POST", "/api/role/records", run.Token, "", map[string]any{"kind": kind, "body": statementCheck()}, nil); code != 400 {
			t.Errorf("an agent's own %s record: %d", kind, code)
		}
	}
	if code, _, _ := l.post(t, l.personal, statementCheck()); code != 401 {
		t.Errorf("a person's token: %d", code)
	}

	refuse := func(token string, good records.ProofCheck, cases map[string]struct {
		change map[string]any
		want   string
	}) {
		t.Helper()
		b, _ := json.Marshal(good)
		for name, tc := range cases {
			body := map[string]any{}
			if err := json.Unmarshal(b, &body); err != nil {
				t.Fatal(err)
			}
			maps.Copy(body, tc.change)
			if s, ok := tc.change["statement"].(string); ok && tc.change["statement_sha256"] == nil {
				body["statement_sha256"] = records.StatementSHA256(s)
			}
			if code, _, e := l.post(t, token, body); code != 400 && code != 409 || !strings.Contains(e, tc.want) {
				t.Errorf("%s: %d %q, want %q", name, code, e, tc.want)
			}
		}
	}
	type cases = map[string]struct {
		change map[string]any
		want   string
	}
	big := strings.Repeat("a", 256<<10+1)
	refuse(run.CallToken, statementCheck(), cases{
		"another tool":     {map[string]any{"tool": "check_lean"}, "tool"},
		"wrong hash":       {map[string]any{"statement_sha256": records.StatementSHA256("other")}, "statement_sha256"},
		"wrong Lean":       {map[string]any{"lean_version": "leanprover/lean4:v4.36.0"}, "Lean"},
		"wrong Mathlib":    {map[string]any{"mathlib_commit": proofCommit}, "Mathlib"},
		"long statement":   {map[string]any{"statement": big}, "256 KiB"},
		"long examples":    {map[string]any{"examples": big}, "256 KiB"},
		"no statement":     {map[string]any{"statement": ""}, "statement"},
		"no examples":      {map[string]any{"examples": ""}, "examples"},
		"a solution":       {map[string]any{"solution": "x"}, "solution"},
		"a result":         {map[string]any{"finished": "proved"}, "solution"},
		"accepts nothing":  {map[string]any{"entries": []any{}}, "entries"},
		"hides a line":     {map[string]any{"statement": "variable (n : ℕ)\n" + checkedStatement}, "entries"},
		"other examples":   {map[string]any{"examples": "import Statement\nexample : 1 = 2 := rfl\n"}, "entries"},
		"an unknown field": {map[string]any{"verdict": "x"}, "verdict"},
		"NUL":              {map[string]any{"statement": "a\x00"}, "NUL"},
	})
	if code, _, e := l.post(t, run.CallToken, proofCheck()); code != 400 || !strings.Contains(e, "Proof stage") {
		t.Errorf("a proof check in Statement: %d %s", code, e)
	}

	l.approve(t, checkedStatement, "check:1")
	run = l.claim(t, l.card, board.Experimentation)
	if code, _, e := l.post(t, run.CallToken, statementCheck()); code != 400 || !strings.Contains(e, "Background and Statement") {
		t.Errorf("a statement check in Proof: %d %s", code, e)
	}
	if code, key, e := l.post(t, run.CallToken, proofCheck()); code != 201 || key != "check:3" {
		t.Fatalf("%d %q %s", code, key, e)
	}
	many := make([]records.ProofStep, 1001)
	refuse(run.CallToken, proofCheck(), cases{
		"not the approved text": {map[string]any{"statement": "def Statement : Prop := False\n"}, "approved"},
		"long solution":         {map[string]any{"solution": big}, "256 KiB"},
		"no solution":           {map[string]any{"solution": ""}, "solution"},
		"examples":              {map[string]any{"examples": "x"}, "solution"},
		"unknown result":        {map[string]any{"finished": "maybe"}, "finished"},
		"accepts no result":     {map[string]any{"finished": ""}, "finished"},
		"too many steps":        {map[string]any{"steps": many}, "1,000"},
		"too large":             {map[string]any{"messages": strings.Repeat("a", 9<<20)}, "8 MiB"},
	})
	if v := l.s.proofView(t, l.jwt, l.ws, l.card); len(v.Steps) != 1 {
		t.Fatalf("%+v", v.Steps)
	}
	run = l.claim(t, l.card, board.Validation)
	if code, _, _ := l.post(t, run.CallToken, proofCheck()); code != 400 {
		t.Errorf("a check in Recheck: %d", code)
	}
	run = l.claim(t, l.s.idleCard(t, l.jwt, l.ws, "a study").ID, board.Hypotheses)
	if code, _, e := l.post(t, run.CallToken, statementCheck()); code != 409 || !strings.Contains(e, "proof") {
		t.Errorf("a study: %d %s", code, e)
	}
	if string(run.Proof) != "" {
		t.Errorf("a study's claim: %s", run.Proof)
	}
	if n := l.s.count(t, `SELECT count(*) FROM record WHERE kind = 'proof_check'`); n != 3 {
		t.Errorf("%d checks recorded, want 3", n)
	}
}

func TestProofClaimCarriesTheLatestChecks(t *testing.T) {
	l := newProofLab(t)
	want := func(when, column, statement, examples, solution, messages string) proofClaim {
		t.Helper()
		run := l.claim(t, l.card, column)
		b, _ := json.Marshal(service.ClaimedProof{LeanVersion: proof.Default.LeanVersion, MathlibRevision: proof.Default.MathlibRevision, MathlibCommit: proof.Default.MathlibCommit,
			Statement: statement, Examples: examples, Solution: solution, Messages: messages})
		if string(run.Proof) != string(b) {
			t.Fatalf("%s: %s, want %s", when, run.Proof, b)
		}
		return run
	}
	run := want("nothing checked", board.Grounding, "", "", "", "")
	check := func(c records.ProofCheck) {
		t.Helper()
		if code, _, e := l.post(t, run.CallToken, c); code != 201 {
			t.Fatalf("%d %s", code, e)
		}
	}
	first := statementCheck()
	first.Messages = "fine"
	check(first)
	draft := statementCheck()
	draft.Statement, draft.Examples, draft.Accepted, draft.Messages = "draft", "draft examples", false, "no"
	draft.StatementSHA256 = records.StatementSHA256("draft")
	draft.Entries, draft.ExampleEntries = nil, nil
	check(draft)
	want("a refused draft", board.Hypotheses, "draft", "draft examples", "", "no")

	// A record that can't be read stops no claim, and leaves the one before it.
	l.s.proofRecord(t, l.ws, l.card, "hypotheses", "proof_check", map[string]any{"statement": 5, "steps": "x"})
	run = want("an unreadable record", board.Hypotheses, "draft", "draft examples", "", "no")

	// Once approved, only what was checked with the approved text counts, and
	// the examples are those approved with it.
	later := statementCheck()
	later.Examples, later.ExampleEntries, later.Accepted = "refused examples", nil, false
	check(later)
	l.approve(t, checkedStatement, "check:1")
	run = want("approved", board.Experimentation, checkedStatement, "import Statement\n", "", "")
	open := proofCheck()
	open.Accepted, open.Finished, open.Solution, open.Messages = false, "", "open", "⊢ False"
	check(proofCheck())
	check(open)
	want("a round later", board.Experimentation, checkedStatement, "import Statement\n", "open", "⊢ False")
	other := "def Statement : Prop := False\n"
	l.approve(t, other, "check:9")
	want("another statement", board.Experimentation, other, "", "", "")
}

// Only the person's daemon reports a recheck, over the whole way from a claim
// to a proved proof; an agent's tokens and other routes never can.
func TestProofRecheckRoute(t *testing.T) {
	l := newProofLab(t)
	run := l.claim(t, l.card, board.Experimentation)
	l.approve(t, checkedStatement, "check:0")
	_, key, _ := l.post(t, run.CallToken, proofCheck())
	l.s.mustUpdate(t, `INSERT INTO record (workspace_id, card_id, board_column, round, kind, role, key, body, agent_run_id)
		SELECT workspace_id, card_id, board_column, round, 'hand_in', role, 'handed', jsonb_build_object('hand_in', jsonb_build_object('status', 'done', 'check', $2::text)), id FROM agent_run WHERE id = $1`, run.AgentRun.ID, key)
	l.s.mustUpdate(t, `UPDATE agent_run SET status = 'completed' WHERE id = $1`, run.AgentRun.ID)
	l.s.mustUpdate(t, `UPDATE card SET board_column = 'validation', round = 9, state = 'working', block_kind = '', flag = '' WHERE id = $1`, l.card)
	l.s.H.Engine = &flow.Engine{Store: l.s.H.Store, AgentRuns: l.s.H.AgentRuns, Inline: true}
	l.s.H.Engine.Kick(uuid.MustParse(l.ws), uuid.MustParse(l.card))

	var claims []struct {
		AgentRun struct {
			ID      string
			Attempt int32
		} `json:"agent_run"`
		Token        string
		CallToken    string                       `json:"call_token"`
		ProofRecheck *service.ClaimedProofRecheck `json:"proof_recheck"`
	}
	if code := l.s.call(t, "POST", "/api/daemon/agent-runs/claim?proofs=proof-v1", l.personal, "", map[string]any{"runtimes": []any{l.ref}, "slots": 1}, &claims); code != 200 || len(claims) != 1 || claims[0].ProofRecheck == nil || claims[0].ProofRecheck.Statement != checkedStatement {
		t.Fatalf("claim: %d %+v", code, claims)
	}
	c := claims[0]
	ref := map[string]any{"workspace_id": l.ws, "runtime_id": l.ref.RuntimeID, "attempt": c.AgentRun.Attempt}
	if code := l.s.call(t, "POST", "/api/daemon/agent-runs/"+c.AgentRun.ID+"/start", l.personal, "", ref, nil); code != 204 {
		t.Fatalf("start: %d", code)
	}
	body := map[string]any{"verdict": "accepted", "used": []string{"a"}, "statement_sha256": records.StatementSHA256(checkedStatement), "solution_sha256": records.StatementSHA256(proofCheck().Solution)}
	maps.Copy(body, ref)
	route := "/api/daemon/proof-rechecks/" + c.AgentRun.ID + "/result"
	for name, token := range map[string]string{"the prover's": run.Token, "the prover's calls": run.CallToken, "the recheck's": c.Token, "the recheck's calls": c.CallToken, "a session": l.jwt, "none": ""} {
		if code := l.s.call(t, "POST", route, token, "", body, nil); code != 401 && code != 403 {
			t.Errorf("%s token: %d", name, code)
		}
	}
	with := func(k string, v any) map[string]any {
		b := maps.Clone(body)
		b[k] = v
		return b
	}
	for name, tc := range map[string]struct {
		route string
		body  map[string]any
		want  int
	}{
		"no attempt":        {route, with("attempt", 0), 400},
		"no such verdict":   {route, with("verdict", "proved"), 400},
		"another attempt":   {route, with("attempt", 7), 409},
		"another statement": {route, with("statement_sha256", "x"), 409},
		"another run":       {"/api/daemon/proof-rechecks/" + run.AgentRun.ID + "/result", body, 404},
		"no run":            {"/api/daemon/proof-rechecks/x/result", body, 404},
		"a study's route":   {"/api/daemon/reruns/" + c.AgentRun.ID + "/result", ref, 404},
	} {
		if code := l.s.call(t, "POST", tc.route, l.personal, "", tc.body, nil); code != tc.want {
			t.Errorf("%s: %d, want %d", name, code, tc.want)
		}
	}
	if v := l.s.proofView(t, l.jwt, l.ws, l.card); v.Status != "rechecking" || v.Recheck != nil {
		t.Fatalf("%s %+v", v.Status, v.Recheck)
	}
	if code := l.s.call(t, "POST", route, l.personal, "", body, nil); code != 200 {
		t.Fatalf("result: %d", code)
	}
	if code := l.s.call(t, "POST", route, l.personal, "", body, nil); code != 409 {
		t.Fatalf("a second result: %d", code)
	}
	for path, in := range map[string]any{"/stop": map[string]any{"reason": "x"}, "/redo": map[string]any{"guidance": "x"}, "/reopen": map[string]any{"guidance": "x"}} {
		if code := l.s.call(t, "POST", "/api/cards/"+l.card+path, l.jwt, l.ws, in, nil); code != 409 {
			t.Errorf("%s after the result: %d", path, code)
		}
	}
	if code := l.s.call(t, "POST", "/api/proofs/"+l.card+"/statement/change", l.jwt, l.ws, map[string]any{"guidance": "x"}, nil); code != 409 {
		t.Errorf("another statement after the result: %d", code)
	}
	if v := l.s.proofView(t, l.jwt, l.ws, l.card); v.Status != "proved" || v.Recheck == nil || v.Recheck.Verdict != "accepted" || len(v.Steps) != 1 || !v.Steps[0].Used {
		t.Fatalf("%s %+v %+v", v.Status, v.Recheck, v.Steps)
	}
}
