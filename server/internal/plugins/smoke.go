package plugins

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
)

// SmokeTenantEnv names the Benchling workspace the release check may use; without it Benchling is skipped.
const SmokeTenantEnv = "LYK_SMOKE_TENANT"

const initializeBody = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"lykeion-smoke","version":"1"}}}`

// Smoke is the release check for oauth and key apps. It reports one line per app to w and returns the slugs that failed.
// oauth apps must answer 401 with a Bearer challenge and publish RFC 9728 and RFC 8414 metadata that supports S256.
// key apps must answer initialize or 401. An app with a tenant in its URL needs the tenant argument and is skipped without one.
func Smoke(ctx context.Context, hc *http.Client, w io.Writer, apps []App, tenant string) []string {
	var failed []string
	for _, app := range apps {
		kind := app.Connection.Kind
		if kind != "oauth" && kind != "key" {
			continue
		}
		serverURL, err := app.ServerURL(tenant)
		if err != nil {
			fmt.Fprintf(w, "skip %s: needs a test tenant (set %s)\n", app.Slug, SmokeTenantEnv)
			continue
		}
		if kind == "oauth" {
			d, err := Discover(ctx, hc, serverURL)
			if err != nil {
				fmt.Fprintf(w, "FAIL %s: %v\n", app.Slug, err)
				failed = append(failed, app.Slug)
				continue
			}
			fmt.Fprintf(w, "ok   %s: %s\n", app.Slug, d.Issuer)
			continue
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, serverURL, bytes.NewBufferString(initializeBody))
		if err != nil {
			fmt.Fprintf(w, "FAIL %s: %v\n", app.Slug, err)
			failed = append(failed, app.Slug)
			continue
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		res, err := hc.Do(req)
		if err != nil {
			fmt.Fprintf(w, "FAIL %s: %v\n", app.Slug, err)
			failed = append(failed, app.Slug)
			continue
		}
		res.Body.Close()
		if res.StatusCode == http.StatusUnauthorized || (res.StatusCode >= 200 && res.StatusCode < 300) {
			fmt.Fprintf(w, "ok   %s: status %d\n", app.Slug, res.StatusCode)
			continue
		}
		fmt.Fprintf(w, "FAIL %s: status %d\n", app.Slug, res.StatusCode)
		failed = append(failed, app.Slug)
	}
	return failed
}

// SmokeTenant is the tenant the release check uses, or "".
func SmokeTenant() string { return strings.TrimSpace(os.Getenv(SmokeTenantEnv)) }
