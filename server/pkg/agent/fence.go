package agent

import (
	"encoding/json"
	"slices"
	"strings"
)

// doorServer is the daemon's tool door, the one MCP server a study run may call.
const doorServer = "lyk_door"

// claudeAllowed lists Claude's own tools a study run may use besides the
// door. Each touches only the run's folder, its own shells or the CLI's own
// state. Native web search is handled separately for eligible runs.
var claudeAllowed = map[string]bool{
	"Bash": true, "Read": true, "Write": true, "Edit": true, "MultiEdit": true, "Glob": true, "Grep": true, "LS": true,
	"TodoWrite": true, "NotebookEdit": true,
	// Skill loads the skills Lykeion staged; ToolSearch loads the door's own
	// tool schemas.
	"Skill": true, "ToolSearch": true,
	// The hand-in's own structured-output tool, if the CLI reports it as a call.
	"StructuredOutput": true,
	// Background shells the run started itself.
	"BashOutput": true, "TaskOutput": true, "KillShell": true, "KillBash": true, "TaskStop": true,
	// Resources of the configured MCP servers, which is the door alone.
	"ListMcpResourcesTool": true, "ReadMcpResourceTool": true,
}

// Fenced reports whether m is a tool call outside what a study run may use,
// and names the call for the person.
func Fenced(harness string, m Message, webSearch bool) (breach bool, what string) {
	if harness == "codex" {
		return codexFenced(m, false, webSearch)
	}
	if m.Type != "tool_use" || m.Server == doorServer ||
		(harness == "claude" && m.Server == "" && (claudeAllowed[m.Tool] || webSearch && m.Tool == "WebSearch")) {
		return false, ""
	}
	return true, m.Tool
}

// LabFenced permits only the private lab door and the CLI machinery used
// to produce the structured answer.
func LabFenced(harness string, m Message) (bool, string) {
	if harness == "codex" {
		return codexFenced(m, true, false)
	}
	if m.Type != "tool_use" || m.Server == doorServer && m.Tool == "mcp__lyk_door__call_tool" ||
		m.Server == "" && m.Tool == "StructuredOutput" {
		return false, ""
	}
	return true, m.Tool
}

// codexFenced judges Codex's own event, so an item type the parser doesn't
// know is a breach rather than a log. A call to another server is caught
// when it starts, before its result reaches the agent.
func codexFenced(m Message, lab, webSearch bool) (bool, string) {
	var ev struct {
		Type string
		Item struct{ Type, Server, Tool string }
	}
	if json.Unmarshal(m.Content, &ev) != nil {
		return m.Type == "tool_use", m.Tool
	}
	switch {
	case m.Type == "tool_use":
	case m.Type == "log" && ev.Type == "item.started" && (ev.Item.Type == "mcp_tool_call" || ev.Item.Type == "web_search" || lab && (ev.Item.Type == "command_execution" || ev.Item.Type == "file_change")):
	default:
		return false, ""
	}
	switch ev.Item.Type {
	case "web_search":
		if webSearch && ev.Item.Server == "" {
			return false, ""
		}
	case "command_execution", "file_change":
		if lab {
			return true, ev.Item.Type
		}
		return false, ""
	case "mcp_tool_call":
		if ev.Item.Server == doorServer && (!lab || ev.Item.Tool == "call_tool") {
			return false, ""
		}
		return true, ev.Item.Server + "/" + ev.Item.Tool
	}
	what := ev.Item.Tool
	if what == "" {
		what = ev.Item.Type
	}
	return true, what
}

// ACPOption is one answer an ACP agent offers to a permission request.
type ACPOption struct{ ID, Kind string } // Kind: allow_once | allow_always | reject_once | reject_always

// acpAllowed judges an ACP tool call by its standard kind. A study run may
// use the CLI's own tools, which the OS sandbox confines to the run folder;
// the lab and no-tools runs only the door and thinking. A kind it doesn't
// know, "other" among them, is allowed only as an identified door call.
func acpAllowed(o ExecOptions, p Provider, kind, title string) bool {
	if kind == "think" || acpDoorCall(p, kind, title) {
		return true
	}
	if o.Lab || o.NoTools {
		return false
	}
	switch kind {
	case "read", "search":
		return true
	case "edit", "delete", "move", "execute":
		return !o.ReadOnly
	case "fetch":
		return o.nativeWebSearch()
	}
	return false
}

// ACPPermit decides one permission request: the chosen optionId, or "" to
// cancel it. It never picks allow_always, so every call keeps being asked.
// A Coresearch chat has no fence; the OS sandbox is its boundary.
func ACPPermit(o ExecOptions, p Provider, kind, title string, options []ACPOption) string {
	kinds := []string{"reject_once", "reject_always"}
	if o.Coresearch || acpAllowed(o, p, kind, title) {
		kinds = append([]string{"allow_once"}, kinds...)
	}
	for _, k := range kinds {
		for _, opt := range options {
			if opt.Kind == k {
				return opt.ID
			}
		}
	}
	return ""
}

// doorTools mirrors the tool names internal/daemon/door.go serves.
var doorTools = []string{"ask_member", "call_tool", "fetch_text", "find_tools", "list_connectors", "list_outputs", "list_source_tools", "member_result", "read_output", "run_code", "run_script", "search_literature", "set_up_environment", "submit_output"}

// acpDoorCall reports whether an ACP tool call is identifiably a door call.
// A provider's DoorTitle decides when it has one. Otherwise only a call of
// kind other (or none) is judged by its title: one naming lyk_door, or a
// door tool's name after one lyk_door prefix. Calls of a standard kind keep
// that kind's policy whatever their title says.
func acpDoorCall(p Provider, kind, title string) bool {
	if p.DoorTitle != nil {
		return p.DoorTitle.MatchString(title)
	}
	if kind != "other" && kind != "" {
		return false
	}
	if strings.Contains(title, doorServer) {
		return true
	}
	name := strings.TrimSpace(title)
	for _, prefix := range []string{"mcp__lyk_door__", "lyk_door/", "lyk_door.", "lyk_door:"} {
		if rest, ok := strings.CutPrefix(name, prefix); ok {
			name = strings.TrimSpace(rest)
			break
		}
	}
	return slices.Contains(doorTools, name)
}
