package share

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
)

type fixtureCase struct {
	Name       string    `json:"name"`
	JoinChunks bool      `json:"joinChunks"`
	Attempt    int32     `json:"attempt"`
	Messages   []Message `json:"messages"`
	Want       []Entry   `json:"want"`
}

// The dashboard's parity test reads the same file.
func loadFixture(t *testing.T) []fixtureCase {
	t.Helper()
	b, err := os.ReadFile("../handler/testdata/share-transcript.json")
	if err != nil {
		t.Fatal(err)
	}
	var f struct{ Cases []fixtureCase }
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	if len(f.Cases) == 0 {
		t.Fatal("no fixture cases")
	}
	return f.Cases
}

func TestRunEntriesMatchFixture(t *testing.T) {
	for _, c := range loadFixture(t) {
		t.Run(c.Name, func(t *testing.T) {
			got := RunEntries(c.Messages, c.Attempt, c.JoinChunks)
			if got == nil {
				t.Fatal("RunEntries returned nil")
			}
			if !reflect.DeepEqual(got, c.Want) {
				g, _ := json.Marshal(got)
				w, _ := json.Marshal(c.Want)
				t.Fatalf("got  %s\nwant %s", g, w)
			}
		})
	}
}

// leaves collects the string values of a decoded JSON value.
func leaves(v any, out *[]string) {
	switch v := v.(type) {
	case string:
		*out = append(*out, v)
	case []any:
		for _, x := range v {
			leaves(x, out)
		}
	case map[string]any:
		for _, x := range v {
			leaves(x, out)
		}
	}
}

func TestRunEntriesLeakNoInput(t *testing.T) {
	cases := loadFixture(t)
	forbidden := []string{"sk-secret", "analyze.py", "--token"}
	for _, c := range cases {
		for _, m := range c.Messages {
			if m.Type != "tool_result" {
				continue
			}
			var v any
			json.Unmarshal(m.Content, &v)
			var s []string
			leaves(v, &s)
			for _, x := range s {
				if len(x) >= 8 { // skip short field values such as "text"
					forbidden = append(forbidden, x)
				}
			}
		}
	}
	for _, c := range cases {
		b, _ := json.Marshal(RunEntries(c.Messages, c.Attempt, c.JoinChunks))
		for _, f := range forbidden {
			if strings.Contains(string(b), f) {
				t.Errorf("%s: snapshot contains %q: %s", c.Name, f, b)
			}
		}
	}
}

func TestRunEntriesEmptyIsNotNil(t *testing.T) {
	b, _ := json.Marshal(RunEntries(nil, 1, false))
	if string(b) != "[]" {
		t.Fatalf("got %s", b)
	}
}

// The dashboard's own cases from tool-step-title.test.ts.
func TestToolStepTitleMatchesDashboard(t *testing.T) {
	for _, c := range []struct {
		tool  string
		input string
		want  string
	}{
		{"Bash", `{"command":"lyk record put --json \"secret payload\""}`, "Save a research record"},
		{"Bash", `{"command":"env TOKEN=x zsh -lc 'lyk output put /secret/path'"}`, "Save a run output"},
		{"shellToolCall", `{"command":"bash -c \"lyk run list\""}`, "List research runs"},
		{"Bash", `{"command":"cd /secret && rg \"private query\" ."}`, "Search files"},
		{"Bash", `{"command":"python /private/science.py\ncat /secret"}`, "Run a Python script"},
		{"Bash", `{"command":"some_unknown --payload {\"x\":1}"}`, "Run a shell command"},
		{"Read", `{"file_path":"/secret/file.txt"}`, "Read a file"},
		{"MultiEdit", `{"file_path":"/secret/file.txt"}`, "Edit a file"},
		{"Write", `{"file_path":"/secret/file.txt"}`, "Write a file"},
		{"Grep", `{"pattern":"secret query"}`, "Search files"},
		{"mcp__web__search", `{"query":"secret query"}`, "Search for information"},
		{"mcp__notebook__execute_python_cell", `{"code":"secret code"}`, "Run a Python notebook cell"},
		{"mcp__lyk_door__call_tool", `{"tool":"mcp__notebook__execute_r_cell","args":{"code":"secret"}}`, "Run an R notebook cell"},
		{"strange_tool", `{"payload":"secret"}`, "Use research tool"},
		{"", `{}`, "Use research tool"},
		{"Bash", `{"command":{"secret":1}}`, "Run a shell command"},
		{"Bash", `{"command":"constructor"}`, "Run a shell command"},
		{"run_code", `{"language":"constructor"}`, "Run a notebook cell"},
		{"execute_constructor_cell", `{}`, "Run a notebook cell"},
		{"Bash", `{"command":"cd /tmp"}`, "Change working directory"},
		{"Bash", `{"command":"/usr/bin/python3.11 x.py"}`, "Run a Python script"},
		{"Bash", `{"command":"lyk run cancel"}`, "Manage research runs"},
		{"Bash", `{"command":"lyk status"}`, "Use the Lykeion CLI"},
	} {
		var input map[string]any
		if err := json.Unmarshal([]byte(c.input), &input); err != nil {
			t.Fatal(err)
		}
		if got := ToolStepTitle(c.tool, input); got != c.want {
			t.Errorf("ToolStepTitle(%q, %s) = %q, want %q", c.tool, c.input, got, c.want)
		}
	}
}
