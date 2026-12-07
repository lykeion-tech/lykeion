package daemon

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const submitSchema = `{"type":"object","required":["answer"],"properties":{"answer":{"type":"string"}}}`

func submitSession(t *testing.T, d *Door) *mcp.ClientSession {
	t.Helper()
	if err := d.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	s, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: d.URL, HTTPClient: &http.Client{Transport: bearer(d.Token)}, DisableStandaloneSSE: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func submit(t *testing.T, s *mcp.ClientSession, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	r, err := s.CallTool(t.Context(), &mcp.CallToolParams{Name: "submit_output", Arguments: args})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestSubmitOutputValidThenInvalidKeepsValid(t *testing.T) {
	d := &Door{Submit: submitSchema}
	s := submitSession(t, d)
	if r := submit(t, s, map[string]any{"answer": "a"}); r.IsError {
		t.Fatalf("valid rejected: %+v", r.Content)
	}
	r := submit(t, s, map[string]any{"answer": 3})
	if !r.IsError || !contains(r.Content[0].(*mcp.TextContent).Text, "answer") {
		t.Fatalf("invalid result: %+v", r)
	}
	if got, ok := d.Submitted(); !ok || got != `{"answer":"a"}` {
		t.Fatalf("submitted %q %v", got, ok)
	}
}

func TestSubmitOutputLastValidWins(t *testing.T) {
	d := &Door{Submit: submitSchema}
	s := submitSession(t, d)
	submit(t, s, map[string]any{"answer": "a"})
	submit(t, s, map[string]any{"answer": "b"})
	if got, _ := d.Submitted(); got != `{"answer":"b"}` {
		t.Fatalf("submitted %q", got)
	}
}

func TestSubmitOutputOfferedInLabAndNoTools(t *testing.T) {
	for name, d := range map[string]*Door{"lab": {Lab: true, Submit: submitSchema}, "notools": {NoTools: true, Submit: submitSchema}, "plain": {NoTools: true}} {
		s := submitSession(t, d)
		var names []string
		for tool, err := range s.Tools(t.Context(), nil) {
			if err != nil {
				t.Fatal(err)
			}
			names = append(names, tool.Name)
		}
		if has := slices.Contains(names, "submit_output"); has != (d.Submit != "") {
			t.Fatalf("%s: tools %v", name, names)
		}
	}
}

func contains(s, sub string) bool { return strings.Contains(s, sub) }
