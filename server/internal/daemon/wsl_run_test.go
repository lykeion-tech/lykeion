package daemon

import (
	"errors"
	"fmt"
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

func TestRunRefusedWhenWSLInteropOrAutomountEnabled(t *testing.T) {
	const want = "Windows interop or drive mounts are on in this WSL distro, so agents could leave the sandbox. In the Lykeion app, run setup again from the Machines page; elsewhere, turn off [interop] and [automount] in /etc/wsl.conf."
	for _, refusal := range []error{sandbox.ErrWSLInterop, fmt.Errorf("%w: /proc/mounts: denied", sandbox.ErrWSLAutomount)} {
		old := checkWSL
		checkWSL = func() error { return refusal }
		called, report := wslRunReport(t, false)
		checkWSL = old
		if called || report.Kind != "fail" || report.Error != want {
			t.Fatalf("%v: called=%t report=%+v", refusal, called, report)
		}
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
