package daemon

import (
	"bufio"
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"lykeion/server/internal/daemon/envs"
	"lykeion/server/internal/records"
)

// maxCloseTheorems is how many Mathlib theorems a statement check looks up.
const maxCloseTheorems = 10

// A solution's code prints what it likes: its messages, one goal, and all goals
// of a check are cut at these sizes. leanMessages keeps no more goals than
// maxProofGoalCount.
const (
	maxProofMessages  = 64 << 10
	maxProofGoal      = 4 << 10
	maxProofGoals     = 64 << 10
	maxProofGoalCount = 1000
	proofCut          = "\n[The rest was cut.]\n"
)

// cutProof keeps the start of a text that is longer than limit.
func cutProof(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	for limit > 0 && !utf8.RuneStart(text[limit]) {
		limit--
	}
	return text[:limit] + proofCut
}

// statementReport is the folder that holds the compiled statement for the files
// that import it. No code but Lykeion's own runs there.
const statementReport = "statement-report"

// proofOptions are Lean's for every file of a proof. Without this one, Lean
// makes a misspelt name in a statement a variable of the theorem. Mathlib is
// built with it too, and a solution may still set the option itself. The
// relaxed form matters only where this is on.
var proofOptions = []string{"-DautoImplicit=false"}

// finalStatement is what the final theorem states for each result. A name with
// _root_ is never one that the statement declares in Lykeion.
var finalStatement = map[string]string{records.Proved: "_root_.Statement", records.Disproved: "¬ _root_.Statement"}

const comparatorConfig = `{"challenge_module":"Challenge","solution_module":"Solution","theorem_names":["Lykeion.result"],"permitted_axioms":["propext","Quot.sound","Classical.choice"]}
`

// leanProofReport reports on a compiled statement or solution, which it loads
// as data.
//
//go:embed lean_proof_report.lean
var leanProofReport string

func newProofCheck(tool string, pair envs.LeanPair, statement string) records.ProofCheck {
	return records.ProofCheck{Tool: tool, Statement: statement, StatementSHA256: records.StatementSHA256(statement),
		LeanVersion: pair.Toolchain, MathlibCommit: pair.Commit}
}

// checkStatement checks a statement and its examples, and looks up the Mathlib
// theorems close. Messages says why they are refused; an error is this
// machine's problem.
func (d *Door) checkStatement(ctx context.Context, pair envs.LeanPair, statement, examples string, close []string) (records.ProofCheck, error) {
	c := newProofCheck("check_statement", pair, statement)
	c.Examples = examples
	err := d.inLeanFolder(ctx, leanQuickLimit, func(ctx context.Context, work string, root *os.Root) error {
		refused, err := d.refuseStatement(ctx, pair, work, root, close, &c)
		c.Accepted = refused == nil
		if refused != nil {
			c.Messages = strings.Join(refused, "\n") + "\n" + c.Messages
		}
		c.Messages = cutProof(c.Messages, maxProofMessages)
		return err
	})
	if err != nil {
		return records.ProofCheck{}, err
	}
	return c, nil
}

// refuseStatement fills c and says why its files may not be used, if they may not.
func (d *Door) refuseStatement(ctx context.Context, pair envs.LeanPair, work string, root *os.Root, close []string, c *records.ProofCheck) (refused []string, err error) {
	if len(close) > maxCloseTheorems {
		return []string{fmt.Sprintf("Name at most %d close theorems.", maxCloseTheorems)}, nil
	}
	for _, f := range []struct {
		name, source string
		entries      *[]records.ProofEntry
	}{{"Statement.lean", c.Statement, &c.Entries}, {"Examples.lean", c.Examples, &c.ExampleEntries}} {
		entries, why, err := d.parseStatement(ctx, pair, work, f.source, f.entries == &c.ExampleEntries)
		if err != nil {
			return nil, err
		}
		for _, w := range why {
			refused = append(refused, f.name+": "+w)
		}
		*f.entries = entries
	}
	if refused != nil {
		return refused, nil
	}

	imports, opens := []string{}, []string{}
	for _, e := range c.ExampleEntries {
		if e.Kind == "import" {
			imports = append(imports, e.Name)
		}
		opens = append(opens, e.Also...)
	}
	if !slices.Contains(imports, "Statement") {
		refused = append(refused, "Examples.lean must import Statement.")
	}
	for _, e := range c.Entries {
		if e.Kind == "import" && !slices.Contains(imports, e.Name) {
			refused = append(refused, "Examples.lean must import "+e.Name+", as Statement.lean does.")
		}
		if e.Name == "Lykeion" || strings.HasPrefix(e.Name, "Lykeion.") {
			refused = append(refused, "Statement.lean may not use the name "+e.Name+": names in Lykeion are kept for the final theorem.")
		}
	}
	if refused != nil {
		return refused, nil
	}

	r, err := d.buildStatement(ctx, pair, work, root, c.Statement)
	c.Messages = r.Messages
	if err != nil {
		return nil, err
	}
	if !r.Accepted {
		return []string{"Statement.lean was refused."}, nil
	}
	if leanUnfinished.MatchString(r.Messages) {
		return []string{"Statement.lean is unfinished: it uses sorry."}, nil
	}
	if ambiguousOpen(r.Messages) {
		return []string{"An open in Statement.lean could mean more than one namespace. Write the namespace's full name."}, nil
	}
	imports = slices.DeleteFunc(imports, func(name string) bool { return name == "Statement" })
	names, _ := json.Marshal(map[string][]string{"imports": imports, "opens": opens, "close": append([]string{}, close...)})
	if err := root.WriteFile(statementReport+"/names.json", names, 0o600); err != nil {
		return nil, err
	}
	var says struct {
		Prop                        *bool
		Axioms, Namespaces, Unknown []string
		Close                       []records.MathlibMatch
	}
	report, err := d.reportOnProof(ctx, pair, filepath.Join(work, statementReport), "statement")
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(report), &says); err != nil || says.Prop == nil {
		return nil, fmt.Errorf("invalid report on the statement: %s", tail(report))
	}
	if !*says.Prop {
		refused = append(refused, "Statement must be a definition of type Prop, with no arguments and no universe parameters: def Statement : Prop := …")
	}
	if why := unpermitted("Statement.lean", says.Axioms); why != "" {
		refused = append(refused, why)
	}
	for _, n := range says.Namespaces {
		refused = append(refused, "An open in Examples.lean also opens "+n+", which Statement.lean declares into. Leave that open out and write full names.")
	}
	for _, n := range says.Unknown {
		refused = append(refused, n+" is not a theorem of the Mathlib modules that Examples.lean imports. Check the name, or import its module there.")
	}
	if c.Close = says.Close; refused != nil {
		return refused, nil
	}

	r, err = d.buildLean(ctx, pair, work, root, leanFile{module: "Examples", source: c.Examples, options: proofOptions, statement: true,
		// The report on a study's Lean file does for the examples.
		report: strings.ReplaceAll(leanReport, "`Check", "`Examples")})
	if err == nil && r.Accepted {
		if ambiguousOpen(r.Messages) {
			refused = []string{"An open in Examples.lean could mean more than one namespace. Write the namespace's full name."}
		} else if err = d.listLean(ctx, pair, work, c.Examples, &r); err == nil && r.Accepted {
			// Statement too: one that a kernel can't replay could never be proved.
			err = d.judgeLean(ctx, pair, work, "Examples", append(leanNames(r.Declarations), "Statement"), &r)
		}
	}
	if err != nil {
		return nil, err
	}
	if c.Messages += r.Messages; !r.Accepted {
		refused = []string{"Examples.lean was refused."}
	}
	return refused, nil
}

// ambiguousOpen reports whether Lean warned that an open leaves out a
// namespace it could also mean.
func ambiguousOpen(messages string) bool { return strings.Contains(messages, "Ambiguous namespace") }

// unpermitted says which of axioms what may not rest on, if any.
func unpermitted(what string, axioms []string) string {
	if slices.Contains(axioms, "sorryAx") {
		return what + " is unfinished: it uses sorry."
	}
	for _, a := range axioms {
		if !records.LeanAxiomsPermitted([]string{a}) {
			return what + " uses the axiom " + a + ", which is not permitted."
		}
	}
	return ""
}

// buildStatement builds a statement and leaves it, with the report on it, in
// the folder statementReport.
func (d *Door) buildStatement(ctx context.Context, pair envs.LeanPair, work string, root *os.Root, statement string) (leanResult, error) {
	return d.buildLean(ctx, pair, work, root, leanFile{module: "Statement", source: statement, options: proofOptions,
		report: leanProofReport, folders: strings.TrimSuffix(statementReport, "report")})
}

// reportOnProof runs leanProofReport in dir on what, statement or solution.
func (d *Door) reportOnProof(ctx context.Context, pair envs.LeanPair, dir, what string) (string, error) {
	var stdout capped
	stderr, exit, err := d.leanStep(ctx, pair, dir, &stdout, "lake", "env", "lean", "--run", "Report.lean", what)
	if err == nil && exit != 0 {
		err = fmt.Errorf("exit status %d: %s", exit, tail(strings.TrimSpace(stderr)))
	}
	if err != nil {
		return "", fmt.Errorf("the report on the %s: %w", what, err)
	}
	return stdout.String(), nil
}

// checkProof builds a solution against statement and lists its steps. The
// solution's code can alter its own compiled output and messages, so this is
// never final: only recheckProof is.
func (d *Door) checkProof(ctx context.Context, pair envs.LeanPair, statement, solution string) (records.ProofCheck, error) {
	c := newProofCheck("check_proof", pair, statement)
	c.Solution = solution
	if len(statement) > maxStatement {
		return records.ProofCheck{}, errors.New("the statement is larger than 256 KiB")
	}
	if len(solution) > maxStatement {
		c.Messages = "The file is larger than 256 KiB.\n"
		return c, nil
	}
	err := d.inLeanFolder(ctx, leanQuickLimit, func(ctx context.Context, work string, root *os.Root) error {
		s, err := d.buildStatement(ctx, pair, work, root, statement)
		if err == nil && !s.Accepted {
			err = fmt.Errorf("the statement no longer builds: %s", tail(strings.TrimSpace(s.Messages)))
		}
		if err != nil {
			return err
		}
		r, err := d.buildLean(ctx, pair, work, root, leanFile{module: "Solution", source: solution, report: leanProofReport, statement: true,
			// Only as JSON do trace_state's messages have a position.
			options: append([]string{"--json"}, proofOptions...)})
		if err != nil {
			return err
		}
		messages, goals := leanMessages(r.Messages)
		c.Messages = messages
		if !r.Accepted {
			return nil
		}
		report, err := d.reportOnProof(ctx, pair, filepath.Join(work, "report"), "solution")
		if err != nil {
			return err
		}
		return fillSteps(&c, report, goals)
	})
	if err != nil {
		return records.ProofCheck{}, err
	}
	c.Messages = cutProof(c.Messages, maxProofMessages)
	return c, nil
}

// leanGoal is a goal that Lean printed at a line.
type leanGoal struct {
	line int
	text string
}

// leanMessages writes the messages of lean --json as Lean prints them, and
// picks out the goals. A line that is no message stays as it is.
func leanMessages(output string) (messages string, goals []leanGoal) {
	var b strings.Builder
	for line := range strings.Lines(output) {
		var m struct {
			Severity, Data, FileName string
			Pos                      struct{ Line, Column int }
		}
		if json.Unmarshal([]byte(line), &m) != nil || m.Severity == "" {
			b.WriteString(line)
			continue
		}
		kind := m.Severity + ": "
		if m.Severity == "information" {
			kind = ""
		}
		fmt.Fprintf(&b, "%s:%d:%d: %s%s\n", m.FileName, m.Pos.Line, m.Pos.Column, kind, strings.TrimSuffix(m.Data, "\n"))
		if (kind == "" && strings.Contains(m.Data, "⊢") || strings.HasPrefix(m.Data, "unsolved goals")) && len(goals) < maxProofGoalCount {
			goals = append(goals, leanGoal{m.Pos.Line, cutProof(m.Data, maxProofGoal)})
		}
	}
	return b.String(), goals
}

// fillSteps reads the report on c's solution into it.
func fillSteps(c *records.ProofCheck, report string, goals []leanGoal) error {
	invalid := func(why any) error { return fmt.Errorf("invalid report on the solution: %v", why) }
	dec := json.NewDecoder(strings.NewReader(report))
	var final struct {
		States *string
		Axioms []string
	}
	if err := dec.Decode(&final); err != nil || final.States == nil || !slices.Contains([]string{"", records.Proved, records.Disproved}, *final.States) {
		return invalid(errors.Join(err, errors.New("what the final theorem states makes no sense")))
	}
	type step struct {
		Key, Name, Doc string
		First, Last    int
		Done           bool
	}
	var steps []step
	for len(steps) <= maxLeanDeclarations {
		var s step
		if err := dec.Decode(&s); err == io.EOF {
			break
		} else if err != nil && strings.HasSuffix(report, outputCut) {
			steps = make([]step, maxLeanDeclarations+1)
		} else if err != nil {
			return invalid(err)
		} else {
			steps = append(steps, s)
		}
	}
	if len(steps) > maxLeanDeclarations {
		c.Messages = "The file states more than 1,000 things. Split it into smaller files.\n" + c.Messages
		return nil
	}
	slices.SortStableFunc(steps, func(a, b step) int { return a.First - b.First })
	lines, size := strings.Split(c.Solution, "\n"), 0
	list := make([]records.ProofStep, 0, len(steps))
	for _, s := range steps {
		if s.Key == "" || s.First < 1 || s.Last < s.First || s.Last > len(lines) {
			return invalid("a step's name or lines make no sense")
		}
		p := records.ProofStep{Key: s.Key, Name: s.Name, Doc: strings.TrimSpace(s.Doc), Source: strings.Join(lines[s.First-1:s.Last], "\n"), Done: s.Done}
		// A hostile report may give every step the whole file.
		if size += len(p.Key) + len(p.Name) + len(p.Doc) + len(p.Source); size > records.MaxLeanDeclarationsSize {
			c.Messages = "The file states more than 1 MiB of text. Split it into smaller files.\n" + c.Messages
			return nil
		}
		list = append(list, p)
	}
	room := min(maxProofGoals, records.MaxLeanDeclarationsSize-size)
	for _, g := range goals {
		// A goal belongs to the shortest step around it, and of two to the later.
		inner := -1
		for i, s := range steps {
			if s.First <= g.line && g.line <= s.Last && (inner < 0 || s.Last-s.First <= steps[inner].Last-steps[inner].First) {
				inner = i
			}
		}
		if inner < 0 {
			continue
		}
		if room -= len(g.text); room < 0 {
			break
		}
		list[inner].Goals = append(list[inner].Goals, g.text)
	}
	c.Steps = list
	why := unpermitted("Lykeion.result", final.Axioms)
	switch {
	case *final.States == "":
		why = "The file has no theorem Lykeion.result that states Statement or ¬ Statement."
	case !slices.Contains(final.Axioms, "sorryAx"):
		c.Finished = *final.States
	}
	if c.Accepted = why == ""; !c.Accepted {
		c.Messages = why + "\n" + c.Messages
	}
	return nil
}

// proofVerdict is the comparator's. Reason, of a rejection, is
// different_statement, unfinished, axiom or kernel. Used holds the Key of each
// records.ProofStep that the final theorem depends on, itself included.
type proofVerdict struct {
	Accepted         bool
	Reason, Messages string
	Used             []string
}

// proofRejections are the comparator's own, from before it runs a kernel.
var proofRejections = []struct {
	reason string
	says   *regexp.Regexp
}{
	{"different_statement", regexp.MustCompile(`(?m)^error: (Challenge and solution |Const does not match |Const not found in )`)},
	{"unfinished", regexp.MustCompile(`(?m)^error: Illegal axiom detected: 'sorryAx'`)},
	{"axiom", regexp.MustCompile(`(?m)^error: Illegal axiom detected: `)},
}

var proofRejected = regexp.MustCompile(proofRejections[0].says.String() + "|" + proofRejections[2].says.String())

// recheckProof has Lean's comparator decide whether solution proves statement,
// or its negation, as result says. The challenge comes from statement alone and
// is exported before any of the solution's code runs. That code reaches neither
// the challenge nor the judge, which reads only the two exports.
func (d *Door) recheckProof(ctx context.Context, pair envs.LeanPair, statement, solution, result string) (proofVerdict, error) {
	final, ok := finalStatement[result]
	if !ok {
		return proofVerdict{}, fmt.Errorf("%q is not a result", result)
	}
	if len(statement) > maxStatement || len(solution) > maxStatement {
		return proofVerdict{}, errors.New("the statement or the solution is larger than 256 KiB")
	}
	var v proofVerdict
	err := d.inLeanFolder(ctx, leanRecheckLimit, func(ctx context.Context, work string, root *os.Root) error {
		challenge, solved, judge := filepath.Join(work, "challenge"), filepath.Join(work, "solution"), filepath.Join(work, "judge")
		if err := errors.Join(leanProject(pair, challenge, "Statement.lean", statement), os.Mkdir(judge, 0o700),
			os.WriteFile(filepath.Join(challenge, "Challenge.lean"), []byte("import Statement\ntheorem Lykeion.result : "+final+" := sorry\n"), 0o600),
			os.WriteFile(filepath.Join(judge, "comparator.json"), []byte(comparatorConfig), 0o600)); err != nil {
			return err
		}
		for _, module := range []string{"Statement", "Challenge"} {
			messages, built, err := d.compileLean(ctx, pair, challenge, module, proofOptions...)
			if err == nil && !built {
				err = errors.New(tail(strings.TrimSpace(messages)))
			}
			if err != nil {
				return fmt.Errorf("the challenge: %w", err)
			}
		}
		theorem := []string{"Lykeion.result"}
		if err := d.exportLean(ctx, pair, challenge, "Challenge", theorem, filepath.Join(judge, "challenge.export")); err != nil {
			return fmt.Errorf("the challenge: %w", err)
		}

		if err := errors.Join(leanProject(pair, solved, "Solution.lean", solution), copyLeanCompiled(root, "challenge", "solution", "Statement")); err != nil {
			return err
		}
		messages, built, err := d.compileLean(ctx, pair, solved, "Solution", proofOptions...)
		if err != nil {
			return err
		}
		if !built {
			v = proofVerdict{Reason: "unfinished", Messages: messages}
			return nil
		}
		// In a folder that the solution's code never wrote, so that what is exported
		// is what the final theorem rests on, and nothing else.
		clean, export := filepath.Join(work, "export"), filepath.Join(judge, "solution.export")
		if err := errors.Join(leanProject(pair, clean, "Report.lean", leanProofReport), copyLeanCompiled(root, "challenge", "export", "Statement"),
			copyLeanCompiled(root, "solution", "export", "Solution")); err != nil {
			return err
		}
		if err := d.exportLean(ctx, pair, clean, "Solution", theorem, export); errors.Is(err, errLeanMissing) {
			v = proofVerdict{Reason: "different_statement", Messages: "The file has no theorem Lykeion.result.\n"}
			return nil
		} else if err != nil {
			return err
		}

		said, accepted, err := d.runJudge(ctx, pair, judge, proofRejected, "comparator", "--challenge-from-export=challenge.export", "--solution-from-export=solution.export")
		if err != nil {
			return err
		}
		if !accepted {
			v = proofVerdict{Reason: "kernel", Messages: said}
			for _, r := range proofRejections {
				if r.says.MatchString(said) {
					v.Reason = r.reason
					break
				}
			}
			return nil
		}
		report, err := d.reportOnProof(ctx, pair, clean, "solution")
		if err != nil {
			return err
		}
		c := records.ProofCheck{Solution: solution}
		if err := fillSteps(&c, report, nil); err != nil {
			return err
		}
		used, err := usedTheorems(export, c.Steps)
		v = proofVerdict{Accepted: true, Used: used}
		return err
	})
	if err != nil {
		return proofVerdict{}, err
	}
	v.Messages = cutProof(v.Messages, maxProofMessages)
	return v, nil
}

// escapeKey writes a part of a name as key in lean_proof_report.lean does.
var escapeKey = strings.NewReplacer(`\`, `\\`, ".", `\.`)

// usedTheorems lists the keys of the steps whose theorems are in an export.
func usedTheorems(path string, steps []records.ProofStep) (used []string, err error) {
	keys := map[string]bool{}
	for _, s := range steps {
		keys[s.Key] = true
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	type part struct {
		pre  int
		text string
	}
	names := map[int]part{}
	for lines := bufio.NewReader(f); ; {
		line, err := lines.ReadBytes('\n')
		if err == io.EOF && len(line) == 0 {
			return used, nil
		} else if err != nil && err != io.EOF {
			return nil, err
		}
		if !bytes.HasPrefix(line, []byte(`{"in":`)) && !bytes.HasPrefix(line, []byte(`{"thm":`)) {
			continue
		}
		var in struct {
			In  int
			Str *struct {
				Pre int
				Str string
			}
			Num *struct {
				Pre int
				I   json.Number
			}
			Thm *struct{ Name int }
		}
		if err := json.Unmarshal(line, &in); err != nil {
			return nil, fmt.Errorf("reading the solution's export: %w", err)
		}
		switch {
		case in.Str != nil:
			names[in.In] = part{in.Str.Pre, escapeKey.Replace(in.Str.Str)}
		case in.Num != nil:
			names[in.In] = part{in.Num.Pre, `\#` + in.Num.I.String()}
		case in.Thm != nil:
			var parts []string
			// A name comes after those it starts with, so this ends.
			for i := in.Thm.Name; i > 0; {
				p := names[i]
				parts = append(parts, p.text)
				if p.pre >= i {
					break
				}
				i = p.pre
			}
			slices.Reverse(parts)
			if key := strings.Join(parts, "."); keys[key] {
				used = append(used, key)
			}
		}
	}
}
