package share

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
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

// The dashboard's parity test checks toolStepTitle against the same table.
func TestToolStepTitleMatchesFixture(t *testing.T) {
	b, err := os.ReadFile("../handler/testdata/share-transcript.json")
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Titles []struct {
			Tool  string         `json:"tool"`
			Input map[string]any `json:"input"`
			Want  string         `json:"want"`
		}
	}
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	if len(f.Titles) == 0 {
		t.Fatal("no title cases")
	}
	for _, c := range f.Titles {
		if got := ToolStepTitle(c.Tool, c.Input); got != c.Want {
			t.Errorf("ToolStepTitle(%q, %v) = %q, want %q", c.Tool, c.Input, got, c.Want)
		}
	}
}

// stamped gives every message a time of its own, from its seq.
func stamped(c fixtureCase) []Message {
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	ms := slices.Clone(c.Messages)
	for i := range ms {
		ms[i].At = base.Add(time.Duration(ms[i].Seq) * time.Second)
	}
	return ms
}

func TestRunStepsFlattenEntries(t *testing.T) {
	for _, c := range loadFixture(t) {
		t.Run(c.Name, func(t *testing.T) {
			msgs := stamped(c)
			var want, got []string
			for _, e := range RunEntries(msgs, c.Attempt, c.JoinChunks) {
				if e.Type == "steps" {
					want = append(want, e.Titles...)
				} else {
					want = append(want, "text:"+e.Text)
				}
			}
			for _, s := range RunSteps(msgs, c.Attempt, c.JoinChunks) {
				if s.Type == "step" {
					got = append(got, s.Text)
				} else {
					got = append(got, "text:"+s.Text)
				}
				if s.At.IsZero() {
					t.Fatalf("step without time: %+v", s)
				}
			}
			if !slices.Equal(got, want) {
				t.Fatalf("got %q want %q", got, want)
			}
		})
	}
}

func TestRunStepsLeakNoInput(t *testing.T) {
	forbidden := []string{"sk-secret", "analyze.py", "--token"}
	for _, c := range loadFixture(t) {
		for _, m := range c.Messages {
			if m.Type != "tool_result" {
				continue
			}
			var v any
			json.Unmarshal(m.Content, &v)
			var s []string
			leaves(v, &s)
			for _, x := range s {
				if len(x) >= 8 {
					forbidden = append(forbidden, x)
				}
			}
		}
	}
	for _, c := range loadFixture(t) {
		for _, s := range RunSteps(stamped(c), c.Attempt, c.JoinChunks) {
			for _, f := range forbidden {
				if strings.Contains(s.Text, f) {
					t.Errorf("%s: step contains %q: %q", c.Name, f, s.Text)
				}
			}
		}
	}
}

func TestRunStepsEmptyIsNotNil(t *testing.T) {
	if s := RunSteps(nil, 1, false); s == nil || len(s) != 0 {
		t.Fatalf("got %#v", s)
	}
}
