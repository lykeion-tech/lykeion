package daemon

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"lykeion/server/internal/daemon/envs"
	"lykeion/server/internal/service"
)

// leanRerun is a rerun of a Lean check of source, and of scripts, on a
// machine with a ready pair whose lake is script.
func leanRerun(t *testing.T, script string, scripts ...service.RerunStep) *rerunCase {
	t.Helper()
	rc := newRerun(t, fakePackages, scripts, nil)
	pair := fakeLeanPair(t, rc.d.bases, "v4.35.0", script)
	rc.c.Rerun.Steps = append(rc.c.Rerun.Steps, service.RerunStep{Key: "lean1", Path: "outputs/Proof.lean", Language: "lean", Script: source, Packages: pair.Packages()})
	return rc
}

// steps are the result's steps by key.
func (rc *rerunCase) steps(t *testing.T) map[string]map[string]any {
	t.Helper()
	if rc.srv.result == nil {
		t.Fatalf("no result posted; fail report %v", rc.srv.fail)
	}
	out := map[string]map[string]any{}
	for _, s := range rc.srv.result["steps"].([]any) {
		out[s.(map[string]any)["key"].(string)] = s.(map[string]any)
	}
	return out
}

func TestRerunRechecksLean(t *testing.T) {
	rc := leanRerun(t, fakeJudge(builds, declares(`["propext"]`), exports, ranJudge+"exit 0"))
	// The study's services belong to its scripts.
	rc.c.Services = []service.ClaimedService{{Name: "db", Start: "start.sh"}}
	rc.run(t)
	got := rc.steps(t)["lean1"]
	if got["output"] != "Lean check: accepted\n" || got["exit_status"] != 0.0 || got["error"] != "" || rc.srv.result["failure"] != nil {
		t.Fatalf("%v", rc.srv.result)
	}
	commands, _ := rc.sandbox.seen()
	var ran []string
	for _, c := range commands {
		if filepath.Base(c[0]) == "lake" {
			ran = append(ran, strings.Join(c[1:3], " "))
		}
	}
	if !slices.Equal(ran, []string{"env lean", "env lean", "env leanexport", "check --from-export"}) {
		t.Fatalf("ran %q", ran)
	}
	if len(rc.conda) != 0 {
		t.Fatalf("a Lean check asked for Python: %v", rc.conda)
	}
}

func TestRerunRejectsLean(t *testing.T) {
	for name, c := range map[string]struct{ build, report, judge, want string }{
		"judge":  {builds, declares(`[]`), ranJudge + "echo 'error: nanoda exited with 101' >&2; exit 1", "nanoda exited with 101"},
		"axiom":  {builds, declares(`["myAxiom"]`), "exit 0", "myAxiom"},
		"failed": {"echo 'Check.lean:3:4: error: unsolved goals'; exit 1", "", "exit 0", "unsolved goals"},
	} {
		t.Run(name, func(t *testing.T) {
			rc := leanRerun(t, fakeJudge(c.build, c.report, exports, c.judge))
			rc.run(t)
			got := rc.steps(t)["lean1"]
			if got["output"] != "Lean check: rejected\n" || got["exit_status"] != 1.0 || !strings.Contains(fmt.Sprint(got["error"]), c.want) {
				t.Fatalf("%v", got)
			}
		})
	}
}

func TestRerunLeanMachineProblemsAreRetried(t *testing.T) {
	limit := maxLeanExport
	maxLeanExport = 64 << 10
	t.Cleanup(func() { maxLeanExport = limit })
	judge := func(s string) string { return fakeJudge(builds, declares(`[]`), exports, s) }
	script := service.RerunStep{Key: "x1", Path: "a.py", Language: envs.Python, Script: "echo 42\n"}
	for name, c := range map[string]struct {
		lake   string
		setup  func(*rerunCase)
		reason string
	}{
		"judge exit 2":   {judge(ranJudge + "exit 2"), nil, "runtime_offline"},
		"killed kernel":  {judge(ranJudge + "echo 'error: nanoda exited with 137' >&2; exit 1"), nil, "runtime_offline"},
		"cut export":     {judge(ranJudge + "echo 'error: Invalid JSON' >&2; exit 1"), nil, "runtime_offline"},
		"signal":         {judge("kill -9 $$"), nil, "runtime_offline"},
		"export too big": {fakeJudge(builds, declares(`[]`), "head -c 1000000 /dev/zero", "exit 0"), nil, "runtime_offline"},
		"out of time": {judge("sleep 60"), func(rc *rerunCase) {
			rc.d.rerunDoor = chainDoor(rc.d.rerunDoor, func(d *Door) { d.LeanTimeout = 2 * time.Second })
		}, "timeout"},
		"no pair":         {"", func(rc *rerunCase) { must(t, os.RemoveAll(filepath.Join(rc.d.bases.Dir, "lean"))) }, "runtime_offline"},
		"unreadable list": {"", func(rc *rerunCase) { rc.c.Rerun.Steps[1].Packages = fakePackages }, "runtime_offline"},
	} {
		// The server parks the fifth failure for the study's owner. Then the
		// check is left out, which the server reads as not rechecked, and the
		// scripts are still replayed.
		for failures := range int32(service.ParkLimit) {
			if failures > 0 && failures < service.ParkLimit-1 {
				continue
			}
			t.Run(fmt.Sprintf("%s, after %d", name, failures), func(t *testing.T) {
				rc := leanRerun(t, c.lake, script)
				rc.c.AgentRun.InfraFailures = failures
				if c.setup != nil {
					c.setup(rc)
				}
				rc.run(t)
				if failures == 0 {
					if rc.srv.result != nil || rc.srv.fail == nil || rc.srv.fail["failure_reason"] != c.reason {
						t.Fatalf("result %v, fail report %v, want reason %s", rc.srv.result, rc.srv.fail, c.reason)
					}
					return
				}
				if got := rc.steps(t); len(got) != 1 || got["x1"]["output"] != "42\n" || got["x1"]["exit_status"] != 0.0 || rc.srv.result["failure"] != nil {
					t.Fatalf("%v", rc.srv.result)
				}
			})
		}
	}
}

// lean4lean fails the same way on every try, so none is spent on it. A killed
// kernel is retried, above.
func TestRerunLeavesOutWhatRetriesCannotHelp(t *testing.T) {
	for _, constant := range []string{"Char.ofNat", "String.ofList"} {
		rc := leanRerun(t, fakeJudge(builds, declares(`[]`), exports, ranJudge+`echo "uncaught exception: at a: (kernel) unknown constant '`+constant+`'" >&2; echo 'error: lean4lean exited with 1' >&2; exit 1`),
			service.RerunStep{Key: "x1", Path: "a.py", Language: envs.Python, Script: "echo 42\n"})
		rc.run(t)
		if got := rc.steps(t); len(got) != 1 || got["x1"]["output"] != "42\n" || got["x1"]["exit_status"] != 0.0 || rc.srv.result["failure"] != nil {
			t.Fatalf("%s: %v", constant, rc.srv.result)
		}
	}
}

// A script's environment that can't be rebuilt says nothing about a Lean file.
func TestRerunKeepsLeanResultsWithoutTheScriptsEnvironment(t *testing.T) {
	rc := leanRerun(t, fakeJudge(builds, declares(`[]`), exports, ranJudge+"exit 0"),
		service.RerunStep{Key: "x1", Path: "a.py", Language: envs.Python, Script: "echo 42\n", Packages: "nothing"})
	rc.run(t)
	if got := rc.steps(t); len(got) != 1 || got["lean1"]["exit_status"] != 0.0 || rc.srv.result["failure"] != "environment" {
		t.Fatalf("%v", rc.srv.result)
	}
}

func TestRerunKeepsEachStepsLeanPair(t *testing.T) {
	lake := fakeJudge(builds, declares(`[]`), exports, ranJudge+"exit 0")
	rc := leanRerun(t, lake)
	other := fakeLeanPair(t, rc.d.bases, "v4.36.0", lake)
	first := rc.c.Rerun.Steps[0]
	second := first
	second.Key, second.Packages = "lean2", other.Packages()
	rc.c.Rerun.Steps = append(rc.c.Rerun.Steps, second)
	rc.run(t)
	if got := rc.steps(t); len(got) != 2 || got["lean1"]["exit_status"] != 0.0 || got["lean2"]["exit_status"] != 0.0 {
		t.Fatalf("%v", rc.srv.result)
	}
	_, policies := rc.sandbox.seen()
	var read []string
	for _, p := range policies {
		if p.NoNetwork {
			read = append(read, filepath.Base(p.Read[0]))
		}
	}
	one, two := "released-leanprover-lean4-v4.35.0@v4.35.0", "released-leanprover-lean4-v4.36.0@v4.36.0"
	if !slices.Equal(read, []string{one, one, one, one, two, two, two, two}) {
		t.Fatalf("pairs %q", read)
	}
}
