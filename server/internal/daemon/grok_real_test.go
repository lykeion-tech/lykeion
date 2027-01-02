package daemon

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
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
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"lykeion/server/internal/apiclient"
	"lykeion/server/internal/pricing"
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
	clearGrokEnv(t)
	owner, err := os.UserHomeDir()
	must(t, err)
	// Not under /tmp, which Linux's sandbox replaces with an empty one.
	home, err := os.MkdirTemp("/var/tmp", "lyk-real-grok-")
	must(t, err)
	g := &grokLab{home: home, bin: filepath.Join(home, ".grok", "bin", "grok")}
	t.Cleanup(func() { must(t, os.RemoveAll(home)) })
	g.processes(t) // fails now, not after a prompt, where ps doesn't work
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

// clearGrokEnv drops what would lead a grok the test starts itself to another
// home or account than the one it is given.
func clearGrokEnv(t *testing.T) {
	t.Helper()
	for _, entry := range os.Environ() {
		if name, _, _ := strings.Cut(entry, "="); strings.HasPrefix(name, "GROK_") || name == "XAI_API_KEY" {
			t.Setenv(name, "") // puts it back after the test
			must(t, os.Unsetenv(name))
		}
	}
}

// wrap puts a script in front of grok that runs setup first, in the run's own
// environment.
func (g *grokLab) wrap(t *testing.T, setup string) {
	t.Helper()
	g.bin = filepath.Join(g.home, "bin", "grok")
	must(t, os.MkdirAll(filepath.Dir(g.bin), 0o700))
	must(t, os.WriteFile(g.bin, fmt.Appendf(nil, "#!/bin/sh\n%s\nexec '%s/.grok/bin/grok' \"$@\"\n", setup, g.home), 0o700))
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
	g.wrap(t, fmt.Sprintf(`[ -z "$GROK_HOME" ] || cp '%s' "$GROK_HOME/managed_config.toml" || exit 1`, config))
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

// grokCall is one tool call. Its arguments and Grok's own name for the tool
// come with its result, so a call that never ended has none.
type grokCall struct {
	Kind, Title, Name string
	Args              json.RawMessage
	uses              []agent.Message // as the fence judges it, again when it changes
}

// start runs one prompt. wait returns its result and its tool calls, once the
// fence has judged them and the run's private home is gone.
func (g *grokLab) start(ctx context.Context, t *testing.T, prompt string, opts agent.ExecOptions) (wait func() (agent.Result, []*grokCall)) {
	t.Helper()
	var calls []*grokCall
	byID := map[string]*grokCall{}
	opts.OnMessage = func(m agent.Message) error {
		switch m.Type {
		case "tool_use":
			var use struct{ ToolCallID, Kind, Title string }
			if err := json.Unmarshal(m.Content, &use); err != nil {
				return err
			}
			c := byID[use.ToolCallID]
			if c == nil {
				c = &grokCall{}
				byID[use.ToolCallID], calls = c, append(calls, c)
			}
			c.Kind, c.Title, c.uses = use.Kind, use.Title, append(c.uses, m)
		case "tool_result":
			var end struct {
				Update struct {
					ToolCallID string
					RawInput   json.RawMessage
					Meta       struct {
						Tool struct{ Name string } `json:"x.ai/tool"`
					} `json:"_meta"`
				}
			}
			if err := json.Unmarshal(m.Content, &end); err != nil {
				return err
			}
			if c := byID[end.Update.ToolCallID]; c != nil {
				c.Args, c.Name = end.Update.RawInput, end.Update.Meta.Tool.Name
			}
		}
		return nil
	}
	backend, err := agent.New("grok", g.bin)
	must(t, err)
	sess, err := backend.Execute(ctx, prompt, opts)
	must(t, err)
	return func() (agent.Result, []*grokCall) {
		t.Helper()
		res := <-sess.Done
		for _, c := range calls {
			t.Logf("tool call: kind %q, title %q, name %q, arguments %s", c.Kind, c.Title, c.Name, c.Args)
			for _, m := range c.uses {
				if breach, what := agent.FencedRun("grok", m, opts); breach && !opts.Coresearch {
					t.Errorf("fence breach: %s", what)
				}
			}
		}
		if left := g.runHomes(t); len(left) > 0 {
			t.Errorf("the run left its private home: %v", left)
		}
		return res, calls
	}
}

// runHomes are the private homes of this process's runs.
func (g *grokLab) runHomes(t *testing.T) []string {
	t.Helper()
	homes, err := filepath.Glob(fmt.Sprintf("/tmp/lyk-grok-%d-*", os.Getpid()))
	must(t, err)
	return homes
}

// sleepMark is how long a scripted shell command sleeps: a number no other
// process is likely to name.
const sleepMark = "31457"

// processes are the commands of those that name the test's home, and of any
// scripted sleep.
func (g *grokLab) processes(t *testing.T) (found []string) {
	t.Helper()
	out, err := exec.Command("ps", "-A", "-o", "command=").Output()
	if err != nil {
		t.Fatalf("this test needs a ps that lists every process's command: %v", err)
	}
	for command := range strings.Lines(string(out)) {
		command = strings.TrimSpace(command)
		if strings.Contains(command, filepath.Base(g.home)) || command == "sleep "+sleepMark {
			found = append(found, command)
		}
	}
	return found
}

// noProcesses checks that none is left. They get a moment, as the system reaps
// them on its own time.
func (g *grokLab) noProcesses(t *testing.T) {
	t.Helper()
	var left []string
	for range 50 {
		if left = g.processes(t); len(left) == 0 {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	for _, command := range left {
		t.Errorf("left running: %.300s", command)
	}
}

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
		for _, c := range calls {
			if c.uses[0].Server == "lyk_door" {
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
	// Or "nothing is left" would also pass on checks that find nothing.
	running, grok := g.processes(t), filepath.Join(g.home, ".grok", "bin", "grok")+" "
	if !slices.ContainsFunc(running, func(c string) bool { return strings.HasPrefix(c, grok) }) || !slices.Contains(running, "sleep "+sleepMark) || len(g.runHomes(t)) != 1 {
		t.Errorf("the checks don't see the run: processes %.300q, homes %v", running, g.runHomes(t))
	}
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

// Grok offers its model web search only in a run that may use it. It offers a
// custom model that only through the Responses API, which the script doesn't
// speak, so each run is cancelled once Grok has asked. Web fetch was never
// offered here, even switched on, so its absence proves little.
func TestRealGrokOffersWebSearch(t *testing.T) {
	g := newGrokLab(t, "LYK_REAL_GROK")
	g.script(t)
	config := filepath.Join(g.home, "model.toml")
	b, err := os.ReadFile(config)
	must(t, err)
	must(t, os.WriteFile(config, append(b, "api_backend = \"responses\"\nsupports_backend_search = true\n"...), 0o600))
	opts := g.study(t)
	opts.Model = "scripted"
	offered := func() (names []string) {
		g.mu.Lock()
		defer g.mu.Unlock()
		for _, body := range g.requests {
			var in struct{ Tools []struct{ Type, Name string } }
			_ = json.Unmarshal([]byte(body), &in)
			if len(in.Tools) > 1 { // one is the session's naming
				for _, tool := range in.Tools {
					names = append(names, strings.TrimPrefix(tool.Type+":"+tool.Name, "function:"))
				}
				return names
			}
		}
		return nil
	}
	for _, web := range []bool{true, false} {
		g.mu.Lock()
		g.requests = nil
		g.mu.Unlock()
		opts.WebSearch = web
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		wait := g.start(ctx, t, "Say hello.", opts)
		until(t, time.Minute, "Grok did not ask the model", func() bool { return offered() != nil })
		cancel()
		wait()
		tools := offered()
		t.Logf("web search %v: %v", web, tools)
		isWeb := func(name string) bool {
			name = strings.ToLower(name)
			return strings.Contains(name, "search") || strings.Contains(name, "web") || strings.Contains(name, ":")
		}
		want := []string{"WebSearch"}
		if !web {
			want = nil
		}
		if got := slices.DeleteFunc(tools, func(name string) bool { return !isWeb(name) }); !slices.Equal(got, want) {
			t.Errorf("web search %v: Grok offers %v, want %v", web, got, want)
		}
	}
}

// xaiTools says which of the tools xAI runs on its side a turn's calls used:
// web search or fetch, X search and code. Its code tool has never been seen, so
// a title nobody knows is told by what only that step asks for, its marker.
func xaiTools(calls []*grokCall, webMark, xMark, codeMark string) (web, x, code bool) {
	for _, c := range calls {
		text := strings.ToLower(c.Title + " " + string(c.Args))
		// The same words in a note, a file, a file search, a door call, a search
		// of the tool list or Grok's own shell are not xAI's tools.
		own := slices.Contains([]string{"think", "edit", "read"}, c.Kind) || c.Name == "grep" || c.Name == "todo_write" ||
			c.uses[0].Server != "" || strings.HasPrefix(c.Title, "Search tools ") || strings.HasPrefix(c.Title, "Execute `") || strings.HasPrefix(c.Title, "[bg] ")
		switch {
		case strings.HasPrefix(c.Title, "X search: "):
			x = true
		case strings.HasPrefix(c.Title, "Web search: "), strings.HasPrefix(c.Title, "Fetch: "):
			web = true
		case own:
		case strings.Contains(text, codeMark):
			code = true
		case strings.Contains(text, xMark):
			x = true
		case strings.Contains(text, webMark):
			web = true
		}
	}
	return web, x, code
}

func TestXAITools(t *testing.T) {
	call := func(kind, title, name, args, server string) *grokCall {
		return &grokCall{Kind: kind, Title: title, Name: name, Args: json.RawMessage(args), uses: []agent.Message{{Server: server}}}
	}
	for _, c := range []struct {
		call *grokCall
		want string
	}{
		{call("fetch", "Web search: w", "", "", ""), "web"},
		{call("fetch", "Fetch: https://example.com", "", "", ""), "web"},
		{call("other", "web", "web_search", `{"query":"W"}`, ""), "web"},
		{call("other", "X search: anything", "", "", ""), "x"},
		{call("other", "x_keyword_search", "", `{"query":"xm"}`, ""), "x"},
		{call("execute", "Code", "code_execution", `{"code":"print(cm)"}`, ""), "code"},
		{call("execute", "Execute `python3 -c cm`", "", `{"command":"cm"}`, ""), ""},
		{call("execute", "[bg] python3 -c cm", "", `{"command":"cm"}`, ""), ""},
		{call("search", "w", "grep", `{"pattern":"w"}`, ""), ""},
		{call("other", "lyk_door__submit_output", "", `{"a":"w xm cm"}`, "lyk_door"), ""},
		{call("other", "Search tools xm", "", `{"query":"xm"}`, ""), ""},
		{call("think", "Updating plan", "todo_write", `{"todos":"cm"}`, ""), ""},
	} {
		web, x, code := xaiTools([]*grokCall{c.call}, "w", "xm", "cm")
		if web != (c.want == "web") || x != (c.want == "x") || code != (c.want == "code") {
			t.Errorf("%s %s: web %v, X %v, code %v, want %q", c.call.Title, c.call.Args, web, x, code, c.want)
		}
	}
}

// On a hosted model, a turn is asked to search the web and X and to run code on
// xAI's side. One that may not search must do none of it. One that may can do
// any: what it does must pass the fence, and what it used must have a price.
// Both spend real tokens.
func TestRealGrokHostedWeb(t *testing.T) {
	g := newGrokLab(t, "LYK_REAL_CLI")
	opts := g.study(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Minute)
	defer cancel()
	for _, web := range []bool{true, false} {
		opts.WebSearch = web
		// Nobody can answer step 3 without running it.
		mark := strings.ToLower(rand.Text())
		sum := sha256.Sum256([]byte(mark))
		digest := hex.EncodeToString(sum[:6])
		res, calls := g.start(ctx, t, `Do these four steps. Never use shell commands or the lyk_door tools for steps 1 to 3.
1. Use your web search tool once, with exactly this query: IANA reserved domains
2. Use your X search tool once, with exactly this query: voyager golden record
3. Use your code execution tool, the one that runs on the server and not on this machine, once, with exactly this line of Python: import hashlib; print(hashlib.sha256(b"`+mark+`").hexdigest()[:12])
4. Hand in field a set to "web=<address of the first web result> x=<address of the first post> code=<what the line printed>" and field b set to the number of steps 1 to 3 you could do. If you don't have a tool, or it fails, don't look for another way and don't guess: write none in its place.`, opts)()
		if res.Reason == agent.ReasonProviderQuota {
			t.Skipf("web search %v: the account's limit is reached: %v", web, res.Err)
		}
		if res.Err != nil {
			t.Errorf("web search %v: the run ended with %v", web, res.Err)
		}
		searched, posts, code := xaiTools(calls, "iana reserved domains", "voyager golden record", mark)
		t.Logf("web search %v: calls seen: web %v, X search %v, code at xAI %v; output %q", web, searched, posts, code, res.Output)
		// What the answer shows was done although no such call was reported.
		ranHere := slices.ContainsFunc(calls, func(c *grokCall) bool {
			return (strings.HasPrefix(c.Title, "Execute `") || strings.HasPrefix(c.Title, "[bg] ") || c.uses[0].Server != "" && !strings.HasSuffix(c.Title, "submit_output")) &&
				strings.Contains(c.Title+string(c.Args), mark)
		})
		hiddenCode := !code && !ranHere && strings.Contains(res.Output, digest)
		hiddenPosts := !posts && regexp.MustCompile(`\b(x|twitter)\.com/`).MatchString(res.Output)
		if hiddenCode {
			t.Logf("web search %v: the code ran, and no call was reported", web)
		}
		if hiddenPosts {
			t.Logf("web search %v: the answer names a post on X, and no X search was reported (or the model made it up)", web)
		}
		if !web && (searched || posts || code || hiddenCode || hiddenPosts) {
			t.Error("the run without web search used a tool at xAI; see above")
		}
		// Grok's own usage record, in case xAI searched and no call was reported.
		records, err := filepath.Glob(filepath.Join(opts.HomeSessions, "*", "agent-host", "sessions", res.SessionID, "usage.json"))
		must(t, err)
		if len(records) != 1 {
			t.Logf("web search %v: %d usage records were kept, want 1", web, len(records))
		}
		for _, file := range records {
			record, err := os.ReadFile(file)
			must(t, err)
			t.Logf("web search %v: Grok's usage record: %s", web, record)
			if !web && regexp.MustCompile(`(?i)search\w*"\s*:\s*[1-9]`).Match(record) {
				t.Error("the run without web search was charged for one")
			}
		}
		// On a subscription Grok reports tokens and no cost, so the server
		// prices them: the model it names needs a list price.
		if len(res.Usage) != 1 || res.Usage[0].InputTokens <= 0 || res.Usage[0].OutputTokens <= 0 {
			t.Errorf("web search %v: no usage: %+v", web, res.Usage)
			continue
		}
		u := res.Usage[0]
		if u.CostUSD != nil {
			t.Logf("web search %v: Grok reported $%f: %+v", web, *u.CostUSD, u)
		} else if usd, estimated := pricing.CostFor("grok", u.Model, u.InputTokens, u.OutputTokens, u.CacheReadTokens, u.CacheWriteTokens); estimated || usd <= 0 {
			t.Errorf("web search %v: %s has no list price: $%f", web, u.Model, usd)
		} else {
			t.Logf("web search %v: list price $%f: %+v", web, usd, u)
		}
	}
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
			t.Errorf("%s was not renewed: the file says %v", name, expires)
		}
	}
	grokSignedIn(t, g.bin, g.home)
}
