package agent

import (
	"encoding/json"
	"testing"
)

func acpCall(kind, title, server string) Message {
	c, _ := json.Marshal(map[string]string{"kind": kind, "title": title, "toolCallId": "1"})
	return Message{Type: "tool_use", Tool: title, Server: server, Content: c}
}

func TestACPFence(t *testing.T) {
	const k = "opencode"
	// breach expectations: study, study+webSearch, read-only, lab, no-tools
	type row struct {
		kind, title, server string
		study, web, ro, lab bool
	}
	rows := []row{
		{"read", "Read a", "", false, false, false, true},
		{"search", "grep", "", false, false, false, true},
		{"think", "thinking", "", false, false, false, false},
		{"edit", "Edit a", "", false, false, true, true},
		{"delete", "rm a", "", false, false, true, true},
		{"move", "mv a b", "", false, false, true, true},
		{"execute", "ls", "", false, false, true, true},
		{"fetch", "GET x", "", true, false, true, true},
		{"other", "lyk_door: call_tool", "", false, false, false, false},
		{"other", "lyk_door_call_tool", "", false, false, false, false},
		{"other", "lyk_door_submit_output", "", false, false, false, false},
		{"other", "lyk_door_unknown", "", true, true, true, true},
		{"other", "lyk_door_lyk_door_call_tool", "", true, true, true, true},
		{"other", "jira_lyk_door_call_tool", "", true, true, true, true},
		{"execute", "lyk_door_call_tool", "", false, false, true, true},
		{"other", "lyk_door call_tool", "", true, true, true, true},
		{"other", "fetch https://x/lyk_door", "", true, true, true, true},
		{"other", "lyk_door: lyk_door/call_tool", "", true, true, true, true},
		{"other", "anything", "lyk_door", false, false, false, false},
		{"other", "mystery", "", true, true, true, true},
		{"", "mystery", "", true, true, true, true},
		{"teleport", "x", "", true, true, true, true},
		{"edit", "lyk_door call_tool", "", false, false, true, true},
	}
	for _, r := range rows {
		m := acpCall(r.kind, r.title, r.server)
		got := func(name string, want bool, b bool) {
			if b != want {
				t.Errorf("%s kind=%q title=%q: breach=%v want %v", name, r.kind, r.title, b, want)
			}
		}
		b, _ := Fenced(k, m, false)
		got("study", r.study, b)
		b, _ = Fenced(k, m, true)
		got("study+web", r.web, b)
		b, _ = FencedRun(k, m, ExecOptions{ReadOnly: true})
		got("readonly", r.ro, b)
		b, _ = LabFenced(k, m)
		got("lab", r.lab, b)
		b, what := FencedRun(k, m, ExecOptions{WebSearch: true, Lab: true})
		got("run-lab", r.lab, b)
		if b && what != r.title {
			t.Errorf("what=%q want %q", what, r.title)
		}
	}
	if b, _ := Fenced(k, Message{Type: "log", Tool: "edit"}, false); b {
		t.Error("non-tool_use is never a breach")
	}
	if b, _ := FencedRun(k, acpCall("execute", "ls", ""), ExecOptions{NoTools: true}); !b {
		t.Error("NoTools must refuse execute")
	}
}

func TestHermesFence(t *testing.T) {
	hermes, _ := ProviderByKey("hermes")
	other, _ := ProviderByKey("opencode")
	study, lab, noTools, ro := ExecOptions{}, ExecOptions{Lab: true}, ExecOptions{NoTools: true}, ExecOptions{ReadOnly: true}
	rows := []struct {
		o           ExecOptions
		p           Provider
		kind, title string
		want        bool
	}{
		{study, hermes, "other", "todo: 3 items", true},
		{study, hermes, "other", "session_search: foo", true},
		{lab, hermes, "other", "todo: 3 items", false},
		{lab, hermes, "other", "session_search: foo", false},
		{noTools, hermes, "other", "todo: 3 items", false},
		{noTools, hermes, "other", "session_search: foo", false},
		{study, hermes, "execute", "delegate_task: research X", false},
		{study, hermes, "other", "memory: add", false},
		{study, hermes, "other", "clarify", false},
		{study, hermes, "other", "cronjob: daily", false},
		{study, hermes, "other", "send_message: hi", false},
		{study, hermes, "other", "mcp_github_create_issue", false},
		{study, hermes, "other", "mcp__github__create_issue: x", false},
		{study, hermes, "execute", "mcp__github__create_issue: x", false},
		{study, hermes, "read", "mcp__github__get: x", false},
		{study, hermes, "other", "mcp__lyk_door__x__y", false},
		{study, hermes, "other", "mcp__lyk_door__submit_output_x", false},
		{study, hermes, "execute", "terminal: ls", true},
		{ro, hermes, "execute", "terminal: ls", false},
		{study, hermes, "read", "read_file: a.txt", true},
		{study, hermes, "other", "mcp__lyk_door__submit_output", true},
		{study, hermes, "other", "mcp__lyk_door__submit_output: {\"a\": 1}", true},
		{lab, hermes, "other", "mcp__lyk_door__call_tool: x", true},
		{study, hermes, "other", "mcp__lyk_door__check_lean: outputs/Proof.lean", true},
		{study, other, "other", "lyk_door/check_lean", true},
		{study, other, "other", "check_statement", true},
		{study, other, "other", "lyk_door/check_proof", true},
		{study, hermes, "other", "mcp__other__submit_output", false},
		{study, hermes, "other", "note mcp__lyk_door__submit_output", false},
		{study, other, "other", "todo", false},
	}
	for _, r := range rows {
		if got := acpAllowed(r.o, r.p, r.kind, r.title); got != r.want {
			t.Errorf("%s %s/%q: got %v, want %v", r.p.Key, r.kind, r.title, got, r.want)
		}
	}
}

func TestGrokFence(t *testing.T) {
	grok, ok := ProviderByKey("grok")
	if !ok {
		t.Fatal("no grok provider")
	}
	always, normal, never := [2]bool{true, true}, [2]bool{true, false}, [2]bool{false, false}
	for _, c := range []struct {
		want   [2]bool // allowed in a normal run, in a lab or no-tools run
		titles []string
	}{
		{always, []string{"lyk_door__submit_output", "lyk_door__run_code", "Search tools *", "Search tools lyk_door__submit_output", "Search tools submit",
			"Plan: Enter", "enter_plan_mode", "List MCP resources", "List MCP resources: lyk_door", "Fetch MCP resource: a://b"}},
		{normal, []string{"List `*.md`", "get_command_or_subagent_output"}},
		{never, []string{"lyk_door__submit_output_x", "lyk_door__submit_output — x", "other__submit_output", "x lyk_door__submit_output", "lyk_door__unknown",
			"Search toolsx", "List x", "Create Goal", "Skill: x", "Ask: y", `Memory search: "z"`, "Plan: Exit", "use_tool", ""}},
	} {
		for _, title := range c.titles {
			for i, o := range []ExecOptions{{}, {Lab: true}, {NoTools: true}} {
				if got, want := acpAllowed(o, grok, "other", title), c.want[min(i, 1)]; got != want {
					t.Errorf("%+v %q: got %v, want %v", o, title, got, want)
				}
			}
		}
	}
	// A hosted model's searches report the kind of a file search.
	for _, title := range []string{`Web search: "x"`, `X search: "x"`} {
		for _, c := range []struct {
			o    ExecOptions
			want bool
		}{{ExecOptions{WebSearch: true}, true}, {ExecOptions{}, false}, {ExecOptions{WebSearch: true, Guest: true}, false}, {ExecOptions{WebSearch: true, NoTools: true}, false}} {
			if got := acpAllowed(c.o, grok, "search", title); got != c.want {
				t.Errorf("%+v %q: got %v, want %v", c.o, title, got, c.want)
			}
		}
	}
	other, _ := ProviderByKey("opencode")
	for _, title := range []string{"Search tools *", "Plan: Enter"} {
		if acpAllowed(ExecOptions{}, other, "other", title) {
			t.Errorf("opencode allows %q", title)
		}
	}
}
