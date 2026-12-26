package e2e

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"lykeion/server/internal/apiclient"
	"lykeion/server/internal/auth"
	"lykeion/server/internal/daemon"
	"lykeion/server/internal/proof"
	"lykeion/server/internal/store"
)

// uiProofEmail owns the lab's only machine with a Lean, so that no other
// spec's runs reach it. Its agent and its Lean are this test binary, under the
// names in uiProofPrograms.
const uiProofEmail = "noor@lab.test"

var uiProofPrograms = map[string]func() error{"ui-proof-agent": uiProofAgent, "lake": uiFakeLake}

// uiProofDaemon runs that machine until ctx ends. The pair stands where an
// install leaves one, so the daemon finds it as it finds a real one, and every
// Lean step runs in the real sandbox.
func uiProofDaemon(ctx context.Context, t *testing.T, st *store.Store, iss auth.Issuer, base string) {
	t.Helper()
	u, err := st.Global().UpsertUserByEmail(ctx, uiProofEmail)
	must(t, err)
	jwt, err := iss.Issue(u.ID, u.Email)
	must(t, err)
	var tok struct{ Token string }
	must(t, (&apiclient.Client{Server: base, Token: jwt}).Do(ctx, "POST", "/api/tokens", map[string]string{"name": "lab proof daemon"}, &tok))

	envDir, v := t.TempDir(), proof.Default
	pair := filepath.Join(envDir, "lean", "released-"+strings.NewReplacer("/", "-", ":", "-").Replace(v.LeanVersion)+"@"+v.MathlibRevision)
	for name, content := range map[string]string{"ready": "", "mathlib/.git/HEAD": v.MathlibCommit + "\n", "mathlib/lake-manifest.json": `{"packages":[]}`} {
		path := filepath.Join(pair, name)
		must(t, os.MkdirAll(filepath.Dir(path), 0o755))
		must(t, os.WriteFile(path, []byte(content), 0o644))
	}
	exe, err := os.Executable()
	must(t, err)
	program, err := os.ReadFile(exe)
	must(t, err)
	lake, agent := filepath.Join(pair, "elan", "bin", "lake"), filepath.Join(t.TempDir(), "ui-proof-agent")
	must(t, os.MkdirAll(filepath.Dir(lake), 0o755))
	must(t, os.WriteFile(lake, program, 0o755))
	must(t, os.WriteFile(agent, program, 0o755))

	cfg := daemon.Config{Server: base, Token: tok.Token, StateDir: t.TempDir(), Home: t.TempDir(), Device: "lab-lean",
		Harnesses: map[string]string{"claude": agent}, Slots: 2, EnvDir: envDir,
		Poll: 200 * time.Millisecond, Heartbeat: time.Second, Flush: 200 * time.Millisecond}
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := daemon.Run(ctx, cfg); err != nil || ctx.Err() == nil {
			t.Errorf("lab proof daemon ended: %v", err)
		}
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(15 * time.Second):
			t.Error("lab proof daemon shutdown did not join")
		}
	})
}

const (
	uiProofImport     = "import Mathlib.Data.Nat.Prime.Infinite\n"
	uiProofStatement  = uiProofImport + "\n/-- A prime is a number above 1 whose only divisors are 1 and itself. -/\ndef IsPrime (p : ℕ) : Prop := 1 < p ∧ ∀ d, d ∣ p → d = 1 ∨ d = p\n\n"
	uiProofAtLeast    = "/-- For every number n there is a prime that is at least n. -/\ndef Statement : Prop := ∀ n : ℕ, ∃ p, n ≤ p ∧ IsPrime p\n"
	uiProofLarger     = "/-- For every number n there is a prime larger than n. -/\ndef Statement : Prop := ∀ n : ℕ, ∃ p, n < p ∧ IsPrime p\n"
	uiProofExamples   = uiProofImport + "import Statement\n\n/-- 9 is not prime, because 3 divides it. -/\ntheorem nine_not_prime : ¬ IsPrime 9 := fun h => by\n  rcases h.2 3 ⟨3, rfl⟩ with h | h <;> omega\n"
	uiProofPrimeStep  = "/-- What Mathlib calls a prime is a prime here too. -/\ntheorem prime_here {p : ℕ} (h : Nat.Prime p) : IsPrime p := by\n"
	uiProofFinalStep  = "\n/-- Mathlib gives a prime from any number on. Starting after n, it is larger than n. -/\ntheorem Lykeion.result : Statement := fun n =>\n  let ⟨p, above, h⟩ := Nat.exists_infinite_primes (n + 1)\n  ⟨p, by omega, prime_here h⟩\n"
	uiProofUnfinished = uiProofImport + "import Statement\n\n" + uiProofPrimeStep + "  trace_state\n  sorry\n" + uiProofFinalStep
	uiProofSolution   = uiProofImport + "import Statement\n\n" + uiProofPrimeStep + "  exact ⟨h.one_lt, fun d hd => (Nat.dvd_prime h).mp hd⟩\n" + uiProofFinalStep
)

var notInSessionNames = regexp.MustCompile("[^a-zA-Z0-9]")

// uiProofAgent stands in for Claude Code on a proof. It writes the files above
// and calls the run's own check tools, as the prompt asks of a real agent.
func uiProofAgent() error {
	args := os.Args[1:]
	flag := func(name string) (string, bool) {
		for i, a := range args[:max(len(args)-1, 0)] {
			if a == name {
				return args[i+1], true
			}
		}
		return "", false
	}
	switch {
	case len(args) > 0 && args[0] == "--version":
		fmt.Println("2.1.69 (Claude Code)")
		return nil
	case len(args) > 0 && args[0] == "--help":
		fmt.Println("  --json-schema <schema>  JSON Schema")
		return nil
	}
	in := bufio.NewReader(os.Stdin)
	if tools, ok := flag("--tools"); ok && tools == "" { // names the run's steps
		for {
			if _, err := in.ReadString('\n'); err != nil {
				return nil
			}
			fmt.Println(`{"type":"assistant","message":{"content":[{"type":"text","text":"1. Work on the proof"}]}}`)
			fmt.Println(`{"type":"result","is_error":false,"session_id":"naming-fixture"}`)
		}
	}
	prompt, err := in.ReadString('\n')
	if err != nil && err != io.EOF {
		return err
	}
	handIn := map[string]any{"ok": true}
	if !strings.Contains(prompt, "Reply with {") {
		schema, _ := flag("--json-schema")
		config, _ := flag("--mcp-config")
		if handIn, err = uiProofHandIn(schema, config, prompt); err != nil {
			return err
		}
		// The daemon looks for the session before it asks the agent to correct itself.
		dir, err := os.Getwd()
		if err != nil {
			return err
		}
		sessions := filepath.Join(os.Getenv("CLAUDE_CONFIG_DIR"), "projects", notInSessionNames.ReplaceAllString(dir, "-"))
		if err := errors.Join(os.MkdirAll(sessions, 0o700), os.WriteFile(filepath.Join(sessions, "proof.jsonl"), nil, 0o600)); err != nil {
			return err
		}
	}
	return json.NewEncoder(os.Stdout).Encode(map[string]any{"type": "result", "is_error": false, "session_id": "proof", "structured_output": handIn,
		"total_cost_usd": 0.01, "modelUsage": map[string]any{"m": map[string]any{"inputTokens": 1, "outputTokens": 1, "costUSD": 0.01}}})
}

// uiProofHandIn does the stage whose hand-in schema asks for.
func uiProofHandIn(schema, config, prompt string) (map[string]any, error) {
	out := map[string]any{"status": "done", "reason": nil, "decision": nil}
	say := func(answer, finding string) { out["answer"], out["finding"] = answer, finding }
	switch {
	case strings.Contains(schema, `"nothing_found"`):
		say("Mathlib already proves a close theorem about its own primes.", "Mathlib has a close theorem.")
		out["mathlib"], out["papers"], out["nothing_found"] = []any{map[string]string{"name": "Nat.exists_infinite_primes", "why": "It gives a prime from any number on."}}, []any{}, nil
	case strings.Contains(schema, `"assumptions"`):
		statement := uiProofStatement + uiProofAtLeast
		if strings.Contains(prompt, "larger than n") {
			statement = uiProofStatement + uiProofLarger
		}
		key, err := uiProofCheck(config, "check_statement", map[string]any{"statement": "Statement.lean", "examples": "Examples.lean", "close_theorems": []string{"Nat.exists_infinite_primes"}},
			map[string]string{"Statement.lean": statement, "Examples.lean": uiProofExamples})
		if err != nil {
			return nil, err
		}
		say("The statement is written in Lean.", "The question is one Lean statement.")
		out["check"], out["title"], out["assumptions"], out["assumptions_example"] = key, "Infinitely many primes", "none", nil
	case strings.Contains(schema, `"check"`):
		// First a sketch with an open step, then the whole proof.
		for _, solution := range []string{uiProofUnfinished, uiProofSolution} {
			key, err := uiProofCheck(config, "check_proof", map[string]any{"solution": "Solution.lean"}, map[string]string{"Solution.lean": solution})
			if err != nil {
				return nil, err
			}
			out["check"] = key
		}
		say("Both steps are proved.", "The statement is proved.")
	default:
		return nil, fmt.Errorf("no proof stage asks for %s", schema)
	}
	return out, nil
}

// uiProofCheck saves files, calls one of the run's tools and answers its key.
func uiProofCheck(configPath, tool string, args map[string]any, files map[string]string) (string, error) {
	for name, text := range files {
		if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
			return "", err
		}
	}
	raw, err := os.ReadFile(configPath)
	if err != nil {
		return "", err
	}
	var config struct {
		Servers map[string]struct {
			URL     string
			Headers map[string]string
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(raw, &config); err != nil {
		return "", err
	}
	door := config.Servers["lyk_door"]
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	client, err := mcp.NewClient(&mcp.Implementation{Name: "proof-fixture", Version: "1"}, nil).Connect(ctx,
		&mcp.StreamableClientTransport{Endpoint: door.URL, HTTPClient: &http.Client{
			Transport: boardSourceBearer(strings.TrimPrefix(door.Headers["Authorization"], "Bearer ")),
		}}, nil)
	if err != nil {
		return "", err
	}
	defer client.Close()
	result, err := client.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		return "", err
	}
	text := ""
	if len(result.Content) > 0 {
		if c, ok := result.Content[0].(*mcp.TextContent); ok {
			text = c.Text
		}
	}
	key, _, _ := strings.Cut(text, "\n")
	if result.IsError || !strings.HasPrefix(key, "check:") {
		return "", fmt.Errorf("%s: %s", tool, text)
	}
	return key, nil
}

// uiLeanCommand is one command of a file, first and last its lines from 1.
type uiLeanCommand struct {
	kind, name, doc, text string
	first, last, end      int
}

// uiLeanCommands reads files as the fake agent and the daemon write them:
// imports line by line, then declarations apart by an empty line.
func uiLeanCommands(source string) (out []uiLeanCommand) {
	at, line := 0, 1
	for block := range strings.SplitAfterSeq(source, "\n\n") {
		parts := []string{block}
		if strings.HasPrefix(block, "import ") {
			parts = strings.SplitAfter(block, "\n")
		}
		for _, part := range parts {
			if text := strings.TrimRight(part, "\n"); text != "" {
				c := uiLeanCommand{text: text, first: line, last: line + strings.Count(text, "\n"), end: at + len(text)}
				code := text
				if rest, ok := strings.CutPrefix(text, "/-- "); ok {
					c.doc, code, _ = strings.Cut(rest, " -/\n")
				}
				if words := strings.Fields(code); len(words) > 1 {
					c.kind, c.name = words[0], words[1]
				}
				out = append(out, c)
			}
			at, line = at+len(part), line+strings.Count(part, "\n")
		}
	}
	return out
}

// uiFakeLake answers the daemon's Lean commands about such files. It proves
// nothing: whatever has no sorry passes. A compiled file is its own source, so
// that the comparator can see which statement each side was built with.
func uiFakeLake() error {
	args, out := os.Args[1:], json.NewEncoder(os.Stdout)
	const library = ".lake/build/lib/lean/"
	compiled := func(module string) (string, error) {
		text, err := os.ReadFile(library + module + ".olean")
		return string(text), err
	}
	command := strings.Join(args, " ")
	last := args[len(args)-1]
	axioms := func(text string) []string {
		if strings.Contains(text, "sorry") {
			return []string{"sorryAx"}
		}
		return []string{"propext"}
	}
	switch {
	case strings.HasPrefix(command, "env lean --run Parse.lean "):
		source, err := os.ReadFile("source.txt")
		if err != nil {
			return err
		}
		for _, c := range uiLeanCommands(string(source)) {
			if err := out.Encode(map[string]any{"kind": c.kind, "name": c.name, "doc": c.doc, "line": c.first, "end": c.end}); err != nil {
				return err
			}
		}
		return out.Encode(map[string]any{"end": len(source)})

	case strings.HasPrefix(command, "env lean ") && strings.Contains(command, " -o "):
		source, err := os.ReadFile(last)
		if err != nil {
			return err
		}
		module := strings.TrimSuffix(last, ".lean")
		if module != "Statement" {
			if _, err := compiled("Statement"); err != nil {
				return err
			}
		}
		for i, line := range strings.Split(string(source), "\n") {
			if strings.TrimSpace(line) == "trace_state" {
				if err := out.Encode(map[string]any{"severity": "information", "fileName": last, "pos": map[string]int{"line": i + 1, "column": 2},
					"data": "p : ℕ\nh : Nat.Prime p\n⊢ IsPrime p"}); err != nil {
					return err
				}
			}
		}
		return os.WriteFile(library+module+".olean", source, 0o600)

	case command == "env lean --run Report.lean statement":
		var names struct{ Close []string }
		raw, err := os.ReadFile("names.json")
		if err == nil {
			err = json.Unmarshal(raw, &names)
		}
		if err != nil {
			return err
		}
		theorems := []map[string]string{}
		for _, name := range names.Close {
			theorems = append(theorems, map[string]string{"name": name, "statement": "∀ (n : ℕ), ∃ p, n ≤ p ∧ Nat.Prime p"})
		}
		return out.Encode(map[string]any{"prop": true, "axioms": []string{}, "namespaces": []string{}, "close": theorems, "unknown": []string{}})

	case command == "env lean --run Report.lean": // on the examples
		text, err := compiled("Examples")
		if err != nil {
			return err
		}
		for _, c := range uiLeanCommands(text) {
			if c.kind == "theorem" {
				if err := out.Encode(map[string]any{"exportable": true, "axioms": axioms(c.text), "doc": c.doc, "first": c.first, "last": c.last, "name": c.name, "user": c.name}); err != nil {
					return err
				}
			}
		}
		return nil

	case command == "env lean --run Report.lean solution":
		text, err := compiled("Solution")
		if err != nil {
			return err
		}
		states := ""
		if strings.Contains(text, "theorem Lykeion.result : Statement ") {
			states = "proved"
		}
		if err := out.Encode(map[string]any{"states": states, "axioms": axioms(text)}); err != nil {
			return err
		}
		for _, c := range uiLeanCommands(text) {
			if c.kind == "theorem" {
				done := !strings.Contains(c.text, "sorry") && (c.name != "Lykeion.result" || !strings.Contains(text, "sorry"))
				if err := out.Encode(map[string]any{"key": c.name, "name": c.name, "doc": c.doc, "first": c.first, "last": c.last, "done": done}); err != nil {
					return err
				}
			}
		}
		return nil

	case strings.HasPrefix(command, "env leanexport "):
		text, err := compiled(args[2])
		if err != nil {
			return err
		}
		statement, err := compiled("Statement")
		if err != nil {
			return err
		}
		if err := out.Encode(map[string]any{"statement": statement, "axioms": axioms(text)}); err != nil {
			return err
		}
		n := 0
		for _, c := range uiLeanCommands(text) {
			if c.kind != "theorem" {
				continue
			}
			pre := 0
			for part := range strings.SplitSeq(c.name, ".") {
				n++
				// The daemon looks for lines that start with "in".
				fmt.Printf(`{"in":%d,"str":{"pre":%d,"str":%q}}`+"\n", n, pre, part)
				pre = n
			}
			fmt.Printf(`{"thm":{"name":%d}}`+"\n", n)
		}
		return nil

	case strings.HasPrefix(command, "check --from-export "):
		return nil

	case strings.HasPrefix(command, "comparator "):
		type export struct {
			Statement string
			Axioms    []string
		}
		var challenge, solution export
		for name, to := range map[string]*export{"challenge.export": &challenge, "solution.export": &solution} {
			raw, err := os.ReadFile(name)
			if err == nil {
				err = json.NewDecoder(bytes.NewReader(raw)).Decode(to)
			}
			if err != nil {
				return err
			}
		}
		if challenge.Statement != solution.Statement {
			return errors.New("error: Const does not match between challenge and target 'Statement'")
		}
		if solution.Axioms[0] == "sorryAx" {
			return errors.New("error: Illegal axiom detected: 'sorryAx'")
		}
		return nil
	}
	return fmt.Errorf("%w: lake %s", fs.ErrInvalid, command)
}
