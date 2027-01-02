package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"lykeion/server/internal/pricing"
)

type Codex struct{ Bin string }

const codexCredFile = "auth.json"

// codexInterruptGrace is how long an interrupted Codex has to exit on SIGINT
// before it is killed.
var codexInterruptGrace = 5 * time.Second

// codexToolFeatures and codexToolSettings turn off Codex's own tools: its
// shell, code mode, skills, images, plans and questions.
var (
	codexToolFeatures = []string{"shell_tool", "unified_exec", "skill_search", "image_generation", "view_image", "goals", "sleep_tool", "tool_suggest", "code_mode", "code_mode_host", "request_permissions_tool", "browser_use"}
	codexToolSettings = []string{"skills.bundled.enabled=false", "skills.include_instructions=false", "project_doc_max_bytes=0", "orchestrator.skills.enabled=false", "orchestrator.mcp.enabled=false", "tools.update_plan.enabled=false", "tools.experimental_request_user_input.enabled=false"}
)

func (c Codex) Execute(ctx context.Context, prompt string, o ExecOptions) (*Session, error) {
	bin := c.Bin
	if bin == "" {
		bin = "codex"
	}
	_, cleanup, err := prepareScratch(&o, "codex")
	if err != nil {
		return nil, err
	}
	if o.Coresearch {
		if err = prepareCoresearchCodexProject(o.Dir, o.CLIPaths.ConfigHome); err != nil {
			cleanup(true)
			return nil, err
		}
	}
	personal := readCodexConfig(runConfigHome("codex", o.ConfigHome))
	// Codex events name no model, so the run must know which one it chose.
	model := o.Model
	if o.Coresearch && (!o.Aristotle || model == "") {
		// Exec events do not identify the provider-selected model. Keep its
		// tokens reportable without guessing a model or injecting a selection.
		model = "unknown"
	}
	if model == "" && !o.Coresearch {
		if model, err = codexModel(ctx, bin, o, personal.Model); err != nil {
			cleanup(true)
			return nil, err
		}
	}
	// These flags belong to exec, before the optional resume subcommand.
	sandbox := "danger-full-access"
	if o.Lab || o.NoTools {
		sandbox = "read-only"
	}
	webSearch := `web_search="disabled"`
	if o.nativeWebSearch() {
		webSearch = `web_search="live"`
	}
	args := []string{"exec", "--json", "--skip-git-repo-check", "-s", sandbox, "-c", webSearch}
	if o.Lab {
		// Best-effort native-tool restrictions. These CLI settings do not prove
		// provider or managed MCP isolation; generic MCP resource operations
		// remain available in supported releases. Keep the account's CLI auth.
		catalog, err := prepareLabCodexCatalog(ctx, bin, o)
		if err != nil {
			cleanup(true)
			return nil, err
		}
		args = append(args, "--strict-config", "-c", "model_catalog_json="+string(raw(catalog)))
		if !o.Coresearch {
			args = append(args, "--ignore-user-config")
		}
	} else if o.NoTools {
		// A run with no tools reads none of the person's config.toml either.
		args = append(args, "--strict-config", "--ignore-user-config")
	}
	if o.Lab || o.NoTools {
		for _, feature := range codexToolFeatures {
			args = append(args, "--disable", feature)
		}
		for _, setting := range codexToolSettings {
			args = append(args, "-c", setting)
		}
	}
	if o.Guest || o.Coresearch {
		// Login profiles replace the trusted run PATH before shell tools run.
		args = append(args, "-c", "allow_login_shell=false")
	}
	if !o.Coresearch || (o.Aristotle && o.Model != "") {
		args = append(args, "-m", model)
	}
	if o.Coresearch {
		args = append(args, "--ignore-user-config", "--ignore-rules", "--disable", "hooks", "--disable", "plugins", "--disable", "remote_plugin", "--disable", "multi_agent", "--disable", "skill_mcp_dependency_install", "--disable", "apps", "--disable", "memories")
		args = append(args, "-c", `project_root_markers=[".agent-owned"]`, "-c", `skills.bundled.enabled=false`)
		o.CLIPaths.ManagedSkills, err = SkillsDir("codex", o.Dir)
		if err != nil {
			cleanup(true)
			return nil, err
		}
		if o.SourcesURL != "" {
			args = append(args, "-c", fmt.Sprintf("mcp_servers.lyk_sources.url=%s", raw(o.SourcesURL)), "-c", `mcp_servers.lyk_sources.bearer_token_env_var="LYK_TOKEN"`)
		}
	} else {
		// A study run keeps the account's config.toml settings but none of the
		// person's own context: no memories, rules, hooks, plugins or ChatGPT
		// apps, whose connectors reach the web past the sources server.
		args = append(args, "--ignore-rules")
		for _, feature := range []string{"apps", "hooks", "memories", "multi_agent", "plugins", "remote_plugin", "skill_mcp_dependency_install"} {
			args = append(args, "--disable", feature)
		}
	}
	if clash := personalClash(personal, o); !o.Coresearch && !o.Lab && !o.NoTools && (clash != "" || personal.Unreadable) {
		// -c deep-merges into a personal entry of the same name, so its headers
		// would reach Lykeion's server. Only ignoring config.toml lets ours win.
		// Personal servers are not re-supplied: their secrets would sit in argv.
		// A config that cannot be read could start servers nothing turns off.
		args = append(args, "--ignore-user-config")
		if o.OnMessage != nil {
			text := "Your Codex config.toml has an MCP server named " + clash + ", which Lykeion uses; this run ignores your config.toml. Rename that entry to keep your Codex settings in Lykeion runs."
			if clash == "" {
				text = "Lykeion could not read your Codex config.toml, so this run ignores it. Fix the file to keep your Codex settings in Lykeion runs."
			}
			if err = o.OnMessage(Message{Type: "status", Content: raw(map[string]string{"type": "continuity", "message": text})}); err != nil {
				cleanup(true)
				return nil, err
			}
		}
	} else if !o.Coresearch && !o.Lab && !o.NoTools {
		if override, err := codexPersonalMCPOff(personal); err != nil {
			cleanup(true)
			return nil, err
		} else if override != "" {
			args = append(args, "-c", override)
		}
	}
	if o.DoorURL != "" {
		// The door's token stays out of argv: Codex reads it from the env.
		args = append(args, "-c", fmt.Sprintf("mcp_servers.lyk_door.url=%s", raw(o.DoorURL)), "-c", `mcp_servers.lyk_door.bearer_token_env_var="LYK_DOOR_TOKEN"`,
			"-c", fmt.Sprintf("mcp_servers.lyk_door.tool_timeout_sec=%d", int(doorCallTimeout.Seconds())))
	}
	if o.Lab && o.DoorURL != "" {
		args = append(args, "-c", `mcp_servers.lyk_door.enabled_tools=["call_tool"]`)
	}
	if o.OutputSchema != "" {
		// Replace only the adapter's prior file; never follow a planted link.
		schema := filepath.Join(o.Dir, ".lyk-output-schema.json")
		exists, err := regularFileExists(schema)
		if err == nil && exists {
			err = os.Remove(schema)
		}
		if err == nil {
			err = privateFile(schema, []byte(o.OutputSchema))
		}
		if err != nil {
			cleanup(true)
			return nil, err
		}
		args = append(args, "--output-schema", schema)
	}
	if o.ModelKey != "" {
		// A colleague's run reaches OpenAI through its pass-through. Its key
		// there stays out of argv. Codex tells its own provider by the name.
		args = append(args, "-c", `model_provider="lykeion"`, "-c", fmt.Sprintf(`model_providers.lykeion={name="OpenAI",base_url=%s,env_key="OPENAI_API_KEY",wire_api="responses"}`, raw(o.ModelURL+"/v1")))
	}
	args = append(args, "--cd", o.Dir)
	if o.Resume != "" {
		args = append(args, "resume", o.Resume)
	}
	args = append(args, "-")
	cmd, err := command(ctx, bin, prompt, o, args...)
	if err != nil {
		cleanup(true)
		return nil, err
	}
	if o.ModelKey != "" {
		cmd.Env = append(cmd.Env, "OPENAI_API_KEY="+o.ModelKey)
	}
	parse, finish := parseCodex(model), func(res *Result, _ emitMessage) { res.Model = model }
	if o.Input != nil {
		in := &codexInput{dir: o.Dir, open: map[string]int{}, done: make(chan struct{})}
		parse, finish = in.parse(parse), in.finish(ctx, model)
		go in.relay(o.Input)
	}
	return run(ctx, cmd, cleanup, parse, finish, o.OnMessage)
}

// codexInput takes messages for a running Codex turn. Codex exec reads no
// input mid-turn, so a message waits until the session has started and no
// item (a shell command, a tool call) is open, then the CLI is interrupted:
// SIGINT, then the kill path. The turn ends cleanly with the message in
// Result.Pending, for the caller to deliver by resuming the session.
type codexInput struct {
	dir                                                string
	mu                                                 sync.Mutex
	open                                               map[string]int
	pending                                            []string
	started, ended, interrupted, failed, usage, closed bool
	done                                               chan struct{}
}

func (in *codexInput) relay(input <-chan string) {
	for {
		select {
		case <-in.done:
			return
		case text, ok := <-input:
			if !ok {
				return
			}
			in.mu.Lock()
			// A message arriving as the turn ends has nowhere to go.
			if !in.closed {
				in.pending = append(in.pending, text)
				in.interrupt()
			}
			in.mu.Unlock()
		}
	}
}

// interrupt stops the turn once a message waits and nothing is open. Call
// with mu held.
func (in *codexInput) interrupt() {
	if in.interrupted || in.ended || !in.started || len(in.pending) == 0 || len(in.open) > 0 {
		return
	}
	in.interrupted = true
	go func() {
		_ = interruptProcessTree(in.dir)
		select {
		case <-in.done:
		case <-time.After(codexInterruptGrace):
			_ = stopProcessTree(in.dir)
		}
	}()
}

func (in *codexInput) parse(next parser) parser {
	return func(line []byte, emit emitMessage, res *Result) (bool, error) {
		ended, err := next(line, emit, res)
		var ev struct {
			Type string `json:"type"`
			Item struct {
				ID string `json:"id"`
			} `json:"item"`
		}
		_ = json.Unmarshal(line, &ev)
		in.mu.Lock()
		defer in.mu.Unlock()
		switch ev.Type {
		case "thread.started":
			in.started = true
		case "item.started":
			in.open[ev.Item.ID]++
		case "item.completed":
			if in.open[ev.Item.ID]--; in.open[ev.Item.ID] <= 0 {
				delete(in.open, ev.Item.ID)
			}
		case "turn.completed":
			in.usage = true
		}
		in.failed = in.failed || err != nil
		in.ended = in.ended || ended
		in.interrupt()
		return ended, err
	}
}

func (in *codexInput) finish(ctx context.Context, model string) func(*Result, emitMessage) {
	return func(res *Result, emit emitMessage) {
		res.Model = model
		in.mu.Lock()
		defer in.mu.Unlock()
		in.closed = true
		close(in.done)
		// Undelivered messages go back even with an error: the caller must
		// give them back to the server if it can't deliver them.
		res.Pending = in.pending
		if !in.interrupted {
			return
		}
		// The exit the interrupt caused is no failure; a bad event still is.
		if !in.failed && ctx.Err() == nil {
			res.Err, res.Reason = nil, ""
		}
		if !in.usage {
			// Usage arrives only with turn.completed: flag the cost, never zero.
			emit(Message{Type: "status", Content: raw(map[string]any{"type": "accounting", "model": model, "policy": "api_list_price_estimate", "priced": false, "conservative_upper_bound": false, "message": "Codex was interrupted to take a message before it reported this turn's usage, so the turn's cost is unknown."})})
		}
	}
}

// personalClash names a personal MCP entry that shares a Lykeion entry's name.
func personalClash(personal codexConfig, o ExecOptions) string {
	if _, ok := personal.MCPServers["lyk_door"]; ok && o.DoorURL != "" {
		return "lyk_door"
	}
	return ""
}

func parseCodex(model string) parser {
	terminalFailure := false
	return func(line []byte, emit emitMessage, res *Result) (bool, error) {
		var ev struct {
			Type     string `json:"type"`
			ThreadID string `json:"thread_id"`
			Message  string `json:"message"`
			Error    struct {
				Message string `json:"message"`
			} `json:"error"`
			Item  struct{ Type, Text, Tool, Server string } `json:"item"`
			Usage struct {
				Input      int64 `json:"input_tokens"`
				Cached     int64 `json:"cached_input_tokens"`
				CacheWrite int64 `json:"cache_write_input_tokens"`
				Output     int64 `json:"output_tokens"`
			} `json:"usage"`
		}
		if err := json.Unmarshal(line, &ev); err != nil {
			return false, fmt.Errorf("invalid Codex event: %w", err)
		}
		cp := append(json.RawMessage(nil), line...)
		switch ev.Type {
		case "thread.started":
			res.SessionID = ev.ThreadID
			emit(Message{Type: "log", Content: cp})
		case "item.completed":
			switch ev.Item.Type {
			case "agent_message":
				res.Output = ev.Item.Text
				emit(Message{Type: "text", Content: raw(ev.Item.Text)})
			case "reasoning":
				emit(Message{Type: "thinking", Content: raw(ev.Item.Text)})
			case "command_execution":
				emit(Message{Type: "tool_use", Tool: "shell", Content: cp})
			case "mcp_tool_call":
				emit(Message{Type: "tool_use", Tool: ev.Item.Tool, Server: ev.Item.Server, Content: cp})
			case "todo_list", "error":
				emit(Message{Type: "log", Content: cp})
			default:
				// Anything else is an action, file changes and web searches
				// among them, so the fence judges every item it doesn't know.
				tool := ev.Item.Tool
				if tool == "" {
					tool = ev.Item.Type
				}
				emit(Message{Type: "tool_use", Tool: tool, Content: cp})
			}
		case "turn.completed":
			v := ev.Usage
			if v.Input < 0 || v.Output < 0 || v.Cached < 0 || v.CacheWrite < 0 || v.Cached > v.Input || v.CacheWrite > v.Input-v.Cached {
				return false, errors.New("invalid Codex usage: negative or inconsistent token counts")
			}
			ordinary := v.Input - v.Cached - v.CacheWrite
			var u Usage
			if len(res.Usage) > 0 {
				u = res.Usage[0]
			} else {
				u.Model = model
			}
			if ordinary > math.MaxInt64-u.InputTokens || v.Output > math.MaxInt64-u.OutputTokens || v.Cached > math.MaxInt64-u.CacheReadTokens || v.CacheWrite > math.MaxInt64-u.CacheWriteTokens {
				return false, errors.New("invalid Codex usage: aggregate token count overflow")
			}
			u.InputTokens += ordinary
			u.CacheReadTokens += v.Cached
			u.CacheWriteTokens += v.CacheWrite
			u.OutputTokens += v.Output
			res.Usage = []Usage{u}
			// The stream may report a reconnect before completing successfully.
			if !terminalFailure {
				res.Err, res.Reason = nil, ""
			}
			upper := pricing.ConservativeUpperBound(model, u.InputTokens, u.CacheReadTokens, u.CacheWriteTokens)
			message := "Standard API list-price estimate with no Fast tier requested; not ChatGPT billed spend."
			if upper {
				message += " Per-request pricing bands are unavailable; long-context rates applied to all aggregate tokens are a conservative upper bound."
			}
			_, priced := pricing.Prices[model]
			emit(Message{Type: "status", Content: cp})
			emit(Message{Type: "status", Content: raw(map[string]any{"type": "accounting", "model": model, "policy": "api_list_price_estimate", "priced": priced, "conservative_upper_bound": upper, "message": message})})
			return true, nil
		case "turn.failed":
			terminalFailure = true
			detail := ev.Error.Message
			if detail == "" {
				detail = "Codex turn failed without details"
			} else {
				res.Reason = classify(detail)
			}
			res.Err = errors.New(detail)
			return true, nil
		case "error":
			if terminalFailure {
				break
			}
			detail := ev.Message
			if detail == "" {
				detail = "Codex error without details"
				res.Reason = ""
			} else {
				res.Reason = classify(detail)
			}
			reconnect := strings.HasPrefix(strings.ToLower(strings.TrimSpace(ev.Message)), "reconnecting")
			terminalFailure = !reconnect && res.Reason != ReasonProviderNetwork
			res.Err = errors.New(detail)
		default:
			emit(Message{Type: "log", Content: cp})
		}
		return false, nil
	}
}

// Project configuration is a reserved daemon-owned tree in a chat. Replacing
// it through the pinned chat root prevents stale local settings from reaching
// the CLI without touching account authentication or session state.
func prepareCoresearchCodexProject(dir, account string) error {
	project := filepath.Join(dir, ".codex")
	rel, err := filepath.Rel(project, account)
	if err != nil || rel == "." || (!strings.HasPrefix(rel, ".."+string(os.PathSeparator)) && rel != "..") {
		return errors.New("Coresearch account home overlaps managed project configuration")
	}
	canonical, err := filepath.EvalSymlinks(account)
	if err != nil {
		return err
	}
	rel, err = filepath.Rel(project, canonical)
	if err != nil || rel == "." || (!strings.HasPrefix(rel, ".."+string(os.PathSeparator)) && rel != "..") {
		return errors.New("Coresearch account home overlaps managed project configuration")
	}
	// Filesystem identity also covers case-insensitive aliases that lexical
	// relative paths cannot recognize.
	projectInfo, statErr := os.Lstat(project)
	if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
		return statErr
	}
	if statErr == nil && projectInfo.IsDir() {
		for current := canonical; ; current = filepath.Dir(current) {
			info, err := os.Stat(current)
			if err != nil {
				return err
			}
			if os.SameFile(projectInfo, info) {
				return errors.New("Coresearch account home overlaps managed project configuration")
			}
			if current == filepath.Dir(current) {
				break
			}
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	info, err := root.Lstat(".codex")
	if err == nil && info.IsDir() {
		// Empty the folder in place. On Linux, removing it would detach the
		// read-only mount a sandbox already running here holds on it, leaving
		// that process a writable folder of the same name.
		sub, err := root.OpenRoot(".codex")
		if err != nil {
			return err
		}
		defer sub.Close()
		f, err := sub.Open(".")
		if err != nil {
			return err
		}
		names, err := f.Readdirnames(-1)
		f.Close()
		if err != nil {
			return err
		}
		for _, name := range names {
			if err = sub.RemoveAll(name); err != nil {
				return err
			}
		}
		return root.Chmod(".codex", 0700)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err = root.RemoveAll(".codex"); err != nil {
		return err
	}
	return root.MkdirAll(".codex", 0700)
}

// Model tool_mode is independent of the code_mode feature flag. A bundled
// model requesting code mode hides direct MCP tools when the host is disabled.
// Read only the binary's offline catalog; no provider refresh is requested.
func prepareLabCodexCatalog(ctx context.Context, bin string, o ExecOptions) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, codexCatalogTimeout)
	defer cancel()
	cmd, err := command(ctx, bin, "", o, "debug", "models", "--bundled")
	if err != nil {
		return "", err
	}
	var data []byte
	parse := func(line []byte, _ emitMessage, _ *Result) (bool, error) {
		if len(data)+len(line)+1 > codexCatalogLimit {
			return false, errors.New("Codex lab catalog exceeds size limit")
		}
		data = append(data, line...)
		data = append(data, '\n')
		return json.Valid(data), nil
	}
	session, err := run(ctx, cmd, func(bool) {}, parse, nil, func(Message) error { return nil })
	if err != nil {
		return "", err
	}
	if result := <-session.Done; result.Err != nil {
		return "", fmt.Errorf("load offline Codex lab catalog: %w", result.Err)
	}
	var catalog struct {
		Models []map[string]json.RawMessage `json:"models"`
	}
	if err := json.Unmarshal(data, &catalog); err != nil {
		return "", fmt.Errorf("parse Codex lab catalog: %w", err)
	}
	if len(catalog.Models) == 0 {
		return "", errors.New("Codex lab catalog is empty")
	}
	for _, model := range catalog.Models {
		if model == nil {
			return "", errors.New("Codex lab catalog contains a null model")
		}
		model["tool_mode"] = raw("direct")
		model["apply_patch_tool_type"] = raw(nil)
		model["shell_type"] = raw("disabled")
		model["experimental_supported_tools"] = raw([]string{})
		model["multi_agent_version"] = raw("disabled")
		for _, key := range []string{"supports_parallel_tool_calls", "supports_search_tool", "include_skills_usage_instructions", "include_plugin_usage_instructions", "include_apps_usage_instructions"} {
			model[key] = raw(false)
		}
	}
	path := filepath.Join(o.Dir, ".lyk-codex-models.json")
	exists, err := regularFileExists(path)
	if err == nil && exists {
		err = os.Remove(path)
	}
	if err == nil {
		err = privateFile(path, raw(catalog))
	}
	return path, err
}
