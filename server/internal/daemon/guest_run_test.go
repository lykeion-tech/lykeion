package daemon

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"lykeion/server/internal/apiclient"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"lykeion/server/internal/apikeys"
	"lykeion/server/internal/configpath"
	"lykeion/server/internal/daemon/sandbox"
	"lykeion/server/pkg/agent"
)

func TestAnUnknownOwnerFailsClosed(t *testing.T) {
	state := t.TempDir()
	called := false
	d := &daemon{cfg: Config{Home: t.TempDir(), StateDir: state, NewBackend: func(string, string) (agent.Backend, error) {
		called = true
		return nil, errors.New("backend was reached")
	}}}
	d.out = &Outbox{Dir: filepath.Join(state, "outbox")}
	c := claimed{}
	c.AgentRun.ID, c.AgentRun.WorkspaceID, c.AgentRun.ResponsibleUserID = uuid.New(), uuid.New(), uuid.New()
	runtimeID := uuid.New()
	c.AgentRun.RuntimeID = &runtimeID
	c.AgentRun.Attempt, c.AgentRun.Harness = 1, "codex"
	must(t, d.runAgentRun(t.Context(), c))
	r, err := readReport(d.out.file(Report{AgentRunID: c.AgentRun.ID, Attempt: 1}))
	must(t, err)
	if called || r.Kind != "fail" || r.FailureReason != agent.ReasonAgentError || r.Error != "unknown runtime owner" {
		t.Fatalf("unknown owner did not fail closed before backend: called=%t report=%+v", called, r)
	}
}

func TestGuestRuntimeOwnerIsRecordedOnRegistrationAndRefresh(t *testing.T) {
	for _, refresh := range []bool{false, true} {
		t.Run(fmt.Sprint(refresh), func(t *testing.T) {
			ws, rt, owner := uuid.New(), uuid.New(), uuid.New()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.Method == "GET" {
					json.NewEncoder(w).Encode([]map[string]any{{"id": ws}})
					return
				}
				json.NewEncoder(w).Encode([]map[string]any{{"id": rt, "owner_id": owner}})
			}))
			defer srv.Close()
			d := &daemon{cfg: Config{Harnesses: map[string]string{"codex": "codex"}}, id: "machine", api: &apiclient.Client{Server: srv.URL}, knownWorkspaces: map[uuid.UUID]bool{}}
			if refresh {
				must(t, d.refreshReferences(t.Context()))
			} else {
				must(t, d.register(t.Context(), d.id))
			}
			if d.ownerOf[rt] != owner {
				t.Fatal("registration lost the runtime owner")
			}
		})
	}
}

func TestAGuestRunGetsItsOwnHomeAndCache(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("macOS guest runs fail closed until process isolation is enforced")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("HERMES_HOME", "")
	writeOwner := func(name, text string) {
		path := filepath.Join(home, ".hermes", name)
		must(t, os.MkdirAll(filepath.Dir(path), 0700))
		must(t, os.WriteFile(path, []byte(text), 0600))
	}
	writeOwner("config.yaml", "model:\n  provider: openrouter\n  default: x\nmcp_servers: {mine: {}}\n")
	writeOwner(".env", "OPENROUTER_API_KEY=key-fixture\nANTHROPIC_TOKEN=subscription-fixture\n")
	writeOwner("auth.json", "sign-in-fixture")
	t.Setenv("XDG_CONFIG_HOME", "")
	must(t, apikeys.Set("openrouter", "sk-or-v1-saved-key-fixture"))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{}`)
	}))
	defer srv.Close()
	state := filepath.Join(home, ".lyk", "daemon")
	runRoot := filepath.Join(home, ".lyk", "runs")
	must(t, os.MkdirAll(runRoot, 0700))
	rt, owner, guest := uuid.New(), uuid.New(), uuid.New()
	d := &daemon{cfg: Config{Home: runRoot, StateDir: state, Server: srv.URL, Harnesses: map[string]string{"hermes": "hermes"}}, api: &apiclient.Client{Server: srv.URL}, ownerOf: map[uuid.UUID]uuid.UUID{rt: owner}}
	d.out = &Outbox{Dir: filepath.Join(state, "outbox")}
	d.messages = &Outbox{Dir: filepath.Join(state, "messages")}
	var got agent.ExecOptions
	lent := map[string]string{}
	d.cfg.NewBackend = func(string, string) (agent.Backend, error) {
		return backendFunc(func(_ context.Context, _ string, o agent.ExecOptions) (*agent.Session, error) {
			got = o
			err := filepath.WalkDir(o.ConfigHome, func(path string, e fs.DirEntry, err error) error {
				if err != nil || e.IsDir() {
					return err
				}
				b, err := os.ReadFile(path)
				lent[e.Name()] = string(b)
				return err
			})
			return nil, errors.Join(err, errors.New("fixture stops here"))
		}), nil
	}
	c := claimed{Token: "ltk_guest"}
	c.AgentRun.ID, c.AgentRun.WorkspaceID, c.AgentRun.ResponsibleUserID = uuid.New(), uuid.New(), guest
	c.AgentRun.RuntimeID = &rt
	c.AgentRun.Harness, c.AgentRun.RequestedModel = "hermes", "fixture"
	c.AgentRun.Attempt = 1
	d.scopes = map[string]bool{}
	must(t, d.runAgentRun(t.Context(), c))
	report, err := readReport(d.out.file(Report{AgentRunID: c.AgentRun.ID, Attempt: 1}))
	must(t, err)
	if !got.Guest || got.ConfigHome != guestACPHome(state, guest.String(), filepath.Base(got.Dir), "hermes") || got.CacheDir != filepath.Join(d.cacheDir(), "guests", guest.String()) || got.HomeSessions != filepath.Join(state, "hermes-sessions", "guests", guest.String()) {
		t.Fatalf("guest launch: report=%+v options=%+v", report, got)
	}
	if !strings.HasPrefix(got.ModelURL, "http://127.0.0.1:") || !strings.HasPrefix(got.ModelKey, "sk-lyk-") {
		t.Fatalf("address %q, key %q", got.ModelURL, got.ModelKey)
	}
	want := map[string]string{".env": "OPENROUTER_API_KEY=" + got.ModelKey + "\n", "config.yaml": "model:\n    base_url: " + got.ModelURL + "/api/v1\n    default: x\n    provider: openrouter\n"}
	if !maps.Equal(lent, want) {
		t.Fatalf("lent %v, want %v", lent, want)
	}
	if _, err := os.Lstat(got.ConfigHome); !os.IsNotExist(err) {
		t.Fatalf("the key outlived the run: %v", err)
	}
}

// The run's made-up key is the CLI's alone: nothing the door starts gets it.
func TestGuestDoorDoesNotReceiveCLIAuth(t *testing.T) {
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "ambient-fixture")
	t.Setenv("ANTHROPIC_API_KEY", "ambient-fixture")
	t.Setenv("CUSTOM_PERSONAL_VALUE", "ambient-custom-fixture")
	opts := agent.ExecOptions{Guest: true, Env: []string{"KEEP=value"}, ModelURL: "http://guest-fixture", ModelKey: "guest-fixture"}
	child := guestDoorOptions(opts)
	if child.ModelURL != "" || child.ModelKey != "" || opts.ModelKey == "" {
		t.Fatalf("door %+v, CLI %+v", child, opts)
	}
	for _, env := range [][]string{agent.ChildEnv(opts), agent.ChildEnv(child), connectorEnv(child, nil)} {
		for _, entry := range env {
			if strings.Contains(entry, "guest-fixture") || strings.Contains(entry, "ambient") {
				t.Fatalf("passed downstream: %s", entry)
			}
		}
	}
}

// guestRun runs a colleague's harness run on a machine whose owner saved
// guestKeys, unless the test removed them.
func guestRun(t *testing.T, d *daemon, rt, guest uuid.UUID, harness, scope string) Report {
	t.Helper()
	c := claimed{Token: "ltk_guest"}
	c.AgentRun.ID, c.AgentRun.WorkspaceID, c.AgentRun.ResponsibleUserID, c.AgentRun.RuntimeID = uuid.New(), rt, guest, &rt // any one workspace
	c.AgentRun.Harness, c.AgentRun.RequestedModel, c.AgentRun.Attempt, c.AgentRun.Prompt = harness, "fixture", 1, "Do it."
	c.AgentRun.ContinuityScope = scope
	must(t, d.runAgentRun(t.Context(), c))
	report, err := readReport(d.out.file(Report{AgentRunID: c.AgentRun.ID, Attempt: 1}))
	must(t, err)
	return report
}

// keyDaemon is a machine whose owner saved guestKeys and is signed in to both
// CLIs. posted returns everything its runs sent to the server, or left for it.
func keyDaemon(t *testing.T) (d *daemon, rt, owner uuid.UUID, posted func() string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	for _, name := range []string{"CLAUDE_CONFIG_DIR", "CODEX_HOME", "ANTHROPIC_API_KEY", "ANTHROPIC_BASE_URL", "OPENAI_API_KEY"} {
		t.Setenv(name, "")
		os.Unsetenv(name)
	}
	saveGuestKeys(t)
	for name, text := range map[string]string{".claude/.credentials.json": `{"claudeAiOauth":{"accessToken":"owner-sign-in"}}`, ".codex/auth.json": `{"tokens":{"access_token":"owner-sign-in"}}`} {
		must(t, os.MkdirAll(filepath.Dir(filepath.Join(home, name)), 0o700))
		must(t, os.WriteFile(filepath.Join(home, name), []byte(text), 0o600))
	}
	var mu sync.Mutex
	var sent strings.Builder
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		sent.Write(b)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{}`)
	}))
	t.Cleanup(srv.Close)
	state, runRoot := filepath.Join(home, ".lyk", "daemon"), filepath.Join(home, ".lyk", "runs")
	must(t, os.MkdirAll(runRoot, 0o700))
	rt, owner = uuid.New(), uuid.New()
	d = &daemon{cfg: Config{Home: runRoot, StateDir: state, Server: srv.URL, Harnesses: map[string]string{}, NewBackend: agent.New}, api: &apiclient.Client{Server: srv.URL}, ownerOf: map[uuid.UUID]uuid.UUID{rt: owner}, scopes: map[string]bool{}}
	d.out, d.messages = &Outbox{Dir: filepath.Join(state, "outbox")}, &Outbox{Dir: filepath.Join(state, "messages")}
	must(t, os.MkdirAll(d.cacheDir(), 0o700))
	return d, rt, owner, func() string {
		mu.Lock()
		defer mu.Unlock()
		all := sent.String()
		for _, dir := range []string{d.out.Dir, d.messages.Dir} {
			must(t, filepath.WalkDir(dir, func(path string, e fs.DirEntry, err error) error {
				if err != nil || e.IsDir() {
					return err
				}
				b, err := os.ReadFile(path)
				all += string(b)
				return err
			}))
		}
		return all
	}
}

// keyCLI is a stand-in for both CLIs: it writes its environment, arguments
// and everything in its home to its cache folder, then ends its turn.
func keyCLI(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(os.Getenv("HOME"), "installation", "cli")
	must(t, os.MkdirAll(filepath.Dir(bin), 0o700))
	must(t, os.WriteFile(bin, []byte(`#!/bin/sh
{
	mkdir -p "$CODEX_HOME/sessions/2027/01/02" && echo '{}' > "$CODEX_HOME/sessions/2027/01/02/rollout-1-s.jsonl"
	env
	for a; do echo "arg $a"; done
	find "${CLAUDE_CONFIG_DIR:-$HOME/.claude}" "${CODEX_HOME:-$HOME/.codex}" -type f -exec cat {} + 2>/dev/null
} > "${npm_config_cache%/npm}/dump"
read -r _
echo '{"type":"thread.started","thread_id":"s"}'
echo '{"type":"turn.completed","usage":{"input_tokens":1,"output_tokens":1}}'
echo '{"type":"result","subtype":"success","session_id":"s","result":"done","modelUsage":{"m":{"inputTokens":1,"outputTokens":1}}}'
`), 0o700))
	return bin
}

func needsGuests(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("colleagues' runs are Linux only")
	}
	if err := sandbox.Check(t.Context()); err != nil {
		t.Skipf("sandbox unavailable: %v", err)
	}
}

func TestGuestRunUsesTheSavedKey(t *testing.T) {
	needsGuests(t)
	for harness, key := range guestKeys {
		t.Run(harness, func(t *testing.T) {
			d, rt, _, posted := keyDaemon(t)
			d.cfg.Harnesses[harness] = keyCLI(t)
			guest := uuid.New()
			report := guestRun(t, d, rt, guest, harness, "")
			b, err := os.ReadFile(filepath.Join(d.runCacheDir(guest.String()), "dump"))
			if err != nil {
				t.Fatalf("%v: %+v", err, report)
			}
			dump := string(b)
			for _, secret := range []string{key, "owner-sign-in"} {
				if strings.Contains(dump, secret) || strings.Contains(posted(), secret) || strings.Contains(fmt.Sprintf("%+v", report), secret) {
					t.Errorf("%q left the daemon", secret)
				}
			}
			home := guestKeyHome(d.cfg.StateDir, guest.String(), harness, key)
			value := func(name string) string {
				m := regexp.MustCompile(`(?m)^` + name + `=(.*)$`).FindStringSubmatch(dump)
				if m == nil {
					return ""
				}
				return m[1]
			}
			if value("HOME") != home {
				t.Errorf("home %q, want %q", value("HOME"), home)
			}
			if harness == "claude" {
				if !regexp.MustCompile(`^http://127\.0\.0\.1:\d+$`).MatchString(value("ANTHROPIC_BASE_URL")) || !strings.HasPrefix(value("ANTHROPIC_API_KEY"), "sk-lyk-") {
					t.Errorf("Claude Code got %q, %q", value("ANTHROPIC_BASE_URL"), value("ANTHROPIC_API_KEY"))
				}
				return
			}
			runKey := value("OPENAI_API_KEY")
			if !strings.HasPrefix(runKey, "sk-lyk-") || strings.Count(dump, runKey) != 1 {
				t.Errorf("Codex got the key %q, %d times", runKey, strings.Count(dump, runKey))
			}
			if !strings.Contains(dump, "arg model_provider=\"lykeion\"\n") || !regexp.MustCompile(`(?m)^arg model_providers\.lykeion=\{name="OpenAI",base_url="http://127\.0\.0\.1:\d+/v1",env_key="OPENAI_API_KEY",wire_api="responses"\}$`).MatchString(dump) {
				t.Errorf("Codex arguments: %s", dump)
			}
		})
	}
}

// The run's address takes its model calls to the provider on the saved key
// until the key is removed, and is gone with the run.
func TestGuestRunReachesTheProvider(t *testing.T) {
	needsGuests(t)
	d, rt, _, _ := keyDaemon(t)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "key "+r.Header.Get("X-Api-Key"))
	}))
	defer provider.Close()
	real := agent.AnthropicKeys
	agent.AnthropicKeys.Base = provider.URL
	t.Cleanup(func() { agent.AnthropicKeys = real })
	ask := func(o agent.ExecOptions) (string, error) {
		req, err := http.NewRequest("POST", o.ModelURL+"/v1/messages", strings.NewReader("{}"))
		must(t, err)
		req.Header.Set("X-Api-Key", o.ModelKey)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			return "", err
		}
		defer res.Body.Close()
		b, err := io.ReadAll(res.Body)
		return string(b), err
	}
	var got agent.ExecOptions
	d.cfg.NewBackend = func(string, string) (agent.Backend, error) {
		return backendFunc(func(_ context.Context, _ string, o agent.ExecOptions) (*agent.Session, error) {
			got = o
			if b, err := ask(o); err != nil || b != "key "+guestKeys["claude"] {
				t.Errorf("the provider saw %q, %v", b, err)
			}
			must(t, apikeys.Set("anthropic", "sk-ant-api03-another-key"))
			if b, err := ask(o); err != nil || !strings.Contains(b, "removed or replaced during this run") {
				t.Errorf("after the key was replaced: %q, %v", b, err)
			}
			return nil, errors.New("fixture stops here")
		}), nil
	}
	guestRun(t, d, rt, uuid.New(), "claude", "")
	if got.ModelURL == "" {
		t.Fatal("the run got no address")
	}
	if b, err := ask(got); err == nil {
		t.Fatalf("the address outlived the run: %q", b)
	}
}

// A CLI that only says it failed leaves the provider's refusal as the reason.
func TestGuestRunSaysWhyTheProviderRefused(t *testing.T) {
	needsGuests(t)
	d, rt, _, _ := keyDaemon(t)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusUnauthorized) }))
	defer provider.Close()
	real := agent.AnthropicKeys
	agent.AnthropicKeys.Base = provider.URL
	t.Cleanup(func() { agent.AnthropicKeys = real })
	d.cfg.NewBackend = func(string, string) (agent.Backend, error) {
		return backendFunc(func(_ context.Context, _ string, o agent.ExecOptions) (*agent.Session, error) {
			req, err := http.NewRequest("POST", o.ModelURL+"/v1/messages", strings.NewReader("{}"))
			must(t, err)
			req.Header.Set("X-Api-Key", o.ModelKey)
			res, err := http.DefaultClient.Do(req)
			must(t, err)
			res.Body.Close()
			done := make(chan agent.Result, 1)
			done <- agent.Result{Err: errors.New("Internal error"), Reason: agent.ReasonAgentError}
			messages := make(chan agent.Message)
			close(messages)
			return &agent.Session{Messages: messages, Done: done}, nil
		}), nil
	}
	report := guestRun(t, d, rt, uuid.New(), "claude", "")
	if report.FailureReason != agent.ReasonSignIn || report.Error != "Anthropic refused the API key saved on this machine. Its owner must replace it." {
		t.Fatalf("%+v", report)
	}
}

// A run starts its CLI again to correct a hand-in. With the key gone by then it
// waits for the machine's owner instead of spending one of the study's attempts.
func TestGuestRunWhoseKeyChangedBeforeItsNextTurn(t *testing.T) {
	needsGuests(t)
	for name, change := range map[string]func() error{
		"replaced": func() error { return apikeys.Set("anthropic", "sk-ant-api03-another-key-fixture") },
		"removed":  func() error { return apikeys.Remove("anthropic") },
	} {
		t.Run(name, func(t *testing.T) {
			d, rt, _, _ := keyDaemon(t)
			turns := 0
			d.cfg.NewBackend = func(string, string) (agent.Backend, error) {
				return backendFunc(func(context.Context, string, agent.ExecOptions) (*agent.Session, error) {
					turns++
					must(t, change())
					done := make(chan agent.Result, 1)
					done <- agent.Result{SessionID: "s", Output: "{}", Pending: []string{"a comment"}}
					messages := make(chan agent.Message)
					close(messages)
					return &agent.Session{Messages: messages, Done: done}, nil
				}), nil
			}
			report := guestRun(t, d, rt, uuid.New(), "claude", "")
			if turns != 1 || report.Kind != "fail" || report.FailureReason != agent.ReasonSignIn || report.Error != "The machine's Anthropic API key was removed or replaced during this run." {
				t.Fatalf("%d turns, %+v", turns, report)
			}
		})
	}
}

func TestGuestRunOutOfCredit(t *testing.T) {
	needsGuests(t)
	d, rt, _, _ := keyDaemon(t)
	d.cfg.NewBackend = func(string, string) (agent.Backend, error) {
		return backendFunc(func(context.Context, string, agent.ExecOptions) (*agent.Session, error) {
			done := make(chan agent.Result, 1)
			done <- agent.Result{Err: errors.New("Your credit balance is too low."), Reason: agent.ReasonProviderQuota}
			messages := make(chan agent.Message)
			close(messages)
			return &agent.Session{Messages: messages, Done: done}, nil
		}), nil
	}
	report := guestRun(t, d, rt, uuid.New(), "claude", "")
	if report.FailureReason != agent.ReasonProviderQuota || report.Error != "The Anthropic API key saved on this machine is out of credit or over its limit. Your credit balance is too low." {
		t.Fatalf("%+v", report)
	}
}

// A study's next run goes on with its session, until the key changes.
func TestGuestRunStartsFreshOnAnotherKey(t *testing.T) {
	needsGuests(t)
	d, rt, _, posted := keyDaemon(t)
	d.cfg.Harnesses["codex"] = keyCLI(t)
	guest, scope := uuid.New(), "card:"+uuid.NewString()+"/column:experimentation/role:member"
	for i, tc := range []struct {
		key            string
		resumes, noted bool
	}{{guestKeys["codex"], false, false}, {guestKeys["codex"], true, false}, {"sk-proj-another-key-fixture", false, true}} {
		must(t, apikeys.Set("openai", tc.key))
		report := guestRun(t, d, rt, guest, "codex", scope)
		b, err := os.ReadFile(filepath.Join(d.runCacheDir(guest.String()), "dump"))
		must(t, err)
		if report.Kind != "complete" || strings.Contains(string(b), "arg resume\narg s\n") != tc.resumes || strings.Contains(posted(), "is not in the CLI's session store; starting a fresh session") != tc.noted {
			t.Fatalf("run %d: %+v\n%s", i+1, report, b)
		}
	}
}

func TestGuestRunWithoutAKey(t *testing.T) {
	for harness, want := range map[string]string{
		"claude": "This machine has no API key for Claude Code, so it runs it only on its owner's studies.",
		"codex":  "This machine has no API key for Codex, so it runs it only on its owner's studies.",
		"hermes": "This machine has no API key for Hermes Agent, so it runs it only on its owner's studies.",
	} {
		d, rt, _, _ := keyDaemon(t)
		path, err := configpath.Keys()
		must(t, err)
		for _, damage := range []func() error{func() error { return os.WriteFile(path, []byte("not JSON"), 0o600) }, func() error { return os.Remove(path) }} {
			must(t, damage())
			d.cfg.NewBackend = func(string, string) (agent.Backend, error) {
				t.Error("the CLI started")
				return nil, errors.New("fixture")
			}
			report := guestRun(t, d, rt, uuid.New(), harness, "")
			// The run waits for the key to come back instead of failing the study.
			if report.Kind != "fail" || report.Error != want || report.FailureReason != agent.ReasonRuntimeOffline {
				t.Errorf("%s: %+v", harness, report)
			}
			if _, err := os.Lstat(filepath.Join(d.cfg.StateDir, "guests")); !os.IsNotExist(err) {
				t.Errorf("a guest home was made: %v", err)
			}
		}
	}
}

func TestOwnersRunIgnoresTheSavedKey(t *testing.T) {
	if err := sandbox.Check(t.Context()); err != nil {
		t.Skipf("sandbox unavailable: %v", err)
	}
	for harness, key := range guestKeys {
		d, rt, owner, _ := keyDaemon(t)
		d.cfg.Harnesses[harness] = keyCLI(t)
		report := guestRun(t, d, rt, owner, harness, "")
		b, err := os.ReadFile(filepath.Join(d.cacheDir(), "dump"))
		if err != nil {
			t.Fatalf("%s: %v: %+v", harness, err, report)
		}
		if dump := string(b); strings.Contains(dump, key) || strings.Contains(dump, "sk-lyk-") || strings.Contains(dump, "ANTHROPIC_BASE_URL=") || strings.Contains(dump, "model_provider") || !strings.Contains(dump, "owner-sign-in") {
			t.Errorf("%s: %s", harness, dump)
		}
	}
}

// Another key is another account: its runs never continue this one's
// sessions, which its provider would refuse.
func TestGuestHomeFollowsTheKey(t *testing.T) {
	d, run, guest, config, paths := guestPolicyFixture(t)
	sum := sha256.Sum256([]byte(guestKeys["codex"]))
	if want := filepath.Join(d.cfg.StateDir, "guests", guest, "codex-"+hex.EncodeToString(sum[:])[:12]); config != want {
		t.Fatalf("%s, want %s", config, want)
	}
	_, err := d.cliPolicy(run, nil, false, paths, guest)
	must(t, err)
	for _, other := range []string{filepath.Join(d.cfg.StateDir, "guests", guest, "codex"), guestKeyHome(d.cfg.StateDir, guest, "codex", "another"), guestKeyHome(d.cfg.StateDir, uuid.NewString(), "codex", guestKeys["codex"])} {
		must(t, os.MkdirAll(other, 0o700))
		if _, err := d.cliPolicy(run, nil, false, agent.CLIPaths{ConfigHome: other, Write: []string{other}}, guest); err == nil {
			t.Errorf("%s got a policy", other)
		}
	}
	must(t, apikeys.Set("openai", "sk-proj-another-key-fixture"))
	if _, err := d.cliPolicy(run, nil, false, paths, guest); err == nil {
		t.Error("the old key's home still got a policy")
	}
	day := filepath.Join(config, "sessions", "2027", "01", "02")
	must(t, os.MkdirAll(day, 0o700))
	must(t, os.WriteFile(filepath.Join(day, "rollout-2027-01-02T00-00-00-s1.jsonl"), []byte("{}\n"), 0o600))
	next := guestKeyHome(d.cfg.StateDir, guest, "codex", "sk-proj-another-key-fixture")
	if !agent.SessionReachable("codex", "s1", config) || agent.SessionReachable("codex", "s1", next) {
		t.Error("a session crossed from one key to another")
	}
}

func TestMacGuestFailsClosedBeforeBackend(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS process-environment isolation guard")
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", "")
	must(t, apikeys.Set("anthropic", guestKeys["claude"]))
	state := t.TempDir()
	called := false
	rt, owner := uuid.New(), uuid.New()
	d := &daemon{cfg: Config{Home: t.TempDir(), StateDir: state, NewBackend: func(string, string) (agent.Backend, error) { called = true; return nil, errors.New("backend reached") }}, ownerOf: map[uuid.UUID]uuid.UUID{rt: owner}}
	d.out = &Outbox{Dir: filepath.Join(state, "outbox")}
	c := claimed{}
	c.AgentRun.ID, c.AgentRun.WorkspaceID, c.AgentRun.ResponsibleUserID = uuid.New(), uuid.New(), uuid.New()
	c.AgentRun.RuntimeID = &rt
	c.AgentRun.Harness = "claude"
	c.AgentRun.Attempt = 1
	must(t, d.runAgentRun(t.Context(), c))
	report, err := readReport(d.out.file(Report{AgentRunID: c.AgentRun.ID, Attempt: 1}))
	must(t, err)
	if called || report.Kind != "fail" || report.FailureReason != agent.ReasonAgentError || report.Error != "shared runs are unavailable on macOS: process environment isolation is not enforced" {
		t.Fatalf("unsafe macOS guest launch: called=%t report=%+v", called, report)
	}
	if _, err := os.Stat(filepath.Join(state, "guests")); !os.IsNotExist(err) {
		t.Fatal("guest secrets prepared before platform guard")
	}
}

func TestGuestExistingRuntimeOwnerRefresh(t *testing.T) {
	ws, rt, owner := uuid.New(), uuid.New(), uuid.New()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/runtimes" {
			json.NewEncoder(w).Encode([]map[string]any{{"id": rt, "owner_id": owner, "daemon_id": "machine", "harness": "codex"}})
			return
		}
		json.NewEncoder(w).Encode([]map[string]any{{"id": ws}})
	}))
	defer srv.Close()
	d := &daemon{cfg: Config{Harnesses: map[string]string{"codex": "codex"}}, id: "machine", api: &apiclient.Client{Server: srv.URL}, knownWorkspaces: map[uuid.UUID]bool{ws: true}, ownerOf: map[uuid.UUID]uuid.UUID{rt: uuid.New()}}
	must(t, d.refreshReferences(t.Context()))
	if d.ownerOf[rt] != owner {
		t.Fatal("refresh kept stale runtime owner")
	}
}

func TestGuestIsolationCapabilityRequest(t *testing.T) {
	previous := slog.Default()
	var logs bytes.Buffer
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	for _, status := range []int{200, 400} {
		logs.Reset()
		calls := 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/daemon/coresearch/claim" {
				fmt.Fprint(w, `{"cells":[],"runs":[],"setups":[],"controls":[]}`)
				return
			}
			if got := r.URL.Query().Get("output_attestation"); got != agent.OutputAttestationProtocol {
				t.Errorf("output attestation protocol = %q, want %q", got, agent.OutputAttestationProtocol)
			}
			if got := r.URL.Query().Get("lean_check"); got != agent.LeanCheckProtocol {
				t.Errorf("Lean check protocol = %q, want %q", got, agent.LeanCheckProtocol)
			}
			calls++
			var body map[string]any
			must(t, json.NewDecoder(r.Body).Decode(&body))
			want := ""
			if runtime.GOOS == "linux" {
				want = agent.GuestIsolationProtocol
			}
			got, _ := body["guest_isolation"].(string)
			if got != want {
				t.Errorf("guest protocol=%q want=%q", got, want)
			}
			if status == 400 {
				w.WriteHeader(400)
				fmt.Fprint(w, `{"error":"unsupported protocol"}`)
			} else {
				fmt.Fprint(w, `[]`)
			}
		}))
		d := &daemon{cfg: Config{Slots: 1}, api: &apiclient.Client{Server: srv.URL}, refs: []runtimeRef{{uuid.New(), uuid.New()}}}
		d.claim(t.Context())
		srv.Close()
		if status == 400 && (!strings.Contains(logs.String(), "claim failed") || !strings.Contains(logs.String(), "unsupported protocol")) {
			t.Fatalf("missing expected protocol refusal warning: %s", logs.String())
		}
		if calls != 2 {
			t.Fatalf("expected one request for each claim mode, got %d", calls)
		}
	}
}

// The daemon reports the keys of the CLIs it found, as they are now, and only
// on Linux, where machines are shared.
func TestDaemonReportsItsKeys(t *testing.T) {
	d, _, _, _ := keyDaemon(t)
	d.platform.OS = "linux"
	if got := d.support(); got != workModelsFlag {
		t.Fatalf("no CLI found: %q", got)
	}
	hermes := filepath.Join(os.Getenv("HOME"), ".hermes")
	t.Setenv("HERMES_HOME", "")
	must(t, os.MkdirAll(hermes, 0o700))
	must(t, os.WriteFile(filepath.Join(hermes, "config.yaml"), []byte("model: {provider: openrouter, default: x}\n"), 0o600))
	must(t, os.WriteFile(filepath.Join(hermes, ".env"), []byte("OPENROUTER_API_KEY=key-fixture\n"), 0o600))
	d.cfg.Harnesses = map[string]string{"codex": "x", "claude": "x", "hermes": "x", "devin": "x"}
	// The owner's own Hermes key is never lent: they save one for colleagues.
	if got, want := d.support(), workModelsFlag+"&api_key_clis=claude,codex"; got != want {
		t.Fatalf("with only the owner's Hermes key: %q, want %q", got, want)
	}
	must(t, apikeys.Set("openrouter", "sk-or-v1-saved-key-fixture"))
	if _, key, err := d.guestKey("hermes"); err != nil || key != "sk-or-v1-saved-key-fixture" {
		t.Fatalf("Hermes would use %q, %v", key, err)
	}
	if got, want := d.support(), workModelsFlag+"&api_key_clis=claude,codex,hermes"; got != want {
		t.Fatalf("%q, want %q", got, want)
	}
	must(t, apikeys.Remove("anthropic"))
	if got, want := d.support(), workModelsFlag+"&api_key_clis=codex,hermes"; got != want {
		t.Fatalf("after removing a key: %q, want %q", got, want)
	}
	d.platform.OS = "darwin"
	if got := d.support(); got != workModelsFlag {
		t.Fatalf("on a Mac: %q", got)
	}
}

// A heartbeat comes every few seconds: a damaged keys file is logged once.
func TestKeyProblemIsLoggedOnce(t *testing.T) {
	d, _, _, _ := keyDaemon(t)
	d.platform.OS, d.cfg.Harnesses = "linux", map[string]string{"claude": "x"}
	path, err := configpath.Keys()
	must(t, err)
	good, err := os.ReadFile(path)
	must(t, err)
	var log strings.Builder
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	for i, want := range []int{1, 1, 1, 2} {
		must(t, os.WriteFile(path, [][]byte{[]byte("not JSON"), []byte("not JSON"), good, []byte("not JSON")}[i], 0o600))
		d.support()
		if got := strings.Count(log.String(), "level=WARN"); got != want {
			t.Fatalf("heartbeat %d: %d warnings, want %d\n%s", i, got, want, log.String())
		}
	}
}

// A colleague's run that the provider refuses says nothing of the owner's
// sign-in: the machine keeps taking runs, and no check follows.
func TestGuestKeyFailureLeavesTheMachineOnline(t *testing.T) {
	for _, reason := range []string{agent.ReasonProviderQuota, agent.ReasonSignIn} {
		for _, guest := range []bool{true, false} {
			d, rt, _, _ := keyDaemon(t)
			d.harnessOf, d.refs, d.rechecks = map[uuid.UUID]string{rt: "claude"}, []runtimeRef{{RuntimeID: rt}}, make(chan string, 1)
			var health int
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/health") {
					health++
				}
				fmt.Fprint(w, `{}`)
			}))
			t.Cleanup(srv.Close)
			d.api = &apiclient.Client{Server: srv.URL}
			must(t, d.send(t.Context(), Report{AgentRunID: uuid.New(), RuntimeID: rt, Attempt: 1, Kind: "fail", FailureReason: reason, Guest: guest}))
			touched := health+len(d.rechecks) > 0 || len(d.claimableReferences(d.refs)) == 0
			if touched == guest {
				t.Errorf("%s, guest %v: %d health reports, %d checks", reason, guest, health, len(d.rechecks))
			}
		}
	}
}
