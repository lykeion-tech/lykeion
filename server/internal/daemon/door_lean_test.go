package daemon

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"lykeion/server/internal/board"
	"lykeion/server/internal/daemon/envs"
	"lykeion/server/pkg/agent"
)

// checkingDoor is a door that offers check_lean, over a study that selected
// a pair whose lake is script, with source saved as outputs/Proof.lean.
func checkingDoor(t *testing.T, script string, setup func(*Door)) (*Door, *lykeion, envs.LeanPair) {
	t.Helper()
	study, pair := fakeLeanStudy(t, script)
	l, dir := newLykeion(t), t.TempDir()
	must(t, os.Mkdir(filepath.Join(dir, "outputs"), 0o700))
	must(t, os.WriteFile(filepath.Join(dir, "outputs", "Proof.lean"), []byte(source), 0o600))
	d := newRunDoor(t, l, dir, func(d *Door) {
		d.Study, d.LeanCheck = study, true
		d.wrap = stubSandbox(&sandboxed{})
		if setup != nil {
			setup(d)
		}
	})
	must(t, d.Study.UseLean(t.Context(), pair.Dir))
	return d, l, pair
}

func TestCheckLeanRecordsAndAnswers(t *testing.T) {
	for name, c := range map[string]struct {
		axioms, output, answer string
		exit                   float64
	}{
		"accepted": {`["propext","Quot.sound"]`, "Lean check: accepted\n", "adds: propext, Quot.sound", 0},
		"no axiom": {`[]`, "Lean check: accepted\n", "adds: no axioms", 0},
		"rejected": {`["myAxiom"]`, "Lean check: rejected\n", "adds: myAxiom", 1},
	} {
		t.Run(name, func(t *testing.T) {
			d, l, pair := checkingDoor(t, fakeLake(builds+"; echo 'Check.lean:3:8: warning: long line'", declares(c.axioms)), nil)
			got, err := useTool(t, d, "check_lean", map[string]any{"path": "outputs/Proof.lean"})
			must(t, err)
			if !strings.HasPrefix(got, "run:x1\n"+c.output) || !strings.Contains(got, "long line") || !strings.HasSuffix(got, "\n"+c.answer) {
				t.Fatalf("answer %q", got)
			}
			runs, _ := l.recorded()
			if len(runs) != 1 {
				t.Fatalf("%d runs posted", len(runs))
			}
			for k, v := range map[string]any{"tool": "check_lean", "language": "lean", "path": "outputs/Proof.lean", "script": source, "output": c.output,
				"exit_status": c.exit, "packages": pair.Packages(), "lean_version": "leanprover/lean4:v4.35.0", "mathlib_commit": strings.Repeat("a", 40)} {
				if runs[0][k] != v {
					t.Errorf("%s = %#v, want %#v", k, runs[0][k], v)
				}
			}
			errText, _ := runs[0]["error"].(string)
			if !strings.HasSuffix(errText, "Check.lean:3:8: warning: long line\n") || strings.Contains(errText, "myAxiom") != (c.exit == 1) {
				t.Errorf("error %q", errText)
			}
			decls, _ := runs[0]["declarations"].([]any)
			if len(decls) != 1 || decls[0].(map[string]any)["name"] != "adds" || decls[0].(map[string]any)["doc"] != "Adds. " {
				t.Errorf("declarations %v", runs[0]["declarations"])
			}
		})
	}
}

func TestCheckLeanNeedsACurrentPair(t *testing.T) {
	for _, tag := range []string{"", "v4.34.0"} {
		d, l, _ := checkingDoor(t, "exit 9", nil)
		must(t, os.Remove(filepath.Join(d.Study.Dir, "lean", ".lyk-pair")))
		if tag != "" {
			must(t, d.Study.UseLean(t.Context(), fakeLeanPair(t, d.Study.Bases, tag, "exit 9").Dir))
		}
		got, err := useTool(t, d, "check_lean", map[string]any{"path": "outputs/Proof.lean"})
		if err == nil || !strings.Contains(err.Error(), "set_up_environment") || !strings.Contains(err.Error(), "v4.35.0 or later") {
			t.Errorf("pair %q: %q %v", tag, got, err)
		}
		if runs, _ := l.recorded(); len(runs) != 0 {
			t.Errorf("pair %q: posted %v", tag, runs)
		}
	}
}

func TestCheckLeanRefusesOtherFiles(t *testing.T) {
	d, l, _ := checkingDoor(t, fakeLake(builds, declares(`[]`)), nil)
	dir := d.Child().Dir
	outside := filepath.Join(t.TempDir(), "x.lean")
	must(t, os.WriteFile(outside, []byte(source), 0o600))
	must(t, os.WriteFile(filepath.Join(dir, "a.py"), []byte(source), 0o600))
	must(t, os.Symlink(outside, filepath.Join(dir, "link.lean")))
	must(t, os.WriteFile(filepath.Join(dir, "big.lean"), []byte(strings.Repeat("x", 256<<10+1)), 0o600))
	for path, want := range map[string]string{
		"a.py":         ".lean",
		"link.lean":    "not inside your working folder",
		outside:        "not inside your working folder",
		"missing.lean": "missing.lean",
		"big.lean":     "256 KiB",
		// The server refuses this path, so the check would be for nothing.
		"../" + filepath.Base(dir) + "/outputs/Proof.lean": "not inside your working folder",
	} {
		if got, err := useTool(t, d, "check_lean", map[string]any{"path": path}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %q %v", path, got, err)
		}
	}
	if runs, _ := l.recorded(); len(runs) != 0 {
		t.Fatalf("posted %v", runs)
	}
}

func TestACheckThatRanOutOfTimeIsNotRecorded(t *testing.T) {
	d, l, _ := checkingDoor(t, fakeLake("sleep 60", ""), func(d *Door) { d.LeanTimeout = time.Second })
	if got, err := useTool(t, d, "check_lean", map[string]any{"path": "outputs/Proof.lean"}); err == nil || err.Error() != "The check ran out of time on this machine." {
		t.Fatalf("%q %v", got, err)
	}
	if runs, _ := l.recorded(); len(runs) != 0 {
		t.Fatalf("posted %v", runs)
	}
}

func TestCheckLeanIsOnlyOfferedWhereItWorks(t *testing.T) {
	for _, c := range []struct {
		protocol, column string
		want             bool
	}{
		{agent.LeanCheckProtocol, board.Experimentation, true},
		{"", board.Experimentation, false},
		{"lean-check-v0", board.Experimentation, false},
		{agent.LeanCheckProtocol, board.Hypotheses, false},
		{agent.LeanCheckProtocol, board.Validation, false},
	} {
		run := claimed{LeanCheck: c.protocol}
		run.AgentRun.BoardColumn = c.column
		d := newRunDoor(t, newLykeion(t), t.TempDir(), func(d *Door) { d.LeanCheck = run.checksLean() })
		if got := slices.Contains(doorTools(t, d), "check_lean"); got != c.want {
			t.Errorf("%+v: offered %v", c, got)
		}
	}
}

func TestLeanSetupNamesCheckLean(t *testing.T) {
	for _, tag := range []string{"v4.34.0", "v4.35.0"} {
		d, _, _ := checkingDoor(t, "", nil)
		fakeLeanPair(t, d.Study.Bases, tag, "")
		got, err := useTool(t, d, "set_up_environment", map[string]any{"lean": "leanprover/lean4:" + tag})
		must(t, err)
		if strings.Contains(got, "check_lean") != (tag == "v4.35.0") {
			t.Errorf("%s: %q", tag, got)
		}
	}
}
