package daemon

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"lykeion/server/internal/apiclient"
	"lykeion/server/internal/board"
	"lykeion/server/internal/daemon/envs"
	"lykeion/server/internal/records"
	"lykeion/server/internal/service"
	"lykeion/server/pkg/agent"
)

const (
	checkStatementDescription = "Check Statement.lean and Examples.lean (paths inside your working folder) with this proof's Lean, and look up close Mathlib theorems by their full names. " +
		"Examples.lean must import the modules that hold them. The answer starts with the check's key, check:N, and says what was accepted or refused. A check has a 10 minute limit."
	checkProofDescription = "Check Solution.lean (a path inside your working folder) against this proof's statement, whatever your Statement.lean now says. " +
		"The answer starts with the check's key, check:N, and says which steps are finished, which are open and what Lean printed: write trace_state before a sorry to see its goal. " +
		"A check has a 10 minute limit, and Recheck checks the file again."
	// maxProofAnswer cuts what a check tells the agent; the record keeps more.
	maxProofAnswer = 32 << 10
)

// proofWork is what a proof's run checks: tool is the one its stage offers, or
// "", and statement the claimed one, which check_proof uses.
type proofWork struct {
	tool      string
	pair      envs.LeanPair
	statement string
}

// proofTool is the check that a proof's stage offers.
func proofTool(column string) string {
	switch column {
	case board.Grounding, board.Hypotheses:
		return "check_statement"
	case board.Experimentation:
		return "check_proof"
	}
	return ""
}

type checkStatementIn struct {
	Statement     string   `json:"statement" jsonschema:"the path of Statement.lean, relative to your working folder"`
	Examples      string   `json:"examples" jsonschema:"the path of Examples.lean, relative to your working folder"`
	CloseTheorems []string `json:"close_theorems,omitempty" jsonschema:"full names of up to 10 Mathlib theorems close to the statement"`
}

type checkProofIn struct {
	Solution string `json:"solution" jsonschema:"the path of Solution.lean, relative to your working folder"`
}

func (d *Door) checkStatementTool(ctx context.Context, _ *mcp.CallToolRequest, in checkStatementIn) (*mcp.CallToolResult, any, error) {
	if len(in.CloseTheorems) > maxCloseTheorems {
		return nil, nil, fmt.Errorf("close_theorems takes at most %d names", maxCloseTheorems)
	}
	for _, name := range in.CloseTheorems {
		if strings.TrimSpace(name) == "" || len(name) > 1024 {
			return nil, nil, errors.New("close_theorems takes full names of Mathlib theorems, each of 1 to 1,024 bytes")
		}
	}
	return d.checkProofFiles(ctx, []string{in.Statement, in.Examples}, func(ctx context.Context, texts []string) (records.ProofCheck, error) {
		c, err := d.checkStatement(ctx, d.Proof.pair, texts[0], texts[1], in.CloseTheorems)
		if errors.Is(err, errLeanLiteral) {
			// The file's to change: no machine can replay it.
			c, err = newProofCheck("check_statement", d.Proof.pair, texts[0]), nil
			c.Examples = texts[1]
			c.Messages = "Lean's kernels can't replay a string literal that these files use. Write them another way, without string literals.\n"
		}
		return c, err
	})
}

func (d *Door) checkProofTool(ctx context.Context, _ *mcp.CallToolRequest, in checkProofIn) (*mcp.CallToolResult, any, error) {
	return d.checkProofFiles(ctx, []string{in.Solution}, func(ctx context.Context, texts []string) (records.ProofCheck, error) {
		return d.checkProof(ctx, d.Proof.pair, d.Proof.statement, texts[0])
	})
}

// checkProofFiles reads the files at paths once, checks and records what it
// read, and answers under the record's key. A check that this machine could not
// make records nothing.
func (d *Door) checkProofFiles(ctx context.Context, paths []string, check func(context.Context, []string) (records.ProofCheck, error)) (*mcp.CallToolResult, any, error) {
	d.executionMu.Lock()
	defer d.executionMu.Unlock()
	var texts []string
	for _, path := range paths {
		if filepath.Ext(path) != ".lean" {
			return nil, nil, fmt.Errorf("%q is not a .lean file", path)
		}
		if !filepath.IsLocal(path) {
			return nil, nil, fmt.Errorf("%q is not inside your working folder: give a path relative to it", path)
		}
		_, contents, err := readScript(d.Child().Dir, path)
		if errors.Is(err, errLongScript) {
			return nil, nil, fmt.Errorf("%q is over 256 KiB, more than a check's record keeps", path)
		}
		if err != nil {
			return nil, nil, err
		}
		if !utf8.Valid(contents) || bytes.IndexByte(contents, 0) >= 0 {
			return nil, nil, fmt.Errorf("%q must be UTF-8 text without NUL characters", path)
		}
		if len(bytes.TrimSpace(contents)) == 0 {
			return nil, nil, fmt.Errorf("%q is empty", path)
		}
		texts = append(texts, string(contents))
	}
	ctx, cancel := d.runContext(ctx)
	defer cancel()
	err := d.sandboxReady()
	var c records.ProofCheck
	if err == nil {
		c, err = check(ctx, texts)
	}
	if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
		return nil, nil, errors.New("The check ran out of time on this machine.")
	}
	if err != nil {
		return nil, nil, fmt.Errorf("this machine could not make the check, which says nothing about your files: %w", err)
	}
	var rec struct{ Key string }
	api := &apiclient.Client{Server: d.Server, Token: d.CallToken}
	if err := api.Do(ctx, "POST", "/api/role/proof-checks", c, &rec); err != nil {
		return nil, nil, fmt.Errorf("the check could not be recorded, so its result is withheld: %w", err)
	}
	answer := rec.Key + "\n" + cutProof(proofAnswer(c), maxProofAnswer)
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: answer}}}, nil, nil
}

// proofAnswer tells the agent what a check found and what is left.
func proofAnswer(c records.ProofCheck) string {
	var b strings.Builder
	switch {
	case c.Accepted && c.Solution == "":
		b.WriteString("Accepted. Both files build and rest only on Lean's own axioms.\n")
	case c.Accepted:
		fmt.Fprintf(&b, "Accepted. Lykeion.result %s the approved statement, with nothing left to sorry. Recheck decides.\n", map[string]string{records.Proved: "proves", records.Disproved: "disproves"}[c.Finished])
	case c.Steps != nil:
		b.WriteString("Not finished: the file builds, but it doesn't settle the approved statement yet.\n")
	default:
		b.WriteString("Refused. Fix what is named here and check again.\n")
	}
	if c.Accepted && c.Solution == "" {
		var examples []string
		for _, e := range c.ExampleEntries {
			if e.Declares() && e.Name != "" {
				examples = append(examples, e.Name)
			}
		}
		if examples != nil {
			b.WriteString("Examples that passed: " + strings.Join(examples, ", ") + "\n")
		}
		b.WriteString("What is left: the owner's approval.\n")
	}
	if len(c.Close) > 0 {
		b.WriteString("[Close Mathlib theorems]\n")
		for _, m := range c.Close {
			fmt.Fprintf(&b, "%s : %s\n", m.Name, m.Statement)
		}
	}
	if len(c.Steps) > 0 {
		var done, open []string
		for _, s := range c.Steps {
			if s.Done {
				done = append(done, s.Name)
			} else {
				open = append(open, s.Name)
			}
		}
		fmt.Fprintf(&b, "Finished steps (%d of %d): %s\n", len(done), len(c.Steps), strings.Join(done, ", "))
		if open != nil {
			b.WriteString("Still open: " + strings.Join(open, ", ") + "\n")
		}
	}
	if c.Messages != "" {
		b.WriteString("[Messages]\n" + c.Messages)
	}
	return b.String()
}

// setUpProof readies exactly the claimed Lean and Mathlib, telling the person
// first when that means an install, and leaves the claim's files in dir.
func (d *daemon) setUpProof(ctx context.Context, p service.ClaimedProof, dir string, sink func(agent.Message) error) (envs.LeanPair, error) {
	machine := d.cfg.Device
	if machine == "" {
		machine = "This machine"
	}
	if d.bases == nil {
		return envs.LeanPair{}, fmt.Errorf("%s has no folder for language environments, so it can't set up Lean", machine)
	}
	if !d.bases.HasLean(p.LeanVersion, p.MathlibCommit) {
		if err := sink(agent.Message{Type: "status", Content: rawJSON(map[string]string{"type": "lean_setup", "message": "Setting up Lean on this machine. This can take up to 30 minutes."})}); err != nil {
			return envs.LeanPair{}, err
		}
	}
	ensure := d.ensureLean
	if ensure == nil {
		ensure = d.bases.EnsureLeanPair
	}
	pair, err := ensure(ctx, envs.LeanPair{Toolchain: p.LeanVersion, Revision: p.MathlibRevision, Commit: p.MathlibCommit})
	if err == nil {
		err = placeProof(dir, p)
	}
	var space envs.NoSpaceError
	switch {
	case err == nil:
		return pair, nil
	case ctx.Err() != nil:
		return pair, ctx.Err()
	case errors.As(err, &space):
		return pair, fmt.Errorf("%s couldn't set up Lean: %w. Free some space in Storage settings", machine, space)
	case strings.Contains(strings.ToLower(err.Error()), "no space left on device"):
		return pair, fmt.Errorf("%s ran out of disk space while setting up Lean, which needs %d GB free. Free some space in Storage settings: %w", machine, envs.LeanSpace>>30, err)
	case errors.Is(err, context.DeadlineExceeded):
		return pair, fmt.Errorf("%s couldn't set up Lean within 30 minutes", machine)
	}
	return pair, fmt.Errorf("%s couldn't set up Lean: %w", machine, err)
}

// proofFiles are the claim's files by the names the agent knows, in order.
func proofFiles(p service.ClaimedProof) [][2]string {
	var out [][2]string
	for _, f := range [][2]string{{"Statement.lean", p.Statement}, {"Examples.lean", p.Examples}, {"Solution.lean", p.Solution}} {
		if f[1] != "" {
			out = append(out, f)
		}
	}
	return out
}

// placeProof writes the claim's files. One that is already there is this run's
// own, and so newer.
func placeProof(dir string, p service.ClaimedProof) error {
	for _, f := range proofFiles(p) {
		out, err := os.OpenFile(filepath.Join(dir, f[0]), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return err
		}
		_, err = out.WriteString(f[1])
		if err = errors.Join(err, out.Close()); err != nil {
			return err
		}
	}
	return nil
}

// proofNote tells the agent where Mathlib's source is and what earlier runs left.
func proofNote(p service.ClaimedProof, pair envs.LeanPair) string {
	note := "\n\nThe installed Mathlib source is in " + filepath.Join(pair.Dir, "mathlib") + "."
	var names []string
	for _, f := range proofFiles(p) {
		names = append(names, f[0])
	}
	if names != nil {
		note += " Your working folder holds the latest " + strings.Join(names, ", ") + "."
	}
	if p.Messages != "" {
		note += " Lean's messages from the last check:\n\n" + cutProof(p.Messages, maxProofAnswer)
	}
	return note
}
