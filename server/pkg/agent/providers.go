package agent

import (
	"context"
	"errors"
	"regexp"
)

type Protocol string

const (
	ProtocolClaude Protocol = "claude"
	ProtocolCodex  Protocol = "codex"
	ProtocolACP    Protocol = "acp"
)

// Provider describes one agent CLI Lykeion can run. Claude and Codex have
// their own adapters, which own their paths, so only Key, Name, Bin and
// Protocol are filled for them.
type Provider struct {
	Key, Name, Bin string
	Protocol       Protocol
	Args           []string       // ACP launch args
	ConfigDir      string         // relative to $HOME
	SignIn         []string       // files under ConfigDir lent to guest runs; empty = not offered on shared machines
	Hidden         []string       // paths relative to $HOME a study run may not read (not to ConfigDir: some live beside it)
	SkillsDir      string         // relative to the run folder; "" = skills through the door
	DoorTitle      *regexp.Regexp // matches this CLI's title for a lyk_door tool call; nil = server name in content only
	MinVersion     string
}

// Providers lists claude, codex, then the ACP batch. Launch args come from
// agentclientprotocol.com/overview/agents and each CLI's docs. SignIn is empty
// wherever the docs don't show credentials as plain files.
//
// excluded: traecli — `traecli acp serve` is only attested by third-party
// projects, not Trae's public docs.
var Providers = []Provider{
	{Key: "claude", Name: "Claude Code", Bin: "claude", Protocol: ProtocolClaude},
	{Key: "codex", Name: "Codex", Bin: "codex", Protocol: ProtocolCodex},
	{Key: "opencode", Name: "OpenCode", Bin: "opencode", Protocol: ProtocolACP, Args: []string{"acp"}, ConfigDir: ".config/opencode"},
	{Key: "kimi", Name: "Kimi Code", Bin: "kimi", Protocol: ProtocolACP, Args: []string{"acp"}, ConfigDir: ".kimi"},
	{Key: "grok", Name: "Grok Build", Bin: "grok", Protocol: ProtocolACP, Args: []string{"agent", "stdio"}, ConfigDir: ".grok"},
	{Key: "kiro", Name: "Kiro", Bin: "kiro-cli", Protocol: ProtocolACP, Args: []string{"acp"}, ConfigDir: ".kiro"},
	{Key: "devin", Name: "Devin", Bin: "devin", Protocol: ProtocolACP, Args: []string{"acp"}, ConfigDir: ".config/devin"},
	// Qoder's docs launch it as `qoder --acp`; the design table said qodercli.
	{Key: "qoder", Name: "Qoder", Bin: "qoder", Protocol: ProtocolACP, Args: []string{"--acp"}, ConfigDir: ".qoder"},
	{Key: "hermes", Name: "Hermes", Bin: "hermes", Protocol: ProtocolACP, Args: []string{"acp"}, ConfigDir: ".hermes"},
	{Key: "copilot", Name: "GitHub Copilot", Bin: "copilot", Protocol: ProtocolACP, Args: []string{"--acp", "--stdio"}, ConfigDir: ".copilot"},
	{
		Key: "antigravity", Name: "Antigravity", Bin: "agy", Protocol: ProtocolACP, Args: []string{"acp"},
		ConfigDir: ".gemini/antigravity-cli", SkillsDir: ".agents/skills",
		Hidden: []string{".gemini/config/skills", ".gemini/config/plugins", ".gemini/antigravity-cli/skills", ".gemini/skills"},
	},
	{Key: "qwen", Name: "Qwen Code", Bin: "qwen", Protocol: ProtocolACP, Args: []string{"--acp"}, ConfigDir: ".qwen"},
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

// ACP runs a provider over the Agent Client Protocol. Stub until the ACP client lands.
type ACP struct {
	Provider Provider
	Bin      string
}

func (ACP) Execute(context.Context, string, ExecOptions) (*Session, error) {
	return nil, errors.New("ACP backend not implemented")
}

func init() {
	Harnesses = map[string]string{}
	ReadOnlyHarnesses = map[string]bool{}
	for _, p := range Providers {
		Harnesses[p.Key] = p.Bin
		ReadOnlyHarnesses[p.Key] = true
	}
}
