package daemon

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const checkLeanDescription = "Check a saved Lean 4 file (.lean, a path inside your working folder) with this study's Lean, which set_up_environment installs at v4.35.0 or later. " +
	"The file may import Mathlib, but no other file of yours. It is accepted when it builds, leaves nothing to sorry and rests only on Lean's own axioms. " +
	"The answer lists what the file states. Lean keeps nothing of an example, so it is neither listed nor checked again: state a result as a named theorem. A check has a 10 minute limit, and Validation checks the file again."

type checkLeanIn struct {
	Path string `json:"path" jsonschema:"the .lean file's path, relative to your working folder"`
}

func (d *Door) checkLean(ctx context.Context, _ *mcp.CallToolRequest, in checkLeanIn) (*mcp.CallToolResult, any, error) {
	d.executionMu.Lock()
	defer d.executionMu.Unlock()
	if filepath.Ext(in.Path) != ".lean" {
		return nil, nil, fmt.Errorf("%q is not a .lean file", in.Path)
	}
	// The server records no path that leaves the folder, even to come back.
	if !filepath.IsLocal(in.Path) {
		return nil, nil, fmt.Errorf("%q is not inside your working folder: give a path relative to it", in.Path)
	}
	_, contents, err := readScript(d.Child().Dir, in.Path)
	if err != nil {
		return nil, nil, err
	}
	if err := d.sandboxReady(); err != nil {
		return nil, nil, err
	}
	ctx, cancel := d.runContext(ctx)
	defer cancel()
	pair, ok, err := d.Study.LeanPair()
	if err != nil {
		return nil, nil, fmt.Errorf("reading the study's Lean version: %w", err)
	}
	if !ok || !pair.Checks() {
		return nil, nil, errors.New("this study has no Lean that check_lean can use: call set_up_environment with a lean version of v4.35.0 or later, for example leanprover/lean4:v4.35.0. A Lean that an earlier version of Lykeion installed has to be set up again")
	}
	r, err := d.quickLeanCheck(ctx, pair, string(contents))
	if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
		return nil, nil, errors.New("The check ran out of time on this machine.")
	}
	if err != nil {
		return nil, nil, err
	}
	out, _, err := d.answerRun(ctx, map[string]any{"tool": "check_lean", "language": "lean", "path": in.Path, "script": string(contents),
		"output": r.output(), "error": r.Messages, "exit_status": r.exit(), "packages": pair.Packages(),
		"lean_version": pair.Toolchain, "mathlib_commit": pair.Commit, "declarations": r.Declarations})
	if err != nil {
		return nil, nil, err
	}
	if len(r.Declarations) > 0 {
		var list strings.Builder
		list.WriteString("\n[Declarations and the axioms they rest on]")
		for _, decl := range r.Declarations {
			axioms := strings.Join(decl.Axioms, ", ")
			if axioms == "" {
				axioms = "no axioms"
			}
			fmt.Fprintf(&list, "\n%s: %s", decl.Name, axioms)
		}
		out.Content[0].(*mcp.TextContent).Text += list.String()
	}
	return out, nil, nil
}
