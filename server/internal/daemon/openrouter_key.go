package daemon

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"lykeion/server/internal/apiclient"
)

// openRouterKey is the machine owner's saved OpenRouter key, which only
// OpenCode is given. It is fetched for each run and never written to disk. A
// server that knows no such key answers 404.
func (d *daemon) openRouterKey(ctx context.Context, harness string) (key, version string, err error) {
	if harness != "opencode" {
		return "", "", nil
	}
	var saved struct{ Key, Version string }
	err = d.api.Do(ctx, "GET", "/api/daemon/openrouter-key", nil, &saved)
	var refused *apiclient.HTTPError
	if errors.As(err, &refused) && refused.Status == http.StatusNotFound {
		return "", "", nil
	}
	if err != nil {
		return "", "", fmt.Errorf("OpenRouter key: %w", err)
	}
	return saved.Key, saved.Version, nil
}

// sawOpenRouterKey compares the key a heartbeat names with the one OpenCode's
// last check used, and checks OpenCode again when they differ: its models
// depend on the key.
func (d *daemon) sawOpenRouterKey(version *string) {
	if _, ok := d.cfg.Harnesses["opencode"]; !ok || version == nil {
		return
	}
	d.mu.Lock()
	changed := d.routerKeySeen != nil && *d.routerKeySeen != *version
	if changed {
		d.routerKeySeen = version
	}
	d.mu.Unlock()
	if changed {
		select {
		case d.keyChanged <- "opencode":
		default:
		}
	}
}
