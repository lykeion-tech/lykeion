//go:build unix

package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"lykeion/server/internal/testutil"
)

type acpRecord struct {
	Argv             []string        `json:"argv"`
	OpenRouter       string          `json:"openrouter"`
	OpenCodeConfig   string          `json:"opencode_config"`
	NoProxy          string          `json:"no_proxy"`
	NoProxyUpper     string          `json:"no_proxy_upper"`
	HermesHome       string          `json:"hermes_home"`
	HermesRuntimeDir string          `json:"hermes_runtime_dir"`
	HermesConfig     string          `json:"hermes_config"`
	HermesInstallDir string          `json:"hermes_install_state"`
	ID               json.RawMessage `json:"id"`
	Method           string          `json:"method"`
	Params           json.RawMessage `json:"params"`
	Result           json.RawMessage `json:"result"`

	// Grok is the GROK_ variables and HOME a Grok run started with, GrokFiles
	// what its home already held, and GrokAuth the auth.json there.
	Grok      map[string]string `json:"grok"`
	GrokFiles []string          `json:"grok_files"`
	GrokAuth  string            `json:"grok_auth"`
}

func acpFixtureProvider(key, scenario string) ACP {
	p, _ := ProviderByKey(key)
	p.Args = []string{"--acp-fixture", scenario}
	return ACP{Provider: p, Bin: os.Args[0]}
}

func acpOptions(t *testing.T) (ExecOptions, string) {
	out := filepath.Join(t.TempDir(), "fixture.jsonl")
	return ExecOptions{Sandbox: testSandbox, Dir: t.TempDir(), Env: []string{"ACP_FIXTURE_OUT=" + out},
		DoorURL: "http://127.0.0.1:1/mcp", DoorToken: "door-secret", RelayBin: "/opt/lyk/bin/lyk"}, out
}

func runACPFixture(t *testing.T, key, scenario string, o ExecOptions) ([]Message, Result) {
	t.Helper()
	s, err := acpFixtureProvider(key, scenario).Execute(t.Context(), "do the thing", o)
	if err != nil {
		t.Fatal(err)
	}
	return collectWithin(t, s, 10*time.Second)
}

func acpRecords(t *testing.T, out string) []acpRecord {
	t.Helper()
	f, err := os.Open(out)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var rs []acpRecord
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		var r acpRecord
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
			t.Fatalf("record %s: %v", sc.Bytes(), err)
		}
		rs = append(rs, r)
	}
	return rs
}

func acpFind(rs []acpRecord, method string) []acpRecord {
	var found []acpRecord
	for _, r := range rs {
		if r.Method == method {
			found = append(found, r)
		}
	}
	return found
}

func acpArgv(rs []acpRecord) []string {
	var argv []string
	for _, r := range rs {
		if r.Argv != nil {
			argv = r.Argv
		}
	}
	return argv
}

func TestACPOnlyDoorMCP(t *testing.T) {
	type server struct {
		Type, Name, URL, Command string
		Args                     []string
		Headers, Env             []struct{ Name, Value string }
	}
	for _, scenario := range []string{"http-mcp", "stdio-mcp"} {
		o, out := acpOptions(t)
		_, res := runACPFixture(t, "opencode", scenario, o)
		if res.Err != nil {
			t.Fatalf("%s: %v", scenario, res.Err)
		}
		rs := acpRecords(t, out)
		var params struct{ MCPServers []server }
		json.Unmarshal(acpFind(rs, "session/new")[0].Params, &params)
		if len(params.MCPServers) != 1 || params.MCPServers[0].Name != "lyk_door" {
			t.Fatalf("%s: mcpServers %+v", scenario, params.MCPServers)
		}
		s := params.MCPServers[0]
		if slices.ContainsFunc(acpArgv(rs), func(a string) bool { return strings.Contains(a, "door-secret") }) {
			t.Fatalf("%s: token in argv", scenario)
		}
		switch scenario {
		case "http-mcp":
			if s.Type != "http" || s.URL != o.DoorURL || len(s.Headers) != 1 || s.Headers[0].Name != "Authorization" || s.Headers[0].Value != "Bearer door-secret" {
				t.Fatalf("http door %+v", s)
			}
		case "stdio-mcp":
			env := map[string]string{}
			for _, e := range s.Env {
				env[e.Name] = e.Value
			}
			if s.Command != o.RelayBin || !slices.Equal(s.Args, []string{"door-relay"}) || env["LYK_DOOR_TOKEN"] != "door-secret" || env["LYK_DOOR_URL"] != o.DoorURL {
				t.Fatalf("stdio door %+v", s)
			}
		}
	}
}

func TestACPNormalizesUpdates(t *testing.T) {
	o, out := acpOptions(t)
	ms, res := runACPFixture(t, "opencode", "ok", o)
	if res.Err != nil {
		t.Fatal(res.Err)
	}
	var types []string
	for _, m := range ms {
		types = append(types, m.Type)
		if m.Type == "tool_use" {
			var c struct{ Kind, Title, ToolCallID string }
			if json.Unmarshal(m.Content, &c) != nil || c.Kind != "read" || c.Title != "Read notes.md" || c.ToolCallID != "t1" {
				t.Fatalf("tool_use content %s", m.Content)
			}
		}
	}
	if !slices.Equal(types, []string{"text", "thinking", "tool_use", "tool_result"}) {
		t.Fatalf("messages %v", types)
	}
	if res.SessionID != "s-new" || res.Model != "m1" || res.Output != "hello" {
		t.Fatalf("result %+v", res)
	}
	if len(res.Usage) != 1 || res.Usage[0].InputTokens != 10 || res.Usage[0].OutputTokens != 5 || res.Usage[0].CostUSD == nil || *res.Usage[0].CostUSD != 0.25 {
		t.Fatalf("usage %+v", res.Usage)
	}
	var init struct {
		ClientCapabilities struct {
			FS       map[string]bool
			Terminal bool
		}
		ClientInfo struct{ Name, Version string }
	}
	json.Unmarshal(acpFind(acpRecords(t, out), "initialize")[0].Params, &init)
	if init.ClientCapabilities.FS["readTextFile"] || init.ClientCapabilities.FS["writeTextFile"] || init.ClientCapabilities.Terminal {
		t.Fatalf("client capabilities %+v", init)
	}
	// ACP's Implementation requires both; Hermes refuses initialize without a version.
	if init.ClientInfo.Name != "lykeion" || init.ClientInfo.Version == "" {
		t.Fatalf("client info %+v", init.ClientInfo)
	}
}

// OpenCode's cost is the session's running total: a run is charged only for
// what its reports add, whether or not the count restarts, and hands on the
// last total.
func TestACPResumedCost(t *testing.T) {
	for _, c := range []struct {
		resume, baseline, costs string
		want, total             float64
	}{
		{"", "", ">1.25", 1.25, 1.25},
		{"", `{"cost_usd":1}`, ">1.25", 1.25, 1.25}, // a fresh session has no earlier cost
		{"", "", ">0.25,0.5,1.25", 1.25, 1.25},
		{"s1", `{"cost_usd":1}`, ">1.25", 0.25, 1.25},
		{"s1", `{"cost_usd":1}`, ">1,1.25,1.5", 0.5, 1.5},
		{"s1", `{"cost_usd":1.25}`, ">1.25", 0, 1.25},
		{"s1", `{"cost_usd":-9}`, ">1.25", 1.25, 1.25},
		{"s1", "", ">1.25", 1.25, 1.25},
		{"s1", "not json", ">1.25", 1.25, 1.25},
		// The count restarted: at the start, whatever it then reached, or
		// between two reports.
		{"s1", `{"cost_usd":9}`, ">1.25", 1.25, 1.25},
		{"s1", `{"cost_usd":1}`, ">0.25,1.25", 1.25, 1.25},
		{"s1", `{"cost_usd":1}`, ">0,1.25", 1.25, 1.25},
		{"s1", `{"cost_usd":1}`, ">1.5,0.25,1.25", 1.75, 1.25},
		{"s1", `{"cost_usd":1}`, ">1.5,0", 0.5, 0},
		// What loading reports was spent before; a lower total is a restart.
		{"s1", `{"cost_usd":1}`, "1>1.25", 0.25, 1.25},
		{"s1", `{"cost_usd":1}`, "0>1.25", 1.25, 1.25},
		{"s1", `{"cost_usd":1}`, "1.125>1.25", 0.25, 1.25}, // spent by no known run
	} {
		o, _ := acpOptions(t)
		o.Resume, o.ClaudeBaseline = c.resume, []byte(c.baseline)
		_, res := runACPFixture(t, "opencode", "costs:"+c.costs, o)
		if res.Err != nil || len(res.Usage) != 1 || res.Usage[0].CostUSD == nil || *res.Usage[0].CostUSD != c.want || string(res.ClaudeSnapshot) != fmt.Sprintf(`{"cost_usd":%v}`, c.total) {
			t.Errorf("%+v: %+v, baseline %s", c, res, res.ClaudeSnapshot)
			if len(res.Usage) == 1 && res.Usage[0].CostUSD != nil {
				t.Errorf("charged %v", *res.Usage[0].CostUSD)
			}
		}
	}
	// A run whose CLI reported no cost keeps the baseline it was given.
	for _, costs := range []string{">", "1>", "0>"} {
		o, _ := acpOptions(t)
		o.Resume, o.ClaudeBaseline = "s1", []byte(`{"cost_usd":1}`)
		if _, res := runACPFixture(t, "opencode", "costs:"+costs, o); string(res.ClaudeSnapshot) != `{"cost_usd":1}` || len(res.Usage) != 0 {
			t.Errorf("%s: %+v, baseline %s", costs, res, res.ClaudeSnapshot)
		}
	}
}

// Only a CLI whose source shows a running total has earlier cost subtracted.
func TestACPCostChargedAsReported(t *testing.T) {
	for _, p := range Providers {
		if p.SessionCost != (p.Key == "opencode") {
			t.Errorf("%s: SessionCost %v", p.Key, p.SessionCost)
		}
	}
	o, _ := acpOptions(t)
	o.Resume, o.ClaudeBaseline = "s1", []byte(`{"cost_usd":1}`)
	_, res := runACPFixture(t, "qwen", "costs:1>0.25,1.25", o)
	if res.Err != nil || len(res.Usage) != 1 || res.Usage[0].CostUSD == nil || *res.Usage[0].CostUSD != 1.25 {
		t.Errorf("%+v", res)
	}
}

func TestACPResumeRefused(t *testing.T) {
	for _, scenario := range []string{"noload", "badload"} {
		o, _ := acpOptions(t)
		o.Resume = "s1"
		_, res := runACPFixture(t, "opencode", scenario, o)
		if !res.ResumeRefused {
			t.Fatalf("%s: %+v", scenario, res)
		}
	}
	// An accepted load replays history, which is not this run's output.
	o, out := acpOptions(t)
	o.Resume = "s1"
	ms, res := runACPFixture(t, "opencode", "stdio-mcp", o)
	if res.Err != nil || res.ResumeRefused || res.SessionID != "s1" || len(ms) != 0 {
		t.Fatalf("load: %+v %v", res, ms)
	}
	if len(acpFind(acpRecords(t, out), "session/new")) != 0 {
		t.Fatal("a resumed run opened a new session")
	}
}

// Consecutive chunks of one kind are one message; a tool call or the turn's
// end closes it.
func TestACPJoinsChunks(t *testing.T) {
	o, _ := acpOptions(t)
	ms, res := runACPFixture(t, "opencode", "chunks", o)
	if res.Err != nil {
		t.Fatal(res.Err)
	}
	var got []string
	for _, m := range ms {
		var text string
		json.Unmarshal(m.Content, &text)
		got = append(got, m.Type+":"+text)
	}
	if !slices.Equal(got, []string{"text:hello", "thinking:ab", "text:x", "tool_use:", "text:y"}) {
		t.Fatalf("messages %q", got)
	}
	if res.Output != "helloxy" {
		t.Fatalf("output %q", res.Output)
	}
}

// A call announced pending is judged by its permission request: refused and
// failed unrun, it is no tool_use for the fence; started anyway, it is.
func TestACPPendingCallJudgedWhenItRuns(t *testing.T) {
	for scenario, want := range map[string][]string{"pending-refused": nil, "pending-runs": {"tool_use", "tool_result"}} {
		o, _ := acpOptions(t)
		ms, res := runACPFixture(t, "opencode", scenario, o)
		if res.Err != nil {
			t.Fatal(res.Err)
		}
		var types []string
		for _, m := range ms {
			types = append(types, m.Type)
			if m.Type == "tool_use" {
				if b, _ := FencedRun("opencode", m, ExecOptions{}); !b {
					t.Errorf("%s: fetch not a breach", scenario)
				}
			}
		}
		if !slices.Equal(types, want) {
			t.Errorf("%s: messages %v", scenario, types)
		}
	}
}

// Grok reports a call before it says what it is or how it stands, so a call is
// judged once it runs, or when its turn ends.
func TestGrokLateStatus(t *testing.T) {
	for _, c := range []struct {
		key, scenario string
		want          []string
		door, breach  bool
	}{
		{"grok", "door", []string{"tool_use", "tool_result", "text"}, true, false},
		{"grok", "other", []string{"tool_use", "tool_result", "text"}, false, true},
		{"grok", "hook-refused", []string{"text"}, false, false},
		{"grok", "silent", []string{"text", "tool_use"}, false, true},
		{"grok", "dies", []string{"text", "tool_use"}, false, true},
		{"grok", "rejected", []string{"text"}, false, false},
		{"grok", "rejected-silent", []string{"text"}, false, false},
		{"opencode", "silent", []string{"tool_use", "tool_use", "text"}, false, true}, // at once, then again by its title
	} {
		o, _ := acpOptions(t)
		ms, res := runACPFixture(t, c.key, "late-status:"+c.scenario, o)
		if (res.Err != nil) != (c.scenario == "dies") {
			t.Fatalf("%s %s: %v", c.key, c.scenario, res.Err)
		}
		var types []string
		for _, m := range ms {
			types = append(types, m.Type)
			if m.Type != "tool_use" {
				continue
			}
			b, _ := FencedRun(c.key, m, ExecOptions{})
			if b != c.breach || (m.Server == doorServer) != c.door {
				t.Errorf("%s %s: breach=%v server=%q for %s", c.key, c.scenario, b, m.Server, m.Content)
			}
		}
		if !slices.Equal(types, c.want) {
			t.Errorf("%s %s: messages %v, want %v", c.key, c.scenario, types, c.want)
		}
	}
}

// A call Grok only announced, with its raw name, never ran as far as anyone
// knows: however the turn ends, it is no breach. One it reports completed is.
func TestGrokAnnouncedCall(t *testing.T) {
	for _, c := range []struct {
		last string
		want []string
	}{
		{"steered", []string{"text", "text"}},
		{"stopped", []string{"text"}},
		{"dies", []string{"text"}},
		{"failed", []string{"text"}},
		{"completed", []string{"tool_use", "tool_result", "text"}},
	} {
		o, _ := acpOptions(t)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		if c.last == "steered" {
			input := make(chan string, 1)
			input <- "also check this"
			o.Input = input
		}
		var types []string
		o.OnMessage = func(m Message) error {
			types = append(types, m.Type)
			if c.last == "stopped" {
				cancel()
			}
			if m.Type == "tool_use" {
				if b, _ := FencedRun("grok", m, ExecOptions{}); !b {
					t.Errorf("%s: no breach for %s", c.last, m.Content)
				}
			}
			return nil
		}
		s, err := acpFixtureProvider("grok", "late-status:announced-"+c.last).Execute(ctx, "do the thing", o)
		if err != nil {
			t.Fatal(err)
		}
		_, res := collectWithin(t, s, 10*time.Second)
		if (res.Err != nil) != (c.last == "stopped" || c.last == "dies") {
			t.Errorf("%s: %v", c.last, res.Err)
		}
		if !slices.Equal(types, c.want) {
			t.Errorf("%s: messages %v, want %v", c.last, types, c.want)
		}
	}
}

// Choosing the model is a start-up request, answered in time or the CLI is
// broken.
func TestACPSetModelTimeout(t *testing.T) {
	old := acpStartTimeout
	acpStartTimeout = 200 * time.Millisecond
	t.Cleanup(func() { acpStartTimeout = old })
	o, _ := acpOptions(t)
	o.Model = "m1"
	start := time.Now()
	s, err := acpFixtureProvider("opencode", "hang-model").Execute(t.Context(), "p", o)
	if err != nil {
		t.Fatal(err)
	}
	_, res := collectWithin(t, s, 2*time.Second)
	if res.Reason != ReasonCLIBroken || time.Since(start) > 2*time.Second {
		t.Fatalf("%+v after %v", res, time.Since(start))
	}
}

func TestACPSignIn(t *testing.T) {
	o, _ := acpOptions(t)
	if _, res := runACPFixture(t, "opencode", "auth", o); res.Reason != ReasonSignIn {
		t.Fatalf("%+v", res)
	}
}

func TestACPInitTimeout(t *testing.T) {
	old := acpStartTimeout
	acpStartTimeout = 200 * time.Millisecond
	t.Cleanup(func() { acpStartTimeout = old })
	o, _ := acpOptions(t)
	in := make(chan string, 1)
	in <- "a comment"
	o.Input = in
	start := time.Now()
	s, err := acpFixtureProvider("opencode", "hang-init").Execute(t.Context(), "p", o)
	if err != nil {
		t.Fatal(err)
	}
	_, res := collectWithin(t, s, 2*time.Second)
	if res.Reason != ReasonCLIBroken || time.Since(start) > 2*time.Second {
		t.Fatalf("%+v after %v", res, time.Since(start))
	}
	// The failure variant of steering: the comment was never delivered.
	if !slices.Equal(res.Pending, []string{"a comment"}) {
		t.Fatalf("pending %v", res.Pending)
	}
}

func TestACPPermitNeverAllowAlways(t *testing.T) {
	for scenario, want := range map[string]string{"perm-always-only": "ro", "tool-other": "ro"} {
		o, out := acpOptions(t)
		runACPFixture(t, "opencode", scenario, o)
		var answer struct {
			Outcome struct{ Outcome, OptionID string }
		}
		for _, r := range acpRecords(t, out) {
			if string(r.ID) == "100" && r.Method == "" {
				json.Unmarshal(r.Result, &answer)
			}
		}
		if answer.Outcome.Outcome != "selected" || answer.Outcome.OptionID != want {
			t.Fatalf("%s: answer %+v", scenario, answer)
		}
	}
	p, _ := ProviderByKey("opencode")
	opts := []ACPOption{{"aa", "allow_always"}, {"ao", "allow_once"}, {"ra", "reject_always"}, {"ro", "reject_once"}}
	for _, c := range []struct {
		o           ExecOptions
		kind, title string
		options     []ACPOption
		want        string
	}{
		{ExecOptions{}, "read", "x", opts, "ao"},
		{ExecOptions{}, "edit", "x", opts, "ao"},
		{ExecOptions{ReadOnly: true}, "edit", "x", opts, "ro"},
		{ExecOptions{ReadOnly: true}, "read", "x", opts, "ao"},
		{ExecOptions{Lab: true}, "read", "x", opts, "ro"},
		{ExecOptions{Lab: true}, "think", "x", opts, "ao"},
		{ExecOptions{}, "other", "x", opts, "ro"},
		{ExecOptions{}, "fetch", "x", opts, "ro"},
		{ExecOptions{WebSearch: true}, "fetch", "x", opts, "ao"},
		{ExecOptions{Coresearch: true}, "other", "x", opts, "ao"},
		// Door calls a CLI reports as kind other, by title.
		{ExecOptions{}, "other", "lyk_door: call_tool", opts, "ao"},
		{ExecOptions{}, "other", "submit_output", opts, "ao"},
		{ExecOptions{}, "", "submit_output", opts, "ao"},
		{ExecOptions{}, "other", "mcp__lyk_door__run_code", opts, "ao"},
		{ExecOptions{}, "other", " lyk_door/find_tools ", opts, "ao"},
		{ExecOptions{}, "other", "web_browse", opts, "ro"},
		{ExecOptions{}, "other", "mcp__other__run_code", opts, "ro"},
		{ExecOptions{}, "other", "fetch https://x/lyk_door", opts, "ro"},
		{ExecOptions{}, "other", "lyk_door run_code", opts, "ro"},
		{ExecOptions{}, "other", "run_code_elsewhere", opts, "ro"},
		{ExecOptions{}, "fetch", "lyk_door fetch", opts, "ro"},
		{ExecOptions{WebSearch: true}, "fetch", "lyk_door fetch", opts, "ao"},
		{ExecOptions{ReadOnly: true}, "execute", "lyk_door: run_code", opts, "ro"},
		{ExecOptions{Lab: true}, "other", "call_tool", opts, "ao"},
		{ExecOptions{Lab: true}, "other", "run_code", opts, "ao"},
		{ExecOptions{Lab: true}, "other", "web_browse", opts, "ro"},
		{ExecOptions{Lab: true}, "fetch", "lyk_door fetch", opts, "ro"},
		// No-tools runs: door calls and thinking only. Read-only runs: no
		// changes, no commands.
		{ExecOptions{NoTools: true, ReadOnly: true}, "read", "x", opts, "ro"},
		{ExecOptions{NoTools: true, ReadOnly: true}, "other", "lyk_door: call_tool", opts, "ao"},
		{ExecOptions{NoTools: true, ReadOnly: true}, "think", "x", opts, "ao"},
		{ExecOptions{ReadOnly: true}, "search", "x", opts, "ao"},
		{ExecOptions{ReadOnly: true}, "execute", "x", opts, "ro"},
		{ExecOptions{ReadOnly: true}, "delete", "x", opts, "ro"},
		{ExecOptions{ReadOnly: true, WebSearch: true}, "fetch", "x", opts, "ro"},
		{ExecOptions{}, "read", "x", []ACPOption{{"aa", "allow_always"}, {"ra", "reject_always"}}, "ra"},
		{ExecOptions{}, "read", "x", []ACPOption{{"aa", "allow_always"}}, ""},
	} {
		if got := ACPPermit(c.o, p, c.kind, c.title, c.options); got != c.want {
			t.Errorf("lab=%v readOnly=%v web=%v coresearch=%v %q %q: got %q, want %q", c.o.Lab, c.o.ReadOnly, c.o.WebSearch, c.o.Coresearch, c.kind, c.title, got, c.want)
		}
	}
}

// A provider's own door-title pattern identifies only calls of kind other:
// a standard kind keeps its policy whatever its title.
func TestACPDoorTitleOnlyForOther(t *testing.T) {
	p, _ := ProviderByKey("opencode")
	p.DoorTitle = regexp.MustCompile(`lyk_door \w+`)
	opts := []ACPOption{{"ao", "allow_once"}, {"ro", "reject_once"}}
	for _, c := range []struct {
		o           ExecOptions
		kind, title string
		want        string
	}{
		{ExecOptions{}, "other", "lyk_door ask", "ao"},
		{ExecOptions{Lab: true}, "", "lyk_door ask", "ao"},
		{ExecOptions{}, "other", "submit_output", "ro"},
		// The pattern must match the whole title.
		{ExecOptions{}, "other", "fetch https://x/lyk_door ask", "ro"},
		{ExecOptions{ReadOnly: true}, "execute", "lyk_door run", "ro"},
		{ExecOptions{}, "fetch", "lyk_door fetch", "ro"},
		{ExecOptions{Lab: true}, "read", "lyk_door read", "ro"},
	} {
		if got := ACPPermit(c.o, p, c.kind, c.title, opts); got != c.want {
			t.Errorf("%+v %q %q: got %q, want %q", c.o.ReadOnly, c.kind, c.title, got, c.want)
		}
	}
}

// A comment taken off the queue for the next turn goes back to Pending when
// that turn never reaches the agent.
func TestACPSteeringLostTurnKeepsComment(t *testing.T) {
	o, _ := acpOptions(t)
	in := make(chan string, 1)
	in <- "also check the appendix"
	o.Input = in
	_, res := runACPFixture(t, "opencode", "steer-die", o)
	if res.Err == nil || !slices.Equal(res.Pending, []string{"also check the appendix"}) {
		t.Fatalf("%+v", res)
	}
}

func TestACPSteering(t *testing.T) {
	o, out := acpOptions(t)
	in := make(chan string, 1)
	in <- "also check the appendix"
	o.Input = in
	_, res := runACPFixture(t, "opencode", "steer", o)
	if res.Err != nil || len(res.Pending) != 0 {
		t.Fatalf("%+v", res)
	}
	rs := acpRecords(t, out)
	var order []string
	for _, r := range rs {
		if r.Method == "session/cancel" || r.Method == "session/prompt" {
			order = append(order, r.Method)
		}
	}
	if !slices.Equal(order, []string{"session/prompt", "session/cancel", "session/prompt"}) {
		t.Fatalf("order %v", order)
	}
	if p := acpFind(rs, "session/prompt")[1].Params; !strings.Contains(string(p), "also check the appendix") {
		t.Fatalf("second prompt %s", p)
	}
}

// Hermes counts tokens for its whole process, cached ones apart from input: a
// message sent during a run must not count the turn before it again.
func TestACPRunningTokens(t *testing.T) {
	for running, want := range map[bool]Usage{
		true:  {Model: "m1", InputTokens: 1500, OutputTokens: 30, CacheReadTokens: 9000, CacheWriteTokens: 100},
		false: {Model: "m1", InputTokens: 2500, OutputTokens: 40, CacheReadTokens: 14000},
	} {
		o, _ := acpOptions(t)
		in := make(chan string, 1)
		in <- "also check the appendix"
		o.Input = in
		a := acpFixtureProvider("opencode", "tokens")
		a.Provider.RunningTokens = running
		s, err := a.Execute(t.Context(), "p", o)
		if err != nil {
			t.Fatal(err)
		}
		if _, res := collectWithin(t, s, 10*time.Second); res.Err != nil || len(res.Usage) != 1 || res.Usage[0] != want {
			t.Errorf("running %v: %+v, want %+v", running, res, want)
		}
	}
	for _, p := range Providers {
		if p.RunningTokens != (p.Key == "hermes") {
			t.Errorf("%s: RunningTokens %v", p.Key, p.RunningTokens)
		}
	}
}

// Grok reports each prompt's tokens and cost in the answer's _meta.
func TestGrokUsage(t *testing.T) {
	meta := func(fields string) string {
		return `{"stopReason":"end_turn","_meta":{"usage":{` + fields + `}}}`
	}
	const tokens = `"inputTokens":1000,"cachedReadTokens":600,"cacheCreationTokens":100,"outputTokens":50`
	const ticks = tokens + `,"costUsdTicks":2500000000`
	one := Usage{Model: "m1", InputTokens: 300, CacheReadTokens: 600, CacheWriteTokens: 100, OutputTokens: 50}
	two := Usage{Model: "m1", InputTokens: 600, CacheReadTokens: 1200, CacheWriteTokens: 200, OutputTokens: 100}
	priced := meta(ticks)
	cases := []struct {
		name  string
		turns []string
		want  Usage
		cost  float64 // -1 for unknown
	}{
		{"one turn", []string{priced}, one, 0.25},
		{"two turns", []string{priced, priced}, two, 0.5},
		{"top-level wins", []string{`{"stopReason":"end_turn","usage":{"inputTokens":10,"outputTokens":5},"_meta":{"usage":{` + ticks + `}}}`}, Usage{Model: "m1", InputTokens: 10, OutputTokens: 5}, -1},
		{"error answer", []string{priced, "error"}, one, -1},
		{"no usage", []string{priced, `{"stopReason":"end_turn"}`}, one, -1},
		{"no usage first", []string{`{"stopReason":"cancelled"}`, priced}, one, -1},
		{"negative counts", []string{meta(`"inputTokens":-5,"cachedReadTokens":-1,"cacheCreationTokens":-1,"outputTokens":-2,"costUsdTicks":0`)}, Usage{Model: "m1"}, 0},
		{"cost reported too", []string{"0.75~" + priced}, one, 0.25},
		{"cost reported too, two turns", []string{"0.75~" + priced, "1.25~" + priced}, two, 0.5},
		{"cost reported alone", []string{"0.75~" + meta(tokens)}, one, 0.75},
		{"cost reported alone, two turns", []string{"0.75~" + meta(tokens), "1.25~" + meta(tokens)}, two, 1.25},
		{"cost reported, ticks in one turn", []string{"0.75~" + priced, "1.25~" + meta(tokens)}, two, -1},
		{"cached over input", []string{meta(`"inputTokens":10,"cachedReadTokens":20`)}, Usage{Model: "m1", InputTokens: 10, CacheReadTokens: 20}, -1},
	}
	for name, unknown := range map[string]string{
		"incomplete": ticks + `,"usageIsIncomplete":true`,
		"partial":    ticks + `,"costIsPartial":true`,
		"no ticks":   tokens,
		"negative":   tokens + `,"costUsdTicks":-1`,
	} {
		for order, turns := range map[string][]string{" first": {meta(unknown), priced}, " last": {priced, meta(unknown)}} {
			cases = append(cases, struct {
				name  string
				turns []string
				want  Usage
				cost  float64
			}{name + order, turns, two, -1})
		}
	}
	for _, c := range cases {
		o, _ := acpOptions(t)
		in := make(chan string, 1)
		if len(c.turns) > 1 {
			in <- "also check the appendix"
		}
		o.Input = in
		a := acpFixtureProvider("opencode", "meta-usage:"+strings.Join(c.turns, "|"))
		a.Provider.SessionCost = false // as Grok's
		s, err := a.Execute(t.Context(), "p", o)
		if err != nil {
			t.Fatal(err)
		}
		_, res := collectWithin(t, s, 10*time.Second)
		checkGrokUsage(t, c.name, res, c.want, c.cost)
	}

	// A run stopped mid-turn lost that turn's cost.
	o, _ := acpOptions(t)
	in := make(chan string, 1)
	in <- "also check the appendix"
	o.Input = in
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	o.OnMessage = func(m Message) error {
		if m.Type == "tool_use" {
			cancel()
		}
		return nil
	}
	s, err := acpFixtureProvider("opencode", "meta-usage:"+priced+"|hang").Execute(ctx, "p", o)
	if err != nil {
		t.Fatal(err)
	}
	_, res := collectWithin(t, s, 30*time.Second)
	checkGrokUsage(t, "stopped", res, one, -1)
}

func checkGrokUsage(t *testing.T, name string, res Result, want Usage, cost float64) {
	t.Helper()
	if len(res.Usage) != 1 {
		t.Errorf("%s: %+v", name, res)
		return
	}
	got, charged := res.Usage[0], -1.0
	if got.CostUSD != nil {
		charged, got.CostUSD = *got.CostUSD, nil
	}
	if got != want || charged != cost {
		t.Errorf("%s: %+v cost %v, want %+v cost %v", name, got, charged, want, cost)
	}
}

func TestACPNewTokens(t *testing.T) {
	r := &acpRun{}
	for i, c := range []struct {
		totals Usage
		total  int64
		want   Usage
	}{
		{Usage{InputTokens: 10, OutputTokens: 2, CacheReadTokens: 5}, 17, Usage{InputTokens: 10, OutputTokens: 2, CacheReadTokens: 5}},
		{Usage{InputTokens: 10, OutputTokens: 2, CacheReadTokens: 5}, 17, Usage{}}, // nothing new
		{Usage{InputTokens: 12, OutputTokens: 3, CacheReadTokens: 9}, 31, Usage{InputTokens: 2, OutputTokens: 1, CacheReadTokens: 4, CacheWriteTokens: 7}},
		{Usage{InputTokens: 20, OutputTokens: 1, CacheReadTokens: 9}, 30, Usage{InputTokens: 20, OutputTokens: 1, CacheReadTokens: 9}}, // the agent started over
		{Usage{InputTokens: 21, OutputTokens: 1, CacheReadTokens: 9, CacheWriteTokens: 4}, 0, Usage{InputTokens: 1, CacheWriteTokens: 4}},
	} {
		if got := r.newTokens(c.totals, c.total); got != c.want {
			t.Errorf("%d: %+v, want %+v", i, got, c.want)
		}
	}
}

// Grok names its limit only in the error's data.
func TestGrokWeeklyLimit(t *testing.T) {
	const limit = `{"code": -32003, "message": "Rate limited", "data": {"message": "Weekly usage limit reached. It resets in 1 day.: Buy credits to keep going now, or upgrade your plan for more weekly usage.", "failure": "usage_pricing_required"}}`
	const want = "Rate limited: Weekly usage limit reached. It resets in 1 day.: Buy credits to keep going now, or upgrade your plan for more weekly usage. (code -32003)"
	t.Setenv("HOME", grokOwner(t, grokAuth("fake-key", time.Hour)))
	for _, method := range []string{"session/new", "session/prompt"} {
		o, _ := acpOptions(t)
		_, res := runACPFixture(t, "grok", "error:"+method+":"+limit, o)
		if res.Reason != ReasonProviderQuota || res.Err == nil || res.Err.Error() != want {
			t.Errorf("%s: %s, %v", method, res.Reason, res.Err)
		}
	}
}

// An error's text holds what its data adds, when that is a message.
func TestRPCErrorText(t *testing.T) {
	for _, c := range []struct{ message, data, want string }{
		{"boom", ``, "boom (code -1)"},
		{"boom", `null`, "boom (code -1)"},
		{"boom", `"why"`, "boom (code -1)"},
		{"boom", `["why"]`, "boom (code -1)"},
		{"boom", `{"message":7}`, "boom (code -1)"},
		{"boom", `{"message":" "}`, "boom (code -1)"},
		{"boom", `{"details":"why"}`, "boom (code -1)"},
		{"boom: why", `{"message":"why"}`, "boom: why (code -1)"},
		{"boom", `{"message":"why"}`, "boom: why (code -1)"},
		{"", `{"message":"why"}`, "why (code -1)"},
		// Cut between words, so never inside a key, which is blanked whole.
		{"boom", `{"message":"` + strings.Repeat("a", 490) + ` sk-or-a-secret-key"}`, "boom: " + strings.Repeat("a", 490) + "… (code -1)"},
		{"boom", `{"message":"` + strings.Repeat("a", 600) + `"}`, "boom (code -1)"},
	} {
		if got := (&rpcError{Code: -1, Message: c.message, Data: json.RawMessage(c.data)}).Error(); got != c.want {
			t.Errorf("%s %s: %q, want %q", c.message, c.data, got, c.want)
		}
	}
}

func TestACPHandIn(t *testing.T) {
	o, _ := acpOptions(t)
	o.OutputSchema = `{"type":"object"}`
	o.Submitted = func() (string, bool) { return `{"a":1}`, true }
	if _, res := runACPFixture(t, "opencode", "submit", o); res.Err != nil || res.Output != `{"a":1}` {
		t.Fatalf("%+v", res)
	}
	o, _ = acpOptions(t)
	o.OutputSchema = `{"type":"object"}`
	o.Submitted = func() (string, bool) { return "", false }
	if _, res := runACPFixture(t, "opencode", "nosubmit", o); res.Reason != ReasonHandInInvalid {
		t.Fatalf("%+v", res)
	}
}

func TestACPKillsProcessGroup(t *testing.T) {
	o, out := acpOptions(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s, err := acpFixtureProvider("opencode", "children").Execute(ctx, "p", o)
	if err != nil {
		t.Fatal(err)
	}
	var pid int
	for deadline := time.Now().Add(10 * time.Second); pid == 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no child started")
		}
		b, _ := os.ReadFile(out + ".child")
		pid, _ = strconv.Atoi(string(b))
	}
	owner, err := readProcess(o.Dir)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	_, res := collectWithin(t, s, 10*time.Second)
	if res.Err == nil {
		t.Fatal("cancelled run reported success")
	}
	if members, err := processGroupMembers(owner.PID); err != nil || slices.ContainsFunc(members, func(m groupMember) bool { return !m.exited }) {
		t.Fatalf("group survived: %+v %v", members, err)
	}
	if testutil.Running(pid) {
		t.Fatalf("child %d survived", pid)
	}
}

// Antigravity always gets the door over HTTP, which its docs say needs a
// process per session, in one launch.
func TestACPHTTPDoorAddsProcessPerSession(t *testing.T) {
	for _, scenario := range []string{"http-mcp", "stdio-mcp"} {
		o, out := acpOptions(t)
		if _, res := runACPFixture(t, "antigravity", scenario, o); res.Err != nil {
			t.Fatalf("%s: %v", scenario, res.Err)
		}
		rs := acpRecords(t, out)
		launches := 0
		for _, r := range rs {
			if r.Argv != nil {
				launches++
			}
		}
		var params struct{ MCPServers []struct{ Type string } }
		json.Unmarshal(acpFind(rs, "session/new")[0].Params, &params)
		if launches != 1 || !slices.Contains(acpArgv(rs), "--process-per-session") || len(params.MCPServers) != 1 || params.MCPServers[0].Type != "http" {
			t.Fatalf("%s: launches %d argv %v servers %+v", scenario, launches, acpArgv(rs), params.MCPServers)
		}
	}
	// Without a door there is no HTTP server to need the flag.
	o, out := acpOptions(t)
	o.DoorURL = ""
	runACPFixture(t, "antigravity", "ok", o)
	if slices.Contains(acpArgv(acpRecords(t, out)), "--process-per-session") {
		t.Fatal("flag without a door")
	}
}

// Both model shapes: legacy session models (session/set_model) and session
// config options of category model (session/set_config_option).
func TestACPModelShapes(t *testing.T) {
	for _, c := range []struct {
		scenario, model, method, params string
		probed                          []Model
	}{
		{"ok", "m1", "session/set_model", `"modelId":"m1"`, []Model{{Value: "m1", Label: "Model One"}}},
		{"config-models", "c2", "session/set_config_option", `"configId":"llm"`, []Model{{Value: "c1", Label: "Config One"}, {Value: "c2", Label: "Config Two", Description: "second"}}},
	} {
		o, out := acpOptions(t)
		o.Model = c.model
		_, res := runACPFixture(t, "opencode", c.scenario, o)
		if res.Err != nil || res.Model != c.model {
			t.Fatalf("%s: %+v", c.scenario, res)
		}
		set := acpFind(acpRecords(t, out), c.method)
		if len(set) != 1 || !strings.Contains(string(set[0].Params), c.params) || !strings.Contains(string(set[0].Params), `"`+c.model+`"`) {
			t.Fatalf("%s: %s calls %+v", c.scenario, c.method, set)
		}
		// Without a chosen model the run reports the session's current one.
		o, _ = acpOptions(t)
		if _, res := runACPFixture(t, "opencode", c.scenario, o); res.Model != c.probed[0].Value {
			t.Fatalf("%s: current model %q", c.scenario, res.Model)
		}
		o, _ = acpOptions(t)
		models, reason, err := ACPProbe(t.Context(), acpFixtureProvider("opencode", c.scenario).Provider, os.Args[0], o)
		if err != nil || reason != "" || !slices.Equal(models, c.probed) {
			t.Fatalf("%s: probe %+v %q %v", c.scenario, models, reason, err)
		}
	}
}

// A colleague's session stored the address of the run that made it, which is
// gone. Setting its model again gives it this run's; where that is refused, a
// fresh session has the right one.
func TestACPResumeOnAnotherPassThrough(t *testing.T) {
	for _, c := range []struct {
		scenario, resume, url string
		want                  int
	}{{"load-models", "s-1", "http://127.0.0.1:9", 1}, {"no-such-model", "s-1", "http://127.0.0.1:9", 1}, {"load-models", "s-1", "", 0}, {"load-models", "", "http://127.0.0.1:9", 0}} {
		o, out := acpOptions(t)
		o.Resume, o.ModelURL = c.resume, c.url
		_, res := runACPFixture(t, "opencode", c.scenario, o)
		if refused := c.scenario == "no-such-model"; res.ResumeRefused != refused || (res.Err != nil) != refused {
			t.Fatalf("%+v: %+v", c, res)
		}
		if set := acpFind(acpRecords(t, out), "session/set_model"); len(set) != c.want || c.want == 1 && !strings.Contains(string(set[0].Params), `"modelId":"m1"`) {
			t.Errorf("%+v: set_model calls %+v", c, set)
		}
	}
}

func TestACPInstructionsPrepended(t *testing.T) {
	o, out := acpOptions(t)
	o.Instructions = "You are the reviewer."
	o.OutputSchema = `{"type":"object"}`
	o.Submitted = func() (string, bool) { return `{}`, true }
	runACPFixture(t, "opencode", "submit", o)
	var params struct{ Prompt []struct{ Type, Text string } }
	json.Unmarshal(acpFind(acpRecords(t, out), "session/prompt")[0].Params, &params)
	if len(params.Prompt) == 0 || !strings.HasPrefix(params.Prompt[0].Text, "<instructions>\nYou are the reviewer.\n</instructions>\n\ndo the thing") ||
		!strings.HasSuffix(params.Prompt[0].Text, "Finish by calling the lyk_door tool submit_output with your final answer.") {
		t.Fatalf("prompt %+v", params.Prompt)
	}
}

// routerRun is an OpenCode run on an OpenRouter model whose person's config is
// config, against an OpenRouter that answers each call with usage.
func routerRun(t *testing.T, config, usage string) (o ExecOptions, out string, calls *atomic.Int32) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	if config != "" {
		dir := filepath.Join(home, ".config/opencode")
		writeFiles(t, dir, "opencode.json")
		if err := os.WriteFile(filepath.Join(dir, "opencode.json"), []byte(config), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	calls = new(atomic.Int32)
	fakeOpenRouter(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: {\"usage\":%s}\n\ndata: [DONE]\n\n", usage)
	})
	o, out = acpOptions(t)
	o.Model = "openrouter/a/b"
	return o, out, calls
}

const routerUsage = `{"prompt_tokens":100,"completion_tokens":20,"cost":0.5,"prompt_tokens_details":{"cached_tokens":40,"cache_write_tokens":10}}`

// What routerRun's two calls came to, and what the fake OpenCode says of them.
var (
	routerSpent    = Usage{Model: "openrouter/a/b", InputTokens: 100, OutputTokens: 40, CacheReadTokens: 80, CacheWriteTokens: 20}
	routerReported = Usage{InputTokens: 10, OutputTokens: 5}
)

func checkUsage(t *testing.T, res Result, want Usage, cost float64) {
	t.Helper()
	if len(res.Usage) != 1 || res.Usage[0].CostUSD == nil || *res.Usage[0].CostUSD != cost {
		t.Fatalf("usage %+v, want cost %v", res.Usage, cost)
	}
	got := res.Usage[0]
	if got.CostUSD = nil; got != want {
		t.Fatalf("usage %+v, want %+v", got, want)
	}
}

// OpenRouter's own figures replace OpenCode's, whose session total stays the
// baseline, and the meter goes with the run.
func TestACPOpenRouterMetered(t *testing.T) {
	o, out, calls := routerRun(t, "", routerUsage)
	o.Resume, o.ClaudeBaseline = "s1", []byte(`{"cost_usd":1}`)
	_, res := runACPFixture(t, "opencode", "router", o)
	if res.Err != nil || calls.Load() != 2 {
		t.Fatalf("%v, %d calls", res.Err, calls.Load())
	}
	checkUsage(t, res, routerSpent, 1)
	if string(res.ClaudeSnapshot) != `{"cost_usd":1.25}` {
		t.Errorf("baseline %s", res.ClaudeSnapshot)
	}
	base := regexp.MustCompile(`127\.0\.0\.1:\d+`).FindString(acpRecords(t, out)[0].OpenCodeConfig)
	if conn, err := net.Dial("tcp", base); err == nil {
		conn.Close()
		t.Errorf("the meter at %q outlived its run", base)
	}

	// Without a charge from OpenRouter, OpenCode's estimate of this run stands.
	o, _, _ = routerRun(t, "", `{"prompt_tokens":100,"completion_tokens":20,"prompt_tokens_details":{"cached_tokens":40,"cache_write_tokens":10}}`)
	o.Resume, o.ClaudeBaseline = "s1", []byte(`{"cost_usd":1}`)
	_, res = runACPFixture(t, "opencode", "router", o)
	checkUsage(t, res, routerSpent, 0.25)
}

// A run stopped in the middle of its turn, which OpenCode reports nothing for,
// still records what it spent.
func TestACPOpenRouterStoppedRun(t *testing.T) {
	breach := errors.New("fence breach")
	for name, want := range map[string]error{"cancelled": context.Canceled, "fenced": breach} {
		t.Run(name, func(t *testing.T) {
			o, _, _ := routerRun(t, "", routerUsage)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			o.OnMessage = func(m Message) error {
				if m.Type != "tool_use" {
					return nil
				}
				if want == breach {
					return breach
				}
				cancel()
				return nil
			}
			s, err := acpFixtureProvider("opencode", "router-hang").Execute(ctx, "p", o)
			if err != nil {
				t.Fatal(err)
			}
			_, res := collectWithin(t, s, 30*time.Second)
			if !errors.Is(res.Err, want) {
				t.Errorf("ended with %v", res.Err)
			}
			checkUsage(t, res, routerSpent, 1)
		})
	}
}

func TestACPOpenRouterNotMetered(t *testing.T) {
	for name, c := range map[string]struct {
		config, model string
		guest         bool
	}{
		"guest":            {"", "openrouter/a/b", true},
		"another provider": {"", "anthropic/c", false},
		"own address":      {`{"provider":{"openrouter":{"options":{"baseURL":"http://127.0.0.1:1"}}}}`, "openrouter/a/b", false},
	} {
		t.Run(name, func(t *testing.T) {
			o, out, calls := routerRun(t, c.config, routerUsage)
			o.Model, o.Guest = c.model, c.guest
			if c.guest {
				o.ConfigHome = t.TempDir()
			}
			_, res := runACPFixture(t, "opencode", "router", o)
			if config := acpRecords(t, out)[0].OpenCodeConfig; res.Err != nil || calls.Load() != 0 || strings.Contains(config, `"provider"`) {
				t.Fatalf("%v, %d calls, config %s", res.Err, calls.Load(), config)
			}
			want := routerReported
			want.Model = c.model
			checkUsage(t, res, want, 1.25)
		})
	}
}

// A person's web proxy would read the token in a request to the door, and the
// key in one to the meter: whichever variable the CLI goes by exempts them, and
// still exempts what the person did.
func TestACPSkipsProxyOnThisMachine(t *testing.T) {
	for name, c := range map[string]struct {
		lower, upper, run    string // the daemon's variables, and the run's own NO_PROXY
		model                string
		wantLower, wantUpper string
	}{
		"neither set":     {"", "", "", "openrouter/a/b", "127.0.0.1", "127.0.0.1"},
		"uppercase only":  {"", "localhost", "", "openrouter/a/b", "localhost,127.0.0.1", "localhost,127.0.0.1"},
		"both, differing": {"a.org, b.org", "b.org,.c.org", "", "openrouter/a/b", "a.org,b.org,.c.org,127.0.0.1", "a.org,b.org,.c.org,127.0.0.1"},
		"already there":   {"127.0.0.1,localhost", "", "", "openrouter/a/b", "127.0.0.1,localhost", "127.0.0.1,localhost"},
		"everything":      {"localhost", "*", "", "openrouter/a/b", "*", "*"},
		"the run's own":   {"", "a.org", "run.org", "openrouter/a/b", "run.org,127.0.0.1", "run.org,127.0.0.1"},
		"not metered":     {"a.org", "b.org", "", "anthropic/c", "a.org,b.org,127.0.0.1", "a.org,b.org,127.0.0.1"},
	} {
		t.Run(name, func(t *testing.T) {
			o, out, _ := routerRun(t, "", routerUsage)
			o.Model = c.model
			t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
			t.Setenv("no_proxy", c.lower)
			t.Setenv("NO_PROXY", c.upper)
			if c.run != "" {
				o.Env = append(o.Env, "NO_PROXY="+c.run)
			}
			if _, res := runACPFixture(t, "opencode", "router", o); res.Err != nil {
				t.Fatal(res.Err)
			}
			if r := acpRecords(t, out)[0]; r.NoProxy != c.wantLower || r.NoProxyUpper != c.wantUpper {
				t.Errorf("no_proxy=%q NO_PROXY=%q, want %q and %q", r.NoProxy, r.NoProxyUpper, c.wantLower, c.wantUpper)
			}
		})
	}
}

// The check that lists a machine's models sends no prompt, and must not make
// OpenCode offer OpenRouter's.
func TestACPProbeNotMetered(t *testing.T) {
	o, out, _ := routerRun(t, `{"model":"openrouter/a/b"}`, routerUsage)
	o.Model = ""
	if _, _, err := ACPProbe(t.Context(), acpFixtureProvider("opencode", "ok").Provider, os.Args[0], o); err != nil {
		t.Fatal(err)
	}
	if config := acpRecords(t, out)[0].OpenCodeConfig; strings.Contains(config, `"provider"`) {
		t.Errorf("the probe's config %s", config)
	}
	// The same run with a prompt is metered.
	o, _, calls := routerRun(t, `{"model":"openrouter/a/b"}`, routerUsage)
	o.Model = ""
	if _, res := runACPFixture(t, "opencode", "router", o); res.Err != nil || calls.Load() != 2 {
		t.Errorf("%v, %d calls", res.Err, calls.Load())
	}
}

func TestACPOpenRouterMeterFails(t *testing.T) {
	o, _, _ := routerRun(t, "", routerUsage)
	openRouterUpstream = "://" // restored by routerRun
	if _, err := acpFixtureProvider("opencode", "router").Execute(t.Context(), "p", o); err == nil {
		t.Fatal("a run started without its meter")
	}
}
