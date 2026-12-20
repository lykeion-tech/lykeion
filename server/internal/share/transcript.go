// Package share builds the read-only content of a shared chat snapshot.
package share

import (
	"bytes"
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"lykeion/server/pkg/agent"
)

// Message is one agent_run_message row, content as AgentRunMessagesAll returns it.
type Message struct {
	Attempt int32
	Seq     int32
	Type    string
	Tool    string
	Content json.RawMessage
	At      time.Time `json:"-"` // when the row was recorded; zero where not needed
}

// Entry is assistant text, or the titles of a group of consecutive tool calls.
type Entry struct {
	Type   string   `json:"type"` // "text" or "steps"
	Text   string   `json:"text,omitempty"`
	Titles []string `json:"titles,omitempty"`
}

// RunEntries is what the dashboard's run card shows for one attempt, as text:
// transcriptBlocks over visibleTranscriptMessages without thinking (see
// RunTurn.vue), with each activity block reduced to the titles of its tool
// calls. Tool inputs, outputs, reasoning, status and re-ask notices are never
// copied. It never returns nil.
func RunEntries(msgs []Message, attempt int32, joinChunks bool) []Entry {
	entries := []Entry{}
	for _, b := range walkRun(msgs, attempt, joinChunks) {
		entries = append(entries, b.Entry)
	}
	return entries
}

// Step is one readable line of a run: a tool's title, or a block of assistant text.
type Step struct {
	Type string    `json:"type"` // "step" or "text"
	Text string    `json:"text"`
	At   time.Time `json:"at"`
}

// RunSteps is RunEntries flattened: one "step" per tool title, stamped with its
// tool_use message's time, and one "text" per text block, stamped with its last
// chunk. It never returns nil.
func RunSteps(msgs []Message, attempt int32, joinChunks bool) []Step {
	steps := []Step{}
	for _, b := range walkRun(msgs, attempt, joinChunks) {
		if b.Type == "text" {
			steps = append(steps, Step{"text", b.Text, b.at})
			continue
		}
		for i, t := range b.Titles {
			steps = append(steps, Step{"step", t, b.ats[i]})
		}
	}
	return steps
}

// runBlock is an Entry plus the times RunSteps needs.
type runBlock struct {
	Entry
	at  time.Time   // text: the last chunk's
	ats []time.Time // steps: one per title
}

// walkRun is the walk both RunEntries and RunSteps share.
func walkRun(msgs []Message, attempt int32, joinChunks bool) []runBlock {
	var ms []Message
	for _, m := range msgs {
		if m.Attempt == attempt && m.Type != "thinking" && visible(m) {
			ms = append(ms, m)
		}
	}
	sort.SliceStable(ms, func(i, j int) bool { return ms[i].Seq < ms[j].Seq })

	stored := map[int32]string{}
	owners := map[string]bool{}
	paired := map[int]bool{}
	for i, m := range ms {
		if isStepTitles(m) {
			// An invalid record names nothing; its steps fall back to generic titles.
			if meta, err := agent.ParseStepTitles(m.Content); err == nil && meta != nil {
				for _, t := range meta.Titles {
					stored[t.Seq] = t.Title
				}
			}
		}
		if m.Type != "tool_use" && m.Type != "tool_result" {
			continue
		}
		id, _, _ := toolCall(m)
		if id == "" {
			continue
		}
		if m.Type == "tool_use" {
			owners[id] = true
		} else if owners[id] {
			paired[i] = true
		}
	}

	entries := []runBlock{}
	// The kind of the last transcript block: "text", "activity" or "reask".
	// A block's entry is appended once it holds something to show.
	last := ""
	var block *runBlock
	flush := func() {
		if block != nil {
			if block.Type == "text" {
				block.Text = strings.TrimSpace(block.Text)
			}
			if block.Text != "" || len(block.Titles) > 0 {
				entries = append(entries, *block)
			}
		}
		block = nil
	}
	for i, m := range ms {
		if paired[i] || isStepTitles(m) {
			continue
		}
		if isReask(m) {
			flush()
			last = "reask"
			continue
		}
		var s string
		isText := m.Type == "text" && json.Unmarshal(m.Content, &s) == nil
		switch {
		case isText && joinChunks && last == "text":
			block.Text += s
			block.at = m.At
		case isText:
			flush()
			block = &runBlock{Entry: Entry{Type: "text", Text: s}, at: m.At}
		case last != "activity":
			flush()
			block = &runBlock{Entry: Entry{Type: "steps"}}
		}
		if isText {
			last = "text"
			continue
		}
		last = "activity"
		if m.Type == "tool_use" {
			block.Titles = append(block.Titles, stepTitle(m, stored))
			block.ats = append(block.ats, m.At)
		}
	}
	flush()
	return entries
}

// stepTitle resolves a title as activitySteps does: the stored title, then the
// agent's own short description, then the generic name.
func stepTitle(m Message, stored map[int32]string) string {
	if t := validTitle(stored[m.Seq], false); t != "" {
		return t
	}
	_, tool, input := toolCall(m)
	if t := suppliedDescription(input); t != "" {
		return t
	}
	if t := suppliedDescription(args(nullish(input["args"], input["arguments"]))); t != "" {
		return t
	}
	return ToolStepTitle(tool, input)
}

func validTitle(value any, supplied bool) string {
	s := strings.TrimSpace(text(value))
	words := len(strings.Fields(s))
	max := 6
	if supplied {
		max = 8
	}
	if s == "" || utf8.RuneCountInString(s) > 80 || strings.ContainsAny(s, "\r\n<>") || words > max || (supplied && words < 2) {
		return ""
	}
	return s
}

func suppliedDescription(input map[string]any) string {
	if t := validTitle(input["human_description"], true); t != "" {
		return t
	}
	return validTitle(input["description"], true)
}

func decoded(raw json.RawMessage) any {
	var v any
	json.Unmarshal(raw, &v)
	return v
}

func object(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return map[string]any{}
}

func filled(v any) bool { return len(object(v)) > 0 }

// args reads arguments some adapters record as JSON text.
func args(v any) map[string]any {
	if s, ok := v.(string); ok {
		var parsed any
		json.Unmarshal([]byte(s), &parsed)
		return object(parsed)
	}
	return object(v)
}

// visible mirrors visibleTranscriptMessages.
func visible(m Message) bool {
	switch m.Type {
	case "log":
		return false
	case "status":
		return isStepTitles(m) || isReask(m)
	case "text", "thinking":
		var s string
		if json.Unmarshal(m.Content, &s) == nil {
			return strings.TrimSpace(s) != ""
		}
		return decoded(m.Content) != nil
	}
	return true
}

func isStepTitles(m Message) bool {
	data := object(decoded(m.Content))
	return m.Type == "status" && data["type"] == "tool_step_titles" && data["version"] == float64(1)
}

func isReask(m Message) bool {
	_, ok := object(decoded(m.Content))["handin_reask"].(float64)
	return m.Type == "status" && ok
}

// toolCall reads a recorded tool message's call id, tool and input in the
// shape each adapter stores it: a Codex item, a Cursor tool_call, a step_update,
// a Claude content block, or (older Claude runs, ACP) the input alone. It
// mirrors the dashboard's toolCall for those three fields.
func toolCall(m Message) (id, tool string, input map[string]any) {
	content := object(decoded(m.Content))
	tool = m.Tool
	input = map[string]any{}
	switch {
	case filled(content["item"]):
		item := object(content["item"])
		id = firstString(item["id"])
		if tool == "" {
			tool = firstString(item["tool"], item["server"])
		}
		if item["type"] == "command_execution" {
			input = map[string]any{"command": item["command"]}
		} else {
			input = args(item["arguments"])
		}
	case filled(content["tool_call"]):
		name, value := firstEntry(m.Content, "tool_call")
		body := object(value)
		id = firstString(content["call_id"])
		if tool == "" {
			tool = name
		}
		input = object(body["args"])
		// An MCP call names the server's tool and nests its arguments.
		if tool == "mcpToolCall" && firstString(input["name"]) != "" {
			tool = firstString(input["name"])
			input = args(input["args"])
		}
	case filled(content["step_update"]):
		step := object(content["step_update"])
		info := object(step["tool_info"])
		if index, ok := step["step_index"].(float64); ok {
			id = "step:" + strconv.FormatFloat(index, 'f', -1, 64)
		}
		if tool == "" {
			tool = firstString(step["tool_name"], info["name"])
		}
		input = object(info["parameters"])
	case m.Type == "tool_result":
		id = firstString(content["tool_use_id"])
	case content["type"] == "tool_use" || filled(content["input"]):
		id = firstString(content["id"])
		if tool == "" {
			tool = firstString(content["name"])
		}
		input = object(content["input"])
	default:
		input = content
	}
	return id, tool, input
}

// firstEntry is the first key of content[field] in recorded order, as
// Object.entries reads it; a Go map would lose the order.
func firstEntry(content json.RawMessage, field string) (string, any) {
	var outer map[string]json.RawMessage
	if json.Unmarshal(content, &outer) != nil {
		return "", nil
	}
	dec := json.NewDecoder(bytes.NewReader(outer[field]))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return "", nil
	}
	key, err := dec.Token()
	if err != nil {
		return "", nil
	}
	var value any
	dec.Decode(&value)
	name, _ := key.(string)
	return name, value
}
