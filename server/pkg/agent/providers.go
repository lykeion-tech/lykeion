package agent

import (
	"regexp"
	"strings"
)

type Protocol string

const (
	ProtocolClaude Protocol = "claude"
	ProtocolCodex  Protocol = "codex"
	ProtocolACP    Protocol = "acp"
)

// Provider describes one agent CLI Lykeion can run. Claude and Codex have
// their own adapters, which own their paths, so only Key, Name, Bin and
// Protocol are filled for them, and Claude's MinVersion.
type Provider struct {
	Key, Name, Bin string
	Protocol       Protocol
	Args           []string // ACP launch args
	ConfigDir      string   // relative to $HOME
	SignIn         []string // files under ConfigDir lent to guest runs; empty = not offered on shared machines
	Private        []string // folders relative to $HOME, besides ConfigDir, that may hold a sign-in SignIn doesn't name
	Hidden         []string // paths relative to $HOME a study run may not read (not to ConfigDir: some live beside it)
	// State are folders relative to $HOME the CLI writes on the owner's
	// machine; nothing else of its config is writable. The person's own CLI
	// reads them later outside any sandbox, so each holds only what the CLI
	// writes and never runs or obeys: sessions, logs, snapshots, history.
	// Never code, plugins, settings or a cache: the run's cache is private.
	// Git folders (OpenCode's snapshots) are code: their config runs hooks
	// and fsmonitor commands. An entry ending in .db is an existing SQLite
	// database, written in place only (OpenCode's sign-in and sessions).
	State      []string
	SkillsDir  string         // relative to the run folder; "" = skills through the door
	DoorTitle  *regexp.Regexp // matches this CLI's title for a lyk_door tool call; nil = server name in content only
	MinVersion string
	// SessionCost says the cost this CLI reports is its session's running
	// total, checked in its source; any other CLI's is charged as reported.
	SessionCost bool
	// RunningTokens says a turn's token counts are the agent process's totals
	// so far, with cached tokens apart from input, checked in its source; any
	// other CLI's are the turn's own, with cached tokens within input.
	RunningTokens bool
	// LateStatus says a call is first reported before it says what it is or
	// how it stands, so no status means pending, not running.
	LateStatus bool
}

// Providers lists claude, codex, then the ACP batch. Launch args come from
// agentclientprotocol.com/overview/agents and each CLI's docs. SignIn is empty
// wherever the docs don't show credentials as plain files of their own: kept
// in a keychain or database, mixed with settings, or not named. ConfigDir is
// where SignIn lives, so Devin's is its data folder, not its settings.
//
// excluded: traecli — `traecli acp serve` is only attested by third-party
// projects, not Trae's public docs.
//
// Hidden names each provider's personal MCP servers, instructions, skills and
// history where they have files of their own. Where a CLI mixes its MCP
// servers into its one settings file (OpenCode's opencode.json, Qwen's
// settings.json), that
// file stays readable: hiding it would drop the CLI's own setup, sign-in type
// included. The fence still refuses any tool call that isn't the door's.
var Providers = []Provider{
	// 2.1.69 is the first Claude Code with --append-system-prompt-file, which
	// hands a run its role.
	{Key: "claude", Name: "Claude Code", Bin: "claude", Protocol: ProtocolClaude, MinVersion: "2.1.69"},
	{Key: "codex", Name: "Codex", Bin: "codex", Protocol: ProtocolCodex},
	{
		Key: "opencode", Name: "OpenCode", Bin: "opencode", Protocol: ProtocolACP, Args: []string{"acp"}, ConfigDir: ".config/opencode", Private: []string{".local/share/opencode"},
		// ACPUsage.totalSessionCost sums the session's stored messages (1.19.6).
		SessionCost: true,
		State:       []string{".local/share/opencode/storage", ".local/share/opencode/log", ".local/state/opencode", ".local/share/opencode/opencode.db"},
		Hidden:      []string{".config/opencode/AGENTS.md", ".config/opencode/agent", ".config/opencode/agents", ".config/opencode/command", ".config/opencode/commands", ".config/opencode/plugin", ".config/opencode/plugins", ".config/opencode/skills"},
	},
	{
		Key: "kimi", Name: "Kimi Code", Bin: "kimi", Protocol: ProtocolACP, Args: []string{"acp"}, ConfigDir: ".kimi-code",
		State:  []string{".kimi-code/sessions", ".kimi-code/logs", ".kimi-code/locks"},
		Hidden: []string{".kimi-code/mcp.json", ".kimi-code/AGENTS.md", ".kimi-code/skills", ".kimi-code/plugins", ".kimi-code/credentials/mcp", ".kimi-code/user-history", ".agents/skills"},
	},
	// Grok's sign-in isn't lent to colleagues' runs: a run could send it out,
	// it works for up to 60 days, and Grok takes no other backend that could
	// add it outside the sandbox.
	// Its ~/.cursor isn't hidden whole: Grok reads its permission settings
	// there and refuses every write when it can't.
	{
		Key: "grok", Name: "Grok Build", Bin: "grok", Protocol: ProtocolACP, ConfigDir: ".grok",
		Args:      []string{"--no-plan", "--no-subagents", "--no-memory", "agent", "--no-leader", "stdio"},
		DoorTitle: grokDoorTitle(), MinVersion: "2.0.0", LateStatus: true,
		Hidden: []string{".claude", ".claude.json", ".agents", ".cursor/rules", ".cursor/skills", ".cursor/skills-cursor", ".cursor/commands", ".cursor/agents", ".cursor/plugins", ".cursor/projects", ".cursor/chats", ".cursor/mcp.json", ".cursor/hooks.json", ".cursor/AGENTS.md"},
	},
	{
		Key: "kiro", Name: "Kiro", Bin: "kiro-cli", Protocol: ProtocolACP, Args: []string{"acp"}, ConfigDir: ".kiro", Private: []string{".local/share/kiro-cli", "Library/Application Support/kiro-cli"},
		Hidden: []string{".kiro/settings/mcp.json", ".kiro/steering", ".kiro/agents", ".kiro/prompts", ".kiro/skills"},
	},
	{
		Key: "devin", Name: "Devin", Bin: "devin", Protocol: ProtocolACP, Args: []string{"acp"}, ConfigDir: ".local/share/devin", SignIn: []string{"credentials.toml"},
		Hidden: []string{".config/devin/mcp_config.json"},
	},
	// excluded: qoder — loads personal MCP servers from its settings; re-add once a sanitized-config route exists
	// Hermes is the one provider whose personal setup loads (user decision
	// 2026-12-08); its tools stay fenced. Each run gets a private home and its
	// own sandboxed gateway (hermes_home.go).
	{
		Key: "hermes", Name: "Hermes Agent", Bin: "hermes", Protocol: ProtocolACP, Args: []string{"acp"}, ConfigDir: ".hermes", SignIn: []string{".env", "auth.json"},
		// Hermes titles an MCP call "mcp__<server>__<tool>", plus ": <preview>" when it has arguments.
		DoorTitle: hermesDoorTitle(),
		// acp_adapter/gateway_session_meta.py turn_usage reports the agent's
		// session_* counters, which start at zero with its process (840fdbe1).
		RunningTokens: true,
		Hidden:        []string{".hermes/state.db", ".hermes/state.db-wal", ".hermes/state.db-shm", ".hermes/sessions", ".hermes/logs"},
	},
	{
		Key: "copilot", Name: "GitHub Copilot", Bin: "copilot", Protocol: ProtocolACP, Args: []string{"--acp", "--stdio"}, ConfigDir: ".copilot",
		State:  []string{".copilot/logs", ".copilot/session-state"},
		Hidden: []string{".copilot/mcp-config.json", ".copilot/mcp-oauth-config", ".copilot/mcp-secrets", ".copilot/agents", ".copilot/copilot-instructions.md", ".copilot/instructions", ".copilot/hooks", ".copilot/skills", ".copilot/extensions", ".copilot/installed-plugins", ".copilot/lsp-config.json", ".copilot/command-history-state"},
	},
	{
		Key: "antigravity", Name: "Antigravity", Bin: "agy", Protocol: ProtocolACP, Args: []string{"acp"},
		ConfigDir: ".gemini/antigravity-cli", Private: []string{".gemini"}, SkillsDir: ".agents/skills", State: []string{".gemini/antigravity-cli/log"},
		Hidden: []string{".gemini/config/skills", ".gemini/config/plugins", ".gemini/antigravity-cli/skills", ".gemini/skills", ".gemini/config/mcp_config.json", ".antigravity/mcp_config.json"},
	},
	// Qwen loads only the door of all MCP servers, its settings.json's own
	// included.
	{Key: "qwen", Name: "Qwen Code", Bin: "qwen", Protocol: ProtocolACP, Args: []string{"--acp", "--allowed-mcp-server-names", "lyk_door"}, ConfigDir: ".qwen", Hidden: []string{".qwen/QWEN.md"}},
}

func ProviderByKey(key string) (Provider, bool) {
	for _, p := range Providers {
		if p.Key == key {
			return p, true
		}
	}
	return Provider{}, false
}

func IsACP(key string) bool {
	p, ok := ProviderByKey(key)
	return ok && p.Protocol == ProtocolACP
}

func init() {
	Harnesses = map[string]string{}
	ReadOnlyHarnesses = map[string]bool{}
	for _, p := range Providers {
		Harnesses[p.Key] = p.Bin
		ReadOnlyHarnesses[p.Key] = true
	}
}

// hermesDoorTitle matches a door tool's Hermes title, "mcp__lyk_door__<tool>"
// with an optional ": <preview>".
func hermesDoorTitle() *regexp.Regexp {
	return regexp.MustCompile(`mcp__lyk_door__` + doorToolPattern() + `(?:: (?s:.*))?`)
}

// grokDoorTitle matches a door tool's Grok title, "lyk_door__<tool>".
func grokDoorTitle() *regexp.Regexp {
	return regexp.MustCompile(`lyk_door__` + doorToolPattern())
}

// doorToolPattern matches any one door tool's name.
func doorToolPattern() string {
	names := make([]string, len(doorTools))
	for i, n := range doorTools {
		names[i] = regexp.QuoteMeta(n)
	}
	return `(?:` + strings.Join(names, "|") + `)`
}
