package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"lykeion/server/internal/apiclient"
	"lykeion/server/internal/board"
	"lykeion/server/internal/daemon/envs"
	"lykeion/server/internal/records"
	"lykeion/server/internal/service"
	"lykeion/server/pkg/agent"
)

// provingDoor is a door of a proof's run whose lake is script, with the three
// files saved in its working folder.
func provingDoor(t *testing.T, tool, script string, setup func(*Door)) (*Door, *lykeion) {
	t.Helper()
	study, pair := fakeLeanStudy(t, script)
	l, dir := newLykeion(t), t.TempDir()
	for name, text := range map[string]string{"Statement.lean": proofStatement, "Examples.lean": proofExamples, "Solution.lean": proofSolution} {
		must(t, os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600))
	}
	return newRunDoor(t, l, dir, func(d *Door) {
		d.Study, d.Proof = study, &proofWork{tool: tool, pair: pair, statement: proofStatement}
		d.wrap = stubSandbox(&sandboxed{})
		if setup != nil {
			setup(d)
		}
	}), l
}

func (l *lykeion) posted() []map[string]any {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.checks)
}

var statementFiles = map[string]any{"statement": "Statement.lean", "examples": "Examples.lean", "close_theorems": []string{"Nat.le_refl"}}

func TestCheckStatementTool(t *testing.T) {
	lake := statementLake(t)
	report := func(close, unknown string) proofLake {
		return lake.with(reportsProof, "echo "+shq(`{"prop":true,"axioms":[],"namespaces":[],"close":[`+close+`],"unknown":[`+unknown+`]}`))
	}
	found := report(`{"name":"Nat.le_refl","statement":"∀ (n : ℕ), n ≤ n"}`, "")
	for name, c := range map[string]struct {
		lake     proofLake
		accepted bool
		says     []string
	}{
		"accepted":        {found, true, []string{"Accepted.", "Examples that passed: one\n", "Nat.le_refl : ∀ (n : ℕ), n ≤ n", "What is left: the owner's approval."}},
		"refused":         {found.with(buildOf("Examples", ""), "echo 'Examples.lean:4:0: error: no'; exit 1"), false, []string{"Refused.", "Examples.lean was refused.", "Examples.lean:4:0: error: no"}},
		"unknown theorem": {report("", `"Nat.le_refl"`), false, []string{"Refused.", "Nat.le_refl is not a theorem of the Mathlib modules that Examples.lean imports."}},
		// The file is at fault: no machine could replay it.
		"string literal": {found.with(checks, ranJudge+"echo \"error: unknown constant 'String.ofList'\" >&2; exit 1"), false, []string{"Refused.", "string", "another way"}},
		"long messages":  {found.with(buildOf("Examples", ""), "echo 'Examples.lean:4:0: error: no'; yes | head -c 100000; exit 1"), false, []string{"Examples.lean:4:0: error: no", "[The rest was cut.]"}},
	} {
		t.Run(name, func(t *testing.T) {
			d, l := provingDoor(t, "check_statement", c.lake.script(), nil)
			got, err := useTool(t, d, "check_statement", statementFiles)
			must(t, err)
			if !strings.HasPrefix(got, "check:1\n") || len(got) > maxProofAnswer+100 {
				t.Fatalf("%d bytes: %.300q", len(got), got)
			}
			for _, want := range c.says {
				if !strings.Contains(got, want) {
					t.Errorf("%.2000q lacks %q", got, want)
				}
			}
			posts := l.posted()
			if len(posts) != 1 {
				t.Fatalf("%d checks posted", len(posts))
			}
			if p := posts[0]; p["tool"] != "check_statement" || p["statement"] != proofStatement || p["examples"] != proofExamples || p["accepted"] != c.accepted ||
				p["statement_sha256"] != records.StatementSHA256(proofStatement) || p["lean_version"] != "leanprover/lean4:v4.35.0" || p["mathlib_commit"] != strings.Repeat("a", 40) ||
				!c.accepted && p["messages"] == nil {
				t.Fatalf("%v", p)
			}
		})
	}
}

// What a check says when it could not be made is never read as a fault in the
// file, and nothing is recorded.
func TestProofToolsMachineProblems(t *testing.T) {
	statement, solution := statementLake(t), solutionLake("", "proved", "[]")
	for name, c := range map[string]struct {
		tool, script, want string
		setup              func(*Door)
	}{
		"killed":     {"check_statement", statement.with(parsesStatement, "exit 137").script(), "says nothing about your files", nil},
		"full disk":  {"check_proof", solution.with(buildOf("Solution", "--json "), "echo 'no space left on device'; exit 1").script(), "says nothing about your files", nil},
		"time":       {"check_proof", solution.with(buildOf("Solution", "--json "), "sleep 60").script(), "The check ran out of time on this machine.", func(d *Door) { d.LeanTimeout = time.Second }},
		"no sandbox": {"check_proof", solution.script(), "says nothing about your files", func(d *Door) { d.SandboxErr = errors.New("broken") }},
	} {
		t.Run(name, func(t *testing.T) {
			d, l := provingDoor(t, c.tool, c.script, c.setup)
			args := statementFiles
			if c.tool == "check_proof" {
				args = map[string]any{"solution": "Solution.lean"}
			}
			if got, err := useTool(t, d, c.tool, args); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("%q %v", got, err)
			}
			if p := l.posted(); len(p) != 0 {
				t.Errorf("posted %v", p)
			}
		})
	}
	d, l := provingDoor(t, "check_proof", solution.script(), nil)
	l.mu.Lock()
	l.failRuns = true
	l.mu.Unlock()
	if got, err := useTool(t, d, "check_proof", map[string]any{"solution": "Solution.lean"}); err == nil || !strings.Contains(err.Error(), "could not be recorded") {
		t.Errorf("unrecorded: %q %v", got, err)
	}
}

// The lake refuses any other statement than the claimed one.
func TestCheckProofToolIgnoresAnEditedStatement(t *testing.T) {
	d, l := provingDoor(t, "check_proof", solutionLake("", "disproved", "[]", `{"key":"nine","name":"nine","doc":"A.","first":2,"last":5,"done":true}`).script(), nil)
	must(t, os.WriteFile(filepath.Join(d.Child().Dir, "Statement.lean"), []byte("def Statement : Prop := True\n"), 0o600))
	got, err := useTool(t, d, "check_proof", map[string]any{"solution": "Solution.lean"})
	must(t, err)
	if !strings.HasPrefix(got, "check:1\nAccepted. Lykeion.result disproves the approved statement") || !strings.Contains(got, "Finished steps (1 of 1): nine") {
		t.Fatalf("%q", got)
	}
	if p := l.posted(); len(p) != 1 || p[0]["statement"] != proofStatement || p[0]["solution"] != proofSolution || p[0]["finished"] != "disproved" || p[0]["accepted"] != true {
		t.Fatalf("%v", p)
	}
}

func TestCheckProofToolSaysWhatIsLeft(t *testing.T) {
	d, l := provingDoor(t, "check_proof", solutionLake(`{"severity":"information","pos":{"line":4,"column":2},"data":"⊢ ¬9 < 9","fileName":"Solution.lean"}`, "disproved", `["sorryAx"]`,
		`{"key":"small","name":"small","doc":"A.","first":1,"last":1,"done":true}`, `{"key":"nine","name":"nine","doc":"B.","first":2,"last":5,"done":false}`).script(), nil)
	got, err := useTool(t, d, "check_proof", map[string]any{"solution": "Solution.lean"})
	must(t, err)
	want := "check:1\nNot finished: the file builds, but it doesn't settle the approved statement yet.\nFinished steps (1 of 2): small\nStill open: nine\n" +
		"[Messages]\nLykeion.result is unfinished: it uses sorry.\nSolution.lean:4:2: ⊢ ¬9 < 9\n"
	if got != want {
		t.Fatalf("%q\nwant %q", got, want)
	}
	if p := l.posted(); len(p) != 1 || p[0]["accepted"] != false || p[0]["finished"] != nil {
		t.Fatalf("%v", p)
	}
	// A file that doesn't build has no steps to count.
	d, _ = provingDoor(t, "check_proof", solutionLake("", "", "[]").with(buildOf("Solution", "--json "), `echo '{"severity":"error","pos":{"line":4,"column":2},"data":"no","fileName":"Solution.lean"}'; exit 1`).script(), nil)
	if got, err := useTool(t, d, "check_proof", map[string]any{"solution": "Solution.lean"}); err != nil || got != "check:1\nRefused. Fix what is named here and check again.\n[Messages]\nLean could not build this file.\nSolution.lean:4:2: error: no\n" {
		t.Fatalf("%q %v", got, err)
	}
}

func TestProofToolsRefuseOtherFiles(t *testing.T) {
	d, l := provingDoor(t, "check_statement", "exit 9", nil)
	dir := d.Child().Dir
	outside := filepath.Join(t.TempDir(), "x.lean")
	must(t, os.WriteFile(outside, []byte(source), 0o600))
	must(t, os.Symlink(outside, filepath.Join(dir, "link.lean")))
	for name, text := range map[string]string{"a.py": source, "big.lean": strings.Repeat("x", 256<<10+1), "empty.lean": " \n", "nul.lean": "a\x00", "latin.lean": "\xe9"} {
		must(t, os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600))
	}
	for path, want := range map[string]string{"a.py": ".lean", "link.lean": "not inside your working folder", outside: "not inside your working folder", "../x.lean": "not inside your working folder",
		"missing.lean": "missing.lean", "big.lean": `"big.lean" is over 256 KiB`, "empty.lean": "empty", "nul.lean": "UTF-8", "latin.lean": "UTF-8"} {
		if got, err := useTool(t, d, "check_statement", map[string]any{"statement": "Statement.lean", "examples": path}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %q %v", path, got, err)
		}
	}
	for _, close := range [][]string{make([]string, 11), {" "}, {strings.Repeat("a", 1025)}} {
		if got, err := useTool(t, d, "check_statement", map[string]any{"statement": "Statement.lean", "examples": "Examples.lean", "close_theorems": close}); err == nil || !strings.Contains(err.Error(), "close_theorems") {
			t.Errorf("%d names: %q %v", len(close), got, err)
		}
	}
	if p := l.posted(); len(p) != 0 {
		t.Fatalf("posted %v", p)
	}
}

func TestProofToolsAreOfferedByStage(t *testing.T) {
	for column, want := range map[string]string{board.Grounding: "check_statement", board.Hypotheses: "check_statement", board.Experimentation: "check_proof", board.Validation: ""} {
		run := claimed{LeanCheck: agent.LeanCheckProtocol, Proof: &service.ClaimedProof{}}
		run.AgentRun.BoardColumn = column
		planning := column == board.Grounding || column == board.Hypotheses
		d := newRunDoor(t, newLykeion(t), t.TempDir(), func(d *Door) {
			d.LeanCheck, d.Planning, d.Proof = run.checksLean(), planning, &proofWork{tool: proofTool(column)}
		})
		var got []string
		for _, name := range doorTools(t, d) {
			if name == "set_up_environment" || strings.HasPrefix(name, "check_") {
				got = append(got, name)
			}
		}
		if strings.Join(got, " ") != want {
			t.Errorf("%s: offers %q, want %q", column, got, want)
		}
	}
	// A study's run has none of them.
	d := newRunDoor(t, newLykeion(t), t.TempDir(), func(d *Door) { d.LeanCheck = true })
	if tools := doorTools(t, d); slices.Contains(tools, "check_statement") || slices.Contains(tools, "check_proof") || !slices.Contains(tools, "check_lean") || !slices.Contains(tools, "set_up_environment") {
		t.Errorf("a study's run: %q", tools)
	}
}

// proofRun is a proof's run on a daemon whose Lean setup is ensure. It says
// what the agent's CLI was started with, if it was.
type proofRun struct {
	d       *daemon
	c       claimed
	started []agent.ExecOptions
	prompts []string
	files   map[string]string
}

func newProofRun(t *testing.T, ensure func(context.Context, envs.LeanPair) (envs.LeanPair, error)) *proofRun {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	// Asked every 5 seconds, it says that the run is no longer running.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{}`)
	}))
	t.Cleanup(srv.Close)
	p := &proofRun{files: map[string]string{}}
	state, runs, owner, rt, card := filepath.Join(home, "state"), filepath.Join(home, "runs"), uuid.New(), uuid.New(), uuid.New()
	must(t, os.MkdirAll(runs, 0o700))
	p.d = &daemon{cfg: Config{Home: runs, StateDir: state, Server: srv.URL, Device: "Ada's laptop", Harnesses: map[string]string{"claude": "/nowhere/claude"}}, api: &apiclient.Client{Server: srv.URL},
		ownerOf: map[uuid.UUID]uuid.UUID{rt: owner}, bases: fakeStudy(t).Bases, scopes: map[string]bool{}, ensureLean: ensure}
	p.d.out, p.d.messages = &Outbox{Dir: filepath.Join(state, "outbox")}, &Outbox{Dir: filepath.Join(state, "messages")}
	p.d.cfg.NewBackend = func(string, string) (agent.Backend, error) {
		return backendFunc(func(_ context.Context, prompt string, o agent.ExecOptions) (*agent.Session, error) {
			p.started, p.prompts = append(p.started, o), append(p.prompts, prompt)
			for _, name := range []string{"Statement.lean", "Examples.lean", "Solution.lean"} {
				if b, err := os.ReadFile(filepath.Join(o.Dir, name)); err == nil {
					p.files[name] = string(b)
				}
			}
			msgs, done := make(chan agent.Message), make(chan agent.Result, 1)
			close(msgs)
			done <- agent.Result{SessionID: "s", Output: "done"}
			close(done)
			return &agent.Session{Messages: msgs, Done: done}, nil
		}), nil
	}
	p.c = claimed{Token: "ltk_run", CallToken: "ltk_call", Proof: &service.ClaimedProof{LeanVersion: "leanprover/lean4:v4.35.0", MathlibRevision: "v4.35.0", MathlibCommit: strings.Repeat("a", 40),
		Statement: proofStatement, Solution: proofSolution, Messages: "Solution.lean:4:2: ⊢ ¬9 < 9\n"}}
	r := &p.c.AgentRun
	r.ID, r.WorkspaceID, r.ResponsibleUserID, r.RuntimeID, r.CardID, r.Attempt = uuid.New(), uuid.New(), owner, &rt, &card, 1
	r.Harness, r.Kind, r.BoardColumn, r.Prompt = "claude", "role", board.Experimentation, "Prove it."
	return p
}

func (p *proofRun) run(t *testing.T) Report {
	t.Helper()
	must(t, p.d.runAgentRun(t.Context(), p.c))
	r, err := readReport(p.d.out.file(Report{AgentRunID: p.c.AgentRun.ID, Attempt: 1}))
	must(t, err)
	return r
}

// said are the run's status messages of type lean_setup.
func (p *proofRun) said(t *testing.T) (out []string) {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(p.d.messages.Dir, "*.json"))
	must(t, err)
	for _, f := range files {
		r, err := readReport(f)
		must(t, err)
		for _, m := range r.Messages {
			var c struct{ Type, Message string }
			if json.Unmarshal(m.Content, &c) == nil && m.Type == "status" && c.Type == "lean_setup" {
				out = append(out, c.Message)
			}
		}
	}
	return out
}

const settingUp = "Setting up Lean on this machine. This can take up to 30 minutes."

func TestLeanSetupComesBeforeTheAgent(t *testing.T) {
	var p *proofRun
	var during []string
	var asked envs.LeanPair
	p = newProofRun(t, func(_ context.Context, want envs.LeanPair) (envs.LeanPair, error) {
		asked, during = want, p.said(t)
		if len(p.started) != 0 {
			t.Error("the agent started before Lean was ready")
		}
		want.Dir = "/bases/lean/pair"
		return want, nil
	})
	if r := p.run(t); r.Kind != "complete" {
		t.Fatalf("%s %s", r.Kind, r.Error)
	}
	if !slices.Equal(during, []string{settingUp}) {
		t.Errorf("during the setup the run said %q", during)
	}
	if want := (envs.LeanPair{Toolchain: "leanprover/lean4:v4.35.0", Revision: "v4.35.0", Commit: strings.Repeat("a", 40)}); asked != want {
		t.Errorf("asked for %+v", asked)
	}
	if len(p.started) != 1 {
		t.Fatalf("%d agents started", len(p.started))
	}
	if p.files["Statement.lean"] != proofStatement || p.files["Solution.lean"] != proofSolution || len(p.files) != 2 {
		t.Errorf("files %v", p.files)
	}
	for _, want := range []string{"Prove it.", "/bases/lean/pair/mathlib", "Statement.lean, Solution.lean", "⊢ ¬9 < 9"} {
		if !strings.Contains(p.prompts[0], want) {
			t.Errorf("the prompt lacks %q: %q", want, p.prompts[0])
		}
	}
}

func TestAFailedLeanSetupStartsNoAgent(t *testing.T) {
	for name, c := range map[string]struct {
		err  error
		want []string
	}{
		"space":    {fmt.Errorf("reserving: %w", envs.NoSpaceError{Need: 18 << 30, Free: 5 << 30}), []string{"Ada's laptop", "18 GB", "5 GB is free", "Storage settings"}},
		"disk":     {errors.New("write: no space left on device"), []string{"Ada's laptop", "18 GB", "Storage settings"}},
		"time":     {context.DeadlineExceeded, []string{"Ada's laptop", "30 minutes"}},
		"platform": {envs.ErrBoundedProvisioningUnavailable, []string{"Ada's laptop", envs.ErrBoundedProvisioningUnavailable.Error()}},
	} {
		t.Run(name, func(t *testing.T) {
			p := newProofRun(t, func(context.Context, envs.LeanPair) (envs.LeanPair, error) { return envs.LeanPair{}, c.err })
			r := p.run(t)
			if r.Kind != "fail" || r.FailureReason != agent.ReasonLeanSetup || len(p.started) != 0 {
				t.Fatalf("%s %q, %d agents", r.Kind, r.FailureReason, len(p.started))
			}
			for _, want := range c.want {
				if !strings.Contains(r.Error, want) {
					t.Errorf("%q lacks %q", r.Error, want)
				}
			}
			if strings.Contains(r.Error, "Storage") != (name == "space" || name == "disk") {
				t.Errorf("%q", r.Error)
			}
		})
	}
}

// The claim's files are part of the setup, so a failure to write one is the
// machine's too.
func TestProofFilesThatCannotBeWrittenNameTheMachine(t *testing.T) {
	d := &daemon{cfg: Config{Device: "Ada's laptop"}, bases: fakeStudy(t).Bases, ensureLean: func(_ context.Context, p envs.LeanPair) (envs.LeanPair, error) { return p, nil }}
	_, err := d.setUpProof(t.Context(), service.ClaimedProof{Statement: "s"}, filepath.Join(t.TempDir(), "gone"), func(agent.Message) error { return nil })
	if err == nil || !strings.HasPrefix(err.Error(), "Ada's laptop couldn't set up Lean: ") {
		t.Fatal(err)
	}
}

func TestAReadyLeanNeedsNoSetup(t *testing.T) {
	p := newProofRun(t, nil)
	fakeLeanPair(t, p.d.bases, "v4.35.0", "exit 9")
	if r := p.run(t); r.Kind != "complete" || len(p.started) != 1 {
		t.Fatalf("%s %s", r.Kind, r.Error)
	}
	if got := p.said(t); len(got) != 0 {
		t.Fatalf("said %q", got)
	}
}

func TestCancellingARunStopsItsLeanSetup(t *testing.T) {
	stopped := false
	p := newProofRun(t, func(ctx context.Context, _ envs.LeanPair) (envs.LeanPair, error) {
		select {
		case <-ctx.Done():
			stopped = true
		case <-time.After(20 * time.Second):
		}
		return envs.LeanPair{}, ctx.Err()
	})
	if r := p.run(t); r.Kind != "fail" || !stopped || len(p.started) != 0 {
		t.Fatalf("%s, stopped %v, %d agents", r.Kind, stopped, len(p.started))
	}
}

// A file that is already there is the run's own, so it is the newer one.
func TestProofFilesNeverReplaceTheRunsOwn(t *testing.T) {
	dir, outside := t.TempDir(), filepath.Join(t.TempDir(), "x")
	must(t, os.WriteFile(filepath.Join(dir, "Solution.lean"), []byte("mine"), 0o600))
	must(t, os.Symlink(outside, filepath.Join(dir, "Examples.lean")))
	must(t, placeProof(dir, service.ClaimedProof{Statement: "s", Examples: "e", Solution: "old"}))
	for name, want := range map[string]string{"Statement.lean": "s", "Solution.lean": "mine"} {
		if b, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(b) != want {
			t.Errorf("%s: %q %v", name, b, err)
		}
	}
	if _, err := os.Lstat(outside); !errors.Is(err, os.ErrNotExist) {
		t.Error("wrote through a link", err)
	}
}
