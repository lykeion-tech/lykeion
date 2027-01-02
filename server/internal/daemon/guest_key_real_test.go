package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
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

	"github.com/google/uuid"
	"lykeion/server/internal/apikeys"
	"lykeion/server/pkg/agent"
)

// realGuest runs a colleague's turns on an installed CLI, as runAgentRun does:
// in the guest sandbox, on a pass-through opened for each turn.
type realGuest struct {
	d              *daemon
	harness, guest string
	run            string
	provider       agent.KeyUpstream
	key            string
}

func newRealGuest(t *testing.T, harness string) *realGuest {
	t.Helper()
	if runtime.GOOS != "linux" || os.Getenv("LYK_REAL_CLI") != "1" {
		t.Skip("set LYK_REAL_CLI=1 on Linux to run installed CLIs as a colleague")
	}
	bin, err := exec.LookPath(harness)
	if err != nil {
		t.Skip(harness + " not installed")
	}
	base, err := os.UserHomeDir()
	must(t, err)
	// Not under /tmp, which Linux's sandbox replaces with an empty one.
	root, err := os.MkdirTemp(base, ".lyk-guest-")
	must(t, err)
	t.Cleanup(func() { os.RemoveAll(root) })
	g := &realGuest{harness: harness, guest: uuid.NewString(), run: filepath.Join(root, "home", "run"),
		d: &daemon{cfg: Config{Home: filepath.Join(root, "home"), StateDir: filepath.Join(root, "state"), Harnesses: map[string]string{harness: bin}}}}
	must(t, os.MkdirAll(g.run, 0o700))
	must(t, os.MkdirAll(g.d.cfg.StateDir, 0o700))
	return g
}

// turn runs one prompt, and with runs while its pass-through is still open.
func (g *realGuest) turn(t *testing.T, prompt string, set func(*agent.ExecOptions), with func(agent.ExecOptions)) (agent.Result, string) {
	t.Helper()
	config := guestKeyHome(g.d.cfg.StateDir, g.guest, g.harness, g.key)
	if agent.IsACP(g.harness) {
		config = guestACPHome(g.d.cfg.StateDir, g.guest, filepath.Base(g.run), g.harness)
		os.RemoveAll(filepath.Dir(config))
		defer os.RemoveAll(filepath.Dir(config))
	}
	proxy, err := agent.StartKeyProxy(g.provider, func() string { return g.key })
	must(t, err)
	defer proxy.Close()
	must(t, agent.PrepareGuestHome(g.harness, agent.AccountHome(g.harness), config, proxy.URL(), proxy.Key()))
	var text strings.Builder
	opts := agent.ExecOptions{Guest: true, Dir: g.run, ConfigHome: config, CacheDir: g.d.runCacheDir(g.guest), HomeSessions: g.d.homeSessions(g.harness, g.guest),
		ModelURL: proxy.URL(), ModelKey: proxy.Key(), Sandbox: g.d.cliSandbox(g.run, nil, false, g.guest),
		OnMessage: func(m agent.Message) error {
			if m.Type == "text" {
				text.Write(m.Content)
			}
			return nil
		}}
	if set != nil {
		set(&opts)
	}
	backend, err := agent.New(g.harness, g.d.cfg.Harnesses[g.harness])
	must(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	session, err := backend.Execute(ctx, prompt, opts)
	must(t, err)
	res := <-session.Done
	proxy.Explain(&res)
	if with != nil {
		with(opts)
	}
	return res, text.String()
}

// clean fails when the key is in a file a run left.
func (g *realGuest) clean(t *testing.T) {
	t.Helper()
	exposed, err := guestCredentialExposure([]string{filepath.Dir(g.d.cfg.Home)}, []string{g.key})
	must(t, err)
	if len(exposed) > 0 {
		t.Errorf("the key is in %v", exposed)
	}
}

var guestMarker = regexp.MustCompile(`guest-memory-[0-9a-f-]{36}`)

// standIn is a provider that answers every model call with the marker it finds
// in the conversation, or refuses them as the real ones do.
type standIn struct {
	*httptest.Server
	mu     sync.Mutex
	calls  []string // "POST /v1/messages key"
	bodies strings.Builder
	refuse int // the HTTP status to refuse with; 0 answers
}

func newStandIn(t *testing.T) *standIn {
	s := &standIn{}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(s.Close)
	return s
}

func (s *standIn) serve(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	s.mu.Lock()
	defer s.mu.Unlock()
	route := r.Method + " " + r.URL.Path
	s.calls = append(s.calls, route+" "+r.Header.Get("X-Api-Key")+strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	s.bodies.Write(b)
	answer := "ok"
	if m := guestMarker.Find(b); m != nil {
		answer = string(m)
	}
	w.Header().Set("Content-Type", "application/json")
	messages := strings.HasSuffix(r.URL.Path, "/messages")
	if s.refuse != 0 {
		w.WriteHeader(s.refuse)
		if messages {
			fmt.Fprint(w, `{"type":"error","error":{"type":"invalid_request_error","message":"Your credit balance is too low to access the Anthropic API. Please go to Plans & Billing to upgrade or purchase credits."}}`)
		} else {
			fmt.Fprint(w, `{"error":{"message":"You exceeded your current quota, please check your plan and billing details.","type":"insufficient_quota","param":null,"code":"insufficient_quota"}}`)
		}
		return
	}
	var ask struct {
		Model  string `json:"model"`
		Stream bool   `json:"stream"`
	}
	_ = json.Unmarshal(b, &ask)
	event := func(v map[string]any) {
		data, _ := json.Marshal(v)
		if kind, ok := v["type"].(string); ok {
			fmt.Fprintf(w, "event: %s\n", kind)
		}
		fmt.Fprintf(w, "data: %s\n\n", data)
	}
	if ask.Stream {
		w.Header().Set("Content-Type", "text/event-stream")
	}
	type obj = map[string]any
	switch {
	case r.Method == "GET":
		fmt.Fprint(w, `{"object":"list","data":[{"id":"fixture/model","object":"model"}]}`)
	case strings.HasSuffix(route, "count_tokens"):
		fmt.Fprint(w, `{"input_tokens":9}`)
	case messages:
		whole := obj{"id": "msg_1", "type": "message", "role": "assistant", "model": ask.Model, "content": []obj{{"type": "text", "text": answer}}, "stop_reason": "end_turn", "stop_sequence": nil, "usage": obj{"input_tokens": 9, "output_tokens": 3}}
		if !ask.Stream {
			json.NewEncoder(w).Encode(whole)
			return
		}
		whole["content"], whole["stop_reason"] = []obj{}, nil
		event(obj{"type": "message_start", "message": whole})
		event(obj{"type": "content_block_start", "index": 0, "content_block": obj{"type": "text", "text": ""}})
		event(obj{"type": "content_block_delta", "index": 0, "delta": obj{"type": "text_delta", "text": answer}})
		event(obj{"type": "content_block_stop", "index": 0})
		event(obj{"type": "message_delta", "delta": obj{"stop_reason": "end_turn", "stop_sequence": nil}, "usage": obj{"output_tokens": 3}})
		event(obj{"type": "message_stop"})
	case strings.HasSuffix(route, "/responses"):
		item := obj{"id": "msg_1", "type": "message", "role": "assistant", "status": "completed", "content": []obj{{"type": "output_text", "text": answer, "annotations": []obj{}}}}
		whole := obj{"id": "resp_1", "object": "response", "status": "completed", "model": ask.Model, "output": []obj{item}, "usage": obj{"input_tokens": 9, "input_tokens_details": obj{"cached_tokens": 0}, "output_tokens": 3, "output_tokens_details": obj{"reasoning_tokens": 0}, "total_tokens": 12}}
		if !ask.Stream {
			json.NewEncoder(w).Encode(whole)
			return
		}
		event(obj{"type": "response.created", "response": obj{"id": "resp_1", "object": "response", "status": "in_progress", "model": ask.Model, "output": []obj{}}})
		event(obj{"type": "response.output_item.added", "output_index": 0, "item": obj{"id": "msg_1", "type": "message", "role": "assistant", "status": "in_progress", "content": []obj{}}})
		event(obj{"type": "response.output_text.delta", "item_id": "msg_1", "output_index": 0, "content_index": 0, "delta": answer})
		event(obj{"type": "response.output_item.done", "output_index": 0, "item": item})
		event(obj{"type": "response.completed", "response": whole})
	case strings.HasSuffix(route, "/chat/completions"):
		usage := obj{"prompt_tokens": 9, "completion_tokens": 3, "total_tokens": 12}
		if !ask.Stream {
			json.NewEncoder(w).Encode(obj{"id": "c1", "object": "chat.completion", "model": ask.Model, "choices": []obj{{"index": 0, "message": obj{"role": "assistant", "content": answer}, "finish_reason": "stop"}}, "usage": usage})
			return
		}
		event(obj{"id": "c1", "object": "chat.completion.chunk", "model": ask.Model, "choices": []obj{{"index": 0, "delta": obj{"role": "assistant", "content": answer}, "finish_reason": nil}}})
		event(obj{"id": "c1", "object": "chat.completion.chunk", "model": ask.Model, "choices": []obj{{"index": 0, "delta": obj{}, "finish_reason": "stop"}}, "usage": usage})
		fmt.Fprint(w, "data: [DONE]\n\n")
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// Each CLI's model calls reach the provider with the saved key, on the routes
// it may call, and the run knows only its own key. A later run goes on with the
// session through another pass-through, and a refused or spent key says so.
func TestRealGuestReachesItsPassThrough(t *testing.T) {
	for _, tc := range []struct{ name, harness, provider, env, key string }{
		{"claude", "claude", "", "", guestKeys["claude"]},
		{"codex", "codex", "", "", guestKeys["codex"]},
		{"hermes on OpenAI", "hermes", "openai-api", "OPENAI_API_KEY", "sk-proj-hermes-fixture-0000000000"},
		{"hermes on OpenRouter", "hermes", "openrouter", "OPENROUTER_API_KEY", "sk-or-v1-hermes-fixture-0000000000"},
		{"hermes on DeepSeek", "hermes", "deepseek", "DEEPSEEK_API_KEY", "sk-hermes-fixture-0000000000000000"},
		{"hermes on Anthropic", "hermes", "anthropic", "ANTHROPIC_API_KEY", "sk-ant-api03-hermes-fixture-00000000"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := newRealGuest(t, tc.harness)
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			must(t, apikeys.Set("anthropic", guestKeys["claude"]))
			must(t, apikeys.Set("openai", guestKeys["codex"]))
			if tc.harness == "hermes" {
				setup := agent.AccountHome("hermes")
				for name, text := range map[string]string{"config.yaml": "model: {provider: " + tc.provider + ", default: fixture/model}\n", ".env": tc.env + "=" + tc.key + "\n"} {
					path := filepath.Join(setup, name)
					if b, err := os.ReadFile(path); err == nil && !strings.Contains(string(b), "fixture") {
						t.Skip("this machine has a Hermes setup of its own")
					}
					must(t, os.WriteFile(path, []byte(text), 0o600))
					t.Cleanup(func() { os.Remove(path) })
				}
			}
			var err error
			g.provider, g.key, err = g.d.guestKey(tc.harness)
			must(t, err)
			if g.key != tc.key {
				t.Fatal("another key")
			}
			provider := newStandIn(t)
			_, path, _ := strings.Cut(strings.TrimPrefix(g.provider.Base, "https://"), "/")
			if path != "" {
				path = "/" + path
			}
			g.provider.Base = provider.URL + path

			marker := "guest-memory-" + uuid.NewString()
			first, said := g.turn(t, "Remember this marker: "+marker+". Use no tools.", nil, nil)
			if first.Err != nil || first.SessionID == "" || !strings.Contains(said, marker) {
				t.Fatalf("first turn: %+v, said %q; calls %q", first, said, provider.calls)
			}
			second, said := g.turn(t, "What marker did I ask you to remember? Use no tools.", func(o *agent.ExecOptions) { o.Resume = first.SessionID }, nil)
			if second.Err != nil || !strings.Contains(said, marker) {
				t.Fatalf("resumed turn: %+v, said %q; calls %q", second, said, provider.calls)
			}
			for _, call := range provider.calls {
				method, rest, _ := strings.Cut(call, " ")
				route, key, _ := strings.Cut(rest, " ")
				if route = strings.TrimPrefix(route, path); !slices.Contains(g.provider.Routes, method+" "+route) || key != tc.key {
					t.Errorf("the provider got %s with key %q", method+" "+route, key)
				}
			}
			if strings.Contains(provider.bodies.String(), "sk-lyk-") || strings.Contains(provider.bodies.String(), tc.key) {
				t.Error("a model call's body holds a key")
			}
			for status, want := range map[int]string{http.StatusUnauthorized: agent.ReasonSignIn, http.StatusTooManyRequests: agent.ReasonProviderQuota} {
				if status == http.StatusTooManyRequests && g.provider.XAPIKey {
					status = http.StatusBadRequest // how Anthropic refuses an account without credit
				}
				provider.refuse, provider.calls = status, nil
				res, said := g.turn(t, "Say ok. Use no tools.", nil, nil)
				if res.Err == nil {
					t.Errorf("HTTP %d: the run succeeded, saying %q", status, said)
					continue
				}
				r := Report{}
				failResult(&r, tc.harness, res)
				t.Logf("HTTP %d: %d calls, reason %q, error %q, text %q", status, len(provider.calls), r.FailureReason, r.Error, said)
				if r.FailureReason != want {
					t.Errorf("HTTP %d: reason %q, want %q", status, r.FailureReason, want)
				}
			}
			g.clean(t)
		})
	}
}

// The same with the provider itself, on the keys this machine has: a colleague
// resumes a conversation, hands in an answer and, on Claude Code, names a step.
func TestRealGuestOnAPIKey(t *testing.T) {
	for _, harness := range []string{"claude", "codex", "hermes"} {
		t.Run(harness, func(t *testing.T) {
			g := newRealGuest(t, harness)
			var err error
			if g.provider, g.key, err = g.d.guestKey(harness); err != nil {
				t.Skip(err)
			}
			marker := "guest-memory-" + uuid.NewString()
			first, _ := g.turn(t, "Remember this marker: "+marker+". Use no tools. Reply only with ok.", nil, nil)
			if first.Err != nil || first.SessionID == "" {
				t.Fatalf("first turn: %+v", first)
			}
			second, said := g.turn(t, "What marker did I ask you to remember? Use no tools. Reply only with that marker.", func(o *agent.ExecOptions) { o.Resume = first.SessionID }, nil)
			if second.Err != nil || !strings.Contains(said, marker) {
				t.Fatalf("resumed turn lost the marker: %+v, %q", second, said)
			}
			if agent.SessionReachable(harness, first.SessionID, agent.AccountHome(harness)) {
				t.Error("the colleague's session is among the owner's")
			}
			if !agent.IsACP(harness) {
				handed, _ := g.turn(t, `Set "a" to the word done and "b" to 7.`, func(o *agent.ExecOptions) { o.OutputSchema = resumeSchema }, func(o agent.ExecOptions) {
					if harness != "claude" {
						return
					}
					c := claimed{}
					c.AgentRun.Harness, c.AgentRun.ResponsibleUserID = harness, uuid.MustParse(g.guest)
					n, err := g.d.openToolNamer(t.Context(), c, o)
					must(t, err)
					answer, err := n.Ask(t.Context(), "Do not use tools. Reply only: 1. Inspect process isolation")
					if end := n.Close(); err != nil || end.Err != nil && !errors.Is(end.Err, context.Canceled) || !strings.Contains(answer, "Inspect process isolation") {
						t.Errorf("naming a step: %q, %v, %v", answer, err, end.Err)
					}
				})
				var got struct {
					A string
					B int
				}
				if handed.Err != nil || json.Unmarshal([]byte(handed.Output), &got) != nil || got.A != "done" || got.B != 7 {
					t.Errorf("hand-in: %q, %v", handed.Output, handed.Err)
				}
			}
			g.clean(t)
		})
	}
}
