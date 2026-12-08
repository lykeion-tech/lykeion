package agent

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

// hermesGatewayWait bounds how long a run's Hermes gateway may take to start.
var hermesGatewayWait = 60 * time.Second

// startHermesGateway starts a Hermes run's own gateway in the sandbox before
// `hermes acp`, which is only a viewer of one. Left to start it itself, acp
// would on macOS ask launchd (`launchctl bootstrap`), which runs it outside
// the sandbox. acp's own start attaches to a ready sessions-only owner
// unchanged (upstream hermes_cli/gateway_runtime.py _upgrade_sessions_only).
// The gateway is ready once home holds its socket; home is short enough
// that Hermes never moves it to a temp folder (hermes_home.go). stop ends
// its whole process group and waits for it.
// Known limit: stop is a process-group kill, not the supervised kill, so after
// a daemon crash the gateway lingers sandboxed until its --idle-exit.
func startHermesGateway(ctx context.Context, o ExecOptions, env []string, home, bin string, entry []string) (stop func(), err error) {
	gctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	cmd, err := command(gctx, bin, "", o, append(slices.Clone(entry), "gateway", "run", "--quiet", "--idle-exit", "--sessions-only")...)
	if err == nil {
		err = configureGroup(cmd)
	}
	if err != nil {
		cancel()
		return nil, err
	}
	cmd.Env = append(cmd.Env, env...)
	cmd.Stdin = nil
	stderr := &diagnosticTail{}
	cmd.Stderr = stderr
	// A process that left the group may still hold stderr open.
	cmd.WaitDelay = acpExitGrace
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, err
	}
	exited := make(chan struct{})
	go func() { cmd.Wait(); close(exited) }()
	var once sync.Once
	stop = func() { once.Do(func() { cancel(); <-exited }) }
	fail := func(err error) (func(), error) {
		stop()
		if tail := stderr.String(); tail != "" {
			err = fmt.Errorf("%w; stderr: %s", err, tail)
		}
		return nil, err
	}
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	timeout := time.After(hermesGatewayWait)
	for {
		if fi, err := os.Lstat(filepath.Join(home, "gateway.sock")); err == nil && fi.Mode()&fs.ModeSocket != 0 {
			return stop, nil
		}
		select {
		case <-exited:
			return fail(errors.New("Hermes gateway exited before it was ready"))
		case <-timeout:
			return fail(fmt.Errorf("Hermes gateway not ready within %v", hermesGatewayWait))
		case <-ctx.Done():
			return fail(ctx.Err())
		case <-tick.C:
		}
	}
}
