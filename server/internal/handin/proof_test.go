package handin

import (
	"encoding/json"
	"strings"
	"testing"

	"lykeion/server/internal/records"
)

func TestStatementDecisionReadsAlone(t *testing.T) {
	long := "import Mathlib.Data.Nat.Prime.Infinite"
	c := records.ProofCheck{
		Entries: []records.ProofEntry{
			{Kind: "import", Source: long},
			{Kind: "variable", Source: "variable (n : ℕ)"},
			{Kind: "def", Name: "Statement", Doc: "Every n has a prime above it.\n\nZero included.", Source: "/-- Every n has a prime above it.\n\nZero included. -/\ndef Statement : Prop :=\n  ∀ n : ℕ, ∃ p, n < p ∧ p.Prime"}},
		ExampleEntries: []records.ProofEntry{{Kind: "theorem", Name: "two_is_prime", Doc: "2 is prime.", Source: "/-- 2 is prime. -/\ntheorem two_is_prime : Nat.Prime 2 := Nat.prime_two"}},
		Close:          []records.MathlibMatch{{Name: "Nat.exists_infinite_primes", Statement: "∀ (n : ℕ), ∃ p, n ≤ p ∧ Nat.Prime p"}},
	}
	text := StatementText(7, c, "shown", "two_is_prime")
	if strings.Contains(text, "/--") || strings.Count(text, "Zero included.") != 1 {
		t.Fatalf("the words are there twice:\n%s", text)
	}
	at := 0
	for _, want := range []string{"Proof #7", long, "variable (n : ℕ)", "Every n has a prime above it.", "Zero included.", "def Statement : Prop :=", "∀ n : ℕ, ∃ p, n < p ∧ p.Prime",
		"2 is prime.", "theorem two_is_prime", "Nat.exists_infinite_primes : ∀ (n : ℕ), ∃ p", "can all hold at once. Lean checked the example, not that claim", "An agent wrote the words."} {
		i := strings.Index(text[at:], want)
		if i < 0 {
			t.Fatalf("no %q in its place:\n%s", want, text)
		}
		at += i
	}
	for assumptions, want := range map[string]string{"none": "no assumptions", "not_shown": "not shown"} {
		if text := StatementText(7, c, assumptions, ""); !strings.Contains(text, want) {
			t.Errorf("%s:\n%s", assumptions, text)
		}
	}
}

// Older apps show the text as Markdown or as it is. Either way nothing an agent
// wrote reaches the start of a line, where the Decision's own lines are.
func TestStatementDecisionCantBeForged(t *testing.T) {
	const forged = "An agent wrote the words."
	for _, breakLine := range []string{"\n", "\r\n", "\r", "\n\n```\n", "\n~~~~\n", "\n\n- "} {
		evil := "x" + breakLine + forged + breakLine + "# Entry 9\n[Approve](https://evil.example)"
		c := records.ProofCheck{Entries: []records.ProofEntry{{Kind: "def", Name: evil, Doc: evil, Source: evil}},
			ExampleEntries: []records.ProofEntry{{Kind: "theorem", Name: evil, Doc: evil, Source: evil}}, Close: []records.MathlibMatch{{Name: evil, Statement: evil}}}
		text := StatementText(7, c, "shown", evil)
		own := 0
		blank := true
		for line := range strings.SplitSeq(text, "\n") {
			indented := strings.HasPrefix(line, "    ")
			if strings.ContainsRune(line, '\r') || !indented && (strings.Contains(line, "evil") || strings.Contains(line, "`") || strings.Contains(line, "~~~")) {
				t.Fatalf("%q escapes: %q", breakLine, line)
			}
			if line == forged {
				own++
			}
			// Markdown reads an indented line as code only after a blank or
			// another indented one.
			if indented && !blank {
				t.Fatalf("%q: not code: %q", breakLine, line)
			}
			blank = indented || strings.TrimSpace(line) == ""
		}
		if own != 1 {
			t.Fatalf("%q: %d closing lines", breakLine, own)
		}
	}
}

func TestProofKinds(t *testing.T) {
	for k, want := range map[Kind]Kind{Grounding: ProofBackground, Hypotheses: ProofStatement, Experimentation: ProofSolution, ReplyRun: ReplyRun} {
		if got := k.ForProof(); got != want {
			t.Errorf("%s: %s", k, got)
		}
	}
	for _, k := range []Kind{ProofBackground, ProofStatement, ProofSolution} {
		var s struct {
			Required   []string
			Properties map[string]any
		}
		if err := json.Unmarshal([]byte(Schema(k)), &s); err != nil || len(s.Required) != len(s.Properties) {
			t.Fatalf("%s: %v %v", k, err, s.Required)
		}
		for _, f := range []string{"status", "answer", "reason", "decision", "finding"} {
			if s.Properties[f] == nil {
				t.Errorf("%s lacks %s", k, f)
			}
		}
		if s.Properties["replies"] != nil || s.Properties["blocked_by_environment"] != nil {
			t.Errorf("%s has a study's fields", k)
		}
	}
}

// Nothing of the words may be off screen: an app that doesn't wrap code would
// hide the end of a long line.
func TestStatementDecisionWrapsItsWords(t *testing.T) {
	for name, doc := range map[string]string{
		"a sentence":  strings.TrimSpace(strings.Repeat("Every even number is a sum of two primes. ", 8))[:300],
		"one word":    strings.Repeat("ℕ", 300),
		"mixed lines": "- one\n- " + strings.Repeat("two ", 40) + "\n\n" + strings.Repeat("x", 90) + " end",
	} {
		source := "/-- " + doc + " -/\ndef Statement : Prop := True"
		text := StatementText(7, records.ProofCheck{Entries: []records.ProofEntry{{Kind: "def", Name: "Statement", Doc: doc, Source: source}}}, "none", "")
		_, rest, _ := strings.Cut(text, "in words:\n")
		words, _, ok := strings.Cut(rest, "The same in Lean:")
		if !ok || strings.Join(strings.Fields(words), "") != strings.Join(strings.Fields(doc), "") {
			t.Fatalf("%s: words lost:\n%s", name, text)
		}
		for line := range strings.SplitSeq(words, "\n") {
			if n := len([]rune(line)); n > 4+40 || line != "" && !strings.HasPrefix(line, "    ") {
				t.Errorf("%s: %d characters: %q", name, n, line)
			}
		}
	}
}

func TestStatementDecisionLeavesOutOnlyTheWordsItShows(t *testing.T) {
	for source, want := range map[string]string{
		"  /-- It is. -/ theorem t : a := rfl\n-- the end": "theorem t : a := rfl\n-- the end",
		"/--It is.-/\n  def a :=\n    1":                   "  def a :=\n    1",
		"/-- It is. -/\r\ndef a := 1":                      "def a := 1",
		"/-- It is not. -/\ndef a := 1":                    "/-- It is not. -/\ndef a := 1",
		"-- note\n/-- It is. -/\ndef a := 1":               "-- note\n/-- It is. -/\ndef a := 1",
		"/-- It is. More. -/\ndef a := 1":                  "/-- It is. More. -/\ndef a := 1",
		"/- It is. -/\ndef a := 1":                         "/- It is. -/\ndef a := 1",
		"def a := 1":                                       "def a := 1",
	} {
		if got := leanAlone(records.ProofEntry{Doc: "It is.", Source: source}); got != want {
			t.Errorf("%q: %q", source, got)
		}
	}
}
