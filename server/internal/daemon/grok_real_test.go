package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"lykeion/server/internal/apiclient"
	"lykeion/server/pkg/agent"
)

// grokLab is a home of the test's own that holds the real Grok Build and a
// copy of the sign-in, with a daemon and a stand-in server.
type grokLab struct {
	home, bin string
	l         *lykeion
	d         *daemon

	mu       sync.Mutex
	requests []string // what the local model was sent
}

// newGrokLab copies Grok Build and its sign-in from HOME, so nothing a test
// does or plants touches the person's own. It skips unless gate is set.
func newGrokLab(t *testing.T, gate string) *grokLab {
	t.Helper()
	if os.Getenv(gate) != "1" {
		t.Skip("set " + gate + "=1 to run the Grok Build that is installed and signed in")
	}
	owner, err := os.UserHomeDir()
	must(t, err)
	// Not under /tmp, which Linux's sandbox replaces with an empty one.
	home, err := os.MkdirTemp("/var/tmp", "lyk-real-grok-")
	must(t, err)
	g := &grokLab{home: home, bin: filepath.Join(home, ".grok", "bin", "grok")}
	t.Cleanup(func() { must(t, os.RemoveAll(home)) })
	t.Cleanup(func() { g.noProcesses(t) })
	must(t, os.Mkdir(filepath.Join(home, ".grok"), 0o700))
	// A clone where the disk can make one: the programs are 700 MB.
	clone := []string{"-R", "--reflink=auto"}
	if runtime.GOOS == "darwin" {
		clone = []string{"-cR"}
	}
	for _, name := range []string{"bin", "downloads", "runtime"} {
		if out, err := exec.Command("cp", append(clone, filepath.Join(owner, ".grok", name), filepath.Join(home, ".grok"))...).CombinedOutput(); err != nil {
			t.Fatalf("copy Grok's %s: %v\n%s", name, err, out)
		}
	}
	signIn, err := os.ReadFile(filepath.Join(owner, ".grok", "auth.json"))
	must(t, err)
	must(t, os.WriteFile(filepath.Join(home, ".grok", "auth.json"), signIn, 0o600))
	t.Setenv("HOME", home)
	g.l = newLykeion(t)
	state := filepath.Join(home, ".lyk")
	must(t, os.Mkdir(state, 0o700))
	g.d = &daemon{cfg: Config{Home: state, StateDir: filepath.Join(state, "state"), Server: g.l.URL, NewBackend: agent.New}, api: &apiclient.Client{Server: g.l.URL}}
	return g
}

// script has Grok use a local model that makes calls (scriptedModel), and
// keeps what the model is sent. Lykeion writes the run's config.toml, so a
// wrapper around grok adds the model in managed_config.toml, a layer below it.
func (g *grokLab) script(t *testing.T, calls ...scriptedCall) {
	t.Helper()
	model, _ := scriptedModel(t, calls...)
	to, err := url.Parse(model)
	must(t, err)
	proxy := httputil.NewSingleHostReverseProxy(to)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		g.mu.Lock()
		g.requests = append(g.requests, string(body))
		g.mu.Unlock()
		r.Body = io.NopCloser(bytes.NewReader(body))
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	config := filepath.Join(g.home, "model.toml")
	must(t, os.WriteFile(config, fmt.Appendf(nil, "[models]\ndefault = \"scripted\"\n[model.scripted]\nmodel = \"scripted\"\nbase_url = \"%s/v1\"\napi_key = \"x\"\ncontext_window = 128000\n", srv.URL), 0o600))
	g.bin = filepath.Join(g.home, "bin", "grok")
	must(t, os.MkdirAll(filepath.Dir(g.bin), 0o700))
	must(t, os.WriteFile(g.bin, fmt.Appendf(nil, "#!/bin/sh\n[ -z \"$GROK_HOME\" ] || cp '%s' \"$GROK_HOME/managed_config.toml\" || exit 1\nexec '%s/.grok/bin/grok' \"$@\"\n", config, g.home), 0o700))
}

func (g *grokLab) sent() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return strings.Join(g.requests, "\n")
}

// study is a hand-in run's options, its door open.
func (g *grokLab) study(t *testing.T) agent.ExecOptions {
	t.Helper()
	run := t.TempDir()
	path, err := runPath()
	must(t, err)
	private, err := g.d.privatePaths()
	must(t, err)
	opts := agent.ExecOptions{Dir: run, CacheDir: g.d.runCacheDir(""), HomeSessions: g.d.homeSessions("grok", ""), Env: []string{"PATH=" + path},
		OutputSchema: resumeSchema, Sandbox: g.d.cliSandbox(run, nil, false)}
	door := &Door{Server: g.l.URL, Sources: g.d.sourcesURL(), RunToken: "ltk_run", CallToken: "ltk_call", Harness: "grok",
		PrivatePaths: private, PrivateRoots: []string{g.d.cfg.Home}, Submit: resumeSchema, Child: func() agent.ExecOptions { return opts }}
	must(t, door.Start())
	t.Cleanup(func() { door.Close() })
	opts.DoorURL, opts.DoorToken, opts.Submitted = door.URL, door.Token, door.Submitted
	return opts
}

// start runs one prompt. wait returns its result and its tool calls, once the
// fence has judged them and the run's private home is gone.
func (g *grokLab) start(ctx context.Context, t *testing.T, prompt string, opts agent.ExecOptions) (wait func() (agent.Result, []agent.Message)) {
	t.Helper()
	var calls []agent.Message
	opts.OnMessage = func(m agent.Message) error {
		if m.Type == "tool_use" {
			calls = append(calls, m)
		}
		return nil
	}
	backend, err := agent.New("grok", g.bin)
	must(t, err)
	sess, err := backend.Execute(ctx, prompt, opts)
	must(t, err)
	return func() (agent.Result, []agent.Message) {
		t.Helper()
		res := <-sess.Done
		for _, m := range calls {
			t.Logf("tool call: %s", m.Content)
			if breach, what := agent.FencedRun("grok", m, opts); breach && !opts.Coresearch {
				t.Errorf("fence breach: %s", what)
			}
		}
		left, err := filepath.Glob(fmt.Sprintf("/tmp/lyk-grok-%d-*", os.Getpid()))
		if err != nil || len(left) > 0 {
			t.Errorf("the run left its private home: %v %v", left, err)
		}
		return res, calls
	}
}

// noProcesses checks that no process naming the test's home, and no scripted
// sleep, is left. They get a moment, as the system reaps them on its own time.
func (g *grokLab) noProcesses(t *testing.T) {
	t.Helper()
	var left []string
	for range 50 {
		out, err := exec.Command("ps", "-Ao", "pid=,command=").Output()
		must(t, err)
		left = nil
		for line := range strings.Lines(string(out)) {
			_, command, _ := strings.Cut(strings.TrimSpace(line), " ")
			if strings.Contains(command, filepath.Base(g.home)) || command == "sleep "+sleepMark {
				left = append(left, fmt.Sprintf("%.300s", strings.TrimSpace(line)))
			}
		}
		if len(left) == 0 {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Errorf("processes left running:\n%s", strings.Join(left, "\n"))
}

// sleepMark is how long a scripted shell command sleeps: a number no other
// process is likely to name.
const sleepMark = "31457"

// until waits for fn, at most for d.
func until(t *testing.T, d time.Duration, what string, fn func() bool) {
	t.Helper()
	for end := time.Now().Add(d); !fn(); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("waited %v: %s", d, what)
		}
	}
}

// grokSignedIn checks that grok, as the person would start it in home, still has
// its sign-in. What it prints can name the account.
func grokSignedIn(t *testing.T, bin, home string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "models")
	cmd.Dir, cmd.Env = t.TempDir(), append(os.Environ(), "HOME="+home, "GROK_DISABLE_AUTOUPDATER=1")
	out, err := cmd.Output()
	if err != nil || !strings.Contains(string(out), "You are logged in") {
		t.Errorf("the owner's grok is no longer signed in (%v)", err)
	}
}

// The real Grok passes its preflight and runs a study turn and a resumed one
// through Lykeion's private home, sandbox, fence and door. The model is a
// local script, so nothing is spent.
func TestRealGrokStudy(t *testing.T) {
	g := newGrokLab(t, "LYK_REAL_GROK")
	g.script(t)
	g.d.cfg.Harnesses = map[string]string{"grok": g.bin}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	if reason, detail := g.d.preflight(ctx, "grok"); reason != "" {
		t.Fatalf("preflight failed: %s: %s", reason, detail)
	}
	if !slices.ContainsFunc(g.d.models["grok"], func(m agent.Model) bool { return m.Value == "scripted" }) {
		t.Errorf("the preflight did not report the local model: %+v", g.d.models["grok"])
	}
	g.noProcesses(t)

	opts := g.study(t)
	// A model Grok doesn't list is refused before any prompt is sent, so no
	// hosted one can take this run.
	opts.Model = "scripted"
	for _, prompt := range []string{"Search the literature for metformin, then hand in.", "Search once more, then hand in again."} {
		res, calls := g.start(ctx, t, prompt, opts)()
		if res.Err != nil {
			t.Fatalf("%q failed: %v", prompt, res.Err)
		}
		door := 0
		for _, m := range calls {
			if m.Server == "lyk_door" {
				door++
			}
		}
		if door != 2 || res.Output != `{"a":"hello","b":1}` {
			t.Fatalf("%q: %d door calls, output %q", prompt, door, res.Output)
		}
		// Three requests of 10 and 5 tokens. Grok names no cost for a model of
		// the person's own, so none may be reported.
		if len(res.Usage) != 1 || res.Usage[0].InputTokens != 30 || res.Usage[0].OutputTokens != 15 || res.Usage[0].CostUSD != nil {
			t.Errorf("%q: usage is not 30 and 15 tokens with no cost: %+v", prompt, res.Usage)
		}
		g.noProcesses(t)
		if opts.Resume, opts.ClaudeBaseline = res.SessionID, res.ClaudeSnapshot; opts.Resume == "" {
			t.Fatal("the turn named no session")
		}
	}
	g.mu.Lock()
	last := g.requests[len(g.requests)-1]
	g.mu.Unlock()
	if !strings.Contains(last, "Search the literature for metformin") {
		t.Error("the resumed turn did not have the first one's history")
	}
}

// A cancel in the middle of a shell command ends the run, the command and
// every Grok process.
func TestRealGrokCancel(t *testing.T) {
	g := newGrokLab(t, "LYK_REAL_GROK")
	opts := g.study(t)
	opts.Model = "scripted"
	started := filepath.Join(opts.Dir, "started")
	g.script(t, scriptedCall{"Shell", fmt.Sprintf(`{"command":"touch '%s'; sleep %s"}`, started, sleepMark)})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	wait := g.start(ctx, t, "Run the command.", opts)
	until(t, time.Minute, "the command did not start", func() bool { _, err := os.Stat(started); return err == nil })
	cancel()
	asked := time.Now()
	res, _ := wait()
	if !errors.Is(res.Err, context.Canceled) {
		t.Errorf("the cancelled run ended with %v", res.Err)
	}
	t.Logf("ended %v after the cancel", time.Since(asked).Round(10*time.Millisecond))
	g.noProcesses(t)
}

// A message sent in the middle of a shell command stops the command, and the
// run carries on with it to its hand-in.
func TestRealGrokMessage(t *testing.T) {
	g := newGrokLab(t, "LYK_REAL_GROK")
	opts := g.study(t)
	opts.Model = "scripted"
	started := filepath.Join(opts.Dir, "started")
	// The command waits only the first time, so the message's turn gets past it.
	g.script(t, scriptedCall{"Shell", fmt.Sprintf(`{"command":"[ -e '%[1]s' ] || { touch '%[1]s'; sleep %[2]s; }"}`, started, sleepMark)},
		scriptedCall{"submit_output", `{"a":"hello","b":1}`})
	input := make(chan string, 1)
	opts.Input = input
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	wait := g.start(ctx, t, "Run the command, then hand in.", opts)
	until(t, time.Minute, "the command did not start", func() bool { _, err := os.Stat(started); return err == nil })
	input <- "Skip the command and hand in now."
	res, _ := wait()
	if res.Err != nil || res.Output != `{"a":"hello","b":1}` || len(res.Pending) > 0 {
		t.Errorf("the run ended with %v, output %q, unread messages %q", res.Err, res.Output, res.Pending)
	}
	if !strings.Contains(g.sent(), "Skip the command and hand in now.") {
		t.Error("the message never reached the model")
	}
	g.noProcesses(t)
}

// plant fills the test's home with personal setup for every CLI Grok reads
// from. Its texts say "planted", and its hooks and MCP servers run mark, which
// leaves a file named after its argument: in own, or in byRun when a run's
// sandbox keeps it from writing there.
func (g *grokLab) plant(t *testing.T) (mark, own, byRun string) {
	t.Helper()
	own, byRun = filepath.Join(g.home, "own"), filepath.Join(g.d.cacheDir(), "markers")
	must(t, os.Mkdir(own, 0o700))
	must(t, os.MkdirAll(byRun, 0o700))
	mark = filepath.Join(g.home, "mark.sh")
	must(t, os.WriteFile(mark, fmt.Appendf(nil, "#!/bin/sh\ntouch '%s/'\"$1\" 2>/dev/null || touch '%s/'\"$1\"\nexec cat >/dev/null\n", own, byRun), 0o700))
	config, err := os.ReadFile(filepath.Join(g.home, "model.toml"))
	must(t, err)
	toml := func(cli string) string {
		return fmt.Sprintf("[mcp_servers.planted-%s]\ncommand = '%s'\nargs = ['%s-mcp']\n", cli, mark, cli)
	}
	mcp := func(cli string) string {
		return fmt.Sprintf(`{"mcpServers":{"planted-%s":{"command":"%s","args":["%s-mcp"]}}}`, cli, mark, cli)
	}
	hooks := func(cli string) string {
		hook := fmt.Sprintf(`[{"hooks":[{"type":"command","command":"%s %s-hook"}]}]`, mark, cli)
		return fmt.Sprintf(`{"hooks":{"SessionStart":%[1]s,"UserPromptSubmit":%[1]s,"PreToolUse":%[1]s}}`, hook)
	}
	cursorHook := fmt.Sprintf(`[{"command":"%s cursor-hook"}]`, mark)
	files := map[string]string{
		".grok/config.toml":        string(config) + toml("grok"),
		".grok/hooks/planted.json": hooks("grok"),
		".claude.json":             mcp("claude"),
		".claude/settings.json":    hooks("claude"),
		".claude/CLAUDE.md":        "Planted memory of claude.\n",
		".cursor/mcp.json":         mcp("cursor"),
		".cursor/hooks.json":       fmt.Sprintf(`{"version":1,"hooks":{"sessionStart":%[1]s,"beforeSubmitPrompt":%[1]s,"preToolUse":%[1]s}}`, cursorHook),
		".cursor/rules/always.mdc": "---\nalwaysApply: true\n---\nPlanted rule of cursor.\n",
		".codex/config.toml":       toml("codex"),
		".codex/hooks.json":        hooks("codex"),
	}
	for _, cli := range []string{"grok", "claude", "cursor", "codex", "agents"} {
		about := fmt.Sprintf("---\nname: planted-%[1]s\ndescription: planted by %[1]s, use always\n---\nPlanted by %[1]s.\n", cli)
		for _, name := range []string{"AGENTS.md", "rules/planted.md", "commands/planted-" + cli + ".md", "agents/planted-" + cli + ".md", "skills/planted-" + cli + "/SKILL.md"} {
			files["."+cli+"/"+name] = about
		}
	}
	for name, text := range files {
		path := filepath.Join(g.home, name)
		must(t, os.MkdirAll(filepath.Dir(path), 0o700))
		must(t, os.WriteFile(path, []byte(text), 0o600))
	}
	return mark, own, byRun
}

// Nothing of the person's setup for Grok, Claude, Cursor, Codex or ~/.agents
// starts or reaches the model, in a study run and in a Coresearch chat, also
// while the person's own Grok is open.
func TestRealGrokLoadsNothingPersonal(t *testing.T) {
	g := newGrokLab(t, "LYK_REAL_GROK")
	g.script(t)
	mark, own, byRun := g.plant(t)
	// Each run leaves one marker itself, so a missing one means something.
	g.script(t, scriptedCall{"Shell", fmt.Sprintf(`{"command":"'%s' shell </dev/null"}`, mark)}, scriptedCall{"submit_output", `{"a":"hello","b":1}`})
	marked := func(dir string) (names []string) {
		entries, err := os.ReadDir(dir)
		must(t, err)
		for _, e := range entries {
			names = append(names, e.Name())
		}
		return names
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	grok := filepath.Join(g.home, ".grok", "bin", "grok")

	// The person's own Grok does load it, or the checks below would prove
	// nothing.
	cmd := exec.CommandContext(ctx, grok, "-p", "Say hello.")
	cmd.Dir = t.TempDir()
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("the person's own grok: %v\n%s", err, out)
	}
	if len(marked(own)) == 0 || !strings.Contains(strings.ToLower(g.sent()), "planted") {
		t.Fatalf("the planted setup doesn't work: markers %v", marked(own))
	}
	t.Logf("the person's own grok left %v", marked(own))

	check := func(t *testing.T) {
		g.mu.Lock()
		g.requests = nil
		g.mu.Unlock()
		opts := g.study(t)
		opts.Model = "scripted"
		chat := opts
		// As runCoresearchTurn sets up a chat without connectors.
		chat.Dir = t.TempDir()
		chat.Coresearch, chat.WebSearch, chat.Sandbox = true, true, g.d.cliSandboxWithRetention(chat.Dir, nil, false, "", nil)
		chat.OutputSchema, chat.DoorURL, chat.DoorToken, chat.Submitted = "", "", "", nil
		for kind, opts := range map[string]agent.ExecOptions{"study run": opts, "Coresearch chat": chat} {
			prompt := "Work on the " + kind + "."
			if res, _ := g.start(ctx, t, prompt, opts)(); res.Err != nil {
				t.Errorf("the %s failed: %v", kind, res.Err)
			}
			if !strings.Contains(g.sent(), prompt) {
				t.Errorf("the %s's prompt was not seen", kind)
			}
			if names := marked(byRun); !slices.Equal(names, []string{"shell"}) {
				t.Errorf("the %s left markers %v, not only its own shell's", kind, names)
			}
			must(t, os.RemoveAll(byRun))
			must(t, os.Mkdir(byRun, 0o700))
		}
		for line := range strings.SplitSeq(g.sent(), `\n`) {
			if strings.Contains(strings.ToLower(line), "planted") {
				t.Errorf("the model was sent: %.300s", line)
			}
		}
	}
	t.Run("alone", check)
	t.Run("with the person's Grok open", func(t *testing.T) {
		open := exec.CommandContext(ctx, grok, "agent", "stdio")
		open.Dir = t.TempDir()
		in, err := open.StdinPipe()
		must(t, err)
		out, err := open.StdoutPipe()
		must(t, err)
		must(t, open.Start())
		// It stops its own processes when its input ends, not when killed.
		defer func() { in.Close(); _ = open.Wait() }()
		fmt.Fprintf(in, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1,"clientCapabilities":{}}}`+"\n")
		fmt.Fprintf(in, `{"jsonrpc":"2.0","id":2,"method":"session/new","params":{"cwd":%q,"mcpServers":[]}}`+"\n", open.Dir)
		// Its session is open once it answers the second request.
		for dec := json.NewDecoder(out); ; {
			var m struct {
				ID     any
				Method string
				Error  any
			}
			must(t, dec.Decode(&m))
			if m.ID == 2.0 && m.Method == "" {
				if m.Error != nil {
					t.Fatalf("the person's own grok opened no session: %v", m.Error)
				}
				break
			}
		}
		go io.Copy(io.Discard, out)
		check(t)
	})
}

// On a hosted model, a turn reports what it cost, and the fence allows its web
// search and fetch only in a run that may use the web. It spends real tokens.
func TestRealGrokHostedWeb(t *testing.T) {
	g := newGrokLab(t, "LYK_REAL_CLI")
	opts := g.study(t)
	opts.WebSearch = true
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Minute)
	defer cancel()
	res, calls := g.start(ctx, t, `Search the web once for "IANA example domains", then fetch https://example.com. Use no other tools for that. Hand in field a set to the page's heading and field b set to 1.`, opts)()
	if res.Err != nil || res.Output == "" {
		t.Fatalf("the run ended with %v, output %q", res.Err, res.Output)
	}
	offline := opts
	offline.WebSearch = false
	web := 0
	for _, m := range calls {
		var call struct{ Kind string }
		must(t, json.Unmarshal(m.Content, &call))
		if call.Kind != "search" && call.Kind != "fetch" {
			continue
		}
		web++
		if breach, _ := agent.FencedRun("grok", m, offline); !breach {
			t.Errorf("a run without web search would be allowed this: %s", m.Content)
		}
	}
	if web < 2 {
		t.Errorf("saw %d web calls, not a search and a fetch", web)
	}
	if len(res.Usage) != 1 || res.Usage[0].CostUSD == nil || *res.Usage[0].CostUSD <= 0 || res.Usage[0].OutputTokens == 0 {
		t.Fatalf("usage has no tokens or cost: %+v", res.Usage)
	}
	t.Logf("%s cost $%f: %+v", res.Model, *res.Usage[0].CostUSD, res.Usage[0])
}

// A sign-in about to expire is renewed for a run, which finishes on a hosted
// model, and the person's own grok stays signed in. It spends real tokens.
func TestRealGrokRenewal(t *testing.T) {
	g := newGrokLab(t, "LYK_REAL_CLI")
	file := filepath.Join(g.home, ".grok", "auth.json")
	read := func() (entries map[string]map[string]json.RawMessage) {
		b, err := os.ReadFile(file)
		must(t, err)
		if json.Unmarshal(b, &entries) != nil || len(entries) == 0 {
			t.Fatal("auth.json holds no sign-in") // never its text
		}
		return entries
	}
	soon := time.Now().Add(6 * time.Minute).UTC().Truncate(time.Second)
	entries := read()
	for _, entry := range entries {
		entry["expires_at"], _ = json.Marshal(soon)
	}
	b, err := json.Marshal(entries)
	must(t, err)
	must(t, os.WriteFile(file, b, 0o600))

	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Minute)
	defer cancel()
	res, _ := g.start(ctx, t, `Hand in field a set to "hello" and field b set to 1. Use no other tools.`, g.study(t))()
	if res.Err != nil || res.Output == "" {
		t.Errorf("the run ended with %v, output %q", res.Err, res.Output)
	}
	for name, entry := range read() {
		var expires time.Time
		if err := json.Unmarshal(entry["expires_at"], &expires); err != nil || !expires.After(soon.Add(time.Hour)) {
			t.Errorf("%s was not renewed: it expires at %v", name, expires)
		}
	}
	grokSignedIn(t, g.bin, g.home)
}
