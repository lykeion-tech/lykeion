package daemon

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"lykeion/server/internal/daemon/envs"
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
	bases := envs.NewBoundedBases(filepath.Join(t.TempDir(), "bases"))
	t.Cleanup(func() {
		mounted, _ := filepath.Glob(filepath.Join(bases.Dir, "lean", "*"))
		for _, dir := range mounted {
			detach := exec.Command("fusermount", "-u", dir)
			if runtime.GOOS == "darwin" {
				detach = exec.Command("/usr/bin/hdiutil", "detach", "-quiet", dir)
			}
			if out, err := detach.CombinedOutput(); err != nil {
				t.Logf("detach %s: %v %s", dir, err, out)
			}
		}
	})
	return bases
}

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
