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

func TestStatementRefusesUnclearCharacters(t *testing.T) {
	const invisible, leftward, space = "an invisible character", "a right-to-left character", "a space that isn't a plain one"
	const greek, form = "a Greek letter drawn like a Latin one", "text that isn't in Unicode's normal form (NFC)"
	for name, c := range map[string]struct{ text, what, char string }{
		"zero width space":   {"def a\u200b := 1", invisible, "U+200B"},
		"override":           {"def a\u202e := 1", invisible, "U+202E"},
		"isolate":            {"def a\u2066 := 1", invisible, "U+2066"},
		"byte order mark":    {"def a\ufeff := 1", invisible, "U+FEFF"},
		"variation selector": {"def a\ufe0f := 1", invisible, "U+FE0F"},
		"far selector":       {"def a\U000e0100 := 1", invisible, "U+E0100"},
		"NUL":                {"def a\x00 := 1", invisible, "U+0000"},
		"carriage return":    {"def a := 1\r", invisible, "U+000D"},
		"line separator":     {"def a\u2028 := 1", invisible, "U+2028"},
		"private use":        {"def a\ue000 := 1", invisible, "U+E000"},
		"Hangul filler":      {"def a\u3164 := 1", invisible, "U+3164"},
		"blank Braille":      {"def a\u2800 := 1", invisible, "U+2800"},
		"Hebrew names":       {"def a (« \u05d0» b : Prop) : Prop := b", leftward, "U+05D0"},
		"Hebrew comment":     {"def b : Nat := /-\u05d0-/ 5 - 3", leftward, "U+05D0"},
		"Arabic letter":      {"-- \u0627", leftward, "U+0627"},
		"Arabic digit":       {"-- \u0661", leftward, "U+0661"},
		"hair space":         {"theorem a : ∀ «n» «n\u200a» : Nat, True := by simp", space, "U+200A"},
		"no-break space":     {"-- a\u00a0b", space, "U+00A0"},
		"ideographic space":  {"-- a\u3000b", space, "U+3000"},
		"Greek omicron":      {"def a (o \u03bf : Nat) : Prop := o = o", greek, "U+03BF"},
		"Greek Alpha":        {"def C (A \u0391 : Prop) : Prop := A → A", greek, "U+0391"},
		"lunate sigma":       {"-- \u03f2", greek, "U+03F2"},
		"Kelvin sign":        {"def a (K \u212a : Nat) : Prop := K = K", form, "U+212A"},
		"Ohm sign":           {"def a (Ω \u2126 : Nat) : Prop := Ω = Ω", form, "U+2126"},
		"Greek semicolon":    {"-- \u037e", form, "U+037E"},
		"accent apart":       {"def a : Prop := \"\u00e9\" = \"e\u0301\"", form, "U+0065 U+0301"},
	} {
		t.Run(name, func(t *testing.T) {
			ran := filepath.Join(t.TempDir(), "ran")
			d, pair := leanDoor(t, fakeParser("touch "+shq(ran)), nil)
			_, refused, err := d.parseStatement(t.Context(), pair, t.TempDir(), "/-- A. -/\n"+c.text+"\n", false)
			must(t, err)
			if len(refused) != 1 || refused[0] != "Line 2 has "+c.what+": "+c.char+"." {
				t.Fatalf("%q", refused)
			}
			if _, err := os.Stat(ran); err == nil {
				t.Fatal("Lean ran")
			}
		})
	}
}

func TestStatementKeepsMathematicalLetters(t *testing.T) {
	const text = "αβγδεζηθικλμνξπρςστυφχψω ϕϑϵ ΓΔΘΛΞΠΣΦΨΩ ℕℤℚℝℂ𝔽𝓝𝒜𝔸 ∀∃∑∏∫∈∉≠≤⟨⟩‖⁻¹₀ᵢ·×→↦∣ éüñ"
	if refused := unreadable(text); refused != nil {
		t.Fatalf("%q", refused)
	}
	for _, r := range "οΑΒΕΖΗΙΚΜΝΟΡΤΥΧϲϳϹ" {
		if len(unreadable(string(r))) != 1 {
			t.Errorf("%U is accepted", r)
		}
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

func TestStatementWithoutCommands(t *testing.T) {
	for text, output := range map[string]string{
		"-- nothing\n":                 "",
		"open Nat\n":                   `{"kind":"open","line":1,"end":8}`,
		"section\nend\n":               `{"kind":"section","line":1,"end":7}{"kind":"end","line":2,"end":11}`,
		"import Mathlib.Tactic\n-- \n": `{"kind":"import","name":"Mathlib.Tactic","line":1,"end":21}`,
	} {
		d, pair := leanDoor(t, fakeParser("echo "+shq(output+`{"end":`+strconv.Itoa(len(text))+`}`)), nil)
		entries, refused, err := d.parseStatement(t.Context(), pair, t.TempDir(), text, false)
		must(t, err)
		if entries != nil || !reflect.DeepEqual(refused, []string{"The file states nothing."}) {
			t.Fatalf("%q %q", entries, refused)
		}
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
