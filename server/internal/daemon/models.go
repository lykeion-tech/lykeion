package daemon

import (
	"context"
	"log/slog"
	"maps"
	"os/exec"
	"slices"

	"lykeion/server/pkg/agent"
)

// Model probes are serial and independent of registration and turn dispatch.
func (d *daemon) probeModels(ctx context.Context) {
	d.modelProbeMu.Lock()
	defer d.modelProbeMu.Unlock()
	models := map[string][]agent.Model{}
	names := make([]string, 0, len(d.cfg.Harnesses))
	for h := range d.cfg.Harnesses {
		names = append(names, h)
	}
	slices.Sort(names)
	for _, h := range names {
		if ctx.Err() != nil {
			return
		}
		list, e := agent.ListModels(ctx, h, d.cfg.Harnesses[h], func(ctx context.Context, paths agent.CLIPaths, bin string, args ...string) (*exec.Cmd, error) {
			return d.cliSandbox(paths.Scratch, nil, false)(ctx, paths, bin, args...)
		})
		if e != nil {
			slog.Warn("CLI model discovery unavailable", "harness", h)
			list = []agent.Model{}
		}
		models[h] = list
	}
	d.mu.Lock()
	// An ACP provider's models come from its health check's session.
	for h, list := range d.acpModels {
		if _, ok := d.cfg.Harnesses[h]; ok {
			models[h] = list
		}
	}
	d.models = models
	d.mu.Unlock()
}

// setACPModels keeps the models an ACP provider's health check reported, for
// the runtime-models report.
func (d *daemon) setACPModels(harness string, list []agent.Model) {
	if list == nil {
		list = []agent.Model{}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.acpModels == nil {
		d.acpModels = map[string][]agent.Model{}
	}
	d.acpModels[harness] = list
	models := maps.Clone(d.models)
	if models == nil {
		models = map[string][]agent.Model{}
	}
	models[harness] = list
	d.models = models
}
