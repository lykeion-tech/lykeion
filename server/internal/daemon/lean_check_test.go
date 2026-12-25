package daemon

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"lykeion/server/internal/daemon/envs"
	"lykeion/server/internal/daemon/sandbox"
)

// fakeLeanStudy is a study beside a ready Lean pair whose lake is script.
func fakeLeanStudy(t *testing.T, script string) (*envs.Study, envs.LeanPair) {
	t.Helper()
	s := fakeStudy(t)
	return s, fakeLeanPair(t, s.Bases, "v4.35.0", script)
}

func fakeLeanPair(t *testing.T, b *envs.Bases, tag, script string) envs.LeanPair {
	t.Helper()
	dir := filepath.Join(b.Dir, "lean", "released-leanprover-lean4-"+tag+"@"+tag)
	for name, content := range map[string]string{
		"ready":                      "",
		"mathlib/.git/HEAD":          strings.Repeat("a", 40) + "\n",
		"mathlib/lake-manifest.json": `{"packages":[{"name":"batteries"}]}`,
		"elan/bin/lake":              "#!/bin/sh\n" + script,
	} {
		path := filepath.Join(dir, name)
		must(t, os.MkdirAll(filepath.Dir(path), 0o755))
		must(t, os.WriteFile(path, []byte(content), 0o755))
	}
	pair, err := b.LeanPairAt(dir)
	must(t, err)
	return pair
}

const (
	leanOlean = ".lake/build/lib/lean/Check.olean"
	builds    = "echo compiled > " + leanOlean
	source    = "import Mathlib.Tactic\n/-- Adds. -/\ntheorem adds :\n    1 + 1 = 2 := by\n  norm_num\n"
)

// fakeLake answers exactly the two commands of a quick check; the report needs
// the compiled file.
func fakeLake(build, report string) string { return fakeJudge(build, report, "exit 9", "exit 9") }

const (
	exports  = "echo exported"
	ranJudge = "echo 'Running nanoda kernel on solution'; "
)

// fakeJudge is fakeLake for a recheck of a file that declares adds: the judge
// needs the export the daemon wrote.
func fakeJudge(build, report, export, judge string) string {
	return `case "$*" in
"env lean -o ` + leanOlean + ` Check.lean")
` + build + `
;;
"env lean --run Report.lean")
[ "$(cat ` + leanOlean + `)" = compiled ] || exit 9
` + report + `
;;
"env leanexport Check -- adds propext Quot.sound Classical.choice Quot Quot.mk "*" semiOutParam outParam")
[ "$(cat ` + leanOlean + `)" = compiled ] || exit 9
` + export + `
;;
"check --from-export check.export --paranoid --inadvisably-no-sandbox")
[ "$(ls)$(cat check.export)" = check.exportexported ] || exit 9
` + judge + `
;;
*) exit 9 ;;
esac
`
}

// declares is a report of one declaration, adds, with axioms, a JSON list.
func declares(axioms string) string {
	return `echo '{"exportable":true,"axioms":` + axioms + `,"doc":"Adds. ","first":3,"last":5,"name":"adds","user":"adds"}'`
}

func shq(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func leanDoor(t *testing.T, script string, setup func(*Door)) (*Door, envs.LeanPair) {
	t.Helper()
	study, pair := fakeLeanStudy(t, script)
	d := newRunDoor(t, newLykeion(t), t.TempDir(), func(d *Door) {
		d.Study = study
		d.wrap = stubSandbox(&sandboxed{})
		if setup != nil {
			setup(d)
		}
	})
	return d, pair
}

func TestLeanCheckAccepts(t *testing.T) {
	d, pair := leanDoor(t, fakeLake(builds+`; echo "$PWD/Check.lean:3:8: warning: long line"; echo "in $PWD" >&2`, declares(`["propext"]`)), nil)
	r, err := d.quickLeanCheck(t.Context(), pair, source)
	must(t, err)
	if r.output() != "Lean check: accepted\n" || r.exit() != 0 {
		t.Fatalf("%q %d %q", r.output(), r.exit(), r.Messages)
	}
	if len(r.Declarations) != 1 {
		t.Fatalf("%+v", r.Declarations)
	}
	got := r.Declarations[0]
	if got.Name != "adds" || got.Doc != "Adds. " || got.Sorry || !slices.Equal(got.Axioms, []string{"propext"}) || got.Source != "theorem adds :\n    1 + 1 = 2 := by\n  norm_num" {
		t.Fatalf("%+v", got)
	}
	// Temporary folders differ on every run, so messages never name them.
	if r.Messages != "Check.lean:3:8: warning: long line\nin .\n" {
		t.Fatalf("%q", r.Messages)
	}
}

func TestLeanCheckRejects(t *testing.T) {
	for name, c := range map[string]struct {
		build, report string
		want          []string
	}{
		"unsolved goal": {"printf 'Check.lean:3:4: error: unsolved goals\\n⊢ 1 + 1 = 3\\n'; exit 1", "", []string{"⊢ 1 + 1 = 3"}},
		"sorry":         {builds + "; echo 'Check.lean:3:8: warning: declaration uses `sorry`'", declares(`["propext","sorryAx"]`), []string{"adds", "sorry"}},
		"native_decide": {builds, declares(`["Lean.ofReduceBool"]`), []string{"adds", "Lean.ofReduceBool"}},
		"own axiom":     {builds, declares(`["myAxiom"]`), []string{"adds", "myAxiom"}},
		"private sorry": {builds, `echo '{"exportable":true,"axioms":["sorryAx"],"doc":"","first":3,"last":5,"name":"_private.Check.0.A.h2","user":"A.h2"}'`, []string{"A.h2 is unfinished"}},
		// A file's own private axiom can share a permitted one's short name.
		"private axiom": {builds, declares(`["_private.Check.0.propext"]`), []string{"_private.Check.0.propext"}},
		"no core":       {builds, "exit 3", []string{"The file doesn't import Lean's core library, so its statements can't be checked."}},
		// Lean keeps no constant for an example, only this warning.
		"example":       {builds + "; echo \"Check.lean:6:0: warning: declaration uses 'sorry'\"", declares(`[]`), []string{"The file has an unfinished step: it uses sorry."}},
		"example, 4.35": {builds + "; echo 'Check.lean:6:0: warning: declaration uses `sorry`'", declares(`[]`), []string{"The file has an unfinished step: it uses sorry."}},
		"no position":   {builds, `echo '{"exportable":true,"axioms":["sorryAx"],"doc":"","first":0,"last":0,"unplaced":true,"name":"sneaky","user":"sneaky"}'`, []string{"sneaky is unfinished"}},
		"long name":     {builds, `echo '{"exportable":true,"axioms":[],"doc":"","first":3,"last":5,"name":"'$(printf '%01025d' 0)'","user":"adds"}'`, []string{"name longer than 1,024 bytes"}},
		"long axiom":    {builds, declares(`["'$(printf '%01025d' 0)'"]`), []string{"name longer than 1,024 bytes"}},
		"nothing":       {builds, "", []string{"The file states nothing to check."}},
	} {
		t.Run(name, func(t *testing.T) {
			d, pair := leanDoor(t, fakeLake(c.build, c.report), nil)
			r, err := d.quickLeanCheck(t.Context(), pair, source)
			must(t, err)
			if r.output() != "Lean check: rejected\n" || r.exit() != 1 {
				t.Fatalf("%q %d", r.output(), r.exit())
			}
			for _, want := range c.want {
				if !strings.Contains(r.Messages, want) {
					t.Errorf("messages %q lack %q", r.Messages, want)
				}
			}
			if name == "private sorry" && (strings.Contains(r.Messages, "_private") || r.Declarations[0].Name != "A.h2" || r.Declarations[0].FullName != "_private.Check.0.A.h2") {
				t.Errorf("%q %+v", r.Messages, r.Declarations)
			}
			if n := strings.Count(r.Messages, "it uses sorry."); n > 1 {
				t.Errorf("one unfinished step explained %d times: %q", n, r.Messages)
			}
			if name == "sorry" && !r.Declarations[0].Sorry {
				t.Error("the declaration is not marked as unfinished")
			}
		})
	}
}

func TestLeanCheckRejectsTooManyDeclarations(t *testing.T) {
	const tooMany = "The file states more than 1,000 things. Split it into smaller files.\n"
	line := `{"exportable":true,"axioms":[],"doc":"","first":3,"last":5,"name":"adds","user":"adds"}`
	limit := maxAnswer
	maxAnswer = 100 << 10
	t.Cleanup(func() { maxAnswer = limit })
	long := `{"exportable":true,"axioms":[],"doc":"` + strings.Repeat("d", 10<<10) + `","first":3,"last":5,"name":"adds","user":"adds"}`
	for name, c := range map[string]struct {
		report string
		want   string
	}{
		"1,000":          {strings.Repeat(line+"\n", 1000), ""},
		"1,001":          {strings.Repeat(line+"\n", 1001), tooMany},
		"under the cap":  {strings.Repeat(long+"\n", 7), ""},
		"cut at the cap": {strings.Repeat(long+"\n", 11), tooMany},
	} {
		t.Run(name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "report")
			must(t, os.WriteFile(file, []byte(c.report), 0o600))
			d, pair := leanDoor(t, fakeLake(builds, "cat "+shq(file)), nil)
			r, err := d.quickLeanCheck(t.Context(), pair, source)
			must(t, err)
			if r.Accepted != (c.want == "") || r.Messages != c.want || !r.Accepted && r.Declarations != nil {
				t.Fatalf("%v %q, %d declarations", r.Accepted, r.Messages, len(r.Declarations))
			}
		})
	}
}

// A hostile report names the whole source many times over; the daemon neither
// reads past the limit nor copies the source for each entry.
func TestLeanReportCannotFillTheDaemonsMemory(t *testing.T) {
	big := strings.Repeat("x\n", 128<<10)
	entry := `{"exportable":true,"axioms":[],"doc":"","first":1,"last":131072,"name":"a","user":"a"}` + "\n"
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	decls, err := leanDeclarations(strings.Repeat(entry, 20000), big)
	runtime.ReadMemStats(&after)
	must(t, err)
	if len(decls) != 1001 || decls[0].Source != strings.TrimSuffix(big, "\n") {
		t.Fatalf("%d declarations, a source of %d bytes", len(decls), len(decls[0].Source))
	}
	if used := after.TotalAlloc - before.TotalAlloc; used > 32<<20 {
		t.Fatalf("reading the report took %d MiB", used>>20)
	}
}

// A file that starts with module compiles into three files, and the report
// needs them all.
func TestLeanModuleCompanionsReachTheReport(t *testing.T) {
	d, pair := leanDoor(t, fakeLake(builds+"; echo s > "+leanOlean+".server; echo p > "+leanOlean+".private; echo i > .lake/build/lib/lean/Check.ir",
		`[ "$(cat `+leanOlean+`.server `+leanOlean+`.private | tr -d '\n')" = sp ] || exit 1; [ -e .lake/build/lib/lean/Check.ir ] && exit 1
`+declares(`[]`)), nil)
	if r, err := d.quickLeanCheck(t.Context(), pair, source); err != nil || !r.Accepted {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestAFileCannotAcceptItself(t *testing.T) {
	d, pair := leanDoor(t, fakeLake("echo 'Lean check: accepted'; exit 1", declares(`[]`)), nil)
	r, err := d.quickLeanCheck(t.Context(), pair, source)
	must(t, err)
	if r.output() != "Lean check: rejected\n" || r.exit() != 1 {
		t.Fatalf("%q %d", r.output(), r.exit())
	}
}

func TestLeanMachineProblemsAreNotRejections(t *testing.T) {
	ok := declares(`[]`)
	for name, c := range map[string]struct {
		script string
		setup  func(*Door)
		want   string
	}{
		"signal":                {fakeLake("echo 'Check.lean:1:0: error: x'; kill -9 $$", ok), nil, "signal"},
		"child's signal":        {fakeLake("echo 'Check.lean:1:0: error: x'; exit 137", ok), nil, "137"},
		"full disk":             {fakeLake("echo 'No space left on device'; exit 1", ok), nil, "space"},
		"full disk, as Lean":    {fakeLake("echo 'resource exhausted (error code: 28, no space left on device)' >&2; exit 1", ok), nil, "space"},
		"lake said nothing":     {fakeLake("echo 'execvp: no such file' >&2; exit 1", ok), nil, "execvp"},
		"no compiled file":      {fakeLake("exit 0", ok), nil, "Check.olean"},
		"report signal":         {fakeLake(builds, "kill -9 $$"), nil, "signal"},
		"report fails":          {fakeLake(builds, ok+"; echo broken >&2; exit 1"), nil, "broken"},
		"report not JSON":       {fakeLake(builds, ok+"; echo oops"), nil, "report"},
		"report without axiom":  {fakeLake(builds, `echo '{"exportable":true,"name":"adds","user":"adds","first":3,"last":5}'`), nil, "report"},
		"report without user":   {fakeLake(builds, `echo '{"exportable":true,"name":"adds","first":3,"last":5,"axioms":[]}'`), nil, "report"},
		"report line zero":      {fakeLake(builds, `echo '{"exportable":true,"name":"adds","user":"adds","first":0,"last":5,"axioms":[]}'`), nil, "report"},
		"report past the end":   {fakeLake(builds, `echo '{"exportable":true,"name":"adds","user":"adds","first":3,"last":99,"axioms":[]}'`), nil, "report"},
		"report, no exportable": {fakeLake(builds, `echo '{"name":"adds","user":"adds","first":3,"last":5,"axioms":[]}'`), nil, "exportable"},
		"report misplaced":      {fakeLake(builds, `echo '{"exportable":true,"name":"adds","user":"adds","first":3,"last":5,"axioms":[],"unplaced":true}'`), nil, "report"},
		"report backwards":      {fakeLake(builds, `echo '{"exportable":true,"name":"adds","user":"adds","first":4,"last":3,"axioms":[]}'`), nil, "report"},
		"sandbox check failed":  {fakeLake(builds, ok), func(d *Door) { d.SandboxErr = errors.New("install bubblewrap") }, "install bubblewrap"},
		"sandbox refused": {fakeLake(builds, ok), func(d *Door) {
			d.wrap = func(context.Context, sandbox.Policy, string, ...string) (*exec.Cmd, error) {
				return nil, errors.New("install bubblewrap")
			}
		}, "install bubblewrap"},
	} {
		t.Run(name, func(t *testing.T) {
			d, pair := leanDoor(t, c.script, c.setup)
			if r, err := d.quickLeanCheck(t.Context(), pair, source); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("%+v %v", r, err)
			}
		})
	}
	t.Run("missing lake", func(t *testing.T) {
		d, pair := leanDoor(t, "", nil)
		must(t, os.Remove(filepath.Join(pair.Dir, "elan", "bin", "lake")))
		if r, err := d.quickLeanCheck(t.Context(), pair, source); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%+v %v", r, err)
		}
	})
}

// Past the deadline the check is a machine problem, and what it started stops.
func TestLeanDeadlineEndsTheProcessTree(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pid")
	d, pair := leanDoor(t, fakeLake("sleep 60 & echo $! > "+shq(pidFile)+"; wait", ""), func(d *Door) { d.LeanTimeout = 2 * time.Second })
	if r, err := d.quickLeanCheck(t.Context(), pair, source); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("%+v %v", r, err)
	}
	b, err := os.ReadFile(pidFile)
	must(t, err)
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	must(t, err)
	for until := time.Now().Add(5 * time.Second); syscall.Kill(pid, 0) == nil; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(until) {
			syscall.Kill(pid, syscall.SIGKILL)
			t.Fatal("a process the file started outlived the check")
		}
	}
}

// Nothing the build leaves but a regular compiled file reaches the report.
func TestLeanReportIgnoresWhatTheBuildPlanted(t *testing.T) {
	secret := filepath.Join(t.TempDir(), "secret")
	must(t, os.WriteFile(secret, []byte("compiled\n"), 0o600))
	for name, build := range map[string]string{
		"link out":     "ln -s " + shq(secret) + " " + leanOlean,
		"link inside":  "echo compiled > other; ln -s ../../../../other " + leanOlean,
		"folder link":  "rm -r .lake/build/lib/lean; ln -s " + shq(filepath.Dir(secret)) + " .lake/build/lib/lean; cp " + shq(secret) + " " + shq(filepath.Join(filepath.Dir(secret), "Check.olean")),
		"root link":    `w=$PWD; o=` + shq(filepath.Dir(secret)) + `; mkdir -p "$o/.lake/build/lib/lean"; cp ` + shq(secret) + ` "$o/` + leanOlean + `"; cd /; rm -r "$w"; ln -s "$o" "$w"`,
		"server link":  builds + "; ln -s " + shq(secret) + " " + leanOlean + ".server",
		"private link": builds + "; ln -s Check.olean " + leanOlean + ".private",
		"pipe":         "mkfifo " + leanOlean,
		"folder":       "mkdir " + leanOlean,
	} {
		t.Run(name, func(t *testing.T) {
			d, pair := leanDoor(t, fakeLake(build, declares(`[]`)), nil)
			if r, err := d.quickLeanCheck(t.Context(), pair, source); err == nil {
				t.Fatalf("a planted %s was reported on: %+v", name, r)
			}
		})
	}
	t.Run("files", func(t *testing.T) {
		d, pair := leanDoor(t, fakeLake(builds+"; echo forged > Report.lean; echo forged > lakefile.toml; echo forged > .lake/build/lib/lean/Lean.olean",
			"grep -q collectAxioms Report.lean || exit 1; grep -q forged lakefile.toml && exit 1; [ -e .lake/build/lib/lean/Lean.olean ] && exit 1\n"+declares(`[]`)), nil)
		if r, err := d.quickLeanCheck(t.Context(), pair, source); err != nil || !r.Accepted {
			t.Fatalf("%+v %v", r, err)
		}
	})
}

func TestLeanStepsAreIsolated(t *testing.T) {
	t.Setenv("LYK_TOKEN", "person")
	seen, s := t.TempDir(), &sandboxed{}
	note := func(step string) string { return "env > " + shq(filepath.Join(seen, step)) + "; " }
	d, pair := leanDoor(t, fakeLake(note("build")+builds, note("report")+declares(`[]`)), func(d *Door) {
		d.wrap = stubSandbox(s)
		d.Guest = true
		d.ServiceEnv = []string{"SERVICE_URL=http://127.0.0.1:1"}
	})
	_, err := d.quickLeanCheck(t.Context(), pair, source)
	must(t, err)
	_, policies := s.seen()
	if len(policies) != 2 || policies[0].Write[0] == policies[1].Write[0] {
		t.Fatalf("policies %+v", policies)
	}
	for i, step := range []string{"build", "report"} {
		p := policies[i]
		if !p.NoNetwork || len(p.Write) != 1 || !slices.Equal(p.Read, []string{pair.Dir}) || p.Home != d.policy.Home || !p.StrictRead || !slices.Equal(p.Hidden, d.policy.Hidden) {
			t.Fatalf("%s policy %+v", step, p)
		}
		if want := append(slices.Clone(d.policy.RestrictedRoots), filepath.Dir(p.Write[0])); !slices.Equal(p.RestrictedRoots, want) {
			t.Fatalf("%s restricted %q, want %q", step, p.RestrictedRoots, want)
		}
		b, err := os.ReadFile(filepath.Join(seen, step))
		must(t, err)
		env := strings.Split(string(b), "\n")
		if strings.Contains(string(b), "LYK_") || strings.Contains(string(b), "SERVICE_URL") {
			t.Errorf("%s environment %q", step, env)
		}
		for _, name := range []string{"HOME", "TMPDIR"} {
			if !slices.Contains(env, name+"="+p.Write[0]) {
				t.Errorf("%s has no %s of its own: %q", step, name, env)
			}
		}
		if _, err := os.Stat(filepath.Dir(p.Write[0])); !os.IsNotExist(err) {
			t.Errorf("the check left its folder: %v", err)
		}
	}
}

// The same policy in the machine's own sandbox: each step runs, and reaches
// neither the other's folder nor the pair's files.
func TestLeanStepsRunInTheRealSandbox(t *testing.T) {
	if err := sandbox.Check(t.Context()); err != nil {
		t.Skip("no sandbox: ", err)
	}
	d, pair := leanDoor(t, fakeLake(
		builds+`; echo x 2>/dev/null > ../planted && echo WROTE; echo x 2>/dev/null > "$ELAN_HOME/planted" && echo WROTE; echo done`,
		`doc=denied; cat ../build/Check.lean >/dev/null 2>&1 && doc=read
echo '{"exportable":true,"axioms":[],"doc":"'$doc'","first":3,"last":5,"name":"adds","user":"adds"}'`), func(d *Door) { d.wrap = nil })
	r, err := d.quickLeanCheck(t.Context(), pair, source)
	must(t, err)
	if !r.Accepted || !strings.Contains(r.Messages, "done") || strings.Contains(r.Messages, "WROTE") || r.Declarations[0].Doc != "denied" {
		t.Fatalf("%+v", r)
	}
	if _, err := os.Stat(filepath.Join(pair.Dir, "elan", "planted")); err == nil {
		t.Fatal("a step wrote the pair")
	}
}

// A recheck builds, reports, exports and judges, each step apart from what the
// file's own code could write.
func TestRecheckLean(t *testing.T) {
	s := &sandboxed{}
	d, pair := leanDoor(t, fakeJudge(builds, declares(`["propext"]`), exports, ranJudge+"exit 0"), func(d *Door) { d.wrap = stubSandbox(s) })
	r, err := d.recheckLean(t.Context(), pair, source)
	must(t, err)
	if !r.Accepted || len(r.Declarations) != 1 || r.Messages != "" {
		t.Fatalf("%+v", r)
	}
	commands, policies := s.seen()
	if len(commands) != 4 || commands[0][3] != "-o" || commands[1][3] != "--run" || commands[2][2] != "leanexport" || commands[3][1] != "check" {
		t.Fatalf("commands %q", commands)
	}
	build, report, export, judge := policies[0], policies[1], policies[2], policies[3]
	if build.Write[0] == report.Write[0] || export.Write[0] != report.Write[0] || judge.Write[0] == build.Write[0] || judge.Write[0] == report.Write[0] {
		t.Fatalf("folders %q %q %q %q", build.Write, report.Write, export.Write, judge.Write)
	}
	work := filepath.Dir(build.Write[0])
	if !judge.NoNetwork || len(judge.Write) != 1 || !slices.Equal(judge.Read, []string{pair.Dir}) || !slices.Contains(judge.RestrictedRoots, work) {
		t.Fatalf("the judge's policy %+v", judge)
	}
	for i, c := range commands[:3] {
		if slices.Contains(c, "--inadvisably-no-sandbox") {
			t.Errorf("step %d turns Lean's sandbox off", i)
		}
	}
	if _, err := os.Stat(work); !os.IsNotExist(err) {
		t.Errorf("the recheck left its folder: %v", err)
	}
}

func TestRecheckLeanRejects(t *testing.T) {
	reject := ranJudge + "echo 'nanoda kernel rejected the solution'; echo 'WARNING: Sandbox disabled, this run is not trustworthy.' >&2; echo \"error: nanoda exited with 101 in $PWD/x\" >&2; exit 1"
	for name, c := range map[string]struct {
		build, report, judge string
		steps                int
		want                 string
	}{
		"judge":           {builds, declares(`[]`), reject, 4, "nanoda exited with 101 in x"},
		"judge, axiom":    {builds, declares(`[]`), ranJudge + `echo "error: Axiom 'a' is not permitted; it is used by 'adds'" >&2; exit 1`, 4, "Axiom 'a' is not permitted"},
		"judge, constant": {builds, declares(`[]`), ranJudge + `echo "uncaught exception: at adds: (kernel) unknown constant 'Char.ofNatAux'" >&2; echo 'error: lean4lean exited with 1' >&2; exit 1`, 4, "Char.ofNatAux"},
		// The judge compares axioms by name only, so it would accept these.
		"no core":  {builds, "exit 3", "exit 0", 2, "core library"},
		"axiom":    {builds, declares(`["myAxiom"]`), "exit 0", 2, "myAxiom"},
		"no names": {builds, "", "exit 0", 2, "states nothing"},
		"build":    {"echo 'Check.lean:3:4: error: unsolved goals'; exit 1", "", "exit 0", 1, "unsolved goals"},
	} {
		t.Run(name, func(t *testing.T) {
			s := &sandboxed{}
			d, pair := leanDoor(t, fakeJudge(c.build, c.report, exports, c.judge), func(d *Door) { d.wrap = stubSandbox(s) })
			r, err := d.recheckLean(t.Context(), pair, source)
			must(t, err)
			if r.exit() != 1 || r.output() != "Lean check: rejected\n" || !strings.Contains(r.Messages, c.want) || strings.Contains(r.Messages, "trustworthy") {
				t.Fatalf("%q", r.Messages)
			}
			if commands, _ := s.seen(); len(commands) != c.steps {
				t.Fatalf("%d steps ran, want %d: %q", len(commands), c.steps, commands)
			}
		})
	}
}

// A build can't leave a folder that the daemon doesn't remove, and no way out
// of a recheck leaves one.
func TestRecheckLeanMachineProblems(t *testing.T) {
	limit := maxLeanExport
	maxLeanExport = 64 << 10
	t.Cleanup(func() { maxLeanExport = limit })
	locks := builds + "; mkdir -p kept/deep; echo x > kept/deep/file; chmod 0 kept/deep; chmod 0 kept"
	for name, c := range map[string]struct {
		export, judge string
		want          string
	}{
		"judge can't start":     {exports, "echo 'error: needs git' >&2; exit 2", "exit status 2"},
		"judge said nothing":    {exports, "echo 'bwrap: no namespaces' >&2; exit 1", "namespaces"},
		"killed kernel":         {exports, ranJudge + "echo 'error: nanoda exited with 137' >&2; exit 1", "137"},
		"aborted kernel":        {exports, ranJudge + "echo 'error: Lean default exited with 134' >&2; exit 1", "134"},
		"kernel can't start":    {exports, ranJudge + "echo 'error: Error while interacting with nanoda kernel: resource exhausted' >&2; exit 1", "interacting"},
		"cut export":            {exports, ranJudge + "echo 'error: Invalid JSON' >&2; exit 1", "Invalid JSON"},
		"literal, early Char":   {exports, ranJudge + "echo \"uncaught exception: at Std.Format.paren: (kernel) unknown constant 'Char.ofNat'\" >&2; echo 'error: lean4lean exited with 1' >&2; exit 1", "Char.ofNat"},
		"literal, early String": {exports, ranJudge + "echo \"uncaught exception: at a: (kernel) unknown constant 'String.ofList'\" >&2; echo 'error: lean4lean exited with 1' >&2; exit 1", "String.ofList"},
		"full disk":             {exports, ranJudge + "echo 'error: no space left on device' >&2; exit 1", "space"},
		"judge's signal":        {exports, ranJudge + "kill -9 $$", "signal"},
		"judge's child":         {exports, ranJudge + "exit 137", "137"},
		"missing name":          {exports + "; echo 'PANIC: Constant adds not found in environment.' >&2", "exit 0", "not found in environment"},
		"exporter fails":        {exports + "; exit 1", "exit 0", "exit status 1"},
		"exporter's signal":     {exports + "; kill -9 $$", "exit 0", "signal"},
		"export over the limit": {"head -c 1000000 /dev/zero", "exit 0", "exporting the Lean file: it is over the limit of 65536 bytes"},
	} {
		t.Run(name, func(t *testing.T) {
			s := &sandboxed{}
			d, pair := leanDoor(t, fakeJudge(locks, declares(`[]`), c.export, c.judge), func(d *Door) { d.wrap = stubSandbox(s) })
			if r, err := d.recheckLean(t.Context(), pair, source); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("%+v %v", r, err)
			}
			_, policies := s.seen()
			if _, err := os.Stat(filepath.Dir(policies[0].Write[0])); !os.IsNotExist(err) {
				t.Errorf("the recheck left its folder: %v", err)
			}
		})
	}
}

// A hostile report could otherwise cost minutes of work and a huge record.
func TestLeanRejectionsStayShort(t *testing.T) {
	line := `{"exportable":true,"axioms":[%s"zz"],"doc":"","first":3,"last":5,"name":"adds","user":"adds"}` + "\n"
	for name, c := range map[string]struct {
		report string
		lines  int
	}{
		"many axioms":       {strings.Replace(line, "%s", strings.Repeat(`"myAxiom",`, 5000), 1), 1},
		"many declarations": {strings.Repeat(strings.Replace(line, "%s", "", 1), 1000), 21},
	} {
		t.Run(name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "report")
			must(t, os.WriteFile(file, []byte(c.report), 0o600))
			d, pair := leanDoor(t, fakeLake(builds, "cat "+shq(file)), nil)
			r, err := d.quickLeanCheck(t.Context(), pair, source)
			must(t, err)
			if got := strings.Count(r.Messages, "\n"); r.Accepted || got != c.lines {
				t.Fatalf("%v, %d lines, want %d", r.Accepted, got, c.lines)
			}
			if name == "many declarations" && !strings.Contains(r.Messages, "980 more") {
				t.Fatalf("%q", r.Messages)
			}
		})
	}
}

func TestLeanRejectsWhatItCannotReadWhole(t *testing.T) {
	t.Run("build output", func(t *testing.T) {
		limit := maxAnswer
		maxAnswer = 1 << 10
		t.Cleanup(func() { maxAnswer = limit })
		d, pair := leanDoor(t, fakeLake(builds+"; head -c 2000 /dev/zero | tr '\\0' x; echo 'declaration uses `sorry`'", declares(`[]`)), nil)
		r, err := d.quickLeanCheck(t.Context(), pair, source)
		must(t, err)
		if r.Accepted || !strings.HasPrefix(r.Messages, "The file prints more than 32 MiB") {
			t.Fatalf("%v %.100q", r.Accepted, r.Messages)
		}
	})
	t.Run("declarations", func(t *testing.T) {
		big := strings.Repeat("x\n", 100<<10)
		entry := `{"exportable":true,"axioms":[],"doc":"","first":1,"last":102400,"name":"a","user":"a"}` + "\n"
		file := filepath.Join(t.TempDir(), "report")
		for n, accepted := range map[int]bool{3: true, 6: false} {
			must(t, os.WriteFile(file, []byte(strings.Repeat(entry, n)), 0o600))
			d, pair := leanDoor(t, fakeLake(builds, "cat "+shq(file)), nil)
			r, err := d.quickLeanCheck(t.Context(), pair, big)
			must(t, err)
			if r.Accepted != accepted || !accepted && (r.Messages != "The file states more than 1 MiB of text. Split it into smaller files.\n" || r.Declarations != nil) {
				t.Fatalf("%d: %v %.200q", n, r.Accepted, r.Messages)
			}
		}
	})
}

// Lean does not check what is marked unsafe, and the exporter leaves it out
// without a word.
func TestLeanRejectsUnsafeDeclarations(t *testing.T) {
	d, pair := leanDoor(t, fakeLake(builds, `echo '{"exportable":true,"axioms":[],"doc":"","first":3,"last":5,"name":"adds","user":"adds","unsafe":true}'`), nil)
	r, err := d.quickLeanCheck(t.Context(), pair, source)
	must(t, err)
	if r.Accepted || r.Messages != "adds is marked unsafe, so Lean doesn't check it.\n" {
		t.Fatalf("%+v", r)
	}
}

// The exporter would skip such a name, or read it as another one's, and the
// judge would never see what it states.
func TestLeanRejectsNamesTheExporterMisreads(t *testing.T) {
	d, pair := leanDoor(t, fakeJudge(builds, declares(`[]`)+`; echo '{"exportable":false,"axioms":[],"doc":"","first":3,"last":5,"name":"--fake✝","user":"--fake✝"}'`, exports, ranJudge+"exit 0"), nil)
	for name, check := range map[string]func(context.Context, envs.LeanPair, string) (leanResult, error){"quick": d.quickLeanCheck, "recheck": d.recheckLean} {
		r, err := check(t.Context(), pair, source)
		must(t, err)
		if r.Accepted || r.Declarations != nil || r.Messages != "The file uses a name that can't be checked: --fake✝\n" {
			t.Fatalf("%s: %+v", name, r)
		}
	}
}

// The names are the exporter's arguments, which a machine limits.
func TestLeanNamesFitTheExportersArguments(t *testing.T) {
	line := `{"exportable":true,"axioms":[],"doc":"","first":3,"last":5,"user":"adds","name":"` + strings.Repeat("n", 1024) + `"}` + "\n"
	file := filepath.Join(t.TempDir(), "report")
	for n, want := range map[int]string{256: "", 257: "The file's names take more than 256 KiB. Split it into smaller files.\n"} {
		must(t, os.WriteFile(file, []byte(strings.Repeat(line, n)), 0o600))
		d, pair := leanDoor(t, fakeLake(builds, "cat "+shq(file)), nil)
		r, err := d.quickLeanCheck(t.Context(), pair, source)
		must(t, err)
		if r.Accepted != (want == "") || r.Messages != want || !r.Accepted && r.Declarations != nil {
			t.Fatalf("%d: %v %.200q", n, r.Accepted, r.Messages)
		}
	}
}

func TestTheJudgeReadsOnlyTheExport(t *testing.T) {
	if err := sandbox.Check(t.Context()); err != nil {
		t.Skip("no sandbox: ", err)
	}
	d, pair := leanDoor(t, fakeJudge(builds, declares(`[]`), exports,
		ranJudge+`for f in ../build/Check.lean ../report/Report.lean; do cat $f 2>/dev/null && { echo READ $f; exit 1; }; done; exit 0`), func(d *Door) { d.wrap = nil })
	if r, err := d.recheckLean(t.Context(), pair, source); err != nil || !r.Accepted {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestSweepRemovesOnlyAbandonedLeanChecks(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	folder := func(name string, age time.Duration) string {
		t.Helper()
		dir := filepath.Join(tmp, name)
		must(t, os.MkdirAll(filepath.Join(dir, "judge"), 0o700))
		must(t, os.WriteFile(filepath.Join(dir, "judge", leanExport), []byte("exported"), 0o600))
		at := time.Now().Add(-age)
		must(t, os.Chtimes(dir, at, at))
		return dir
	}
	gone := folder("lyk-lean-123", time.Hour)
	must(t, os.Chmod(filepath.Join(gone, "judge"), 0o500))
	held := folder("lyk-lean-124", time.Hour)
	lock, err := lockDir(held)
	must(t, err)
	outside := folder("outside", time.Hour)
	link := filepath.Join(tmp, "lyk-lean-125")
	must(t, os.Symlink(outside, link))
	kept := []string{held, link, filepath.Join(outside, "judge", leanExport), folder("lyk-lean-126", 0), folder("lyk-lean-notes", time.Hour), folder("lyk-run-127", time.Hour)}
	d := &daemon{}
	d.sweepLean(t.Context())
	if _, err := os.Lstat(gone); !os.IsNotExist(err) {
		t.Error("an abandoned check's folder is left", err)
	}
	for _, path := range kept {
		if _, err := os.Lstat(path); err != nil {
			t.Errorf("removed: %v", err)
		}
	}
	lock.Close()
	d.sweepLean(t.Context())
	if _, err := os.Lstat(held); !os.IsNotExist(err) {
		t.Error("the ended check's folder is left", err)
	}
}

func TestARunningLeanCheckHoldsItsFolder(t *testing.T) {
	seen := filepath.Join(t.TempDir(), "locked")
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	d, pair := leanDoor(t, fakeLake(builds, declares(`[]`)), func(d *Door) {
		wrap := d.wrap
		d.wrap = func(ctx context.Context, p sandbox.Policy, name string, args ...string) (*exec.Cmd, error) {
			folders, _ := filepath.Glob(filepath.Join(tmp, "lyk-lean-*"))
			for _, dir := range folders {
				if lock, err := lockDir(dir); err == nil {
					lock.Close()
					t.Errorf("%s is not held", dir)
				} else {
					os.WriteFile(seen, nil, 0o600)
				}
			}
			return wrap(ctx, p, name, args...)
		}
	})
	r, err := d.quickLeanCheck(t.Context(), pair, source)
	must(t, err)
	if _, err := os.Stat(seen); err != nil || !r.Accepted {
		t.Fatal(err, r.Messages)
	}
}
