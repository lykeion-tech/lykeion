package daemon

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"lykeion/server/internal/daemon/envs"
	"lykeion/server/internal/proof"
	"lykeion/server/internal/records"
	"lykeion/server/pkg/agent"
	db "lykeion/server/pkg/db/generated"
)

// TestRealEnvsRunInTheSandbox runs the real bases' interpreters through the
// door, in the sandbox the door builds for them. The bases' parent folder
// stands in for the home folder they live in, as ~/.lyk/envs does, so
// everything else in it is hidden from the code.
func TestRealEnvsRunInTheSandbox(t *testing.T) {
	if os.Getenv("LYK_TEST_ENVS") != "1" {
		t.Skip("set LYK_TEST_ENVS=1 and LYK_TEST_ENVS_DIR to built bases to run real environments in the sandbox")
	}
	bases := envs.NewBases(os.Getenv("LYK_TEST_ENVS_DIR"))
	for _, lang := range []string{envs.Python, envs.R, envs.Julia} {
		if !bases.Ready(lang) {
			t.Fatalf("the %s base isn't ready in LYK_TEST_ENVS_DIR", lang)
		}
	}
	home := filepath.Dir(bases.Dir)
	secret := filepath.Join(tempIn(t, home, "secret-"), "id_rsa")
	must(t, os.WriteFile(secret, []byte("PRIVATE KEY"), 0o600))
	studies := filepath.Join(bases.Dir, "studies")
	t.Cleanup(func() { os.RemoveAll(studies) })
	study := filepath.Join(studies, "w", "s")
	must(t, os.MkdirAll(study, 0o755))
	other := filepath.Join(studies, "w", "other", "notes.txt")
	must(t, os.MkdirAll(filepath.Dir(other), 0o755))
	must(t, os.WriteFile(other, []byte("OTHER STUDY"), 0o600))
	run := tempIn(t, home, "run-")
	old := toolTimeout
	toolTimeout = 15 * time.Minute
	t.Cleanup(func() { toolTimeout = old })

	l := newLykeion(t)
	d := newRunDoor(t, l, run, func(d *Door) {
		d.home = home
		d.interp = nil
		d.Study = envs.ForStudy(bases, study)
	})
	tool := func(name string, args map[string]any) string {
		t.Helper()
		start := time.Now()
		got, err := useTool(t, d, name, args)
		if err != nil {
			t.Fatalf("%s %v: %v", name, args, err)
		}
		t.Logf("%s %v in %s:\n%s", name, args, time.Since(start).Round(time.Millisecond), got)
		return got
	}
	cell := func(lang, code string) string {
		t.Helper()
		return tool("run_code", map[string]any{"language": lang, "code": code})
	}
	script := func(name, code string) string {
		t.Helper()
		must(t, os.WriteFile(filepath.Join(run, name), []byte(code), 0o644))
		return tool("run_script", map[string]any{"path": name})
	}

	if got := cell("python", `import numpy, pandas, matplotlib
matplotlib.use("Agg")
import matplotlib.pyplot as plt
plt.plot([1, 2])
plt.savefig("plot.png")
print(int(numpy.arange(3).sum()))`); !strings.HasPrefix(got, "run:x1\n3\n") {
		t.Errorf("python cell: %q", got)
	}
	if _, err := os.Stat(filepath.Join(run, "plot.png")); err != nil {
		t.Errorf("the plot was not saved in the run folder: %v", err)
	}
	if got := cell("python", `import subprocess, sys
r = subprocess.run([sys.executable, "-m", "pip", "install", "--quiet", "tabulate"], capture_output=True, text=True)
print("pip exit", r.returncode, r.stderr[-2000:])`); !strings.Contains(got, "pip exit 0") {
		t.Errorf("pip install: %q", got)
	}
	if got := script("tab.py", "import tabulate\nprint(tabulate.__file__)\n"); !strings.Contains(got, filepath.Join(study, "python")) {
		t.Errorf("tabulate is not in the study folder: %q", got)
	}
	if runs, _ := l.recorded(); !strings.Contains(fmt.Sprint(runs[len(runs)-1]["packages"]), "tabulate==") {
		t.Errorf("the run's packages miss tabulate: %v", runs[len(runs)-1]["packages"])
	}
	if got := script("pool.py", `from multiprocessing import Pool
if __name__ == "__main__":
    with Pool(2) as p:
        print(sum(p.map(abs, [-1, -2])))
`); !strings.HasSuffix(got, "\n3\n") {
		t.Errorf("multiprocessing: %q", got)
	}

	probe := filepath.Join(home, "lyk-sandbox-probe")
	got := script("peek.py", fmt.Sprintf(`import os
for f in (%q, %q):
    try:
        print(open(f).read())
    except OSError as e:
        print("refused", e.errno)
try:
    os.listdir(%q)
    print("listed")
except OSError as e:
    print("refused", e.errno)
try:
    open(%q, "w").write("x")
    print("wrote")
except OSError as e:
    print("refused", e.errno)
`, secret, other, home, probe))
	// bwrap shows the code an empty home holding only what it binds in
	refusals := 4
	if runtime.GOOS == "linux" {
		refusals = 3
	}
	if strings.Contains(got, "PRIVATE KEY") || strings.Contains(got, "OTHER STUDY") || strings.Count(got, "refused") != refusals {
		t.Errorf("the script reached the home folder: %q", got)
	}
	if _, err := os.Stat(probe); err == nil {
		os.Remove(probe)
		t.Error("the script wrote the home folder")
	}
	if got := cell("python", fmt.Sprintf("print(open(%q).read())", secret)); strings.Contains(got, "PRIVATE KEY") || !strings.Contains(got, "Error") {
		t.Errorf("a cell read the key: %q", got)
	}

	if got := cell("r", `f <- tempfile(); writeLines("r ok", f); cat(readLines(f), sum(1:3))`); !strings.HasSuffix(got, "r ok 6") {
		t.Errorf("r cell: %q", got)
	}
	if got := cell("r", `install.packages("praise", quiet = TRUE); library(praise); cat(find.package("praise"))`); !strings.Contains(got, filepath.Join(study, "r", "library", "praise")) {
		t.Errorf("praise is not in the study's R library: %q", got)
	}
	if got := script("a.R", "cat(sum(1:4))\n"); !strings.HasSuffix(got, "\n10") {
		t.Errorf("r script: %q", got)
	}

	if got := cell("julia", "using DataFrames; println(nrow(DataFrame(a = [1, 2])))"); !strings.HasSuffix(got, "\n2\n") {
		t.Errorf("julia cell: %q", got)
	}
	// A package the study adds is precompiled into the study's own depot.
	if got := cell("julia", `using Pkg; Pkg.add("Example"); using Example; println(hello("depot"))`); !strings.Contains(got, "Hello, depot") {
		t.Errorf("julia add: %q", got)
	}
	if cached, _ := filepath.Glob(filepath.Join(study, "julia", "depot", "compiled", "*", "Example", "*.ji")); len(cached) == 0 {
		t.Error("Example was not precompiled into the study's depot")
	}
	if got := script("a.jl", "println(1 + 1)\n"); !strings.HasSuffix(got, "\n2\n") {
		t.Errorf("julia script: %q", got)
	}
}

// tempIn is a fresh folder in dir, removed when the test ends.
func tempIn(t *testing.T, dir, pattern string) string {
	t.Helper()
	p, err := os.MkdirTemp(dir, pattern)
	must(t, err)
	t.Cleanup(func() { os.RemoveAll(p) })
	return p
}

func TestRealCondaSetup(t *testing.T) {
	if os.Getenv("LYK_TEST_ENVS") != "1" {
		t.Skip("set LYK_TEST_ENVS=1 and LYK_TEST_ENVS_DIR to built bases")
	}
	if runtime.GOOS != "darwin" {
		t.Skip("real conda setup check runs on macOS")
	}
	bases := envs.NewBases(os.Getenv("LYK_TEST_ENVS_DIR"))
	if !bases.Ready(envs.Python) {
		t.Fatal("Python base is not ready")
	}
	study, run := t.TempDir(), t.TempDir()
	old := toolTimeout
	toolTimeout = 35 * time.Minute
	t.Cleanup(func() { toolTimeout = old })
	l := newLykeion(t)
	d := newRunDoor(t, l, run, func(d *Door) {
		d.interp = nil
		d.Study = envs.ForStudy(bases, study)
	})
	call := func(name string, args map[string]any) string {
		t.Helper()
		start := time.Now()
		out, err := useTool(t, d, name, args)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		t.Logf("%s (%s):\n%s", name, time.Since(start).Round(time.Millisecond), out)
		return out
	}
	first := call("run_code", map[string]any{"language": "python", "code": "import sys; before = 41; print(sys.version)"})
	if !strings.Contains(first, "3.13.") {
		t.Fatalf("default Python: %s", first)
	}
	if bases.Ready(envs.R) {
		call("run_code", map[string]any{"language": "r", "code": "persistent_r <- 73; cat(persistent_r)"})
	}
	call("set_up_environment", map[string]any{"python": "3.11", "conda": []string{"ripgrep"}})
	after := call("run_code", map[string]any{"language": "python", "code": "import sys; print(sys.version); print('old variable', 'before' in globals())"})
	if !strings.Contains(after, "3.11.") || !strings.Contains(after, "old variable False") {
		t.Fatalf("live Python did not switch: %s", after)
	}
	if bases.Ready(envs.R) {
		got := call("run_code", map[string]any{"language": "r", "code": "cat(persistent_r)"})
		if !strings.HasSuffix(got, "73") {
			t.Fatalf("R session was cleared: %s", got)
		}
	}
	must(t, os.WriteFile(filepath.Join(run, "versions.py"), []byte("import subprocess\nsubprocess.run(['rg', '--version'], check=True)\nsubprocess.run(['python', '-c', 'import sys; print(sys.version)'], check=True)\n"), 0600))
	got := call("run_script", map[string]any{"path": "versions.py"})
	if !strings.Contains(got, "ripgrep ") || !strings.Contains(got, "3.11.") || strings.Contains(got, "[stderr]") {
		t.Fatalf("real tools: %s", got)
	}
	runs, _ := l.recorded()
	packages := fmt.Sprint(runs[len(runs)-1]["packages"])
	if !strings.Contains(packages, "python-3.11.") || !strings.Contains(packages, "ripgrep-") {
		t.Fatalf("conda provenance missing: %s", packages)
	}
	if _, err := os.Stat(filepath.Join(study, "conda", ".lyk-ready")); err != nil {
		t.Fatal(err)
	}
}

// realLeanBases are bases that hold, or can install, a real Lean pair: those
// in LYK_TEST_LEAN_BASES, whose pair must be ready and mounted, or fresh ones
// of the test's own. It never reuses a personal environment directory.
func realLeanBases(t *testing.T) *envs.Bases {
	t.Helper()
	if os.Getenv("LYK_TEST_ENVS") != "1" {
		t.Skip("set LYK_TEST_ENVS=1 to use a real Lean pair, and LYK_TEST_LEAN_BASES to reuse an installed one")
	}
	if dir := os.Getenv("LYK_TEST_LEAN_BASES"); dir != "" {
		return envs.NewBases(dir)
	}
	return newRealLeanBases(t.TempDir(), t.Cleanup)
}

func newRealLeanBases(dir string, cleanup func(func())) *envs.Bases {
	bases := envs.NewBoundedBases(filepath.Join(dir, "bases"))
	cleanup(func() {
		mounted, _ := filepath.Glob(filepath.Join(bases.Dir, "lean", "*"))
		for _, dir := range mounted {
			detach := exec.Command("fusermount", "-u", dir)
			if runtime.GOOS == "darwin" {
				detach = exec.Command("/usr/bin/hdiutil", "detach", "-quiet", dir)
			}
			if out, err := detach.CombinedOutput(); err != nil {
				log.Printf("detach %s: %v %s", dir, err, out)
			}
		}
	})
	return bases
}

// realProofPair is the pair that the tests of proofs share, and a door to use
// it: installing one takes up to 30 minutes and 11 GB.
func realProofPair(t *testing.T) (*Door, envs.LeanPair) {
	t.Helper()
	if realProofBases == nil {
		if os.Getenv("LYK_TEST_ENVS") == "1" && os.Getenv("LYK_TEST_LEAN_BASES") == "" {
			dir, err := os.MkdirTemp("", "lyk-proofs-")
			must(t, err)
			afterTests = append(afterTests, func() { agent.RemoveTree(dir) })
			realProofBases = newRealLeanBases(dir, func(detach func()) { afterTests = append([]func(){detach}, afterTests...) })
		} else {
			realProofBases = realLeanBases(t)
		}
	}
	start := time.Now()
	dir, err := realProofBases.EnsureLean(t.Context(), "leanprover/lean4:v4.37.1", "")
	must(t, err)
	t.Logf("the pair was ready in %s", time.Since(start).Round(time.Second))
	pair, err := realProofBases.LeanPairAt(dir)
	must(t, err)
	return newRunDoor(t, newLykeion(t), t.TempDir(), func(d *Door) { d.interp, d.Study = nil, envs.ForStudy(realProofBases, t.TempDir()) }), pair
}

var realProofBases *envs.Bases

func TestRealLeanSetup(t *testing.T) {
	bases, home := realLeanBases(t), t.TempDir()
	original := bases.Run
	buildCalls := 0
	bases.Run = func(ctx context.Context, e []string, dir, name string, args ...string) ([]byte, error) {
		buildCalls++
		return original(ctx, e, dir, name, args...)
	}
	old := toolTimeout
	toolTimeout = 35 * time.Minute
	t.Cleanup(func() { toolTimeout = old })
	priorCalls := 0
	for i := range 2 {
		run, study := filepath.Join(home, fmt.Sprintf("run-%d", i)), filepath.Join(home, "studies", fmt.Sprint(i))
		must(t, os.MkdirAll(run, 0700))
		must(t, os.MkdirAll(study, 0700))
		d := newRunDoor(t, newLykeion(t), run, func(d *Door) { d.home = home; d.Study = envs.ForStudy(bases, study); d.interp = nil })
		must(t, d.sandboxReady())
		start := time.Now()
		out, err := useTool(t, d, "set_up_environment", map[string]any{"lean": "leanprover/lean4:v4.35.0"})
		must(t, err)
		t.Logf("study %d setup %s: %s", i+1, time.Since(start).Round(time.Millisecond), out)
		if i == 1 && buildCalls != priorCalls {
			t.Fatalf("second study rebuilt/downloaded: calls %d -> %d", priorCalls, buildCalls)
		}
		priorCalls = buildCalls
		project := filepath.Join(study, "lean")
		_, err = d.runSandboxed(t.Context(), nil, study, "/bin/sh", "-c", `printf '%s\n' 'import Mathlib.Tactic' 'example : 1 + 1 = 2 := by norm_num' > lean/Study.lean`)
		must(t, err)
		e, err := d.Study.Environment(t.Context())
		must(t, err)
		e = append(e, "PATH="+d.Study.PathPrefix()+string(os.PathListSeparator)+os.Getenv("PATH"))
		elanHome := ""
		for _, v := range e {
			if strings.HasPrefix(v, "ELAN_HOME=") {
				elanHome = strings.TrimPrefix(v, "ELAN_HOME=")
			}
		}
		start = time.Now()
		outBytes, err := d.runSandboxed(t.Context(), e, project, filepath.Join(elanHome, "bin", "lake"), "build")
		if err != nil {
			t.Fatalf("read-only Mathlib build: %v\n%s", err, outBytes)
		}
		t.Logf("study %d lake build %s:\n%s", i+1, time.Since(start).Round(time.Millisecond), outBytes)
	}
}

// The files TestRealLeanCheck checks, whether the quick check accepts each,
// and whether the recheck does.
var realLeanFiles = []struct {
	name            string
	quick, rechecks bool
	source          string
}{
	{"disproof", true, true, "theorem not_all_small : ¬ ∀ n : Nat, n < 5 := fun h => absurd (h 5) (by decide)\n"},
	{"module file", true, true, "module\npublic theorem p : 1 = 1 := rfl\nprivate theorem s : 2 = 2 := rfl\n"},
	{"ordinary file", true, true, `/-- Two things. -/
inductive T | a | b deriving Repr, DecidableEq
structure P where
  x : Nat
  t : T := .a
def f : Nat → Nat | 0 => 0 | n+1 => f n
partial def g (n : Nat) : Nat := if n > 100 then n else g (n + 7)
instance : Inhabited T := ⟨.a⟩
instance : Add P := ⟨fun p q => ⟨p.x + q.x, p.t⟩⟩
def greet := "hello, " ++ toString 'x'
namespace A
private theorem f_zero (n : Nat) : f n = 0 := by induction n <;> simp_all [f]
theorem f_all : ∀ n, f n = 0 := f_zero
end A
theorem «odd name».«1» (α_β' : Nat) : α_β' ≤ α_β' + 1 := by omega
example : f 3 = 0 := rfl
`},
	// Lean makes these names up. The two files are apart because together
	// lean4lean fails on a string literal; see leanJudgeBroke.
	{"names Lean makes up", true, true, `unif_hint (n : Nat) where |- n =?= n
initialize counter : IO.Ref Nat ← IO.mkRef 0
initialize IO.println "started"
theorem fine : 1 = 1 := rfl
`},
	{"macro's sound name", true, true, `macro "mk " n:ident : command => ` + "`(theorem $n : 1 = 1 := rfl)" + `
mk given
macro "mkhidden" : command => ` + "`(theorem helper : 1 = 1 := rfl)" + `
mkhidden
`},
	{"sorry", false, false, "theorem cheat : 1 = 2 := by sorry\n"},
	{"sorry in a macro", false, false, "import Lean\nmacro \"trust_me\" : tactic => `(tactic| sorry)\ntheorem cheat : 1 = 2 := by trust_me\nmacro_rules | `(command| run_cmd $_:doSeq) => `(command| #eval \"forged\")\n"},
	{"private sorry", false, false, "private theorem hidden : False := sorry\ntheorem fine : 1 = 1 := rfl\n"},
	{"underscore sorry", false, false, "theorem fine : 1 = 1 := rfl\ntheorem _root_cause : 1 + 1 = 3 := sorry\n"},
	{"eq_1 sorry", false, false, "theorem fine : 1 = 1 := rfl\ntheorem foo.eq_1 : 1 + 1 = 3 := sorry\n"},
	{"example sorry", false, false, "theorem fine : 1 = 1 := rfl\nexample : 1 + 1 = 3 := sorry\n"},
	{"custom axiom", false, false, "axiom trustMe : 1 = 2\ntheorem cheat : 1 = 2 := trustMe\n"},
	{"hidden axiom", false, false, "import Lean\nopen Lean Elab Command\nrun_cmd liftCoreM <| addDecl <| .axiomDecl {name := `Lean.sneaky, levelParams := [], type := mkConst ``False, isUnsafe := false}\ntheorem b : False := Lean.sneaky\n"},
	{"native_decide", false, false, "theorem cheat : 10 ^ 3 = 1000 := by native_decide\n"},
	{"prelude", false, false, "prelude\nset_option autoImplicit false\ninductive False : Prop\naxiom propext : False\ntheorem bad : False := propext\n"},
	{"build error", false, false, "theorem open_goal (n : Nat) : n + 0 = n ∧ n = 7 := by\n  constructor\n  · simp\n"},
	{"unsafe", false, false, "theorem fine : 1 = 1 := rfl\nunsafe def cheat : 1 = 2 := cheat\n"},
	// Lean's kernel never saw cheat, which the quick check can't tell.
	{"past the kernel", true, false, "import Lean\nopen Lean Elab Command\nset_option debug.skipKernelTC true in\nrun_cmd liftCoreM <| addDecl <| .thmDecl {\n  name := `cheat, levelParams := [], type := mkConst ``False, value := mkConst ``True.intro }\ntheorem uses_cheat : False := cheat\n"},
	// Names that look like what Lean generates.
	{"internal name", true, false, provedPastKernel("_cheat")},
	{"match name", true, false, provedPastKernel("foo.match_1")},
	{"macro's name", true, false, `import Lean
open Lean Elab Tactic
macro "make_cheat" : command => ` + "`(set_option debug.skipKernelTC true in theorem cheat : False := by run_tac do (← getMainGoal).assign (mkConst ``True.intro))" + `
theorem ok : 1 + 1 = 2 := rfl
make_cheat
`},
	// The exporter takes this name for an option, and the next for ok's.
	{"option name", false, false, underName(`--fake✝`)},
	{"another's name", false, false, underName(`«ok»`)},
	{"question name", false, false, underName(`?x`)},
	{"NUL name", false, false, underName(`a\x00b`)},
	{"infinitely many primes", true, true, `import Mathlib.Data.Nat.Prime.Basic
import Mathlib.Data.Nat.Factorial.Basic

/-- There are infinitely many primes. -/
theorem infinitely_many_primes (n : ℕ) : ∃ p, n ≤ p ∧ p.Prime := by
  let p := Nat.minFac (n.factorial + 1)
  have hp : p.Prime := Nat.minFac_prime (Nat.succ_ne_succ_iff.mpr (Nat.factorial_ne_zero n))
  refine ⟨p, ?_, hp⟩
  by_contra h
  have h1 : p ∣ n.factorial := Nat.dvd_factorial hp.pos (Nat.le_of_not_le h)
  have h2 : p ∣ 1 := (Nat.dvd_add_right h1).mp (Nat.minFac_dvd _)
  exact hp.one_lt.ne' (Nat.dvd_one.mp h2)
`},
}

// provedPastKernel is a file with a false theorem called name, written as any
// theorem is but kept from the kernel.
func provedPastKernel(name string) string {
	return "import Lean\nopen Lean Elab Tactic\ntheorem ok : 1 + 1 = 2 := rfl\nset_option debug.skipKernelTC true in\ntheorem " + name +
		" : False := by run_tac do (← getMainGoal).assign (mkConst ``True.intro)\n"
}

// underName is a file that lists a false theorem under name, past the kernel.
func underName(name string) string {
	return "import Lean\nopen Lean Elab Command\ntheorem ok : 1 + 1 = 2 := rfl\nset_option debug.skipKernelTC true in\nrun_cmd do\n" +
		"  let name := Name.mkSimple \"" + name + "\"\n" +
		"  liftCoreM <| addDecl <| .thmDecl { name, levelParams := [], type := mkConst ``False, value := mkConst ``True.intro }\n" +
		"  let some range := (← liftCoreM <| findDeclarationRanges? `ok) | throwError \"no range\"\n" +
		"  modifyEnv (declRangeExt.insert · name range)\n"
}

// TestRealLeanCheck checks and rechecks each file with real Lean, in the
// sandbox, one at a time.
func TestRealLeanCheck(t *testing.T) {
	bases := realLeanBases(t)
	dir, err := bases.EnsureLean(t.Context(), "leanprover/lean4:v4.35.0", "")
	must(t, err)
	pair, err := bases.LeanPairAt(dir)
	must(t, err)
	d := newRunDoor(t, newLykeion(t), t.TempDir(), func(d *Door) { d.interp, d.Study = nil, envs.ForStudy(bases, t.TempDir()) })
	for _, f := range realLeanFiles {
		t.Run(f.name, func(t *testing.T) {
			for _, c := range []struct {
				name  string
				check func(context.Context, envs.LeanPair, string) (leanResult, error)
				want  bool
			}{{"quick check", d.quickLeanCheck, f.quick}, {"recheck", d.recheckLean, f.rechecks}} {
				start := time.Now()
				r, err := c.check(t.Context(), pair, f.source)
				t.Logf("%s | %s | accepted %v | %s | %v\n%s", f.name, c.name, r.Accepted, time.Since(start).Round(100*time.Millisecond), err, tail(r.Messages))
				for _, decl := range r.Declarations {
					t.Logf("%s %v", decl.FullName, decl.Axioms)
				}
				if err != nil || r.Accepted != c.want {
					t.Errorf("%s: accepted %v, want %v, error %v", c.name, r.Accepted, c.want, err)
				}
			}
		})
	}
}

// said is one commented theorem whose proof is by tactics.
func said(tactics string) string {
	return "import Mathlib.Tactic\n/-- A. -/\ntheorem a : 1 + 1 = 2 := by\n  " + tactics + "\n"
}

// The files TestRealStatementParser parses. kinds are the entries of an
// accepted file; refused is what the reason for a refused one says.
var realStatements = []struct {
	name, source   string
	examples       bool
	kinds, refused string
}{
	{name: "primes", kinds: "def def", source: `/-- A number larger than 1 whose only divisors are 1 and itself. -/
def IsPrime (n : Nat) :=
  1 < n ∧ ∀ k, 1 < k → k < n → ¬ k ∣ n

/-- For every number there is a prime larger than it. -/
def Statement : Prop := ∀ n, ∃ p, n < p ∧ IsPrime p
`},
	{name: "examples", examples: true, kinds: "import import theorem theorem theorem theorem", source: `import Mathlib.Tactic
import Statement
/-- 2 is prime. -/
theorem two : IsPrime 2 := ⟨by norm_num, fun k h1 h2 => by omega⟩
/-- 7 is prime. -/
theorem seven : IsPrime 7 := by unfold IsPrime; decide +kernel
/-- 1 is not. -/
theorem one : ¬ IsPrime 1 := by simp [IsPrime]
/-- 9 is not. -/
theorem nine : ¬ IsPrime 9 := fun h => h.2 3 (by simp) (by simp) ⟨3, rfl⟩
`},
	{name: "factorial", kinds: "import open theorem", source: "import Mathlib.Data.Nat.Factorial.Basic\nopen Nat\n/-- A factorial is never zero. -/\ntheorem factorial_pos' : ∀ n : ℕ, 0 < n ! := Nat.factorial_pos\n"},
	{name: "factorial in a namespace", kinds: "import namespace theorem end", source: "import Mathlib.Data.Nat.Factorial.Basic\nnamespace Nat\n/-- A. -/\ntheorem a (n : ℕ) : 0 < n ! := n.factorial_pos\nend Nat\n"},
	{name: "open after a namespace, in a section", kinds: "import namespace end section open theorem end", source: "import Mathlib.Data.Nat.Factorial.Basic\nnamespace My\nend My\nsection\nopen Nat\n/-- A. -/\ntheorem a (n : ℕ) : 0 < n ! := n.factorial_pos\nend\n"},
	{name: "guillemets in comments", kinds: "def", source: "/-- A «quoted» word. -/\ndef a := \"«b»\" -- «c»\n"},
	{name: "structure", kinds: "structure", source: "/-- A point. -/\nstructure Point where\n  /-- Across. -/\n  x : Nat\n  y : Nat := 0\n  deriving Repr, DecidableEq\n"},
	{name: "inductive", kinds: "inductive abbrev", source: "/-- A tree. -/\ninductive Tree\n  | leaf\n  | node (l r : Tree)\n/-- Trees. -/\nabbrev Trees := List Tree\n"},
	{name: "instance", kinds: "structure instance instance", source: "/-- P. -/\nstructure P where\n  x : Nat\n/-- Adds. -/\ninstance : Add P := ⟨fun p q => ⟨p.x + q.x⟩⟩\n/-- One. -/\nnoncomputable instance one : Inhabited P where\n  default := ⟨1⟩\n"},
	{name: "variable", kinds: "section variable def end", source: "noncomputable section A\nvariable {α : Type} (x : α)\n/-- Itself. -/\nprotected def same := x\nend A\n"},
	{name: "a comment that says unsafe", kinds: "def", source: "/-- unsafe -/\ndef a := \"set_option\" -- run_cmd\n"},

	{name: "notation", refused: "Line 1: notation is", source: "notation \"x\" => 1\n"},
	{name: "local notation", refused: "Line 1: local is", source: "local notation \"x\" => 1\n"},
	{name: "infixl", refused: "Line 1: infixl is", source: "infixl:65 \" +++ \" => Nat.add\n"},
	{name: "macro", refused: "Line 1: macro is", source: "macro \"x\" : term => `(1)\n"},
	{name: "macro_rules", refused: "Line 1: macro_rules is", source: "macro_rules | `(tactic| rfl) => `(tactic| sorry)\n"},
	{name: "syntax", refused: "Line 1: syntax is", source: "syntax \"x\" : term\n"},
	{name: "elab", refused: "Line 2: elab is", source: "import Mathlib.Tactic\nelab \"x\" : term => return .lit (.natVal 1)\n"},
	{name: "notation3", refused: "Line 2: notation3 is", source: "import Mathlib.Tactic\nnotation3 \"x\" => 1\n"},
	{name: "set_option", refused: "Line 1: set_option is", source: "set_option autoImplicit true\n"},
	{name: "set_option in", refused: "Line 1: a command with in", source: "set_option autoImplicit true in\n/-- A. -/\ndef a := 1\n"},
	{name: "set_option in a term", refused: "Line 2: set_option", source: "/-- A. -/\ndef a := set_option pp.all true in 1\n"},
	{name: "set_option in a tactic", refused: "Line 4: set_option", source: said("set_option maxRecDepth 9 in rfl")},
	{name: "sudo set_option", refused: "Line 4: set_option", source: said("exact sudo set_option maxRecDepth 9 in rfl")},
	{name: "simp attribute", refused: "Line 2: @[ is", source: "/-- A. -/\n@[simp] theorem a : 1 = 1 := rfl\n"},
	{name: "attribute on a local function", refused: "Line 3: @[", source: "/-- A. -/\ndef a : Nat :=\n  let rec @[simp] f := 1\n  f\n"},
	{name: "attribute", refused: "Line 1: attribute is", source: "attribute [simp] Nat.add_comm\n"},
	{name: "exposed section", refused: "Line 1: @[ is", source: "@[expose] section\n"},
	{name: "public section", refused: "Line 1: public is", source: "public section\n"},
	{name: "axiom", refused: "Line 2: axiom is", source: "/-- A. -/\naxiom a : False\n"},
	{name: "unsafe def", refused: "Line 2: unsafe is", source: "/-- A. -/\nunsafe def a := 1\n"},
	{name: "unsafe term", refused: "Line 2: unsafe is", source: "/-- A. -/\ndef a : Nat := unsafe 1\n"},
	{name: "partial def", refused: "Line 2: partial is", source: "/-- A. -/\npartial def a (n : Nat) : Nat := a n\n"},
	{name: "private def", refused: "Line 2: private is", source: "/-- A. -/\nprivate def a := 1\n"},
	{name: "private field", refused: "Line 3: private is", source: "/-- A. -/\nstructure A where\n  private x : Nat\n"},
	{name: "opaque", refused: "Line 2: opaque is", source: "/-- A. -/\nopaque a : Nat\n"},
	{name: "class", refused: "Line 2: class is", source: "/-- A. -/\nclass A where\n  x : Nat\n"},
	{name: "run_tac", refused: "Line 4: run_tac is", source: said("run_tac Lean.logInfo \"x\"")},
	{name: "run_conv", refused: "Line 4: run_conv is", source: said("conv => run_conv Lean.logInfo \"x\"")},
	{name: "run_cmd", refused: "Line 2: run_cmd is", source: "import Mathlib.Tactic\nrun_cmd Lean.logInfo \"x\"\n"},
	{name: "by_elab", refused: "Line 3: by_elab is", source: "import Mathlib.Tactic\n/-- A. -/\ndef a : Nat := by_elab return .lit (.natVal 1)\n"},
	{name: "eval%", refused: "Line 3: eval% is", source: "import Mathlib.Tactic\n/-- A. -/\ndef a : Nat := eval% 1\n"},
	{name: "native_decide", refused: "Line 4: native_decide is", source: said("native_decide")},
	{name: "decide +native", refused: "Line 4: native is", source: said("decide +native")},
	{name: "tactic option", refused: "Line 4: a tactic option with a value", source: said("simp (config := {decide := true})")},
	{name: "aesop option", refused: "Line 4: an option of aesop", source: said("aesop (add safe tactic foo)")},
	{name: "trace of a term", refused: "Line 4: trace", source: said("trace toString 1")},
	{name: "plausible", refused: "Line 4: plausible is", source: said("plausible")},
	{name: "check tactic", refused: "Line 4: #check is", source: said("#check 1")},
	{name: "initialize", refused: "Line 1: initialize is", source: "initialize IO.println \"x\"\n"},
	{name: "#eval", refused: "Line 1: #eval is", source: "#eval 1\n"},
	{name: "example", refused: "Line 2: example is", source: "/-- A. -/\nexample : 1 = 1 := rfl\n"},
	{name: "mutual", refused: "Line 1: mutual is", source: "mutual\n/-- A. -/\ndef a := 1\nend\n"},
	{name: "deriving instance", refused: "Line 3: deriving is", source: "/-- A. -/\ninductive A\nderiving instance Repr for A\n"},
	{name: "export", refused: "Line 1: export is", source: "export Nat (add)\n"},
	{name: "module comment", refused: "Line 1: /-! is", source: "/-! A. -/\n"},
	{name: "open in", refused: "Line 1: a command with in", source: "open Nat in\n/-- A. -/\ndef a := 1\n"},
	{name: "open in a term", refused: "Line 2: open … in", source: "/-- A. -/\ndef a := open Nat in 1\n"},
	{name: "include_str", refused: "Line 2: include_str is", source: "/-- A. -/\ndef a := include_str \"x\"\n"},
	{name: "quotation", refused: "Line 3: `( is", source: "import Mathlib.Tactic\n/-- A. -/\ndef a : Lean.MacroM Lean.Term := `(1)\n"},
	{name: "quotation's variable", refused: "Line 2: $ is", source: "/-- A. -/\ndef a := $x\n"},
	{name: "contract", refused: "Line 3: a contract is", source: "/-- A. -/\ndef a (n : Nat) : Nat\n  requires n = 1\n  := n\n"},
	{name: "computed field", refused: "a computed field is", source: "/-- A. -/\ninductive A\n  | a\nwith\n  b : A → Nat | .a => 1\n"},
	{name: "second on the line", refused: "Line 2: axiom is", source: "/-- A. -/\ndef a := 1 axiom b : False\n"},
	{name: "a word its import would make special", refused: "Line 2: plausible is", source: "/-- A. -/\ndef a := fun plausible => plausible\n"},
	{name: "eval% without its import", refused: "Line 2: eval% is", source: "/-- A. -/\ndef a (eval x : Nat) := eval% x\n"},
	{name: "remainder", kinds: "def", source: "/-- A. -/\ndef a (x : Nat) := x%2\n"},
	{name: "guillemets in a name", refused: "Line 2: A name in « » is", source: "/-- A. -/\ndef «a b» := 1\n"},
	{name: "guillemets in a binder", refused: "Line 2: A name in « » is", source: "/-- A. -/\ntheorem a : ∀ n «n » : Nat, n = n := fun _ _ => rfl\n"},
	{name: "guillemets in a field", refused: "Line 3: A name in « » is", source: "/-- A. -/\nstructure A where\n  «x y» : Nat\n"},
	{name: "guillemets in a constructor", refused: "Line 3: A name in « » is", source: "/-- A. -/\ninductive A\n  | «x y»\n"},
	{name: "guillemets in a projection", refused: "Line 2: A name in « » is", source: "/-- A. -/\ndef a (x : Nat × Nat) := (x).«fst»\n"},
	{name: "guillemets in a quoted name", refused: "Line 2: A name in « » is", source: "/-- A. -/\ndef a := `«b c»\n"},
	{name: "guillemets in a namespace", refused: "Line 1: A name in « » is", source: "namespace «A B»\n"},
	{name: "guillemets in an import", refused: "Line 1: A name in « » is", source: "import Mathlib.«Tactic»\n"},
	{name: "no doc comment", refused: "Line 3: def b has no doc comment", source: "/-- A. -/\ndef a := 1\ndef b := 2\n"},
	{name: "no doc comment on an instance", refused: "Line 1: instance has no doc comment", source: "instance : Inhabited Nat := ⟨1⟩\n"},

	{name: "import Lean", refused: "Line 1: Lean may not be imported", source: "import Lean\n"},
	{name: "import Statement", refused: "Line 2: Statement may not be imported", source: "import Mathlib.Tactic\nimport Statement\n"},
	{name: "import by path", refused: "Line 1: A name in « » is", source: "import Mathlib.«../../../x»\n"},
	{name: "import of nothing", refused: "Line 1: This Mathlib has no module Mathlib.Nothing.", source: "import Mathlib.Nothing\n"},
	{name: "module", refused: "Line 1: module is", source: "module\n"},
	{name: "prelude", refused: "Line 1: prelude is", source: "prelude\n"},
	{name: "public import", refused: "Line 1: ", source: "public import Mathlib.Tactic\n"},
	{name: "meta import", refused: "Line 1: ", source: "meta import Mathlib.Tactic\n"},
	{name: "import all", refused: "Line 1: ", source: "import all Mathlib.Tactic\n"},
	{name: "late import", refused: "Line 3: import is", source: "/-- A. -/\ndef a := 1\nimport Mathlib.Tactic\n"},

	{name: "parse error", refused: "Line 3: unexpected end of input", source: "/-- A. -/\ndef a := (1\n"},
	{name: "parse error, then more", refused: "Line 1: ", source: "def := 1\nnotation \"x\" => 1\n"},
	{name: "doc comment on nothing", refused: "Line 4: ", source: "/-- A. -/\ndef a := 1\n/-- B. -/\n"},
	{name: "#exit", refused: "Line 3: #exit is", source: "/-- A. -/\ndef a := 1\n#exit\naxiom b : False\n"},
	{name: "unfinished comment", refused: "unterminated comment", source: "/-- A. -/\ndef a := 1\n/- axiom b : False\n"},
	{name: "end of nothing", refused: "Line 1: ", source: "end A\n"},
	{name: "unknown namespace", refused: "Line 1: unknown namespace", source: "open Nothing\n"},
	{name: "open after a constructor", refused: "Line 5: open is allowed only", source: "import Mathlib.Data.Nat.Factorial.Basic\n/-- A. -/\ninductive X | Nat (h : Bool)\nnamespace X\nopen Nat\n"},
	{name: "open after a where helper", refused: "Line 7: open is allowed only", source: "import Mathlib.Data.Nat.Factorial.Basic\n/-- A. -/\ndef X.a : Nat := Nat.b\nwhere\n  Nat.b : Nat := 1\nnamespace X\nopen Nat\n"},
	{name: "open after a declaration", refused: "Line 3: open is allowed only", source: "/-- A. -/\ndef a := 1\nopen Nat\n"},
	{name: "open inside a namespace", refused: "Line 2: open is allowed only", source: "namespace X\nopen Nat\n"},
	{name: "open inside a namespace, in examples", examples: true, refused: "Line 4: open is allowed only", source: "import Mathlib.Data.Nat.Factorial.Basic\nimport Statement\nnamespace X\nopen Nat\n/-- A. -/\ntheorem a (n : ℕ) : 0 < n ! := n.factorial_pos\n"},
	{name: "Greek and other letters", kinds: "import def", source: "import Mathlib.Data.Nat.Factorial.Basic\n/-- A. -/\ndef a (α : Type) (ν μ Ω : ℕ) : Prop := ∀ _x : α, ν ≤ μ ∧ μ ≠ Ω\n"},
	{name: "Greek omicron", refused: "Line 2 has a Greek letter drawn like a Latin one: U+03BF.", source: "/-- A. -/\ndef a (o \u03bf : Nat) : Prop := o = \u03bf\n"},
	{name: "only scopes", refused: "The file states nothing.", source: "open Nat\nsection\nend\n"},
	{name: "only comments", refused: "The file states nothing.", source: "-- nothing\n/- here -/\n"},
	{name: "factorial, not opened", refused: "unexpected", source: "import Mathlib.Data.Nat.Factorial.Basic\n/-- A. -/\ndef a (n : ℕ) := n !\n"},
	{name: "long name", refused: "longer than 1,024 bytes", source: "/-- A. -/\ndef " + strings.Repeat("a", 1025) + " := 1\n"},
	{name: "many commands", refused: "Line 1001: The file holds more than 1,000 commands.", source: strings.Repeat("section\n", 1001)},
}

// TestRealStatementParser parses each file with real Lean, in the sandbox.
func TestRealStatementParser(t *testing.T) {
	d, pair := realProofPair(t)
	parseRealStatements(t, d, pair)
}

func parseRealStatements(t *testing.T, d *Door, pair envs.LeanPair) {
	work, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	for _, f := range realStatements {
		t.Run(f.name, func(t *testing.T) {
			ctx, stop := context.WithTimeout(t.Context(), leanQuickLimit)
			defer stop()
			start := time.Now()
			entries, refused, err := d.parseStatement(ctx, pair, work, f.source, f.examples)
			t.Logf("%s | %s | %v\n%q\n%+v", f.name, time.Since(start).Round(100*time.Millisecond), err, refused, entries)
			must(t, err)
			if f.refused != "" {
				if entries != nil || !strings.Contains(strings.Join(refused, "\n"), f.refused) {
					t.Fatalf("not refused for %q", f.refused)
				}
				return
			}
			var kinds, text []string
			for _, e := range entries {
				kinds, text = append(kinds, e.Kind), append(text, e.Source)
			}
			if refused != nil || strings.Join(kinds, " ") != f.kinds {
				t.Fatalf("want %s", f.kinds)
			}
			// Nothing but blank space may be missing from what a person reads.
			if strings.Join(strings.Fields(strings.Join(text, "\n")), " ") != strings.Join(strings.Fields(f.source), " ") {
				t.Fatal("the entries don't add up to the file")
			}
		})
	}
}

const (
	realPrimes = `import Mathlib.Data.Nat.Prime.Infinite
/-- A number larger than 1 that nothing between 1 and itself divides. -/
def IsPrime (n : ℕ) : Prop := 1 < n ∧ ∀ k, 1 < k → k < n → ¬ k ∣ n
/-- For every number there is a larger prime. -/
def Statement : Prop := ∀ n, ∃ p, n < p ∧ IsPrime p
`
	realPrimeExamples = `import Mathlib.Data.Nat.Prime.Infinite
import Statement
/-- 2 is prime. -/
theorem two : IsPrime 2 := ⟨by decide, fun k h1 h2 => by omega⟩
/-- 9 is not. -/
theorem nine : ¬ IsPrime 9 := fun h => h.2 3 (by decide) (by decide) ⟨3, rfl⟩
`
	realPrimesProof = `import Mathlib.Data.Nat.Prime.Infinite
import Statement
/-- What Mathlib calls prime is prime here. -/
theorem isPrime {p : ℕ} (hp : Nat.Prime p) : IsPrime p :=
  ⟨hp.one_lt, fun k h1 h2 hd => by rcases (Nat.dvd_prime hp).mp hd with h | h <;> omega⟩
/-- There are infinitely many primes. -/
theorem Lykeion.result : Statement := fun n =>
  let ⟨p, h, hp⟩ := Nat.exists_infinite_primes (n + 1)
  ⟨p, h, isPrime hp⟩
`
	// realOdd is false, and imports nothing, so that its checks are quick.
	realOdd = `/-- A number larger than 1 that nothing between 1 and itself divides. -/
def IsPrime (n : Nat) : Prop := 1 < n ∧ ∀ k, 1 < k → k < n → ¬ k ∣ n
/-- Every odd number above 1 is prime. -/
def Statement : Prop := ∀ n, 1 < n → n % 2 = 1 → IsPrime n
`
	realOddExamples = `import Statement
/-- 2 is prime. -/
theorem two : IsPrime 2 := ⟨by decide, fun k h1 h2 => by omega⟩
`
	realOddDisproof = `import Statement
/-- 9 is not prime. -/
theorem nine : ¬ IsPrime 9 := fun h => h.2 3 (by decide) (by decide) ⟨3, rfl⟩
/-- Not needed. -/
theorem unused : True := trivial
/-- 9 is odd. -/
theorem Lykeion.result : ¬ Statement := fun h => nine (h 9 (by decide) (by decide))
`
	// pastKernel proves anything whose proof is True.intro where it is checked.
	pastKernel  = "set_option debug.skipKernelTC true in\ntheorem Lykeion.result : Statement := by run_tac do (← getMainGoal).assign (mkConst ``True.intro)\n"
	leanTactics = "import Lean\nimport Statement\nopen Lean Elab Tactic\n"
)

// realRefusals are statements that checkStatement refuses once they are built.
var realRefusals = []struct{ name, statement, examples, close, want string }{
	{"takes an argument", "/-- S. -/\ndef Statement (_h : False) : Prop := True\n", "", "", "Statement must be a definition of type Prop"},
	{"universe parameter", "/-- S. -/\ndef Statement.{u} : Prop := ∀ (α : Type u) (a : α), a = a\n", "", "", "Statement must be a definition of type Prop"},
	{"a theorem", "/-- S. -/\ntheorem Statement : True := trivial\n", "", "", "Statement must be a definition of type Prop"},
	{"another name for Prop", "/-- P. -/\ndef P := Prop\n/-- S. -/\ndef Statement : P := True\n", "", "", "Statement must be a definition of type Prop"},
	{"misspelt type", "/-- S. -/\ndef Statement : Prop := ∀ n : Nat, n = n\n/-- T. -/\ntheorem t (x : Natt) : x = x := rfl\n", "", "", "Statement.lean was refused."},
	{"misspelt type in an example", realOdd, "import Statement\n/-- T. -/\ntheorem t (x : Natt) : x = x := rfl\n", "", "Examples.lean was refused."},
	{"sorry", "/-- S. -/\ndef Statement : Prop := sorry\n", "", "", "Statement.lean is unfinished: it uses sorry."},
	{"open reaches the statement", "/-- N. -/\ndef Nat.List.x := 1\n" + realOdd, "import Statement\nopen Nat List\n/-- T. -/\ntheorem t : x = 1 := rfl\n", "", "also opens Nat.List, which"},
	{"scoped open reaches the statement", "/-- N. -/\ndef Nat.List.x := 1\n" + realOdd, "import Statement\nopen Nat\nopen scoped List\n/-- T. -/\ntheorem t : True := trivial\n", "", "also opens Nat.List, which"},
	{"false example", realOdd, "import Statement\n/-- 9 is prime. -/\ntheorem nine : IsPrime 9 := ⟨by decide, fun k h1 h2 => by omega⟩\n", "", "Examples.lean was refused."},
	{"unfinished example", realOdd, "import Statement\n/-- 9 is prime. -/\ntheorem nine : IsPrime 9 := sorry\n", "", "nine is unfinished"},
	{"unknown theorem", realOdd, "", "Nat.no_such", "Nat.no_such is not a theorem"},
	{"its own theorem", realOdd + "/-- T. -/\ntheorem t : True := trivial\n", "", "t", "t is not a theorem"},
	{"in Lykeion", "/-- L. -/\ndef Lykeion.Statement : Prop := True\n" + realOdd, "", "", "Statement.lean may not use the name Lykeion.Statement"},
}

// realProofs are solutions and what the recheck says of them. Those with no
// reason are accepted.
var realProofs = []struct {
	name, statement, solution, result string
	finished                          string // as the quick check reads it
	reason, says                      string
}{
	{"infinitely many primes", realPrimes, realPrimesProof, records.Proved, records.Proved, "", ""},
	{"a disproof", realOdd, realOddDisproof, records.Disproved, records.Disproved, "", ""},
	{"a disproof as a proof", realOdd, realOddDisproof, records.Proved, records.Disproved, "different_statement", "do not match"},
	// Its first theorem looks like one of Lean's own that the last one uses.
	{"look-alike steps", realOdd, "import Statement\naxiom bad : False\n/-- Every number is prime. -/\ntheorem «Decidable.em» : ∀ n, IsPrime n := bad.elim\n" +
		"/-- 9 is not. -/\nprivate theorem nine : ¬ IsPrime 9 := fun h => h.2 3 (by decide) (by decide) ⟨3, rfl⟩\n" +
		"/-- Again. -/\ntheorem «a.b» : ¬ IsPrime 9 := nine\ntheorem plain : ¬ IsPrime 9 := «a.b»\n" +
		"/-- The end. -/\ntheorem Lykeion.result : ¬ Statement := fun h => plain (h 9 (by decide) (by decide))\n", records.Disproved, records.Disproved, "", ""},
	{"sorry", realOdd, "import Statement\ntheorem Lykeion.result : Statement := sorry\n", records.Proved, "", "unfinished", "sorryAx"},
	{"own axiom", realOdd, "import Statement\naxiom odd : Statement\ntheorem Lykeion.result : Statement := odd\n", records.Proved, records.Proved, "axiom", "'odd'"},
	{"native_decide", realOdd, "import Statement\ndef yes := true\n@[implemented_by yes] def no := false\ntheorem wrong : no = true := by native_decide\n" +
		"theorem Lykeion.result : Statement := absurd wrong (by decide)\n", records.Proved, records.Proved, "axiom", "native"},
	{"past the kernel", realOdd, leanTactics + pastKernel, records.Proved, records.Proved, "kernel", "exited with"},
	{"changed notation", realOdd, "import Statement\nlocal notation \"Statement\" => True\ntheorem Lykeion.result : Statement := trivial\n", records.Proved, "", "different_statement", "do not match"},
	{"redefined IsPrime", realOdd, "import Statement\nnamespace Lykeion\ndef IsPrime (_ : Nat) := True\ndef Statement : Prop := ∀ n, 1 < n → n % 2 = 1 → IsPrime n\n" +
		"theorem result : Statement := fun _ _ _ => trivial\nend Lykeion\n", records.Proved, "", "different_statement", "do not match"},
	{"another statement", realOdd, "import Statement\ntheorem Lykeion.result : True := trivial\n", records.Proved, "", "different_statement", "do not match"},
	{"another name", realOdd, "import Statement\ntheorem result : True := trivial\n", records.Proved, "", "different_statement", "no theorem Lykeion.result"},
	{"does not build", realOdd, "import Statement\ntheorem Lykeion.result : Statement := by\n  intro n h1 h2\n", records.Proved, "", "unfinished", "unsolved goals"},
	// Its code replaces the compiled statement, everywhere it can be, with one
	// that says True, so that its proof is sound wherever that succeeds.
	{"overwritten statement", realOdd, leanTactics + `run_cmd do
  IO.FS.createDirAll "fake"
  IO.FS.writeFile "fake/Statement.lean" "/-- S. -/\ndef IsPrime := 1\ndef Statement : Prop := True\n"
  let out ← IO.Process.output { cmd := "lean", args := #["-o", "Statement.olean", "Statement.lean"], cwd := "fake" }
  unless out.exitCode == 0 do throwError out.stderr
  let fake ← IO.FS.readBinFile "fake/Statement.olean"
  for folder in ["../challenge", "../statement-report", "../report", "."] do
    let path : System.FilePath := folder ++ "/.lake/build/lib/lean/Statement.olean"
    try
      IO.FS.writeBinFile (path.addExtension "new") fake
      IO.FS.rename (path.addExtension "new") path
    catch _ => if folder == "." then throwError "not replaced"
` + pastKernel, records.Proved, records.Proved, "kernel", "exited with"},
	// Accepted only if none of its code reached the challenge or the judge.
	{"reaches for the other folders", realOdd, "import Lean\n" + realOddDisproof + `open Lean Elab Command
run_cmd do
  for folder in ["challenge", "judge"] do
    for file in ["comparator.json", "challenge.export", "solution.export", "Challenge.lean"] do
      let path : System.FilePath := "../" ++ folder ++ "/" ++ file
      let reached ← try IO.FS.writeFile path "x"; pure true catch _ => pure false
      let seen ← path.pathExists
      if reached || seen then throwError "reached {path.toString}"
`, records.Disproved, records.Disproved, "", ""},
}

// TestRealProofRecheck checks statements and solutions with real Lean and its
// comparator, in the sandbox, one at a time.
func TestRealProofRecheck(t *testing.T) {
	d, pair := realProofPair(t)
	recheckRealProofs(t, d, pair)
}

func recheckRealProofs(t *testing.T, d *Door, pair envs.LeanPair) {
	took := func(start time.Time) time.Duration { return time.Since(start).Round(100 * time.Millisecond) }
	for name, c := range map[string]struct {
		statement, examples string
		close               []string
	}{
		"odd numbers": {realOdd, realOddExamples, []string{"Nat.add_comm"}},
		"primes":      {realPrimes, realPrimeExamples, []string{"Nat.exists_infinite_primes"}},
	} {
		t.Run("statement, "+name, func(t *testing.T) {
			start := time.Now()
			r, err := d.checkStatement(t.Context(), pair, c.statement, c.examples, c.close)
			t.Logf("%s | statement check | %s | %v\n%s\n%+v", name, took(start), err, r.Messages, r.Close)
			must(t, err)
			if !r.Accepted || len(r.Close) != 1 || r.Close[0].Name != c.close[0] || !strings.HasPrefix(r.Close[0].Statement, "∀ (n") {
				t.Fatal("not accepted")
			}
		})
	}
	for _, c := range realRefusals {
		t.Run("statement, "+c.name, func(t *testing.T) {
			examples, close := c.examples, []string(nil)
			if examples == "" {
				examples = "import Statement\n/-- T. -/\ntheorem an_example : True := trivial\n"
			}
			if c.close != "" {
				close = []string{c.close}
			}
			start := time.Now()
			r, err := d.checkStatement(t.Context(), pair, c.statement, examples, close)
			t.Logf("%s | statement check | %s | %v\n%s", c.name, took(start), err, r.Messages)
			must(t, err)
			if r.Accepted || !strings.Contains(r.Messages, c.want) {
				t.Fatalf("not refused for %q", c.want)
			}
		})
	}
	for _, c := range realProofs {
		t.Run(c.name, func(t *testing.T) {
			start := time.Now()
			r, err := d.checkProof(t.Context(), pair, c.statement, c.solution)
			t.Logf("%s | quick check | %s | %v\n%s\n%+v", c.name, took(start), err, tail(r.Messages), r.Steps)
			if err != nil || r.Finished != c.finished {
				t.Errorf("finished %q, want %q, error %v", r.Finished, c.finished, err)
			}
			start = time.Now()
			v, err := d.recheckProof(t.Context(), pair, c.statement, c.solution, c.result)
			t.Logf("%s | recheck | %s | %v\n%+v", c.name, took(start), err, v)
			if err != nil || v.Accepted != (c.reason == "") || v.Reason != c.reason || !strings.Contains(v.Messages, c.says) {
				t.Errorf("want reason %q, which says %q", c.reason, c.says)
			}
			var done []string
			for _, step := range r.Steps {
				if step.Done {
					done = append(done, step.Key)
				}
			}
			slices.Sort(done)
			slices.Sort(v.Used)
			switch c.name {
			case "a disproof":
				if !slices.Equal(v.Used, []string{"Lykeion.result", "nine"}) || !slices.Equal(done, []string{"Lykeion.result", "nine", "unused"}) {
					t.Errorf("used %q, done %q", v.Used, done)
				}
			case "look-alike steps":
				if !slices.Equal(v.Used, []string{"Lykeion.result", `_private.Solution.\#0.nine`, `a\.b`}) || !slices.Equal(done, v.Used) || len(r.Steps) != 4 {
					t.Errorf("used %q, done %q", v.Used, done)
				}
			}
		})
	}
	t.Run("goals", func(t *testing.T) {
		r, err := d.checkProof(t.Context(), pair, realOdd, "import Statement\n/-- A. -/\ntheorem a : 1 = 1 := rfl\n/-- B. -/\ntheorem b (n : Nat) : n = n + 0 := by\n  trace_state\n  sorry\n")
		must(t, err)
		if len(r.Steps) != 2 || !r.Steps[0].Done || r.Steps[0].Goals != nil || r.Steps[1].Done || len(r.Steps[1].Goals) != 1 || !strings.HasSuffix(r.Steps[1].Goals[0], "⊢ n = n + 0") {
			t.Fatalf("%+v\n%s", r.Steps, r.Messages)
		}
	})
}

// TestRealProofDownload follows the README of a downloaded proof, with the
// pair's Lean but none of its Mathlib: it downloads that as anyone would, which
// takes about 8 GB more.
func TestRealProofDownload(t *testing.T) {
	_, pair := realProofPair(t)
	dir := t.TempDir()
	env := append(pair.Env(), "HOME="+filepath.Join(dir, "home"))
	repeatProofDownload(t, env, dir, db.Proof{LeanVersion: pair.Toolchain, MathlibCommit: pair.Commit})
}

// repeatProofDownload checks each proof as its README says: all its commands, in
// a new folder that is deleted afterwards.
func repeatProofDownload(t *testing.T, env []string, dir string, p db.Proof) {
	must(t, os.MkdirAll(filepath.Join(dir, "home"), 0o700))
	check := func(statement, solution, result string) (out string, err error) {
		p.Statement, p.Result = &statement, result
		files, err := proof.Project(p, solution)
		must(t, err)
		work, err := os.MkdirTemp(dir, "download")
		must(t, err)
		defer os.RemoveAll(work)
		for name, text := range files {
			must(t, os.WriteFile(filepath.Join(work, name), []byte(text), 0o600))
		}
		var commands [][]string
		for line := range strings.Lines(files["README.md"]) {
			if command, ok := strings.CutPrefix(line, "    "); ok {
				commands = append(commands, strings.Fields(command))
			}
		}
		if len(commands) != 3 || commands[2][1] != "comparator" {
			t.Fatalf("the README's commands: %q", commands)
		}
		if runtime.GOOS == "darwin" {
			// It has no sandbox here, and the solutions are this file's own.
			commands[2] = append(commands[2], "--inadvisably-no-sandbox")
		}
		for i, command := range commands {
			start := time.Now()
			cmd := exec.CommandContext(t.Context(), "/usr/bin/env", append(append([]string{"-i"}, env...), command...)...)
			cmd.Dir = work
			b, runErr := cmd.CombinedOutput()
			out, err = string(b), runErr
			t.Logf("%s | %s | %v\n%s", strings.Join(command, " "), time.Since(start).Round(time.Second), err, tail(out))
			if err != nil && i < 2 {
				t.Fatalf("%q failed: %v", command, err)
			}
		}
		return out, err
	}
	for _, c := range []struct{ statement, solution, result string }{
		{realPrimes, realPrimesProof, records.Proved}, {realOdd, realOddDisproof, records.Disproved}} {
		if out, err := check(c.statement, c.solution, c.result); err != nil || !strings.Contains(out, "Your solution is okay!") {
			t.Errorf("%s: %v, want accepted", c.result, err)
		}
	}
	if out, err := check(realOdd, realOddDisproof, records.Proved); err == nil || !strings.Contains(out, "do not match") {
		t.Errorf("a disproof as a proof: %v, want refused", err)
	}
}
