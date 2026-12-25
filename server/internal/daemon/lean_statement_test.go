package daemon

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"lykeion/server/internal/records"
)

// fakeParser is a lake that answers only the parser's command, for a
// statement, with script.
func fakeParser(script string) string {
	return `[ "$*" = "env lean --run Parse.lean statement" ] || exit 9
` + script
}

func TestStatementRefusesInvisibleCharacters(t *testing.T) {
	for name, char := range map[string]string{
		"U+200B": "\u200b", "U+202E": "\u202e", "U+2066": "\u2066", "U+FEFF": "\ufeff", "U+FE0F": "\ufe0f",
		"U+0000": "\x00", "U+000D": "\r", "U+2028": "\u2028", "U+E000": "\ue000", "U+E0100": "\U000e0100",
		"U+3164": "\u3164", "U+2800": "\u2800",
	} {
		t.Run(name, func(t *testing.T) {
			ran := filepath.Join(t.TempDir(), "ran")
			d, pair := leanDoor(t, fakeParser("touch "+shq(ran)), nil)
			_, refused, err := d.parseStatement(t.Context(), pair, t.TempDir(), "/-- A. -/\ndef a"+char+" := 1\n", false)
			must(t, err)
			if len(refused) != 1 || refused[0] != "Line 2 has an invisible character: "+name+"." {
				t.Fatalf("%q", refused)
			}
			if _, err := os.Stat(ran); err == nil {
				t.Fatal("Lean ran")
			}
		})
	}
}

func TestStatementRefusesUnreadableText(t *testing.T) {
	d, pair := leanDoor(t, fakeParser("exit 9"), nil)
	for source, want := range map[string]string{
		"def a := 1\n\xff":                  "Line 2 is not valid UTF-8 text.",
		strings.Repeat("a", maxStatement+1): "The file is larger than 256 KiB.",
	} {
		_, refused, err := d.parseStatement(t.Context(), pair, t.TempDir(), source, false)
		must(t, err)
		if len(refused) != 1 || refused[0] != want {
			t.Fatalf("%q", refused)
		}
	}
}

func TestStatementParserOutput(t *testing.T) {
	const text = "import Mathlib.Tactic\n\n-- é, a note\nopen Nat\n/-- Two `x`. -/\ndef two :=\n  2 -- why\n\n  /-- It is. -/ theorem A.t : two = 2 := rfl\n-- the end\n"
	at := func(s string) string { return strconv.Itoa(strings.Index(text, s) + len(s)) }
	d, pair := leanDoor(t, fakeParser(`cmp -s source.txt `+shq(writeTemp(t, text))+` || exit 9
cat <<'END'
{"kind":"import","name":"Mathlib.Tactic","line":1,"end":`+at("Mathlib.Tactic")+`}
{"kind":"open","line":4,"end":`+at("open Nat")+`}
{"kind":"def","name":"two","doc":" Two `+"`x`"+`. ","line":5,"end":`+at("\n  2")+`}
{"kind":"theorem","name":"A.t","doc":" It is. ","line":9,"end":`+at("rfl")+`}
{"end":`+strconv.Itoa(len(text))+`}
END
`), nil)
	entries, refused, err := d.parseStatement(t.Context(), pair, t.TempDir(), text, false)
	must(t, err)
	want := []records.ProofEntry{
		{Kind: "import", Name: "Mathlib.Tactic", Source: "import Mathlib.Tactic"},
		{Kind: "open", Source: "-- é, a note\nopen Nat"},
		{Kind: "def", Name: "two", Doc: "Two `x`.", Source: "/-- Two `x`. -/\ndef two :=\n  2 -- why"},
		{Kind: "theorem", Name: "A.t", Doc: "It is.", Source: "  /-- It is. -/ theorem A.t : two = 2 := rfl\n-- the end"},
	}
	if refused != nil || !reflect.DeepEqual(entries, want) {
		t.Fatalf("%q\n%q", refused, entries)
	}
}

func TestStatementParserRefusals(t *testing.T) {
	const text = "/-- -/\ndef a := 1\nnotation \"x\" => 1\n"
	for name, c := range map[string]struct{ output, want string }{
		"refused":       {`{"line":3,"refused":"notation is not allowed."}`, "Line 3: notation is not allowed."},
		"several lines": {`{"line":3,"refused":"unexpected token;\n  expected term"}`, "Line 3: unexpected token; expected term"},
		"no doc comment": {`{"kind":"def","name":"a","doc":" \u00a0","line":1,"end":17}
{"end":` + strconv.Itoa(len(text)) + `}`, "Line 1: def a has no doc comment. Say in plain words what it means, in /-- … -/ right above it."},
	} {
		t.Run(name, func(t *testing.T) {
			d, pair := leanDoor(t, fakeParser("cat <<'END'\n"+c.output+"\nEND\n"), nil)
			entries, refused, err := d.parseStatement(t.Context(), pair, t.TempDir(), text, false)
			must(t, err)
			if entries != nil || !reflect.DeepEqual(refused, []string{c.want}) {
				t.Fatalf("%q %q", entries, refused)
			}
		})
	}
	for name, script := range map[string]string{
		"stack overflow": "echo 'Stack overflow detected. Aborting.' >&2; exit 134",
		"deep recursion": "echo \"deep recursion was detected at 'interpreter'\" >&2; exit 1",
	} {
		t.Run(name, func(t *testing.T) {
			d, pair := leanDoor(t, fakeParser(script), nil)
			_, refused, err := d.parseStatement(t.Context(), pair, t.TempDir(), text, false)
			must(t, err)
			if len(refused) != 1 || !strings.Contains(refused[0], "nested too deeply") {
				t.Fatalf("%q", refused)
			}
		})
	}
}

func TestStatementParserMachineProblems(t *testing.T) {
	const text = "/-- A. -/\ndef a := 1\n"
	for name, script := range map[string]string{
		"killed":          "exit 137",
		"failed":          "echo 'object file is corrupt' >&2; exit 1",
		"garbage":         "echo nonsense",
		"no output":       "",
		"cut off":         `echo '{"kind":"def","name":"a","doc":"A.","line":1,"end":20}'`,
		"ends early":      `echo '{"end":3}'`,
		"end out of file": `echo '{"kind":"def","name":"a","doc":"A.","line":1,"end":99}'`,
		"end goes back":   `echo '{"kind":"def","name":"a","doc":"A.","line":1,"end":20}{"kind":"def","name":"a","doc":"A.","line":1,"end":2}'`,
		"unknown kind":    `echo '{"kind":"axiom","name":"a","doc":"A.","line":1,"end":20}{"end":21}'`,
		"deadline":        "exec sleep 60",
	} {
		t.Run(name, func(t *testing.T) {
			d, pair := leanDoor(t, fakeParser(script), nil)
			ctx, stop := context.WithTimeout(t.Context(), 20*time.Second)
			if name == "deadline" {
				ctx, stop = context.WithTimeout(t.Context(), 200*time.Millisecond)
			}
			defer stop()
			entries, refused, err := d.parseStatement(ctx, pair, t.TempDir(), text, false)
			if err == nil || refused != nil || entries != nil {
				t.Fatalf("%q %q %v", entries, refused, err)
			}
		})
	}
}

func writeTemp(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "text")
	must(t, os.WriteFile(path, []byte(text), 0o600))
	return path
}
