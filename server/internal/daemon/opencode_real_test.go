package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	_ "unsafe" // for go:linkname

	"lykeion/server/internal/apiclient"
	"lykeion/server/pkg/agent"
)

// openRouterUpstream is where a run's meter sends OpenRouter's requests. The
// agent package offers no way to change it, as the person's key goes there.
//
//go:linkname openRouterUpstream lykeion/server/pkg/agent.openRouterUpstream
var openRouterUpstream string

// scriptedCall is a tool call the scripted model makes: the end of the tool's
// name, and its arguments.
type scriptedCall struct{ tool, args string }

// scriptedModel is an OpenAI-compatible model on 127.0.0.1 that makes calls in
// order and then says it is done. Given none, it searches the sources door and
// hands in {"a":"hello","b":1}. As OpenRouter does, it says what each answer
// cost.
func scriptedModel(t *testing.T, calls ...scriptedCall) (url string, tools func() []string) {
	t.Helper()
	if calls == nil {
		calls = []scriptedCall{{"call_tool", `{"server":"sources","tool":"search_literature","args":{"query":"metformin"}}`}, {"submit_output", `{"a":"hello","b":1}`}}
	}
	var mu sync.Mutex
	var offered []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Messages []struct{ Role string }
			Tools    []struct{ Function struct{ Name string } }
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		answered := 0 // the turn's tool results so far
		for _, m := range in.Messages {
			switch m.Role {
			case "user":
				answered = 0
			case "tool":
				answered++
			}
		}
		names := make([]string, len(in.Tools))
		for i, tool := range in.Tools {
			names[i] = tool.Function.Name
		}
		// A request with no tools, or with one, is the CLI naming its session.
		working := len(names) > 1
		if working {
			mu.Lock()
			offered = names
			mu.Unlock()
		}
		delta, finish := map[string]any{"role": "assistant", "content": "Done."}, "stop"
		if working && answered < len(calls) {
			name, args := calls[answered].tool, calls[answered].args
			if i := slices.IndexFunc(names, func(n string) bool { return strings.HasSuffix(n, name) }); i >= 0 {
				name = names[i]
			} else if slices.Contains(names, "CallMcpTool") {
				// Grok offers one tool that calls any server's.
				name, args = "CallMcpTool", fmt.Sprintf(`{"server":"lyk_door","toolName":%q,"arguments":%s}`, name, args)
			}
			finish = "tool_calls"
			delta = map[string]any{"role": "assistant", "tool_calls": []any{map[string]any{"index": 0, "id": fmt.Sprintf("call_%d", len(in.Messages)), "type": "function",
				"function": map[string]string{"name": name, "arguments": args}}}}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, choice := range []map[string]any{{"index": 0, "delta": delta}, {"index": 0, "delta": map[string]any{}, "finish_reason": finish}} {
			b, _ := json.Marshal(map[string]any{"id": "c", "object": "chat.completion.chunk", "model": "scripted", "choices": []any{choice},
				"usage": map[string]any{"prompt_tokens": 10, "completion_tokens": 5, "total_tokens": 15, "cost": 0.25}})
			fmt.Fprintf(w, "data: %s\n\n", b)
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)
	return srv.URL, func() []string { mu.Lock(); defer mu.Unlock(); return offered }
}

// The installed OpenCode, never used in this home, passes its preflight with
// an OpenRouter key set, reports OpenRouter's models, and runs a sandboxed
// study turn whose door calls stay inside the fence, a second one, and one on
// an OpenRouter model that records what the calls really cost. The model is a
// local script and the key is fake, so it needs no account and spends nothing.
func TestRealOpenCodeStudy(t *testing.T) {
	if os.Getenv("LYK_REAL_OPENCODE") != "1" {
		t.Skip("set LYK_REAL_OPENCODE=1 to run the installed OpenCode against a scripted local model")
	}
	bin, err := exec.LookPath("opencode")
	must(t, err)
	model, offered := scriptedModel(t)
	// Not under /tmp, which Linux's sandbox replaces with an empty one, nor in
	// the account's own home, which a run with another HOME may not overlap.
	home, err := os.MkdirTemp("/var/tmp", "lyk-opencode-")
	must(t, err)
	t.Cleanup(func() { os.RemoveAll(home) })
	// Where OpenCode's installer puts it: a sandbox reads the home it is given
	// and the system's folders, not wherever PATH found this copy.
	installed := filepath.Join(home, ".opencode", "bin", "opencode")
	must(t, os.MkdirAll(filepath.Dir(installed), 0o700))
	bin, err = filepath.EvalSymlinks(bin)
	must(t, err)
	if out, err := exec.Command("cp", bin, installed).CombinedOutput(); err != nil {
		t.Fatalf("install OpenCode: %v\n%s", err, out)
	}
	bin = installed
	relay := filepath.Join(home, "bin", "lyk")
	if out, err := exec.Command("go", "build", "-o", relay, "lykeion/server/cmd/lyk").CombinedOutput(); err != nil {
		t.Fatalf("build lyk: %v\n%s", err, out)
	}
	t.Setenv("HOME", home)
	t.Setenv("OPENROUTER_API_KEY", "sk-or-fake")
	config := filepath.Join(home, ".config", "opencode")
	must(t, os.MkdirAll(config, 0o700))
	b, err := json.Marshal(map[string]any{"model": "local/scripted", "small_model": "local/scripted", "provider": map[string]any{"local": map[string]any{
		"npm": "@ai-sdk/openai-compatible", "name": "Local", "options": map[string]string{"baseURL": model, "apiKey": "x"},
		"models": map[string]any{"scripted": map[string]any{"name": "Scripted", "tool_call": true,
			"limit": map[string]int{"context": 100000, "output": 1000}, "cost": map[string]int{"input": 1000, "output": 2000}}}}}})
	must(t, err)
	must(t, os.WriteFile(filepath.Join(config, "opencode.json"), b, 0o600))
	l := newLykeion(t)
	state := filepath.Join(home, ".lyk")
	must(t, os.MkdirAll(state, 0o700))
	d := &daemon{cfg: Config{Home: state, StateDir: filepath.Join(state, "state"), Server: l.URL, Harnesses: map[string]string{"opencode": bin}, NewBackend: agent.New}, api: &apiclient.Client{Server: l.URL}}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	if reason, detail := d.preflight(ctx, "opencode"); reason != "" {
		t.Fatalf("preflight failed: %s: %s", reason, detail)
	}
	routed, routerModel := 0, ""
	for _, m := range d.models["opencode"] {
		if strings.HasPrefix(m.Value, "openrouter/") {
			routed++
			routerModel = m.Value
		}
	}
	t.Logf("%d models, %d through OpenRouter", len(d.models["opencode"]), routed)
	if routed == 0 {
		t.Fatal("no OpenRouter model reported")
	}

	run := t.TempDir()
	path, err := runPath()
	must(t, err)
	private, err := d.privatePaths()
	must(t, err)
	var messages []agent.Message
	opts := agent.ExecOptions{Dir: run, CacheDir: d.runCacheDir(""), Env: []string{"PATH=" + path}, OutputSchema: resumeSchema, RelayBin: relay, Model: "local/scripted",
		OnMessage: func(m agent.Message) error { messages = append(messages, m); return nil }}
	opts.Sandbox = d.cliSandbox(run, nil, false)
	door := &Door{Server: l.URL, Sources: d.sourcesURL(), RunToken: "ltk_run", CallToken: "ltk_call", Harness: "opencode",
		PrivatePaths: private, PrivateRoots: []string{state}, Submit: resumeSchema, Child: func() agent.ExecOptions { return opts }}
	must(t, door.Start())
	defer door.Close()
	opts.DoorURL, opts.DoorToken, opts.Submitted = door.URL, door.Token, door.Submitted
	backend, err := agent.New("opencode", bin)
	must(t, err)
	upstream := openRouterUpstream
	t.Cleanup(func() { openRouterUpstream = upstream })
	openRouterUpstream = model
	for _, turn := range []string{"first", "resumed", "OpenRouter"} {
		messages = nil
		metered := turn == "OpenRouter"
		if metered {
			// The meter is reached past the person's web proxy, dead here. Were a
			// request to miss the meter, the proxy keeps it from OpenRouter.
			opts.Model, opts.Resume, opts.ClaudeBaseline = routerModel, "", nil
			for _, k := range []string{"HTTP_PROXY", "http_proxy", "HTTPS_PROXY", "https_proxy", "ALL_PROXY"} {
				opts.Env = append(opts.Env, k+"=http://127.0.0.1:1")
			}
		}
		sess, err := backend.Execute(ctx, "Search the literature for metformin, then hand in.", opts)
		must(t, err)
		res := <-sess.Done
		doorCalls := 0
		for _, m := range messages {
			if m.Type == "tool_use" && m.Server == "lyk_door" {
				doorCalls++
			}
			if breach, what := agent.FencedRun("opencode", m, opts); breach {
				t.Errorf("%s turn: fence breach: %s", turn, what)
			}
		}
		if res.Err != nil {
			t.Fatalf("%s turn failed: %v (tools offered: %v)", turn, res.Err, offered())
		}
		if doorCalls != 2 || res.Output != `{"a":"hello","b":1}` {
			t.Fatalf("%s turn: %d door calls, output %q (tools offered: %v)", turn, doorCalls, res.Output, offered())
		}
		// The scripted model asked $0.25 for each of the turn's three requests.
		if metered {
			if len(res.Usage) != 1 || res.Usage[0].CostUSD == nil || *res.Usage[0].CostUSD != 0.75 || res.Usage[0].InputTokens != 30 || res.Usage[0].OutputTokens != 15 || res.Usage[0].Model != routerModel {
				t.Errorf("%s turn's usage is not three requests at $0.25: %+v", turn, res.Usage)
			}
			break
		}
		// OpenCode prices the turn itself: three requests at $0.02, and a
		// resumed session is charged only for its new ones.
		if len(res.Usage) != 1 || res.Usage[0].CostUSD == nil || math.Abs(*res.Usage[0].CostUSD-0.06) > 1e-9 {
			t.Errorf("%s turn's usage is not $0.06: %+v", turn, res.Usage)
		}
		if opts.Resume, opts.ClaudeBaseline = res.SessionID, res.ClaudeSnapshot; opts.Resume == "" {
			t.Fatal("the turn named no session")
		}
	}
}
