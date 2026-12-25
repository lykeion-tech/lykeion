package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"lykeion/server/internal/daemon/sandbox"
	"lykeion/server/internal/records"
)

const (
	proofStatement = "import Mathlib.Tactic\nopen Nat\n/-- Every number is small. -/\ndef Statement : Prop := ∀ n : Nat, n < 9\n"
	proofExamples  = "import Mathlib.Tactic\nimport Statement\nopen Nat\n/-- 1 is small. -/\ntheorem one : 1 < 9 := by decide\n"
	proofSolution  = "import Statement\n/-- 9 is not small. -/\ntheorem nine : ¬ 9 < 9 := by\n  trace_state\n  sorry\n/-- The end. -/\ntheorem Lykeion.result : ¬ Statement :=\n  fun h => nine (h 9)\n"
)

// proofLake is a lake that answers each command as its script says, and any
// other command with exit status 9.
type proofLake map[string]string

func buildOf(module, options string) string {
	return "env lean " + options + "-DautoImplicit=false -o " + compiledLean(module) + " " + module + ".lean"
}

func compiles(module string) string { return "echo " + module + " > " + compiledLean(module) }

func exportOf(module, names string) string {
	return "env leanexport " + module + " -- " + names + " " + strings.Join(leanTargets, " ")
}

const (
	parsesStatement = "env lean --run Parse.lean statement"
	parsesExamples  = "env lean --run Parse.lean examples"
	reportsProof    = "env lean --run Report.lean statement"
	listsExamples   = "env lean --run Report.lean"
	reportsSolution = "env lean --run Report.lean solution"
	checks          = "check --from-export check.export --paranoid --inadvisably-no-sandbox"
	compares        = "comparator --challenge-from-export=challenge.export --solution-from-export=solution.export --paranoid --inadvisably-no-sandbox"
)

func (l proofLake) with(command, script string) proofLake {
	c := proofLake{command: script}
	for k, v := range l {
		if k != command {
			c[k] = v
		}
	}
	return c
}

func (l proofLake) script() string {
	var b strings.Builder
	b.WriteString("case \"$*\" in\n")
	for command, script := range l {
		b.WriteString(shq(command) + ")\n" + script + "\n;;\n")
	}
	b.WriteString("*) echo \"no such command: $*\" >&2; exit 9 ;;\nesac\n")
	return b.String()
}

// parsed is the parser's list of source: kind, name, doc and last words of each
// command.
func parsed(t *testing.T, source string, commands ...[4]string) string {
	t.Helper()
	var b strings.Builder
	for _, c := range commands {
		at := strings.Index(source, c[3])
		if at < 0 {
			t.Fatalf("%q lacks %q", source, c[3])
		}
		line, _ := json.Marshal(map[string]any{"kind": c[0], "name": c[1], "doc": c[2], "line": 1, "end": at + len(c[3])})
		fmt.Fprintf(&b, "%s\n", line)
	}
	fmt.Fprintf(&b, `{"end":%d}`, len(source))
	return "cat <<'END'\n" + b.String() + "\nEND"
}

func statementLake(t *testing.T) proofLake {
	return proofLake{
		parsesStatement: parsed(t, proofStatement, [4]string{"import", "Mathlib.Tactic", "", "Mathlib.Tactic"}, [4]string{"open", "Nat", "", "open Nat"},
			[4]string{"def", "Statement", "Every number is small.", "n < 9"}),
		parsesExamples: parsed(t, proofExamples, [4]string{"import", "Mathlib.Tactic", "", "Mathlib.Tactic"}, [4]string{"import", "Statement", "", "Statement"},
			[4]string{"open", "Nat", "", "open Nat"}, [4]string{"theorem", "one", "1 is small.", "by decide"}),
		buildOf("Statement", ""): compiles("Statement"),
		reportsProof:             `echo '{"prop":true,"axioms":["propext"],"namespaces":[],"close":[],"unknown":[]}'`,
		buildOf("Examples", ""):  `[ "$(cat ` + compiledLean("Statement") + `)" = Statement ] || exit 9; ` + compiles("Examples"),
		listsExamples: "[ \"$(cat " + compiledLean("Statement") + " " + compiledLean("Examples") + " | tr '\\n' ' ')\" = 'Statement Examples ' ] || exit 9\ngrep -q '`Examples' Report.lean || exit 9\n" +
			`echo '{"exportable":true,"axioms":[],"doc":"1 is small.","first":4,"last":5,"name":"one","user":"one"}'`,
		exportOf("Examples", "one Statement"): exports,
		checks:                                `[ "$(ls)$(cat check.export)" = check.exportexported ] || exit 9; ` + ranJudge + "exit 0",
	}
}

func TestCheckStatement(t *testing.T) {
	lake := statementLake(t)
	report := func(s string) proofLake { return lake.with(reportsProof, "echo "+shq(s)) }
	const fine = `"axioms":[],"namespaces":[],"close":[],"unknown":[]}`
	imports := [4]string{"import", "Mathlib.Tactic", "", "Mathlib.Tactic"}
	for name, c := range map[string]struct {
		lake                proofLake
		statement, examples string
		close               []string
		want                string // why it is refused, or empty
	}{
		"accepted":               {lake: lake},
		"False → Prop":           {lake: report(`{"prop":false,` + fine), want: "Statement must be a definition of type Prop"},
		"universe parameters":    {lake: report(`{"prop":false,` + fine), want: "universe"},
		"sorry":                  {lake: report(`{"prop":true,"axioms":["propext","sorryAx"],"namespaces":[],"close":[],"unknown":[]}`), want: "Statement.lean is unfinished: it uses sorry."},
		"axiom":                  {lake: report(`{"prop":true,"axioms":["odd"],"namespaces":[],"close":[],"unknown":[]}`), want: "Statement.lean uses the axiom odd"},
		"sorry in the build":     {lake: lake.with(buildOf("Statement", ""), compiles("Statement")+"; echo 'Statement.lean:3:0: warning: declaration uses `sorry`'"), want: "Statement.lean is unfinished: it uses sorry."},
		"open into statement":    {lake: report(`{"prop":true,"axioms":[],"namespaces":["Nat.Prime"],"close":[],"unknown":[]}`), want: "An open in Examples.lean also opens Nat.Prime, which Statement.lean declares into."},
		"ambiguous, statement":   {lake: lake.with(buildOf("Statement", ""), compiles("Statement")+"; echo 'Statement.lean:2:0: warning: Ambiguous namespace `Nat`: it is'"), want: "An open in Statement.lean could mean more than one namespace."},
		"ambiguous, examples":    {lake: lake.with(buildOf("Examples", ""), compiles("Examples")+"; echo 'Examples.lean:2:0: warning: Ambiguous namespace `Nat`: it is'"), want: "An open in Examples.lean could mean more than one namespace."},
		"unknown theorem":        {lake: report(`{"prop":true,"axioms":[],"namespaces":[],"close":[],"unknown":["Nat.nope"]}`), close: []string{"Nat.nope"}, want: "Nat.nope is not a theorem of the Mathlib modules that Examples.lean imports."},
		"too many theorems":      {lake: lake, close: make([]string, 11), want: "at most 10"},
		"statement unreadable":   {lake: lake, statement: "def a\u200b := 1\n", want: "Statement.lean: Line 1 has an invisible character"},
		"examples unreadable":    {lake: lake, examples: "def a\u200b := 1\n", want: "Examples.lean: Line 1 has an invisible character"},
		"import not repeated":    {lake: lake.with(parsesExamples, parsed(t, proofExamples, [4]string{"import", "Statement", "", "Statement"}, [4]string{"theorem", "one", "A.", "by decide"})), want: "Examples.lean must import Mathlib.Tactic, as Statement.lean does."},
		"statement not used":     {lake: lake.with(parsesExamples, parsed(t, proofExamples, imports, [4]string{"theorem", "one", "A.", "by decide"})), want: "Examples.lean must import Statement."},
		"kept name":              {lake: lake.with(parsesStatement, parsed(t, proofStatement, imports, [4]string{"theorem", "Lykeion.result", "A.", "n < 9"})), want: "Lykeion.result"},
		"kept namespace":         {lake: lake.with(parsesStatement, parsed(t, proofStatement, imports, [4]string{"namespace", "Lykeion", "", "open Nat"}, [4]string{"def", "Lykeion.Statement", "A.", "n < 9"})), want: "Lykeion"},
		"statement fails":        {lake: lake.with(buildOf("Statement", ""), "echo 'Statement.lean:3:0: error: no'; exit 1"), want: "Statement.lean:3:0: error: no"},
		"failing example":        {lake: lake.with(buildOf("Examples", ""), "echo 'Examples.lean:4:0: error: no'; exit 1"), want: "Examples.lean:4:0: error: no"},
		"unfinished example":     {lake: lake.with(listsExamples, `echo '{"exportable":true,"axioms":["sorryAx"],"doc":"","first":4,"last":5,"name":"one","user":"one"}'`), want: "one is unfinished"},
		"example, judge says no": {lake: lake.with(checks, ranJudge+"echo 'error: nanoda exited with 101' >&2; exit 1"), want: "Lean's own judge rejected this file."},
	} {
		t.Run(name, func(t *testing.T) {
			d, pair := leanDoor(t, c.lake.script(), nil)
			statement, examples := proofStatement, proofExamples
			if c.statement != "" {
				statement = c.statement
			}
			if c.examples != "" {
				examples = c.examples
			}
			r, err := d.checkStatement(t.Context(), pair, statement, examples, c.close)
			must(t, err)
			if r.Accepted != (c.want == "") || !strings.Contains(r.Messages, c.want) {
				t.Fatalf("accepted %v: %q", r.Accepted, r.Messages)
			}
			if r.Tool != "check_statement" || r.Statement != statement || r.StatementSHA256 != records.StatementSHA256(statement) || r.Examples != examples || r.LeanVersion != pair.Toolchain || r.MathlibCommit != pair.Commit {
				t.Fatalf("%+v", r)
			}
			if r.Accepted && (len(r.Entries) != 3 || r.Entries[2].Name != "Statement" || len(r.ExampleEntries) != 4) {
				t.Fatalf("%+v %+v", r.Entries, r.ExampleEntries)
			}
		})
	}
}

// The report is asked only for what it can answer without the text of either
// file, and its answer is what the person sees.
func TestCheckStatementLooksUpTheorems(t *testing.T) {
	asked := filepath.Join(t.TempDir(), "asked")
	lake := statementLake(t).with(reportsProof, "cp names.json "+shq(asked)+`; echo '{"prop":true,"axioms":[],"namespaces":[],"close":[{"name":"Nat.le_refl","statement":"∀ (n : ℕ), n ≤ n"}],"unknown":[]}'`)
	lake[parsesExamples] = strings.Replace(lake[parsesExamples], `"kind":"open"`, `"also":["Nat.Prime"],"kind":"open"`, 1)
	d, pair := leanDoor(t, lake.script(), nil)
	r, err := d.checkStatement(t.Context(), pair, proofStatement, proofExamples, []string{"Nat.le_refl"})
	must(t, err)
	if !r.Accepted || !reflect.DeepEqual(r.Close, []records.MathlibMatch{{Name: "Nat.le_refl", Statement: "∀ (n : ℕ), n ≤ n"}}) {
		t.Fatalf("%+v", r)
	}
	b, err := os.ReadFile(asked)
	must(t, err)
	if string(b) != `{"close":["Nat.le_refl"],"imports":["Mathlib.Tactic"],"opens":["Nat.Prime"]}` {
		t.Fatalf("%s", b)
	}
}

func TestCheckStatementMachineProblems(t *testing.T) {
	lake := statementLake(t)
	for name, c := range map[string]struct{ command, script, want string }{
		"parser killed":   {parsesStatement, "exit 137", "137"},
		"no compiled":     {buildOf("Statement", ""), "exit 0", "Statement.olean"},
		"report fails":    {reportsProof, "echo broken >&2; exit 1", "broken"},
		"report says no":  {reportsProof, "echo nonsense", "report"},
		"report is empty": {reportsProof, "echo '{}'", "report"},
		"kernel killed":   {checks, ranJudge + "echo 'error: nanoda exited with 137' >&2; exit 1", "137"},
		"full disk":       {buildOf("Examples", ""), "echo 'no space left on device'; exit 1", "space"},
	} {
		t.Run(name, func(t *testing.T) {
			d, pair := leanDoor(t, lake.with(c.command, c.script).script(), nil)
			if r, err := d.checkStatement(t.Context(), pair, proofStatement, proofExamples, nil); err == nil || !strings.Contains(err.Error(), c.want) || !reflect.DeepEqual(r, records.ProofCheck{}) {
				t.Fatalf("%+v %v", r, err)
			}
		})
	}
}

// solutionLake checks a solution whose build prints said and whose report is
// states, axioms and then steps.
func solutionLake(said, states, axioms string, steps ...string) proofLake {
	return proofLake{
		buildOf("Statement", ""): "[ \"$(cat Statement.lean)\" = " + shq(strings.TrimSpace(proofStatement)) + " ] || exit 9; " + compiles("Statement"),
		// The solution's code may write its own copy of the statement.
		buildOf("Solution", "--json "): "echo forged > " + compiledLean("Statement") + "; " + compiles("Solution") + "; printf %s " + shq(said),
		reportsSolution: "[ \"$(cat " + compiledLean("Statement") + ")\" = Statement ] || exit 9\ncat <<'END'\n" +
			`{"states":"` + states + `","axioms":` + axioms + "}\n" + strings.Join(steps, "\n") + "\nEND",
	}
}

func TestCheckProofFinished(t *testing.T) {
	for name, c := range map[string]struct {
		states, axioms, finished string
		accepted                 bool
		says                     string
	}{
		"proved":         {"proved", `["propext"]`, records.Proved, true, ""},
		"disproved":      {"disproved", `[]`, records.Disproved, true, ""},
		"sorry":          {"proved", `["propext","sorryAx"]`, "", false, "Lykeion.result is unfinished: it uses sorry."},
		"another's name": {"", `[]`, "", false, "Lykeion.result"},
		"own axiom":      {"proved", `["odd"]`, records.Proved, false, "Lykeion.result uses the axiom odd, which is not permitted."},
	} {
		t.Run(name, func(t *testing.T) {
			d, pair := leanDoor(t, solutionLake("", c.states, c.axioms).script(), nil)
			r, err := d.checkProof(t.Context(), pair, proofStatement, proofSolution)
			must(t, err)
			if r.Finished != c.finished || r.Accepted != c.accepted || !strings.Contains(r.Messages, c.says) || c.says == "" && r.Messages != "" {
				t.Fatalf("%+v", r)
			}
			if r.Tool != "check_proof" || r.Solution != proofSolution || r.StatementSHA256 != records.StatementSHA256(proofStatement) {
				t.Fatalf("%+v", r)
			}
		})
	}
}

func TestCheckProofGoals(t *testing.T) {
	lake := solutionLake(`{"severity":"information","pos":{"line":4,"column":2},"data":"⊢ ¬9 < 9","fileName":"Solution.lean"}
{"severity":"information","pos":{"line":4,"column":2},"data":"Nat : Type","fileName":"Solution.lean"}
{"severity":"warning","pos":{"line":3,"column":8},"data":"declaration uses `+"`sorry`"+`","fileName":"Solution.lean"}
{"severity":"information","pos":{"line":1,"column":0},"data":"⊢ elsewhere","fileName":"Solution.lean"}
not a message
`, "disproved", `["sorryAx"]`,
		// The report's order is not the file's.
		`{"key":"Lykeion.result","name":"Lykeion.result","doc":"The end. ","first":6,"last":8,"done":false}`,
		`{"key":"nine","name":"nine","doc":"9 is not small. ","first":2,"last":5,"done":false}`)
	d, pair := leanDoor(t, lake.script(), nil)
	r, err := d.checkProof(t.Context(), pair, proofStatement, proofSolution)
	must(t, err)
	want := []records.ProofStep{
		{Key: "nine", Name: "nine", Doc: "9 is not small.", Source: "/-- 9 is not small. -/\ntheorem nine : ¬ 9 < 9 := by\n  trace_state\n  sorry", Goals: []string{"⊢ ¬9 < 9"}},
		{Key: "Lykeion.result", Name: "Lykeion.result", Doc: "The end.", Source: "/-- The end. -/\ntheorem Lykeion.result : ¬ Statement :=\n  fun h => nine (h 9)"},
	}
	if r.Accepted || !reflect.DeepEqual(r.Steps, want) {
		t.Fatalf("%+v", r.Steps)
	}
	if want := "Lykeion.result is unfinished: it uses sorry.\nSolution.lean:4:2: ⊢ ¬9 < 9\nSolution.lean:4:2: Nat : Type\nSolution.lean:3:8: warning: declaration uses `sorry`\nSolution.lean:1:0: ⊢ elsewhere\nnot a message\n"; r.Messages != want {
		t.Fatalf("%q", r.Messages)
	}
}

func TestCheckProofThatDoesNotBuild(t *testing.T) {
	lake := solutionLake("", "proved", "[]", `{"key":"nine","name":"nine","doc":"A.","first":2,"last":5,"done":true}`)
	d, pair := leanDoor(t, lake.with(buildOf("Solution", "--json "), `printf '%s\n' '{"severity":"error","pos":{"line":4,"column":2},"data":"unsolved goals\n⊢ False","fileName":"Solution.lean"}'; exit 1`).script(), nil)
	r, err := d.checkProof(t.Context(), pair, proofStatement, proofSolution)
	must(t, err)
	if r.Accepted || r.Finished != "" || r.Steps != nil || r.Messages != "Lean could not build this file.\nSolution.lean:4:2: error: unsolved goals\n⊢ False\n" {
		t.Fatalf("%+v", r)
	}
	r, err = d.checkProof(t.Context(), pair, proofStatement, strings.Repeat("a", maxStatement+1))
	must(t, err)
	if r.Accepted || r.Messages != "The file is larger than 256 KiB.\n" {
		t.Fatalf("%q", r.Messages)
	}
	// The statement built when it was approved.
	d, pair = leanDoor(t, lake.with(buildOf("Statement", ""), "echo 'Statement.lean:1:0: error: no'; exit 1").script(), nil)
	if r, err := d.checkProof(t.Context(), pair, proofStatement, proofSolution); err == nil {
		t.Fatalf("%+v", r)
	}
}

func TestCheckProofLimitsItsSteps(t *testing.T) {
	step := `{"key":"nine","name":"nine","doc":"A.","first":1,"last":%d,"done":true}`
	for name, c := range map[string]struct {
		solution, step string
		n              int
		want           string
	}{
		"1,000 steps": {proofSolution, fmt.Sprintf(step, 1), 1000, ""},
		"1,001 steps": {proofSolution, fmt.Sprintf(step, 1), 1001, "more than 1,000 things"},
		"1 MiB":       {strings.Repeat("x\n", 100<<10), fmt.Sprintf(step, 100<<10), 6, "more than 1 MiB"},
	} {
		t.Run(name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "report")
			must(t, os.WriteFile(file, []byte(`{"states":"proved","axioms":[]}`+"\n"+strings.Repeat(c.step+"\n", c.n)), 0o600))
			goal := `{"severity":"information","pos":{"line":1},"data":"⊢ ` + strings.Repeat("x", 1<<20) + `","fileName":"Solution.lean"}`
			lake := solutionLake("", "", "[]").with(reportsSolution, "cat "+shq(file)).with(buildOf("Solution", "--json "), compiles("Solution")+"; cat "+shq(writeTemp(t, goal)))
			d, pair := leanDoor(t, lake.script(), nil)
			r, err := d.checkProof(t.Context(), pair, proofStatement, c.solution)
			must(t, err)
			if r.Accepted != (c.want == "") || !strings.Contains(r.Messages, c.want) || !r.Accepted && r.Steps != nil {
				t.Fatalf("%v %d %.200q", r.Accepted, len(r.Steps), r.Messages)
			}
			if b, _ := json.Marshal(r); len(b) > 2<<20 {
				t.Fatalf("a check of %d bytes", len(b))
			}
		})
	}
}

// recheckLake rechecks a proof; the judge needs both exports.
func recheckLake(final string) proofLake {
	const nameLines = `{"in":1,"str":{"pre":0,"str":"nine"}}
{"in":2,"str":{"pre":0,"str":"Lykeion"}}
{"in":3,"str":{"pre":2,"str":"result"}}
{"in":4,"str":{"pre":0,"str":"no_comment"}}
{"in":5,"str":{"pre":0,"str":"h"}}
{"in":6,"str":{"pre":0,"str":"_private"}}
{"in":7,"str":{"pre":6,"str":"Solution"}}
{"in":8,"num":{"i":0,"pre":7}}
{"in":9,"str":{"pre":8,"str":"small"}}
{"in":10,"str":{"pre":0,"str":"Decidable"}}
{"in":11,"str":{"pre":10,"str":"em"}}
{"thm":{"all":[11],"levelParams":[],"name":11,"type":1,"value":1}}
{"thm":{"all":[1],"levelParams":[],"name":1,"type":1,"value":1}}
{"thm":{"all":[4],"levelParams":[],"name":4,"type":1,"value":1}}
{"thm":{"all":[9],"levelParams":[],"name":9,"type":1,"value":1}}
{"thm":{"all":[3],"levelParams":[],"name":3,"type":1,"value":1}}`
	// Beside what the solution's code left, the exporter could run its project file.
	clean := "[ \"$(cat " + compiledLean("Statement") + " " + compiledLean("Solution") + " | tr '\\n' ' ')\" = 'Statement Solution ' ] && ! grep -q forged lakefile.toml || exit 9\n"
	built := func(modules string) string {
		return `[ "$(cd ` + leanLibrary + `; ls | tr '\n' ' ')" = '` + modules + `' ] || exit 9; `
	}
	return proofLake{
		buildOf("Statement", ""):                "[ \"$(cat Statement.lean)\" = " + shq(strings.TrimSpace(proofStatement)) + " ] || exit 9; " + compiles("Statement"),
		buildOf("Challenge", ""):                "[ \"$(cat Challenge.lean)\" = " + shq("import Statement\ntheorem Lykeion.result : "+final+" := sorry") + " ] || exit 9; " + compiles("Challenge") + "; echo 'warning: declaration uses `sorry`'",
		exportOf("Challenge", "Lykeion.result"): built("Challenge.olean Statement.olean ") + "echo challenge",
		buildOf("Solution", ""):                 built("Statement.olean ") + compiles("Solution") + "; echo forged > lakefile.toml; echo forged > " + compiledLean("Statement"),
		exportOf("Solution", "Lykeion.result"):  clean + "cat <<'END'\n" + nameLines + "\nEND",
		compares: `[ "$(ls | tr '\n' ' ')" = "challenge.export comparator.json solution.export " ] || exit 9
[ "$(cat challenge.export)" = challenge ] || exit 9
[ "$(cat comparator.json)" = '{"challenge_module":"Challenge","solution_module":"Solution","theorem_names":["Lykeion.result"],"permitted_axioms":["propext","Quot.sound","Classical.choice"]}' ] || exit 9
` + ranJudge + "exit 0",
		reportsSolution: clean + `cat <<'END'
{"states":"disproved","axioms":[]}
{"key":"nine","name":"nine","doc":"A.","first":2,"last":5,"done":true}
{"key":"Decidable\\.em","name":"Decidable.em","doc":"Every number is prime.","first":2,"last":5,"done":false}
{"key":"_private.Solution.\\#0.small","name":"small","doc":"A.","first":2,"last":5,"done":true}
{"key":"unused","name":"unused","doc":"A.","first":2,"last":5,"done":true}
{"key":"Lykeion.result","name":"Lykeion.result","doc":"A.","first":6,"last":8,"done":true}
END`,
	}
}

const recheckedDisproof = "¬ _root_.Statement"

func TestRecheckProofVerdicts(t *testing.T) {
	lake := recheckLake(recheckedDisproof)
	says := func(s string) proofLake { return lake.with(compares, "echo \"error: "+s+"\" >&2; exit 1") }
	for name, c := range map[string]struct {
		lake         proofLake
		reason, want string
	}{
		"accepted":          {lake, "", ""},
		"other statement":   {says("Challenge and solution theorem statement do not match: 'Lykeion.result'"), "different_statement", "do not match"},
		"other definition":  {says("Const does not match between challenge and target 'IsPrime'"), "different_statement", "IsPrime"},
		"not a theorem":     {says("Challenge and solution constant kind don't match: 'Lykeion.result'"), "different_statement", "kind"},
		"no such theorem":   {lake.with(exportOf("Solution", "Lykeion.result"), "echo 'PANIC: Constant Lykeion.result not found in environment.' >&2"), "different_statement", "Lykeion.result"},
		"sorry":             {says("Illegal axiom detected: 'sorryAx'"), "unfinished", "sorryAx"},
		"does not build":    {lake.with(buildOf("Solution", ""), "echo 'Solution.lean:4:2: error: unsolved goals'; exit 1"), "unfinished", "unsolved goals"},
		"axiom":             {says("Illegal axiom detected: 'odd'"), "axiom", "odd"},
		"kernel":            {lake.with(compares, ranJudge+"echo 'nanoda kernel rejected the solution'; echo 'error: nanoda exited with 101' >&2; exit 1"), "kernel", "nanoda exited with 101"},
		"name of a problem": {says("Const does not match between challenge and target 'exited with 137'"), "different_statement", "137"},
	} {
		t.Run(name, func(t *testing.T) {
			d, pair := leanDoor(t, c.lake.script(), nil)
			v, err := d.recheckProof(t.Context(), pair, proofStatement, proofSolution, records.Disproved)
			must(t, err)
			if v.Accepted != (c.reason == "") || v.Reason != c.reason || !strings.Contains(v.Messages, c.want) {
				t.Fatalf("%+v", v)
			}
			if v.Accepted && !slices.Equal(v.Used, []string{"nine", `_private.Solution.\#0.small`, "Lykeion.result"}) || !v.Accepted && v.Used != nil {
				t.Fatalf("%q", v.Used)
			}
		})
	}
	t.Run("proved", func(t *testing.T) {
		d, pair := leanDoor(t, recheckLake("_root_.Statement").script(), nil)
		if v, err := d.recheckProof(t.Context(), pair, proofStatement, proofSolution, records.Proved); err != nil || !v.Accepted {
			t.Fatalf("%+v %v", v, err)
		}
	})
}

func TestRecheckProofMachineProblems(t *testing.T) {
	lake := recheckLake(recheckedDisproof)
	judge := func(s string) proofLake { return lake.with(compares, s) }
	for name, c := range map[string]struct {
		lake   proofLake
		result string
		want   string
	}{
		"can't start":          {judge("echo 'error: needs git' >&2; exit 2"), records.Disproved, "exit status 2"},
		"killed kernel":        {judge(ranJudge + "echo 'error: nanoda exited with 137' >&2; exit 1"), records.Disproved, "137"},
		"judge killed":         {judge("exit 137"), records.Disproved, "137"},
		"cut export":           {judge("echo 'error: Invalid JSON' >&2; exit 1"), records.Disproved, "Invalid JSON"},
		"unknown rejection":    {judge("echo 'error: something new' >&2; exit 1"), records.Disproved, "something new"},
		"incomplete export":    {judge("echo \"error: Constant not found in solution 'x'\" >&2; exit 1"), records.Disproved, "not found"},
		"full disk":            {judge(ranJudge + "echo 'error: no space left on device' >&2; exit 1"), records.Disproved, "space"},
		"full disk, solution":  {lake.with(buildOf("Solution", ""), "echo 'no space left on device'; exit 1"), records.Disproved, "space"},
		"solution not started": {lake.with(buildOf("Solution", ""), "echo 'execvp: no' >&2; exit 1"), records.Disproved, "execvp"},
		"export fails":         {lake.with(exportOf("Solution", "Lykeion.result"), "echo broken >&2; exit 1"), records.Disproved, "broken"},
		"statement fails":      {lake.with(buildOf("Statement", ""), "echo 'Statement.lean:1:0: error: no'; exit 1"), records.Disproved, "error: no"},
		"challenge fails":      {lake.with(buildOf("Challenge", ""), "echo 'Challenge.lean:1:0: error: no'; exit 1"), records.Disproved, "error: no"},
		"challenge's export":   {lake.with(exportOf("Challenge", "Lykeion.result"), "echo 'Constant Lykeion.result not found in environment.' >&2"), records.Disproved, "not found"},
		"no such result":       {lake, "maybe", "maybe"},
	} {
		t.Run(name, func(t *testing.T) {
			d, pair := leanDoor(t, c.lake.script(), nil)
			if v, err := d.recheckProof(t.Context(), pair, proofStatement, proofSolution, c.result); err == nil || !strings.Contains(err.Error(), c.want) || !reflect.DeepEqual(v, proofVerdict{}) {
				t.Fatalf("%+v %v", v, err)
			}
		})
	}
	t.Run("too large", func(t *testing.T) {
		s := &sandboxed{}
		d, pair := leanDoor(t, lake.script(), func(d *Door) { d.wrap = stubSandbox(s) })
		big := strings.Repeat("a", maxStatement+1)
		for _, c := range [][2]string{{big, proofSolution}, {proofStatement, big}} {
			if v, err := d.recheckProof(t.Context(), pair, c[0], c[1], records.Disproved); err == nil || !strings.Contains(err.Error(), "larger than 256 KiB") {
				t.Errorf("%+v %v", v, err)
			}
		}
		if r, err := d.checkProof(t.Context(), pair, big, proofSolution); err == nil || !strings.Contains(err.Error(), "larger than 256 KiB") {
			t.Errorf("%+v %v", r.Accepted, err)
		}
		if commands, _ := s.seen(); len(commands) != 0 {
			t.Errorf("Lean ran %d times", len(commands))
		}
	})
	t.Run("literal", func(t *testing.T) {
		d, pair := leanDoor(t, judge(ranJudge+"echo \"uncaught exception: at a: (kernel) unknown constant 'String.ofList'\" >&2; echo 'error: lean4lean exited with 1' >&2; exit 1").script(), nil)
		if _, err := d.recheckProof(t.Context(), pair, proofStatement, proofSolution, records.Disproved); !errors.Is(err, errLeanLiteral) {
			t.Fatal(err)
		}
	})
	t.Run("deadline", func(t *testing.T) {
		d, pair := leanDoor(t, judge("exec sleep 60").script(), func(d *Door) { d.LeanTimeout = 3 * time.Second })
		if _, err := d.recheckProof(t.Context(), pair, proofStatement, proofSolution, records.Disproved); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
	})
}

func TestRecheckProofFoldersAreIsolated(t *testing.T) {
	s := &sandboxed{}
	d, pair := leanDoor(t, recheckLake(recheckedDisproof).script(), func(d *Door) { d.wrap = stubSandbox(s) })
	v, err := d.recheckProof(t.Context(), pair, proofStatement, proofSolution, records.Disproved)
	must(t, err)
	commands, policies := s.seen()
	var folders []string
	for i, p := range policies {
		work := filepath.Dir(p.Write[0])
		if !p.NoNetwork || len(p.Write) != 1 || !slices.Equal(p.Read, []string{pair.Dir}) || !slices.Contains(p.RestrictedRoots, work) {
			t.Fatalf("policy %+v", p)
		}
		folders = append(folders, filepath.Base(p.Write[0]))
		if slices.Contains(commands[i], "--inadvisably-no-sandbox") != (i == 5) {
			t.Errorf("%q", commands[i])
		}
	}
	// The challenge is done before any of the solution's code runs.
	if !v.Accepted || !slices.Equal(folders, []string{"challenge", "challenge", "challenge", "solution", "export", "judge", "export"}) {
		t.Fatalf("%+v %q", v, folders)
	}

	if err := sandbox.Check(t.Context()); err != nil {
		t.Skip("no sandbox: ", err)
	}
	lake := recheckLake(recheckedDisproof)
	lake[buildOf("Solution", "")] += `
for f in challenge judge; do
	echo x 2>/dev/null > ../$f/planted && echo WROTE; echo x 2>/dev/null > ../$f/challenge.export && echo WROTE
	cat ../$f/Challenge.lean ../$f/challenge.export 2>/dev/null && echo READ
done > said
[ ! -s said ] || { cat said; exit 1; }`
	lake[compares] = "cat ../solution/Solution.lean ../challenge/Challenge.lean 2>/dev/null && exit 9\n" + lake[compares]
	d, pair = leanDoor(t, lake.script(), func(d *Door) { d.wrap = nil })
	if v, err := d.recheckProof(t.Context(), pair, proofStatement, proofSolution, records.Disproved); err != nil || !v.Accepted {
		t.Fatalf("%+v %v", v, err)
	}
}

// A solution's code prints what it likes, and gives its theorems any lines.
func TestProofOutputStaysSmall(t *testing.T) {
	message := func(line int, text string) string {
		b, _ := json.Marshal(map[string]any{"severity": "information", "pos": map[string]int{"line": line}, "data": text, "fileName": "Solution.lean"})
		return string(b) + "\n"
	}
	file := func(text string) string { return "cat " + shq(writeTemp(t, text)) }
	var steps strings.Builder
	steps.WriteString(`{"states":"proved","axioms":[]}` + "\n")
	for i := range 999 {
		fmt.Fprintf(&steps, `{"key":"s%d","name":"s","doc":"A.","first":1,"last":8,"done":true}`+"\n", i)
	}
	steps.WriteString(`{"key":"inner","name":"inner","doc":"A.","first":3,"last":5,"done":false}` + "\n")
	said := message(4, "⊢ "+strings.Repeat("é", 1<<20)) + strings.Repeat(message(4, "⊢ "+strings.Repeat("x", 3000)), 500)
	lake := solutionLake("", "", "[]").with(reportsSolution, file(steps.String())).with(buildOf("Solution", "--json "), compiles("Solution")+"; "+file(said))
	d, pair := leanDoor(t, lake.script(), nil)
	r, err := d.checkProof(t.Context(), pair, proofStatement, proofSolution)
	must(t, err)
	if len(r.Steps) != 1000 {
		t.Fatalf("%d steps", len(r.Steps))
	}
	size := 0
	for _, step := range r.Steps {
		if (step.Key == "inner") != (step.Goals != nil) {
			t.Fatalf("%s has %d goals", step.Key, len(step.Goals))
		}
		for _, g := range step.Goals {
			if size += len(g); len(g) > maxProofGoal+len(proofCut) || !utf8.ValidString(g) {
				t.Fatalf("a goal of %d bytes", len(g))
			}
		}
	}
	if size == 0 || size > maxProofGoals {
		t.Fatalf("goals of %d bytes", size)
	}
	short := func(messages, start string) {
		t.Helper()
		if !strings.HasPrefix(messages, start) || !strings.HasSuffix(messages, proofCut) || len(messages) > maxProofMessages+len(proofCut) || !utf8.ValidString(messages) {
			t.Fatalf("messages of %d bytes: %.80q", len(messages), messages)
		}
	}
	short(r.Messages, "Solution.lean:4:0: ⊢ é")

	long := file(strings.Repeat("Solution.lean:1:0: error: no\n", 10<<10)) + "; exit 1"
	d, pair = leanDoor(t, recheckLake(recheckedDisproof).with(buildOf("Solution", ""), long).script(), nil)
	v, err := d.recheckProof(t.Context(), pair, proofStatement, proofSolution, records.Disproved)
	must(t, err)
	short(v.Messages, "Lean could not build")
	d, pair = leanDoor(t, statementLake(t).with(buildOf("Examples", ""), long).script(), nil)
	c, err := d.checkStatement(t.Context(), pair, proofStatement, proofExamples, nil)
	must(t, err)
	short(c.Messages, "Examples.lean was refused.")
}
