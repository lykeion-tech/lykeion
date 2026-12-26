package daemon

import (
	"context"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"lykeion/server/internal/apiclient"
	"lykeion/server/internal/daemon/envs"
	"lykeion/server/internal/records"
	"lykeion/server/internal/service"
)

// proofRerun is a recheck of a disproof on a machine whose lake is script. The
// stand-in server takes its result as it takes a study's.
func proofRerun(t *testing.T, script string) *rerunCase {
	t.Helper()
	rc := newRerun(t, "", nil, nil)
	pair := fakeLeanPair(t, rc.d.bases, "v4.35.0", script)
	rc.c.Rerun, rc.c.ProofRecheck = nil, &service.ClaimedProofRecheck{Statement: proofStatement, StatementSHA256: records.StatementSHA256(proofStatement), Solution: proofSolution,
		Result: records.Disproved, LeanVersion: pair.Toolchain, MathlibRevision: pair.Revision, MathlibCommit: pair.Commit}
	rc.d.api.HTTP = &http.Client{Transport: coreRoundTrip(func(r *http.Request) (*http.Response, error) {
		if strings.HasPrefix(r.URL.Path, "/api/daemon/reruns/") {
			t.Error("the result went to a study's route")
		}
		if strings.HasSuffix(r.URL.Path, "/messages") {
			return &http.Response{StatusCode: 204, Header: http.Header{}, Body: http.NoBody, Request: r}, nil
		}
		r = r.Clone(r.Context())
		r.URL.Path = strings.Replace(r.URL.Path, "/proof-rechecks/", "/reruns/", 1)
		return http.DefaultTransport.RoundTrip(r)
	})}
	return rc
}

// recheck is run for a recheck, whose messages go before its result.
func (rc *rerunCase) recheck(t *testing.T) {
	t.Helper()
	must(t, rc.d.runAgentRun(t.Context(), rc.c))
	must(t, rc.d.messages.Flush(t.Context()))
	must(t, rc.d.out.Flush(t.Context()))
}

func (rc *rerunCase) reported(t *testing.T, verdict, reason string) map[string]any {
	t.Helper()
	r := rc.srv.result
	if r == nil || rc.srv.fail != nil {
		t.Fatalf("result %v, fail report %v", r, rc.srv.fail)
	}
	if r["verdict"] != verdict || r["reason"] != reason || r["statement_sha256"] != records.StatementSHA256(proofStatement) || r["solution_sha256"] != records.StatementSHA256(proofSolution) ||
		r["workspace_id"] != rc.c.AgentRun.WorkspaceID.String() || r["runtime_id"] != rc.c.AgentRun.RuntimeID.String() || r["attempt"] != 1.0 {
		t.Fatalf("%v", r)
	}
	return r
}

func TestProofRecheckJob(t *testing.T) {
	lake := recheckLake(recheckedDisproof)
	rc := proofRerun(t, lake.script())
	rc.recheck(t)
	r := rc.reported(t, "accepted", "")
	if used, _ := r["used"].([]any); len(used) != 3 || used[0] != "nine" {
		t.Fatalf("%v", r["used"])
	}
	if es, _ := filepath.Glob(filepath.Join(rc.d.cfg.Home, "*")); len(es) != 0 {
		t.Fatalf("left behind: %v", es)
	}
	for _, token := range rc.srv.tokens {
		if token != "Bearer lyk_daemon" {
			t.Fatal("the run's own token was used")
		}
	}

	rc = proofRerun(t, lake.with(compares, "echo \"error: Illegal axiom detected: 'odd'\" >&2; exit 1").script())
	rc.recheck(t)
	if r := rc.reported(t, "rejected", "axiom"); !strings.Contains(r["messages"].(string), "odd") {
		t.Fatalf("%v", r)
	}

	// The exact Lean is set up first, and the person hears of it.
	rc = proofRerun(t, lake.script())
	ready, err := rc.d.bases.EnsureLeanPair(t.Context(), envs.LeanPair{Toolchain: rc.c.ProofRecheck.LeanVersion, Revision: rc.c.ProofRecheck.MathlibRevision, Commit: rc.c.ProofRecheck.MathlibCommit})
	must(t, err)
	rc.c.ProofRecheck.LeanVersion = "leanprover/lean4:v4.36.0"
	p := &proofRun{d: rc.d}
	var said []string
	rc.d.ensureLean = func(_ context.Context, want envs.LeanPair) (envs.LeanPair, error) {
		said = p.said(t)
		if want.Toolchain != "leanprover/lean4:v4.36.0" || want.Commit != ready.Commit {
			t.Errorf("asked for %+v", want)
		}
		return ready, nil
	}
	rc.recheck(t)
	rc.reported(t, "accepted", "")
	if !slices.Equal(said, []string{settingUp}) {
		t.Fatalf("during the setup it said %q", said)
	}
}

func TestProofRecheckTellsTimeoutsApart(t *testing.T) {
	lake := recheckLake(recheckedDisproof)
	judge := func(s string) string { return lake.with(compares, s).script() }
	limit := func(rc *rerunCase) {
		rc.d.rerunDoor = chainDoor(rc.d.rerunDoor, func(d *Door) { d.LeanTimeout = 3 * time.Second })
	}
	for name, c := range map[string]struct {
		lake    string
		setup   func(*rerunCase)
		verdict string // or
		reason  string // of the failure
	}{
		"out of time": {judge("exec sleep 60"), limit, "timeout", ""},
		"unreadable literal": {judge(ranJudge + "echo \"uncaught exception: at a: (kernel) unknown constant 'String.ofList'\" >&2; echo 'error: lean4lean exited with 1' >&2; exit 1"),
			nil, "unreplayable", ""},
		"killed kernel": {judge(ranJudge + "echo 'error: nanoda exited with 137' >&2; exit 1"), nil, "", "runtime_offline"},
		"full disk":     {judge(ranJudge + "echo 'error: no space left on device' >&2; exit 1"), nil, "", "runtime_offline"},
		"setup out of time": {lake.script(), func(rc *rerunCase) {
			rc.c.ProofRecheck.LeanVersion = "leanprover/lean4:v4.36.0"
			rc.d.ensureLean = func(context.Context, envs.LeanPair) (envs.LeanPair, error) {
				return envs.LeanPair{}, context.DeadlineExceeded
			}
		}, "", "lean_setup"},
		"no sandbox": {lake.script(), func(rc *rerunCase) { rc.d.sandboxErr = errors.New("missing") }, "", "sandbox"},
	} {
		// Never rejected, however often it was tried.
		for _, failures := range []int32{0, service.ParkLimit - 1} {
			t.Run(name, func(t *testing.T) {
				rc := proofRerun(t, c.lake)
				rc.c.AgentRun.InfraFailures = failures
				if c.setup != nil {
					c.setup(rc)
				}
				rc.recheck(t)
				if c.verdict != "" {
					rc.reported(t, c.verdict, "")
				} else if rc.srv.result != nil || rc.srv.fail["failure_reason"] != c.reason {
					t.Fatalf("result %v, fail report %v", rc.srv.result, rc.srv.fail)
				}
			})
		}
	}
}

// Stop, or a changed statement, ends the check on the machine.
func TestCancellingAProofRecheckEndsIt(t *testing.T) {
	rc := proofRerun(t, recheckLake(recheckedDisproof).with(compares, "exec sleep 60").script())
	next := rc.d.api.HTTP.Transport
	rc.d.api.HTTP.Transport = coreRoundTrip(func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, "/status") {
			return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"status":"cancelled"}`)), Request: r}, nil
		}
		return next.RoundTrip(r)
	})
	start := time.Now()
	rc.recheck(t)
	if took := time.Since(start); took > 40*time.Second {
		t.Fatalf("it went on for %s", took)
	}
	if rc.srv.result != nil {
		t.Fatalf("%v", rc.srv.result)
	}
}

// A result the server no longer wants ends there: nothing stays to be sent
// again, and an attempt that still runs is ended.
func TestARefusedRecheckResultIsFinished(t *testing.T) {
	// 404: a sweep took the attempt from this machine.
	for _, answers := range [][2]int{{409, 204}, {409, 409}, {404, 204}} {
		rc := proofRerun(t, "exit 9")
		var posted []string
		rc.d.api = &apiclient.Client{Server: "http://lab", HTTP: &http.Client{Transport: coreRoundTrip(func(r *http.Request) (*http.Response, error) {
			posted = append(posted, filepath.Base(r.URL.Path))
			status := answers[1]
			if strings.HasPrefix(r.URL.Path, "/api/daemon/proof-rechecks/") {
				status = answers[0]
			}
			return &http.Response{StatusCode: status, Header: http.Header{}, Body: http.NoBody, Request: r}, nil
		})}}
		must(t, rc.d.out.Put(Report{AgentRunID: rc.c.AgentRun.ID, WorkspaceID: rc.c.AgentRun.WorkspaceID, RuntimeID: *rc.c.AgentRun.RuntimeID, Attempt: 1, Kind: "proof_recheck", ProofRecheck: &records.ProofRecheck{Verdict: "accepted"}}))
		must(t, rc.d.out.Flush(t.Context()))
		if !slices.Equal(posted, []string{"result", "fail"}) {
			t.Fatalf("posted %q", posted)
		}
		if left, _ := filepath.Glob(filepath.Join(rc.d.out.Dir, "*.json")); len(left) != 0 {
			t.Fatalf("still to be sent: %v", left)
		}
	}
}
