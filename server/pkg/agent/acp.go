package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// ACP runs a provider over the Agent Client Protocol (agentclientprotocol.com,
// protocol version 1) on the CLI's stdio.
type ACP struct {
	Provider Provider
	Bin      string
}

var (
	// acpStartTimeout bounds initialize and session/new; a CLI that doesn't
	// answer them is broken.
	acpStartTimeout = 60 * time.Second
	// acpExitGrace is how long the agent has to answer a cancel or to exit
	// once its input ends, before its process group is killed.
	acpExitGrace = 2 * time.Second
)

var errResumeRefused = errors.New("the CLI refused to resume the session")

type acpInit struct {
	AgentCapabilities struct {
		LoadSession     bool `json:"loadSession"`
		MCPCapabilities struct {
			HTTP bool `json:"http"`
		} `json:"mcpCapabilities"`
	} `json:"agentCapabilities"`
}

// acpNewSession is session/new's answer; session/load's carries the same
// model fields. Models come either as the legacy session models or as a
// session config option of category model.
type acpNewSession struct {
	SessionID     string            `json:"sessionId"`
	ConfigOptions []acpConfigOption `json:"configOptions"`
	Models        struct {
		CurrentModelID  string `json:"currentModelId"`
		AvailableModels []struct {
			ModelID     string `json:"modelId"`
			Name        string `json:"name"`
			Description string `json:"description"`
		} `json:"availableModels"`
	} `json:"models"`
}

type acpConfigValue struct {
	Value       string `json:"value"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

type acpConfigOption struct {
	ID           string `json:"id"`
	Category     string `json:"category"`
	CurrentValue string `json:"currentValue"`
	// Options are values, or groups of values.
	Options []struct {
		acpConfigValue
		Options []acpConfigValue `json:"options"`
	} `json:"options"`
}

func (s acpNewSession) modelOption() *acpConfigOption {
	for i := range s.ConfigOptions {
		if s.ConfigOptions[i].Category == "model" {
			return &s.ConfigOptions[i]
		}
	}
	return nil
}

func (s acpNewSession) current() string {
	if opt := s.modelOption(); opt != nil {
		return opt.CurrentValue
	}
	return s.Models.CurrentModelID
}

func (s acpNewSession) models() []Model {
	var values []acpConfigValue
	if opt := s.modelOption(); opt != nil {
		for _, v := range opt.Options {
			if v.Value != "" {
				values = append(values, v.acpConfigValue)
			}
			values = append(values, v.Options...)
		}
	} else {
		for _, m := range s.Models.AvailableModels {
			values = append(values, acpConfigValue{m.ModelID, m.Name, m.Description})
		}
	}
	var models []Model
	for _, v := range values {
		label := v.Name
		if label == "" {
			label = v.Value
		}
		models = append(models, Model{Value: v.Value, Label: label, Description: v.Description})
	}
	return models
}

// acpTool is one tool call as its updates have described it so far.
type acpTool struct {
	kind, title, status string
	judged              [2]string // kind and title its last tool_use carried
	emitted, rejected   bool      // a tool_use was emitted; its permission was refused
}

// acpRun is one launched agent: the connection, and the state its output
// and its driver share.
type acpRun struct {
	a ACP
	o ExecOptions
	c *acpConn
	// Output goroutine only: the calls by toolCallId, and the message or
	// thought chunks not yet emitted.
	tools     map[string]acpTool
	chunk     strings.Builder
	chunkType string // "text" or "thinking"

	mu     sync.Mutex
	replay bool // a session/load is replaying history
	text   strings.Builder
	cost   *float64 // what usage_update messages say this run cost
	ticks  *float64 // what Grok's ticks add up to, which wins over cost
	total  float64  // with SessionCost, the session's cost as last known
	usage  Usage
	// counted is, with RunningTokens, the agent's totals already in usage. It
	// starts at zero because each Hermes run starts its own gateway, which
	// holds the totals (TestHermesRunsShareNoGateway).
	counted Usage
	// unpriced says a turn had no ticks: where others had some, their sum is
	// too low, so the cost is unknown.
	unpriced                               bool
	sessionID                              string
	pending                                []string
	inflight, cancelled, closed, usageSeen bool
}

// acpBaseline is an ACP session's usage baseline: what it had cost in all,
// as the CLI last reported it, when a run on it ended.
type acpBaseline struct {
	CostUSD float64 `json:"cost_usd"`
}

// acpPriorCost is what the session o resumes had cost before this run. A
// missing or unreadable baseline counts as nothing, so spend is never
// understated.
func acpPriorCost(o ExecOptions) float64 {
	var b acpBaseline
	if o.Resume == "" || json.Unmarshal(o.ClaudeBaseline, &b) != nil {
		return 0
	}
	return max(0, b.CostUSD)
}

func (a ACP) bin() string {
	if a.Bin != "" {
		return a.Bin
	}
	return a.Provider.Bin
}

// alwaysHTTPDoor: Antigravity's docs give it HTTP MCP servers, which need a
// process per session, a flag that must be on argv before initialize.
func (a ACP) alwaysHTTPDoor() bool { return a.Provider.Key == "antigravity" }

func (a ACP) args(o ExecOptions) []string {
	args := slices.Clone(a.Provider.Args)
	if o.DoorURL != "" && a.alwaysHTTPDoor() {
		args = append(args, "--process-per-session")
	}
	// xAI runs Grok's web search inside the model's answer, so it asks no
	// permission the fence could refuse. The flag is grok's own, so it goes first.
	if a.Provider.Key == "grok" && !o.nativeWebSearch() {
		args = append([]string{"--disable-web-search"}, args...)
	}
	return args
}

// launch starts the agent through the sandbox and supervisor and runs drive
// beside it. drive's Result decides the run's outcome; the agent's own exit
// only reports a failure drive saw as a lost agent. metered lets OpenCode's
// OpenRouter calls be counted (openRouterMeter).
func (a ACP) launch(ctx context.Context, o ExecOptions, args []string, metered bool, drive func(context.Context, *acpRun) Result) (*Session, error) {
	key := ""
	if a.Provider.Key == "opencode" && !o.Guest {
		key = o.OpenRouterKey
	}
	o.OnMessage = blankKeyInMessages(key, o.OnMessage)
	_, cleanup, err := prepareScratch(&o, a.Provider.Key)
	if err != nil {
		return nil, err
	}
	// The run's context outlives ctx so a cancel can reach the agent first.
	runCtx, kill := context.WithCancel(context.WithoutCancel(ctx))
	// release ends what runs beside the agent: the run's private home and
	// Hermes's gateway, or OpenCode's meter.
	release := func() {}
	var meter *openRouterMeter
	var startMeter func() (string, error)
	if metered {
		startMeter = func() (string, error) {
			m, err := startOpenRouterMeter()
			if err != nil {
				return "", err
			}
			meter, release = m, m.close
			return m.url(), nil
		}
	}
	fail := func(err error) (*Session, error) {
		release()
		kill()
		cleanup(true)
		return nil, err
	}
	var extra []string
	var r *acpRun
	// ready runs once the agent's process is recorded, before it starts.
	ready := func() error { return nil }
	bin := a.bin()
	// endHome saves the run's session, then removes its private home.
	endHome := func(home string, save func(home, store, id string) error) {
		r.mu.Lock()
		id := r.sessionID
		r.mu.Unlock()
		// A session that fails to save only makes a later resume refused, and
		// the daemon then starts a fresh one.
		if err := save(home, o.HomeSessions, id); err != nil {
			slog.Warn("keep run session", "path", home, "err", err)
		}
		removeRunHome(home)
	}
	// Hermes and Grok have a private home for a guest's run too.
	if !o.Guest || a.Provider.Key == "hermes" || a.Provider.Key == "grok" {
		owner, err := os.UserHomeDir()
		if err == nil && !o.Guest {
			extra, err = acpEnv(a.Provider, owner, o, startMeter)
		}
		if err != nil {
			return fail(err)
		}
		if a.Provider.Key == "hermes" {
			root := ""
			if o.Guest {
				// A guest's Hermes setup is in the guest's home (childEnv's
				// HOME); the tools stay the owner's.
				guest := o.ConfigHome
				if guest == "" {
					guest = filepath.Join(o.Dir, ".cli-home")
				}
				root = filepath.Join(guest, ".hermes")
				extra = append(extra, "HERMES_RUNTIME_DIR="+filepath.Join(owner, ".hermes", "tools"))
			} else if root, err = hermesProfileRoot(owner); err != nil {
				return fail(err)
			}
			checkout, generation, err := HermesInstall(owner)
			if err != nil {
				return fail(err)
			}
			var entry []string
			bin, entry = hermesEntry(checkout, generation)
			args = append(slices.Clone(entry), args...)
			home, err := prepareHermesHome(root)
			if err != nil {
				return fail(err)
			}
			release = func() { removeRunHome(home) }
			o.CLIPaths.RunHome = home
			// Stands in for the install's state folder, which the run may
			// neither read nor lock (hermes_install.go).
			state := filepath.Join(home, "install-state")
			if err := os.Mkdir(state, 0o700); err != nil {
				return fail(err)
			}
			if err := restoreHermesSession(o.HomeSessions, o.Resume, home); err != nil {
				return fail(err)
			}
			extra = append(extra, "HERMES_HOME="+home, "HERMES_INSTALL_STATE_DIR="+state)
			gatewayEnv, gatewayBin := slices.Clone(extra), bin
			// The gateway starts once the supervisor has published the run's
			// .agent-process, before acp is let run: bubblewrap binds that
			// file read-only and refuses to start while it is absent.
			ready = func() error {
				stop, err := startHermesGateway(ctx, o, gatewayEnv, home, gatewayBin, entry)
				if err != nil {
					return err
				}
				release = func() {
					stop()
					endHome(home, saveHermesSession)
				}
				return nil
			}
		}
		if a.Provider.Key == "grok" {
			home, err := prepareGrokHome(o.nativeWebSearch())
			if err != nil {
				return fail(err)
			}
			release = func() { removeRunHome(home) }
			o.CLIPaths.RunHome = home
			if err := restoreGrokSession(o.HomeSessions, o.Resume, home); err != nil {
				return fail(err)
			}
			// Without a sign-in the run still starts, and Grok asks for one.
			lent, err := lendGrokSignIn(ctx, bin, owner, home, nil)
			if err != nil && ctx.Err() == nil {
				slog.Warn("lend Grok sign-in", "path", home, "err", err)
			}
			extra = append(extra, grokEnv(home)...)
			if !o.nativeWebSearch() {
				// What xAI runs inside the answer, web search and code. One switch
				// covers them and Grok's own web search, so a run that may search
				// keeps them all. X search is apart: grokNoWebHook refuses it.
				extra = append(extra, "GROK_BACKEND_SEARCH=false")
			}
			if o.Guest && o.CacheDir != "" {
				// A guest can't read the owner's unpacked runtime, so Grok unpacks
				// its own, 356 MB, for every run. It is code a run can change, so
				// it is never kept for another.
				dir, err := makeGrokRuntime(o)
				if err != nil {
					return fail(err)
				}
				extra = append(extra, "GROK_AGENT_HOST_RUNTIME_DIR="+dir)
			}
			ready = func() error {
				keepCtx, stop := context.WithCancel(ctx)
				kept := make(chan struct{})
				go func() { keepGrokSignIn(keepCtx, bin, owner, home, lent); close(kept) }()
				release = func() {
					stop()
					<-kept
					dropSignIn(home)
					endHome(home, saveGrokSession)
				}
				return nil
			}
		}
	}
	cmd, err := command(runCtx, bin, "", o, args...)
	if err != nil {
		return fail(err)
	}
	cmd.Env = append(cmd.Env, extra...)
	if key != "" {
		cmd.Env = append(cmd.Env, openRouterKeyEnv+"="+key)
	}
	stdin, input, err := os.Pipe()
	if err != nil {
		return fail(err)
	}
	defer stdin.Close()
	cmd.Stdin = stdin
	r = &acpRun{a: a, o: o, c: newACPConn(input), tools: map[string]acpTool{}, total: acpPriorCost(o)}
	r.c.notify, r.c.request, r.c.replied = r.update, r.permit, r.settle
	outcome := make(chan Result, 1)
	finish := func(res *Result, emit emitMessage) {
		r.settle(emit)
		release()
		removeRunCache(o.CacheDir, a.Provider.Key, o.Dir)
		r.c.close()
		out := <-outcome
		res.SessionID, res.Model, res.Output, res.ResumeRefused, res.Pending = out.SessionID, out.Model, out.Output, out.ResumeRefused, out.Pending
		r.mu.Lock()
		cost := r.cost
		res.ClaudeSnapshot = o.ClaudeBaseline
		if cost != nil {
			if a.Provider.SessionCost {
				res.ClaudeSnapshot, _ = json.Marshal(acpBaseline{CostUSD: r.total})
			}
		}
		if r.ticks != nil {
			cost = r.ticks
			if r.unpriced {
				cost = nil
			}
		}
		u := r.usage
		u.CostUSD = cost
		counted := false
		if meter != nil {
			var spent Usage
			if spent, counted = meter.usage(); counted {
				u = spent
				if u.CostUSD == nil {
					u.CostUSD = cost
				}
			}
		}
		if r.usageSeen || cost != nil || counted {
			u.Model = out.Model
			if u.Model == "" {
				u.Model = "unknown"
			}
			res.Usage = []Usage{u}
		}
		r.mu.Unlock()
		if errors.Is(out.Err, errACPGone) && res.Err != nil {
			out.Err = errors.Join(out.Err, res.Err) // how it exited
		}
		res.Err, res.Reason = out.Err, out.Reason
	}
	session, err := run(runCtx, cmd, cleanup, r.c.parse, finish, o.OnMessage, ready)
	if err != nil {
		input.Close()
		release()
		kill()
		return nil, err
	}
	go func() {
		out := drive(ctx, r)
		r.c.closeInput()
		if ctx.Err() != nil {
			kill()
		} else {
			select {
			case <-r.c.gone:
			case <-time.After(acpExitGrace):
				if stopProcessTree(o.Dir) != nil {
					kill()
				}
			}
		}
		outcome <- out
	}()
	return blankKeyInResult(key, session), nil
}

func (a ACP) Execute(ctx context.Context, prompt string, o ExecOptions) (*Session, error) {
	return a.launch(ctx, o, a.args(o), true, func(ctx context.Context, r *acpRun) Result { return r.drive(ctx, prompt) })
}

// ACPProbe is the no-prompt health check: initialize + session/new + close.
func ACPProbe(ctx context.Context, p Provider, bin string, o ExecOptions) (models []Model, reason string, err error) {
	a := ACP{Provider: p, Bin: bin}
	o.OnMessage = func(Message) error { return nil }
	s, err := a.launch(ctx, o, a.args(o), false, func(ctx context.Context, r *acpRun) Result {
		init, err := r.initialize(ctx)
		if err != nil {
			return r.failed(ctx, err)
		}
		servers, err := r.door(init)
		if err != nil {
			return r.failed(ctx, err)
		}
		var s acpNewSession
		if err := r.startCall(ctx, "session/new", map[string]any{"cwd": r.o.Dir, "mcpServers": servers}, &s); err != nil {
			return r.failed(ctx, err)
		}
		models = FitModels(s.models(), s.current())
		return Result{}
	})
	if err != nil {
		return nil, ReasonCLIBroken, err
	}
	res := <-s.Done
	if res.Err != nil {
		return nil, res.Reason, res.Err
	}
	return models, "", nil
}

// startCall is a start-up request, which must be answered in time.
func (r *acpRun) startCall(ctx context.Context, method string, params, out any) error {
	tctx, cancel := context.WithTimeout(ctx, acpStartTimeout)
	defer cancel()
	err := r.c.call(tctx, method, params, out)
	if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
		return fmt.Errorf("ACP %s: no answer within %v", method, acpStartTimeout)
	}
	return err
}

func (r *acpRun) initialize(ctx context.Context) (acpInit, error) {
	var init acpInit
	err := r.startCall(ctx, "initialize", map[string]any{
		"protocolVersion":    1,
		"clientCapabilities": map[string]any{"fs": map[string]bool{"readTextFile": false, "writeTextFile": false}, "terminal": false},
		"clientInfo":         map[string]string{"name": "lykeion", "version": "1"},
	}, &init)
	return init, err
}

// door is the one MCP server the agent gets. The token travels in the
// session/new message on stdin, never in argv.
func (r *acpRun) door(init acpInit) ([]any, error) {
	o := r.o
	if o.DoorURL == "" {
		return []any{}, nil
	}
	if init.AgentCapabilities.MCPCapabilities.HTTP || r.a.alwaysHTTPDoor() {
		return []any{map[string]any{"type": "http", "name": doorServer, "url": o.DoorURL,
			"headers": []map[string]string{{"name": "Authorization", "value": "Bearer " + o.DoorToken}}}}, nil
	}
	if o.RelayBin == "" {
		return nil, errors.New("the CLI takes only stdio MCP servers and no door relay was given")
	}
	return []any{map[string]any{"name": doorServer, "command": o.RelayBin, "args": []string{"door-relay"},
		"env": []map[string]string{{"name": "LYK_DOOR_URL", "value": o.DoorURL}, {"name": "LYK_DOOR_TOKEN", "value": o.DoorToken}}}}, nil
}

// failed maps a start-up or turn error to a Result.
func (r *acpRun) failed(ctx context.Context, err error) Result {
	var rerr *rpcError
	switch {
	case ctx.Err() != nil:
		return Result{Err: ctx.Err(), Reason: ReasonRuntimeOffline}
	case errors.As(err, &rerr):
		// ACP's auth_required is -32000.
		if rerr.Code == -32000 || strings.Contains(strings.ToLower(rerr.Message), "authenticat") {
			return Result{Err: err, Reason: ReasonSignIn}
		}
		return Result{Err: err, Reason: classify(rerr.Error())}
	}
	// The agent exited, stopped answering or can't be written to.
	return Result{Err: err, Reason: ReasonCLIBroken}
}

func (r *acpRun) drive(ctx context.Context, prompt string) (res Result) {
	o := r.o
	done := make(chan struct{})
	if o.Input != nil {
		go r.relay(o.Input, done)
	}
	defer func() {
		r.mu.Lock()
		r.closed = true
		res.Pending, r.pending = r.pending, nil
		res.SessionID = r.sessionID
		r.mu.Unlock()
		close(done)
	}()
	init, err := r.initialize(ctx)
	if err != nil {
		return r.failed(ctx, err)
	}
	servers, err := r.door(init)
	if err != nil {
		return r.failed(ctx, err)
	}
	var s acpNewSession
	if o.Resume != "" {
		if !init.AgentCapabilities.LoadSession {
			return Result{Err: errResumeRefused, ResumeRefused: true}
		}
		r.mu.Lock()
		r.replay = true
		r.mu.Unlock()
		err := r.startCall(ctx, "session/load", map[string]any{"sessionId": o.Resume, "cwd": o.Dir, "mcpServers": servers}, &s)
		r.mu.Lock()
		r.replay = false
		r.mu.Unlock()
		var rerr *rpcError
		if errors.As(err, &rerr) && ctx.Err() == nil {
			return Result{Err: fmt.Errorf("%w: %v", errResumeRefused, err), ResumeRefused: true}
		}
		if err != nil {
			return r.failed(ctx, err)
		}
		r.sessionID = o.Resume
	} else {
		if err := r.startCall(ctx, "session/new", map[string]any{"cwd": o.Dir, "mcpServers": servers}, &s); err != nil {
			return r.failed(ctx, err)
		}
		r.sessionID = s.SessionID
	}
	model := s.current()
	if o.Model != "" {
		model = o.Model
		method, params := "session/set_model", map[string]any{"sessionId": r.sessionID, "modelId": o.Model}
		if opt := s.modelOption(); opt != nil {
			method, params = "session/set_config_option", map[string]any{"sessionId": r.sessionID, "configId": opt.ID, "value": o.Model}
		}
		if err := r.startCall(ctx, method, params, nil); err != nil {
			return r.failed(ctx, err)
		}
	}
	text := prompt
	if o.Instructions != "" {
		text = "<instructions>\n" + o.Instructions + "\n</instructions>\n\n" + text
	}
	if o.OutputSchema != "" {
		text += "\n\nFinish by calling the lyk_door tool submit_output with your final answer."
	}
	var steered []string // the comments this turn's prompt carries
	for {
		stop, err := r.turn(ctx, text)
		if err != nil {
			// A turn that never answered didn't take its comments.
			r.mu.Lock()
			r.pending = append(steered, r.pending...)
			r.mu.Unlock()
			out := r.failed(ctx, err)
			out.Model = model
			return out
		}
		switch stop {
		case "end_turn", "cancelled":
			// A message that came in during the turn is the next prompt.
			r.mu.Lock()
			steered, r.pending = r.pending, nil
			r.closed = len(steered) == 0
			r.mu.Unlock()
			if len(steered) > 0 {
				text = strings.Join(steered, "\n\n")
				continue
			}
			if stop == "cancelled" {
				return Result{Err: errors.New("the agent cancelled its turn"), Reason: ReasonAgentError, Model: model}
			}
		case "max_tokens":
			return Result{Err: errors.New("the agent reached its token limit"), Reason: ReasonContextExhausted, Model: model}
		case "refusal":
			return Result{Err: errors.New("the agent refused to continue"), Reason: ReasonAgentError, Model: model}
		default:
			return Result{Err: fmt.Errorf("the agent stopped: %s", stop), Reason: ReasonAgentError, Model: model}
		}
		out := Result{Model: model}
		if o.OutputSchema == "" {
			r.mu.Lock()
			out.Output = r.text.String()
			r.mu.Unlock()
			return out
		}
		// The hand-in is only ever a schema-valid submit_output, never final text.
		if o.Submitted != nil {
			if v, ok := o.Submitted(); ok {
				out.Output = v
				return out
			}
		}
		out.Err, out.Reason = errors.New("the agent finished without calling submit_output"), ReasonHandInInvalid
		return out
	}
}

// turn sends one prompt and waits for its stop reason. On ctx's end it
// cancels the turn and gives the agent a grace period to answer.
func (r *acpRun) turn(ctx context.Context, text string) (string, error) {
	r.mu.Lock()
	r.text.Reset()
	r.mu.Unlock()
	ch, err := r.c.start("session/prompt", map[string]any{"sessionId": r.sessionID, "prompt": []map[string]string{{"type": "text", "text": text}}})
	if err != nil {
		return "", err
	}
	r.mu.Lock()
	r.inflight, r.cancelled = true, false
	cancel := len(r.pending) > 0 && r.cancelTurn()
	r.mu.Unlock()
	if cancel {
		r.sendCancel()
	}
	var resp struct {
		StopReason string `json:"stopReason"`
		Usage      *struct {
			Input      int64 `json:"inputTokens"`
			Output     int64 `json:"outputTokens"`
			CacheRead  int64 `json:"cachedReadTokens"`
			CacheWrite int64 `json:"cachedWriteTokens"`
			Total      int64 `json:"totalTokens"`
		} `json:"usage"`
		Meta json.RawMessage `json:"_meta"`
	}
	err = r.c.await(ctx, ch, &resp)
	if ctx.Err() != nil {
		_ = r.c.notifyAgent("session/cancel", map[string]string{"sessionId": r.sessionID})
		grace, cancel := context.WithTimeout(context.Background(), acpExitGrace)
		_ = r.c.await(grace, ch, nil)
		cancel()
		r.mu.Lock()
		r.unpriced = true
		r.mu.Unlock()
		return "", ctx.Err()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.inflight = false
	var t Usage
	var total int64
	var ticks *int64
	seen := false
	if u := resp.Usage; err == nil && u != nil {
		t = Usage{InputTokens: u.Input, OutputTokens: u.Output, CacheReadTokens: u.CacheRead, CacheWriteTokens: u.CacheWrite}
		total, seen = u.Total, true
	} else if err == nil {
		// Grok puts each prompt's counts and cost in _meta. Any other shape
		// there is not usage.
		var meta struct {
			Usage *struct {
				Input      int64  `json:"inputTokens"`
				Output     int64  `json:"outputTokens"`
				CacheRead  int64  `json:"cachedReadTokens"`
				CacheWrite int64  `json:"cacheCreationTokens"`
				Ticks      *int64 `json:"costUsdTicks"`
				Incomplete bool   `json:"usageIsIncomplete"`
				Partial    bool   `json:"costIsPartial"`
			} `json:"usage"`
		}
		if json.Unmarshal(resp.Meta, &meta) == nil && meta.Usage != nil {
			m := meta.Usage
			t = Usage{InputTokens: m.Input, OutputTokens: m.Output, CacheReadTokens: m.CacheRead, CacheWriteTokens: m.CacheWrite}
			seen = true
			if !m.Incomplete && !m.Partial && m.Ticks != nil && *m.Ticks >= 0 {
				ticks = m.Ticks
			}
		}
	}
	if ticks == nil {
		r.unpriced = true
	} else {
		cost := float64(*ticks) / 1e10 // Grok's ticks per dollar
		if r.ticks != nil {
			cost += *r.ticks
		}
		r.ticks = &cost
	}
	if seen {
		t.InputTokens, t.OutputTokens = max(0, t.InputTokens), max(0, t.OutputTokens)
		t.CacheReadTokens, t.CacheWriteTokens = max(0, t.CacheReadTokens), max(0, t.CacheWriteTokens)
		if r.a.Provider.RunningTokens {
			t = r.newTokens(t, total)
		} else if t.CacheReadTokens+t.CacheWriteTokens <= t.InputTokens {
			// Usage counts input apart from cached input, where ACP's input
			// tokens hold it.
			t.InputTokens -= t.CacheReadTokens + t.CacheWriteTokens
		}
		r.usage.InputTokens += t.InputTokens
		r.usage.OutputTokens += t.OutputTokens
		r.usage.CacheReadTokens += t.CacheReadTokens
		r.usage.CacheWriteTokens += t.CacheWriteTokens
		r.usageSeen = true
	}
	return resp.StopReason, err
}

// newTokens is what an agent's token totals add to those counted before. A
// count that went down means the agent started over, so all of it is new. An
// agent that starts over and is past every earlier count by the end of its
// next turn goes unnoticed, and the run is undercounted.
//
// Hermes leaves cache writes out (acp_adapter/gateway_session_meta.py:175
// turn_usage), but its total holds them: input, cache reads and writes and
// output, never reasoning apart from output (agent/usage_pricing.py:90-95
// CanonicalUsage.prompt_tokens and total_tokens, 840fdbe1). Through Codex it
// is Codex's own total (agent/codex_runtime.py:209). Call with mu held.
func (r *acpRun) newTokens(t Usage, total int64) Usage {
	if t.CacheWriteTokens == 0 {
		t.CacheWriteTokens = max(0, total-t.InputTokens-t.OutputTokens-t.CacheReadTokens)
	}
	was := r.counted
	r.counted = t
	if t.InputTokens < was.InputTokens || t.OutputTokens < was.OutputTokens || t.CacheReadTokens < was.CacheReadTokens || t.CacheWriteTokens < was.CacheWriteTokens {
		return t
	}
	t.InputTokens -= was.InputTokens
	t.OutputTokens -= was.OutputTokens
	t.CacheReadTokens -= was.CacheReadTokens
	t.CacheWriteTokens -= was.CacheWriteTokens
	return t
}

// cancelTurn marks the turn in flight cancelled, reporting whether the
// caller must send the cancel. Call with mu held; send after unlocking, as
// the output goroutine needs mu while the agent may be blocked writing.
func (r *acpRun) cancelTurn() bool {
	if r.inflight && !r.cancelled {
		r.cancelled = true
		return true
	}
	return false
}

func (r *acpRun) sendCancel() {
	_ = r.c.notifyAgent("session/cancel", map[string]string{"sessionId": r.sessionID})
}

// relay takes messages for the running session: each cancels the turn in
// flight and is sent as the next prompt once the turn has answered.
func (r *acpRun) relay(input <-chan string, done <-chan struct{}) {
	for {
		select {
		case <-done:
			return
		case text, ok := <-input:
			if !ok {
				return
			}
			r.mu.Lock()
			// A message arriving as the run ends has nowhere to go.
			cancel := false
			if !r.closed {
				r.pending = append(r.pending, text)
				cancel = r.cancelTurn()
			}
			r.mu.Unlock()
			if cancel {
				r.sendCancel()
			}
		}
	}
}

// update normalizes session/update notifications into messages.
func (r *acpRun) update(method string, params json.RawMessage, emit emitMessage, _ *Result) {
	if method != "session/update" {
		return
	}
	var p struct {
		Update struct {
			SessionUpdate string `json:"sessionUpdate"`
			Content       struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
			ToolCallID string `json:"toolCallId"`
			Kind       string `json:"kind"`
			Title      string `json:"title"`
			Status     string `json:"status"`
			Cost       *struct {
				Amount   float64 `json:"amount"`
				Currency string  `json:"currency"`
			} `json:"cost"`
		} `json:"update"`
	}
	// The content field differs by update kind; decode what fits.
	_ = json.Unmarshal(params, &p)
	u := p.Update
	r.mu.Lock()
	replay := r.replay
	r.mu.Unlock()
	if u.SessionUpdate == "usage_update" && u.Cost != nil && u.Cost.Currency == "USD" {
		r.addCost(u.Cost.Amount)
	}
	if replay {
		return
	}
	switch u.SessionUpdate {
	case "agent_message_chunk", "agent_thought_chunk":
		if u.Content.Type != "text" {
			break
		}
		kind := "text"
		if u.SessionUpdate == "agent_thought_chunk" {
			kind = "thinking"
		} else {
			r.mu.Lock()
			r.text.WriteString(u.Content.Text)
			r.mu.Unlock()
		}
		// Consecutive chunks make one message.
		if kind != r.chunkType {
			r.flushChunks(emit)
			r.chunkType = kind
		}
		r.chunk.WriteString(u.Content.Text)
	case "tool_call", "tool_call_update":
		r.flushChunks(emit)
		t := r.tools[u.ToolCallID]
		if u.Kind != "" {
			t.kind = u.Kind
		}
		if u.Title != "" {
			t.title = u.Title
		}
		if u.Status != "" {
			t.status = u.Status
		}
		late := r.a.Provider.LateStatus
		if late && t.status == "" {
			t.status = "pending"
		}
		// A pending call waits for its permission request, which refuses
		// what the run may not do. It is judged once it runs (or arrives
		// with no status), and again whenever an update changes what it is.
		// A refused call that only fails never ran, nor did one that fails
		// before a LateStatus CLI gave it both a kind and a title.
		unrun := !t.emitted && t.status == "failed" && (t.rejected || late && (t.kind == "" || t.title == ""))
		running := t.status != "pending" && !unrun
		if running && (!t.emitted || t.judged != [2]string{t.kind, t.title}) {
			t.emitted, t.judged = true, [2]string{t.kind, t.title}
			emit(r.toolUse(u.ToolCallID, t.kind, t.title))
		}
		r.tools[u.ToolCallID] = t
		if running && (u.Status == "completed" || u.Status == "failed") {
			emit(Message{Type: "tool_result", Content: append(json.RawMessage(nil), params...)})
		}
	}
}

// addCost takes in one cost report. Where it is the session's running total,
// the run is charged what each report adds to the one before, the first to
// what earlier runs were charged; a lower total means the CLI's count
// restarted, so all of it is new. A total reported while the session loads
// was spent before this run: it only shows such a restart.
func (r *acpRun) addCost(amount float64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	amount = max(0, amount)
	if !r.a.Provider.SessionCost {
		if !r.replay {
			r.cost = &amount
		}
		return
	}
	if r.replay {
		r.total = min(r.total, amount)
		return
	}
	added := amount
	if amount >= r.total {
		added -= r.total
	}
	if r.cost != nil {
		added += *r.cost
	}
	r.cost, r.total = &added, amount
}

// settle runs when a request is answered: it emits the buffered chunks and,
// for a LateStatus CLI, judges the described calls that never got a status.
// A call with no kind was only announced, as a turn can end right after that.
func (r *acpRun) settle(emit emitMessage) {
	r.flushChunks(emit)
	if !r.a.Provider.LateStatus {
		return
	}
	for _, id := range slices.Sorted(maps.Keys(r.tools)) {
		if t := r.tools[id]; t.kind != "" && !t.emitted && !t.rejected && t.status != "failed" {
			t.emitted, t.judged = true, [2]string{t.kind, t.title}
			r.tools[id] = t
			emit(r.toolUse(id, t.kind, t.title))
		}
	}
}

// flushChunks emits the buffered chunks as one message.
func (r *acpRun) flushChunks(emit emitMessage) {
	if r.chunk.Len() == 0 {
		return
	}
	emit(Message{Type: r.chunkType, Content: raw(r.chunk.String())})
	r.chunk.Reset()
}

func (r *acpRun) toolUse(id, kind, title string) Message {
	m := Message{Type: "tool_use", Tool: title, Content: raw(map[string]string{"kind": kind, "title": title, "toolCallId": id})}
	if m.Tool == "" {
		m.Tool = kind
	}
	if acpDoorCall(r.a.Provider, kind, title) {
		m.Server = doorServer
	}
	return m
}

// permit answers the agent's requests. Only permission requests are served:
// Lykeion offers no file system or terminal.
func (r *acpRun) permit(method string, params json.RawMessage) (any, *rpcError) {
	if method != "session/request_permission" {
		return nil, &rpcError{Code: -32601, Message: "method not found: " + method}
	}
	var p struct {
		ToolCall struct {
			ToolCallID string `json:"toolCallId"`
			Kind       string `json:"kind"`
			Title      string `json:"title"`
		} `json:"toolCall"`
		Options []struct {
			OptionID string `json:"optionId"`
			Kind     string `json:"kind"`
		} `json:"options"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &rpcError{Code: -32602, Message: "invalid params"}
	}
	kind, title := p.ToolCall.Kind, p.ToolCall.Title
	known := r.tools[p.ToolCall.ToolCallID]
	if kind == "" {
		kind = known.kind
	}
	if title == "" {
		title = known.title
	}
	options := make([]ACPOption, 0, len(p.Options))
	for _, opt := range p.Options {
		options = append(options, ACPOption{ID: opt.OptionID, Kind: opt.Kind})
	}
	id := ACPPermit(r.o, r.a.Provider, kind, title, options)
	allowed := slices.ContainsFunc(options, func(o ACPOption) bool { return o.ID == id && o.Kind == "allow_once" })
	if p.ToolCall.ToolCallID != "" {
		known.kind, known.title, known.rejected = kind, title, !allowed
		r.tools[p.ToolCall.ToolCallID] = known
	}
	if id != "" {
		return map[string]any{"outcome": map[string]string{"outcome": "selected", "optionId": id}}, nil
	}
	return map[string]any{"outcome": map[string]string{"outcome": "cancelled"}}, nil
}

// acpEnv is what an ACP CLI on the owner's machine needs in its environment.
//   - The XDG folders are pinned to the home's defaults, which the grants,
//     the hidden paths and the sanitizer below all read: a relocated one in
//     the daemon's environment would lead the CLI past them.
//   - Its cache is the run's own (acpRunCache), never the owner's, which
//     the person's own CLI would later load code from.
//   - OpenCode merges OPENCODE_CONFIG_CONTENT over its global config, so
//     each MCP server the person declared there is turned off, and so are
//     its own tools the fence would discard the run for. It reads no
//     config or instructions from the run folder: a run could plant them,
//     and OpenCode stops when it can't write to the .opencode placeholder.
//   - Hermes loads its tools from the owner's own folder; its home is the
//     run's own (hermes_home.go).
//
// meter, if given, starts the run's OpenRouter meter and returns its address;
// it is called only for a run openCodeMCPOff sends there.
func acpEnv(p Provider, home string, o ExecOptions, meter func() (string, error)) ([]string, error) {
	cache := acpRunCache(o.CacheDir, p.Key, o.Dir)
	env := []string{"XDG_CONFIG_HOME=" + filepath.Join(home, ".config"), "XDG_DATA_HOME=" + filepath.Join(home, ".local", "share"), "XDG_STATE_HOME=" + filepath.Join(home, ".local", "state")}
	if cache != "" {
		env = append(env, "XDG_CACHE_HOME="+cache)
	}
	if p.Key == "hermes" {
		return append(env, "HERMES_RUNTIME_DIR="+filepath.Join(home, ".hermes", "tools")), nil
	}
	if p.Key != "opencode" {
		return env, nil
	}
	config := filepath.Join(home, p.ConfigDir)
	if _, err := os.Lstat(filepath.Join(config, "opencode.jsonc")); err == nil {
		return nil, errors.New("OpenCode's opencode.jsonc can't be checked for MCP servers; use opencode.json")
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	var configs [][]byte
	for _, name := range []string{"config.json", "opencode.json"} {
		b, err := os.ReadFile(filepath.Join(config, name))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		configs = append(configs, b)
	}
	off, err := openCodeMCPOff(configs, o, meter)
	if err != nil {
		return nil, err
	}
	env = append(env, "OPENCODE_DISABLE_PROJECT_CONFIG=1")
	// The run's cache starts empty, and OpenCode would offer only the models it
	// was built with. It reads the list the person's own OpenCode last fetched.
	// ponytail: only as fresh as that; have the daemon fetch it if people use
	// OpenCode through Lykeion alone.
	list := filepath.Join(home, ".cache", "opencode", "models.json")
	if fi, err := os.Stat(list); err == nil && fi.Mode().IsRegular() {
		env = append(env, "OPENCODE_MODELS_PATH="+list)
	}
	if off != "" {
		env = append(env, "OPENCODE_CONFIG_CONTENT="+off)
	}
	return env, nil
}

// openCodeMCPOff turns off every MCP server OpenCode's global config files
// declare, in shapes https://opencode.ai/config.json accepts: a legacy
// mcp.<name> entry as {"enabled":false}, an mcp.servers.<name> one with its
// type and command or url and "disabled":true. Nothing else is carried
// over, environments and headers included. Outside a Coresearch chat, which
// has no fence, it also removes OpenCode's tools a run may not use from the
// model's list: one call to them discards the run. A top-level "tools" alone
// loses to the person's "permission" and to their agent's own settings, so
// the names are also denied, both ways again on the build agent, which is
// made the default over one of theirs and kept on: OpenCode won't start with
// a disabled default. A run sure to use OpenRouter, at its usual address, is
// sent to its meter; no other run gets the entry, as OpenCode offers the
// models of every provider its config names, key or not. "" when there is
// nothing to say.
func openCodeMCPOff(configs [][]byte, o ExecOptions, meter func() (string, error)) (string, error) {
	legacy := map[string]any{}
	servers := map[string]any{}
	model, elsewhere := "", false // the person's default; OpenRouter at another address
	for _, b := range configs {
		var c struct {
			MCP      map[string]json.RawMessage `json:"mcp"`
			Model    *string                    `json:"model"`
			Provider struct {
				OpenRouter struct {
					API     string `json:"api"`
					Options struct {
						BaseURL string `json:"baseURL"`
					} `json:"options"`
					Models map[string]struct {
						Provider struct {
							API string `json:"api"`
						} `json:"provider"`
					} `json:"models"`
				} `json:"openrouter"`
			} `json:"provider"`
		}
		if err := json.Unmarshal(b, &c); err != nil {
			return "", fmt.Errorf("OpenCode config: %w", err)
		}
		if c.Model != nil {
			model = *c.Model // a later file wins
		}
		router := c.Provider.OpenRouter
		elsewhere = elsewhere || router.API != "" || router.Options.BaseURL != ""
		for _, m := range router.Models {
			elsewhere = elsewhere || m.Provider.API != ""
		}
		for name, raw := range c.MCP {
			switch name {
			case "timeout":
			case "servers":
				var ss map[string]struct {
					Type    string   `json:"type"`
					Command []string `json:"command,omitempty"`
					URL     string   `json:"url,omitempty"`
				}
				if err := json.Unmarshal(raw, &ss); err != nil {
					return "", fmt.Errorf("OpenCode config mcp.servers: %w", err)
				}
				for n, sv := range ss {
					entry := map[string]any{"type": sv.Type, "disabled": true}
					switch {
					case sv.Type == "local" && len(sv.Command) > 0:
						entry["command"] = sv.Command
					case sv.Type == "remote" && sv.URL != "":
						entry["url"] = sv.URL
					default:
						return "", fmt.Errorf("OpenCode MCP server %q has no command or url to turn it off by", n)
					}
					servers[n] = entry
				}
			default:
				legacy[name] = map[string]bool{"enabled": false}
			}
		}
	}
	if len(servers) > 0 {
		legacy["servers"] = servers
	}
	off := map[string]any{}
	if len(legacy) > 0 {
		off["mcp"] = legacy
	}
	if !o.Coresearch {
		names := []string{"todowrite", "task", "question", "skill"}
		if !o.nativeWebSearch() {
			names = append(names, "webfetch", "websearch")
		}
		tools, deny := map[string]bool{}, map[string]string{}
		for _, n := range names {
			tools[n], deny[n] = false, "deny"
		}
		off["tools"], off["permission"] = tools, deny
		off["default_agent"] = "build"
		off["agent"] = map[string]any{"build": map[string]any{"disable": false, "tools": tools, "permission": deny}}
	}
	if o.Model != "" {
		model = o.Model
	}
	if meter != nil && !elsewhere && strings.HasPrefix(model, "openrouter/") {
		address, err := meter()
		if err != nil {
			return "", err
		}
		off["provider"] = map[string]any{"openrouter": map[string]any{"options": map[string]string{"baseURL": address}}}
	}
	if len(off) == 0 {
		return "", nil
	}
	out, err := json.Marshal(off)
	return string(out), err
}

// acpRunCache is a run's private cache under the daemon's cache folder:
// its own for each run folder, and removed when the run ends, so nothing a
// run leaves there (plugins, packages) reaches another run. "" without a
// cache folder.
func acpRunCache(cache, key, dir string) string {
	if cache == "" {
		return ""
	}
	return filepath.Join(cache, acpRunCacheRel(key, dir))
}

func acpRunCacheRel(key, dir string) string {
	sum := sha256.Sum256([]byte(dir))
	return filepath.Join("xdg", key, hex.EncodeToString(sum[:8]))
}

// makeGrokRuntime makes the empty folder in the run's cache where a guest's
// Grok unpacks its runtime. A run in the same folder may have left one there
// if the daemon was killed.
func makeGrokRuntime(o ExecOptions) (string, error) {
	removeRunCache(o.CacheDir, "grok", o.Dir)
	if err := os.MkdirAll(o.CacheDir, 0o700); err != nil {
		return "", err
	}
	// As in removeRunCache, a planted link must not lead out of the cache.
	r, err := openRealDir(o.CacheDir)
	if err != nil {
		return "", err
	}
	defer r.Close()
	own := acpRunCacheRel("grok", o.Dir)
	if err := r.MkdirAll(own, 0o700); err != nil {
		return "", err
	}
	// Fails if there still is one.
	rel := filepath.Join(own, "grok-runtime")
	return filepath.Join(o.CacheDir, rel), r.Mkdir(rel, 0o700)
}

// removeRunCache removes a run's cache through the cache folder as a root:
// every run can write that folder, so a link one planted there (xdg ->
// ~/Documents) must not lead the daemon's removal out of it. The run may have
// locked what it left, so that is undone first.
func removeRunCache(cache, key, dir string) {
	if cache == "" {
		return
	}
	r, err := openRealDir(cache)
	if err != nil {
		return
	}
	defer r.Close()
	rel := acpRunCacheRel(key, dir)
	if parent, err := openDirRoot(r, filepath.Dir(rel)); err == nil {
		unlockRunHome(parent, filepath.Base(rel))
		parent.Close()
	}
	if err := r.RemoveAll(rel); err != nil {
		slog.Warn("remove run cache", "path", filepath.Join(cache, rel), "err", err)
	}
}
