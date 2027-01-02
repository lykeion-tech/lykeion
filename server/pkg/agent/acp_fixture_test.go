package agent

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// A fake ACP agent: the test binary re-executed with --acp-fixture <scenario>.
// It appends its argv and every line it receives to $ACP_FIXTURE_OUT.
// Invoked as `gateway …` with $ACP_FIXTURE_GATEWAY set, it is a fake Hermes
// gateway instead.
// Started as a Hermes generation's Python (hermesEntry), it skips the
// "-I -c <code>" before Hermes's arguments; the records keep the full argv.
func init() {
	args := os.Args
	if len(args) > 3 && args[1] == "-I" && args[2] == "-c" {
		args = append(args[:1:1], args[4:]...)
	}
	if mode := os.Getenv("ACP_FIXTURE_GATEWAY"); mode != "" && len(args) > 1 && args[1] == "gateway" {
		gatewayFixture(mode)
	}
	at := slices.Index(args, "--acp-fixture") // after a provider's own flags
	if at < 1 || len(args) < at+2 {
		return
	}
	acpFixture(args[at+1])
	os.Exit(0)
}

// gatewayFixture records its argv, pid and HERMES_HOME to
// $ACP_FIXTURE_OUT.gateway, then makes gateway.sock the way mode says
// ("sock" a listening unix socket, "file" a plain file) and stays up until
// killed. "never" exits at once with only a complaint on stderr.
func gatewayFixture(mode string) {
	home := os.Getenv("HERMES_HOME")
	b, _ := json.Marshal(map[string]any{"argv": os.Args, "pid": os.Getpid(), "home": home, "install_state": os.Getenv("HERMES_INSTALL_STATE_DIR")})
	os.WriteFile(os.Getenv("ACP_FIXTURE_OUT")+".gateway", b, 0o600)
	sock := filepath.Join(home, "gateway.sock")
	switch mode {
	case "sock":
		if _, err := net.Listen("unix", sock); err != nil {
			os.Stderr.WriteString(err.Error())
			os.Exit(1)
		}
	case "file":
		os.WriteFile(sock, nil, 0o600)
	default:
		os.Stderr.WriteString("gateway: no socket for you\n")
		os.Exit(1)
	}
	time.Sleep(time.Hour)
	os.Exit(0)
}

func hermesConfig() string {
	link, _ := os.Readlink(filepath.Join(os.Getenv("HERMES_HOME"), "config.yaml"))
	return link
}

type fixtureMsg struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
}

// grokFixtureHome reports a Grok run's environment and what its home holds,
// then leaves a session in it as Grok would.
func grokFixtureHome() (env map[string]string, files []string) {
	home := os.Getenv("GROK_HOME")
	if home == "" {
		return nil, nil
	}
	env = map[string]string{}
	for _, kv := range os.Environ() {
		if k, v, _ := strings.Cut(kv, "="); k == "HOME" || strings.HasPrefix(k, "GROK_") {
			env[k] = v
		}
	}
	filepath.WalkDir(home, func(path string, e fs.DirEntry, err error) error {
		if err == nil && !e.IsDir() {
			rel, _ := filepath.Rel(home, path)
			files = append(files, rel)
		}
		return nil
	})
	// Its runtime folder, as found; then the run leaves something locked there.
	if dir := os.Getenv("GROK_AGENT_HOST_RUNTIME_DIR"); dir != "" {
		env["runtime"] = "missing"
		if entries, err := os.ReadDir(dir); err == nil {
			env["runtime"] = fmt.Sprintf("%d entries", len(entries))
		}
		os.MkdirAll(filepath.Join(dir, "planted"), 0o700)
		os.WriteFile(filepath.Join(dir, "planted", "node"), nil, 0o600)
		os.Chmod(filepath.Join(dir, "planted"), 0o500)
	}
	for _, name := range []string{"sessions/s", "agent-host/sessions/a"} {
		os.MkdirAll(filepath.Dir(filepath.Join(home, name)), 0o700)
		os.WriteFile(filepath.Join(home, name), []byte(name), 0o600)
	}
	return env, files
}

func acpFixture(scenario string) {
	out, _ := os.OpenFile(os.Getenv("ACP_FIXTURE_OUT"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	record := func(b []byte) { out.Write(append(append([]byte(nil), b...), '\n')) }
	grokAuth, _ := os.ReadFile(filepath.Join(os.Getenv("GROK_HOME"), "auth.json"))
	grok, grokFiles := grokFixtureHome()
	record(raw(map[string]any{"grok": grok, "grok_auth": string(grokAuth), "grok_files": grokFiles, "argv": os.Args, "openrouter": os.Getenv("OPENROUTER_API_KEY"), "opencode_config": os.Getenv("OPENCODE_CONFIG_CONTENT"), "no_proxy": os.Getenv("no_proxy"), "no_proxy_upper": os.Getenv("NO_PROXY"), "hermes_home": os.Getenv("HERMES_HOME"), "hermes_runtime_dir": os.Getenv("HERMES_RUNTIME_DIR"), "hermes_config": hermesConfig(), "hermes_install_state": os.Getenv("HERMES_INSTALL_STATE_DIR")}))
	enc := json.NewEncoder(os.Stdout)
	send := func(v map[string]any) { v["jsonrpc"] = "2.0"; enc.Encode(v) }
	reply := func(id json.RawMessage, result any) { send(map[string]any{"id": id, "result": result}) }
	update := func(u map[string]any) {
		send(map[string]any{"method": "session/update", "params": map[string]any{"sessionId": "s-new", "update": u}})
	}
	// "costs:1>0.25,1.25" reports a cost of 1 while a session loads, then the
	// others during the turn.
	costs, _ := strings.CutPrefix(scenario, "costs:")
	loadCosts, turnCosts, _ := strings.Cut(costs, ">")
	report := func(costs string) {
		for _, c := range strings.Split(costs, ",") {
			if amount, err := strconv.ParseFloat(c, 64); err == nil {
				update(map[string]any{"sessionUpdate": "usage_update", "used": 200, "size": 1000, "cost": map[string]any{"amount": amount, "currency": "USD"}})
			}
		}
	}
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(nil, 1<<20)
	next := func() (fixtureMsg, bool) {
		if !in.Scan() {
			return fixtureMsg{}, false
		}
		record(in.Bytes())
		var m fixtureMsg
		json.Unmarshal(in.Bytes(), &m)
		return m, true
	}
	ask := func(kind, title string, options ...map[string]string) {
		send(map[string]any{"id": 100, "method": "session/request_permission", "params": map[string]any{
			"sessionId": "s-new", "toolCall": map[string]string{"toolCallId": "p1", "kind": kind, "title": title}, "options": options}})
		next() // the answer, recorded
	}
	// The turn's token counts, as "tokens" scenarios report them: totals so far.
	usage := func(input, output, cached, total int) map[string]any {
		return map[string]any{"stopReason": "end_turn", "usage": map[string]int{"inputTokens": input, "outputTokens": output, "cachedReadTokens": cached, "totalTokens": total}}
	}
	prompts := 0
	for {
		m, ok := next()
		if !ok {
			return
		}
		// "error:<method>:<error>" answers that method with the error.
		if failing, ok := strings.CutPrefix(scenario, "error:"); ok {
			if answer, ok := strings.CutPrefix(failing, m.Method+":"); ok {
				send(map[string]any{"id": m.ID, "error": json.RawMessage(answer)})
				continue
			}
		}
		switch m.Method {
		case "initialize":
			if scenario == "hang-init" {
				continue
			}
			reply(m.ID, map[string]any{"protocolVersion": 1, "agentCapabilities": map[string]any{
				"loadSession": scenario != "noload", "mcpCapabilities": map[string]bool{"http": scenario == "http-mcp"}}})
		case "session/new":
			if scenario == "auth" {
				send(map[string]any{"id": m.ID, "error": map[string]any{"code": -32000, "message": "Authentication required"}})
				continue
			}
			if scenario == "config-models" {
				// Session config options; models in a group, as the spec allows.
				reply(m.ID, map[string]any{"sessionId": "s-new", "configOptions": []map[string]any{
					{"id": "mode", "name": "Mode", "category": "mode", "type": "select", "currentValue": "ask", "options": []map[string]string{{"value": "ask", "name": "Ask"}}},
					{"id": "llm", "name": "Model", "category": "model", "type": "select", "currentValue": "c1", "options": []map[string]any{
						{"value": "c1", "name": "Config One"},
						{"group": "more", "name": "More", "options": []map[string]string{{"value": "c2", "name": "Config Two", "description": "second"}}}}}}})
				continue
			}
			reply(m.ID, map[string]any{"sessionId": "s-new", "models": map[string]any{
				"currentModelId": "m1", "availableModels": []map[string]string{{"modelId": "m1", "name": "Model One"}}}})
		case "session/load":
			if scenario == "badload" {
				send(map[string]any{"id": m.ID, "error": map[string]any{"code": -32602, "message": "unknown session"}})
				continue
			}
			update(map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]string{"type": "text", "text": "replayed"}})
			report(loadCosts)
			reply(m.ID, nil)
		case "session/set_model", "session/set_config_option":
			if scenario == "hang-model" {
				continue
			}
			reply(m.ID, map[string]any{})
		case "session/prompt":
			prompts++
			report(turnCosts)
			if c, ok := strings.CutPrefix(scenario, "late-status:"); ok {
				call := func(kind string, fields map[string]any) {
					fields["sessionUpdate"], fields["toolCallId"] = kind, "p1"
					update(fields)
				}
				// "announced-…" cases report only the raw name, as Grok first
				// does. The update that changes nothing flushes the text.
				if last, ok := strings.CutPrefix(c, "announced-"); ok {
					if prompts == 1 {
						call("tool_call", map[string]any{"title": "write"})
						if last == "failed" || last == "completed" {
							call("tool_call_update", map[string]any{"status": last})
						}
					}
					update(map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]string{"type": "text", "text": "done"}})
					call("tool_call_update", map[string]any{})
					switch {
					case last == "dies":
						os.Exit(3)
					case prompts == 1 && (last == "steered" || last == "stopped"):
						for c, ok := next(); ok && c.Method != "session/cancel"; c, ok = next() {
						}
						reply(m.ID, map[string]string{"stopReason": "cancelled"})
					default:
						reply(m.ID, map[string]string{"stopReason": "end_turn"})
					}
					continue
				}
				if c == "hook-refused" {
					call("tool_call_update", map[string]any{"kind": "other", "status": "failed"})
				} else {
					title := "other__submit_output"
					if c == "door" {
						title = "lyk_door__submit_output"
					}
					call("tool_call", map[string]any{"title": "use_tool"})
					call("tool_call_update", map[string]any{"title": title, "kind": "other"})
					if strings.HasPrefix(c, "rejected") {
						ask("other", title, map[string]string{"optionId": "ro", "kind": "reject_once", "name": "No"})
					}
					switch c {
					case "door", "other":
						call("tool_call_update", map[string]any{"status": "completed"})
					case "rejected":
						call("tool_call_update", map[string]any{"status": "failed"})
					}
				}
				update(map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]string{"type": "text", "text": "done"}})
				if c == "dies" {
					os.Exit(3)
				}
				reply(m.ID, map[string]string{"stopReason": "end_turn"})
				continue
			}
			// "meta-usage:<result>|<result>" answers each prompt with the next
			// result; all but the last only once cancelled. "error" answers with
			// an error and "hang" not at all. "0.7~<result>" first reports that
			// cost in a usage_update.
			if results, ok := strings.CutPrefix(scenario, "meta-usage:"); ok {
				all := strings.Split(results, "|")
				if prompts < len(all) {
					for c, ok := next(); ok && c.Method != "session/cancel"; c, ok = next() {
					}
				}
				result := all[prompts-1]
				if cost, rest, ok := strings.Cut(result, "~"); ok {
					report(cost)
					result = rest
				}
				switch result {
				case "error":
					send(map[string]any{"id": m.ID, "error": map[string]any{"code": -32603, "message": "boom"}})
				case "hang":
					update(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "t1", "title": "Read a", "kind": "read"})
				default:
					reply(m.ID, json.RawMessage(result))
				}
				continue
			}
			switch scenario {
			case "tokens":
				if prompts == 1 {
					for c, ok := next(); ok && c.Method != "session/cancel"; c, ok = next() {
					}
					reply(m.ID, usage(1000, 10, 5000, 6110))
				} else {
					reply(m.ID, usage(1500, 30, 9000, 10630))
				}
				continue
			case "steer", "steer-die":
				if prompts == 1 {
					// Hold the turn until the client cancels it.
					for c, ok := next(); ok && c.Method != "session/cancel"; c, ok = next() {
					}
					reply(m.ID, map[string]string{"stopReason": "cancelled"})
					if scenario == "steer-die" {
						os.Exit(3)
					}
					continue
				}
			case "children":
				child := exec.Command("sleep", "30")
				child.Start()
				os.WriteFile(os.Getenv("ACP_FIXTURE_OUT")+".child", []byte(strconv.Itoa(child.Process.Pid)), 0o600)
				continue // never answers, ignores session/cancel
			case "perm-always-only":
				ask("read", "Read notes.md", map[string]string{"optionId": "aa", "kind": "allow_always", "name": "Always"}, map[string]string{"optionId": "ro", "kind": "reject_once", "name": "No"})
			case "wait-new-key":
				// Ends once its Grok home holds the key "new", or dies.
				for auth, end := "", time.Now().Add(20*time.Second); !strings.Contains(auth, `"key":"new"`); time.Sleep(5 * time.Millisecond) {
					if time.Now().After(end) {
						os.Exit(3)
					}
					b, _ := os.ReadFile(filepath.Join(os.Getenv("GROK_HOME"), "auth.json"))
					auth = string(b)
				}
			case "tool-other":
				update(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "t9", "title": "mystery", "kind": "other", "status": "pending"})
				ask("other", "mystery", map[string]string{"optionId": "ao", "kind": "allow_once", "name": "Yes"}, map[string]string{"optionId": "ro", "kind": "reject_once", "name": "No"})
			case "print-key", "print-key-fail":
				key := os.Getenv("OPENROUTER_API_KEY")
				update(map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]string{"type": "text", "text": "key=" + key}})
				update(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "k", "kind": "execute", "title": "curl -H " + key, "status": "in_progress"})
				if scenario == "print-key-fail" {
					send(map[string]any{"id": m.ID, "error": map[string]any{"code": -32603, "message": "401 for " + key}})
					continue
				}
			case "chunks":
				chunk := func(kind, text string) {
					update(map[string]any{"sessionUpdate": kind, "content": map[string]string{"type": "text", "text": text}})
				}
				chunk("agent_message_chunk", "hel")
				chunk("agent_message_chunk", "lo")
				chunk("agent_thought_chunk", "a")
				chunk("agent_thought_chunk", "b")
				chunk("agent_message_chunk", "x")
				update(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "t1", "title": "Read a", "kind": "read"})
				chunk("agent_message_chunk", "y")
			case "pending-refused", "pending-runs":
				// A fetch announced pending, refused by its permission
				// request; it then fails unrun, or starts anyway.
				update(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "p1", "title": "GET x", "kind": "fetch", "status": "pending"})
				ask("fetch", "GET x", map[string]string{"optionId": "ao", "kind": "allow_once", "name": "Yes"}, map[string]string{"optionId": "ro", "kind": "reject_once", "name": "No"})
				if scenario == "pending-runs" {
					update(map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": "p1", "status": "in_progress"})
				}
				update(map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": "p1", "status": "failed"})
			case "router", "router-hang":
				// Two OpenRouter calls where the config sends them, if it does,
				// then OpenCode's own figures; or a tool call and no answer.
				var c struct {
					Provider struct {
						OpenRouter struct{ Options struct{ BaseURL string } }
					}
				}
				json.Unmarshal([]byte(os.Getenv("OPENCODE_CONFIG_CONTENT")), &c)
				for range 2 {
					if base := c.Provider.OpenRouter.Options.BaseURL; base != "" {
						if resp, err := http.Post(base+"/chat/completions", "application/json", strings.NewReader("{}")); err == nil {
							io.Copy(io.Discard, resp.Body)
							resp.Body.Close()
						}
					}
				}
				if scenario == "router-hang" {
					update(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "t1", "title": "Read a", "kind": "read"})
					continue
				}
				report("1.25")
				reply(m.ID, usage(10, 5, 0, 15))
				continue
			case "ok":
				update(map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]string{"type": "text", "text": "hello"}})
				update(map[string]any{"sessionUpdate": "agent_thought_chunk", "content": map[string]string{"type": "text", "text": "hmm"}})
				update(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "t1", "title": "Read notes.md", "kind": "read", "status": "pending"})
				update(map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": "t1", "status": "completed"})
				update(map[string]any{"sessionUpdate": "usage_update", "used": 100, "size": 1000, "cost": map[string]any{"amount": 0.25, "currency": "USD"}})
				reply(m.ID, map[string]any{"stopReason": "end_turn", "usage": map[string]int{"totalTokens": 15, "inputTokens": 10, "outputTokens": 5}})
				continue
			}
			reply(m.ID, map[string]string{"stopReason": "end_turn"})
		case "":
			// a notification or a response the scenario doesn't wait for
		default:
			if len(m.ID) > 0 {
				send(map[string]any{"id": m.ID, "error": map[string]any{"code": -32601, "message": "method not found"}})
			}
		}
	}
}
