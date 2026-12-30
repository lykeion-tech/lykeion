//go:build unix

package daemon

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"lykeion/server/internal/apiclient"
	"lykeion/server/pkg/agent"
)

func routerKeyServer(t *testing.T, status int, body string) (*apiclient.Client, *atomic.Int32) {
	t.Helper()
	var asked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/daemon/openrouter-key" {
			asked.Add(1)
			w.WriteHeader(status)
		}
		fmt.Fprint(w, body)
	}))
	t.Cleanup(srv.Close)
	return &apiclient.Client{Server: srv.URL}, &asked
}

func TestOpenRouterKeyFetch(t *testing.T) {
	for _, tc := range []struct {
		name, harness string
		status        int
		body, key     string
		fails         bool
		asks          int32
	}{
		{"saved", "opencode", 200, `{"key":"sk-or-1","version":"v1"}`, "sk-or-1", false, 1},
		{"none", "opencode", 200, `{"key":"","version":""}`, "", false, 1},
		{"another CLI", "claude", 200, `{"key":"sk-or-1","version":"v1"}`, "", false, 0},
		{"older server", "opencode", 404, `{"error":"not found"}`, "", false, 1},
		{"unreadable", "opencode", 409, `{"error":"save it again in Settings"}`, "", true, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api, asked := routerKeyServer(t, tc.status, tc.body)
			d := &daemon{api: api}
			key, _, err := d.openRouterKey(t.Context(), tc.harness)
			if key != tc.key || (err != nil) != tc.fails || asked.Load() != tc.asks {
				t.Fatalf("key %q, err %v, asked %d", key, err, asked.Load())
			}
			if tc.fails && !strings.Contains(err.Error(), "save it again in Settings") {
				t.Fatalf("err %v", err)
			}
		})
	}
}

// A new key brings new models, so a heartbeat that names another key than the
// last check used has OpenCode checked at once, and only once.
func TestOpenRouterKeyChangeChecksOpenCode(t *testing.T) {
	var calls atomic.Int32
	d := &daemon{rechecks: make(chan string, 4), keyChanged: make(chan string, 1), cfg: Config{Harnesses: map[string]string{"opencode": "opencode"},
		Preflight: func(_ context.Context, h string) (string, string) { calls.Add(1); return "", "" }}}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go d.preflights(ctx)
	v1, v2 := "v1", "v2"
	d.sawOpenRouterKey(&v1) // not checked yet: the check fetches the key itself
	d.routerKeySeen = &v1
	d.sawOpenRouterKey(nil) // a server that keeps no key
	d.sawOpenRouterKey(&v1)
	time.Sleep(50 * time.Millisecond)
	if n := calls.Load(); n != 0 {
		t.Fatalf("%d checks with the key unchanged", n)
	}
	d.sawOpenRouterKey(&v2)
	d.sawOpenRouterKey(&v2)
	waitFor(t, func() bool { return calls.Load() == 1 })
	time.Sleep(50 * time.Millisecond)
	if n := calls.Load(); n != 1 {
		t.Fatalf("%d checks for one change", n)
	}
	other := &daemon{cfg: Config{Harnesses: map[string]string{"claude": "claude"}}, routerKeySeen: &v1, keyChanged: make(chan string, 1)}
	other.sawOpenRouterKey(&v2)
	if len(other.keyChanged) != 0 {
		t.Fatal("a machine without OpenCode checks it")
	}
}

// An OpenCode run and its health check start with the key; a colleague's run
// never asks for it.
func TestOpenCodeRunsWithTheSavedKey(t *testing.T) {
	g := newACPRig(t, "submit")
	api, asked := routerKeyServer(t, 200, `{"key":"sk-or-v1-fixture0123","version":"v1","accepted":true}`)
	g.d.api, g.d.cfg.Server = api, api.Server
	g.d.cfg.Harnesses["opencode"] = g.d.cfg.Harnesses["kimi"]
	if report := g.runAs(t, "opencode", "role", "", doneSchema); report.Kind != "complete" {
		t.Fatalf("%s %q", report.Kind, report.Error)
	}
	if log := fixtureLog(t, g.log); !strings.Contains(log, "openrouter sk-or-v1-fixture0123\n") {
		t.Fatalf("agent saw:\n%s", log)
	}
	must(t, os.Remove(g.log))
	if reason, detail := g.d.preflight(t.Context(), "opencode"); reason != "" {
		t.Fatalf("preflight %s %s", reason, detail)
	}
	if log := fixtureLog(t, g.log); !strings.Contains(log, "openrouter sk-or-v1-fixture0123\n") || *g.d.routerKeySeen != "v1" {
		t.Fatalf("health check saw:\n%s", log)
	}
	// Checking another CLI says nothing about the key OpenCode was checked with.
	if reason, detail := g.d.preflight(t.Context(), "kimi"); reason != "" {
		t.Fatalf("preflight %s %s", reason, detail)
	}
	g.d.keyChanged = make(chan string, 1)
	v1 := "v1"
	if g.d.sawOpenRouterKey(&v1); len(g.d.keyChanged) != 0 || *g.d.routerKeySeen != "v1" {
		t.Fatalf("another CLI's check has OpenCode checked again (seen %q)", *g.d.routerKeySeen)
	}
	before := asked.Load()
	g.owner = uuid.New() // the run's responsible person, no longer the machine's owner
	if report := g.runAs(t, "opencode", "role", "", doneSchema); report.Kind != "fail" || asked.Load() != before {
		t.Fatalf("a colleague's run: %s, key asked %d times", report.Kind, asked.Load()-before)
	}
}

// An output that holds the key stays on the machine, and the hand-in waits for
// it to be corrected.
func TestOpenCodeRunKeepsItsKeyOutOfOutputs(t *testing.T) {
	const key = "sk-or-v1-fixture0123"
	g := newACPRig(t, "save-key")
	var sent atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/daemon/openrouter-key":
			fmt.Fprintf(w, `{"key":%q,"version":"v1"}`, key)
		case r.URL.Path == "/api/role/records":
			fmt.Fprint(w, `[]`)
		case r.URL.Path == "/api/role/outputs" || strings.HasSuffix(r.URL.Path, "/hand-in"):
			sent.Add(1)
			fmt.Fprint(w, `{"accepted":true}`)
		default:
			fmt.Fprint(w, `{}`)
		}
	}))
	t.Cleanup(srv.Close)
	g.d.api, g.d.cfg.Server = &apiclient.Client{Server: srv.URL}, srv.URL
	g.d.cfg.Harnesses["opencode"] = g.d.cfg.Harnesses["kimi"]
	report := g.runAs(t, "opencode", "role", "", doneSchema)
	if log := fixtureLog(t, g.log); strings.Contains(log, "failed") {
		t.Fatalf("agent saw:\n%s", log)
	}
	if report.Kind != "fail" || sent.Load() != 0 || !strings.Contains(report.Error, "outputs/env.txt was not saved: it contains your OpenRouter key") || strings.Contains(report.Error, key) {
		t.Fatalf("%s %q, %d sent", report.Kind, report.Error, sent.Load())
	}
}

// A run stops with the reason when the key can't be had, before the CLI starts.
func TestOpenCodeRunStopsWithoutItsKey(t *testing.T) {
	for status, reason := range map[int]string{409: "", 503: agent.ReasonRuntimeOffline} {
		g := newACPRig(t, "submit")
		api, _ := routerKeyServer(t, status, `{"error":"no key"}`)
		g.d.api, g.d.cfg.Server = api, api.Server
		g.d.cfg.Harnesses["opencode"] = g.d.cfg.Harnesses["kimi"]
		must(t, os.MkdirAll(filepath.Join(os.Getenv("HOME"), ".config", "opencode"), 0o700))
		report := g.runAs(t, "opencode", "role", "", doneSchema)
		if report.Kind != "fail" || !strings.Contains(report.Error, "no key") || reason != "" && report.FailureReason != reason {
			t.Errorf("%d: %s %q %q", status, report.Kind, report.Error, report.FailureReason)
		}
		if fixtureLog(t, g.log) != "" {
			t.Errorf("%d: the CLI started", status)
		}
	}
}
