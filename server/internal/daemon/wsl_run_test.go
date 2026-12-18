package daemon

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/google/uuid"

	"lykeion/server/internal/daemon/sandbox"
	"lykeion/server/pkg/agent"
)

func wslRunReport(t *testing.T, guest bool) (called bool, report Report) {
	t.Helper()
	state := t.TempDir()
	rt, owner := uuid.New(), uuid.New()
	d := &daemon{cfg: Config{Home: t.TempDir(), StateDir: state, NewBackend: func(string, string) (agent.Backend, error) { called = true; return nil, errors.New("backend reached") }}, ownerOf: map[uuid.UUID]uuid.UUID{rt: owner}}
	d.out = &Outbox{Dir: filepath.Join(state, "outbox")}
	c := claimed{}
	c.AgentRun.ID, c.AgentRun.WorkspaceID, c.AgentRun.ResponsibleUserID = uuid.New(), uuid.New(), owner
	if guest {
		c.AgentRun.ResponsibleUserID = uuid.New()
	}
	c.AgentRun.RuntimeID = &rt
	c.AgentRun.Harness = "claude"
	c.AgentRun.Attempt = 1
	must(t, d.runAgentRun(t.Context(), c))
	report, err := readReport(d.out.file(Report{AgentRunID: c.AgentRun.ID, Attempt: 1}))
	must(t, err)
	return called, report
}

func TestRunRefusedWhenWSLInteropEnabled(t *testing.T) {
	old := checkWSL
	checkWSL = func() error { return sandbox.ErrWSLInterop }
	defer func() { checkWSL = old }()
	called, report := wslRunReport(t, false)
	if called || report.Kind != "fail" || report.Error != "Windows interop is on in the Lykeion Linux environment, so agents could leave the sandbox. Run setup again from the Machines page." {
		t.Fatalf("called=%t report=%+v", called, report)
	}
}

func TestSharedRunRefusedUnderWSL(t *testing.T) {
	oldIn, oldCheck := inWSL, checkWSL
	inWSL, checkWSL = func() bool { return true }, func() error { return nil }
	defer func() { inWSL, checkWSL = oldIn, oldCheck }()
	called, report := wslRunReport(t, true)
	if called || report.Kind != "fail" || report.Error != "shared runs are unavailable on Windows" {
		t.Fatalf("called=%t report=%+v", called, report)
	}
}
