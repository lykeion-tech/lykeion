package handin

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"

	"lykeion/server/internal/records"
	db "lykeion/server/pkg/db/generated"
)

// The hand-ins of a proof's stages. A proof is worked in a study's columns,
// but hands in what its own stage makes.
const (
	ProofBackground Kind = "proof_background"
	ProofStatement  Kind = "proof_statement"
	ProofSolution   Kind = "proof_solution"
)

// ForProof is the kind a proof's run owes where a study's owes k.
func (k Kind) ForProof() Kind {
	switch k {
	case Grounding:
		return ProofBackground
	case Hypotheses:
		return ProofStatement
	case Experimentation:
		return ProofSolution
	}
	return k
}

type MathlibRef struct {
	Name string `json:"name"`
	Why  string `json:"why"`
}

func proofSchema(extra ...any) string {
	return build(append([]any{"finding", desc(nullStr(), "The main finding in one plain-language sentence, for a researcher scanning the proof. Null when status is not done.")}, extra...)...)
}

func (c *converter) background(h HandIn) {
	if len(h.Mathlib) == 0 && len(h.Papers) == 0 && h.NothingFound == nil {
		c.problem("a done Background hand-in needs at least one mathlib entry or paper, or nothing_found with what was searched")
	}
	c.papers(h.Papers)
}

// LatestCheck is the newest live check tool made in round, among one card's
// records.
func LatestCheck(recs []db.Record, round int32, tool string) (key string, check records.ProofCheck) {
	last := 0
	for _, r := range recs {
		if r.Kind != "proof_check" || r.Round != round || r.SupersededAt != nil {
			continue
		}
		n, _ := strconv.Atoi(strings.TrimPrefix(r.Key, "check:"))
		if c := records.Body[records.ProofCheck](r); n > last && c.Tool == tool && c.StatementSHA256 == records.StatementSHA256(c.Statement) {
			last, key, check = n, r.Key, c
		}
	}
	return key, check
}

// proofProblems says why a lead's done hand-in of proof number can't rest on
// the check it names among the card's records.
func proofProblems(k Kind, number int32, h HandIn, recs []db.Record, round int32) []string {
	tool := map[Kind]string{ProofStatement: "check_statement", ProofSolution: "check_proof"}[k]
	if tool == "" {
		return nil
	}
	key, check := LatestCheck(recs, round, tool)
	switch {
	case key == "":
		return []string{"check: this round has no " + tool + " result yet. Run it, then hand in the key it answers with"}
	case deref(h.Check) != key:
		return []string{fmt.Sprintf("check: hand in %s, this round's latest %s result, or check the files you mean again and hand in the new key", key, tool)}
	case k == ProofSolution:
		return nil
	case !check.Accepted:
		return []string{"check: " + key + " was refused. Fix what it names, run check_statement again and hand in the new key"}
	}
	var probs []string
	title := deref(h.Title)
	if !within(title, 200) || strings.ContainsFunc(title, unreadable) || strings.ContainsAny(title, "\r\n") {
		probs = append(probs, "title: give the proof a title of one line, 1 to 200 characters")
	}
	assumptions, example := deref(h.Assumptions), deref(h.AssumptionsExample)
	switch assumptions {
	case "shown":
		found := false
		for _, e := range check.ExampleEntries {
			found = found || e.Declares() && e.Name != "" && e.Name == example
		}
		if !found {
			probs = append(probs, "assumptions_example: name the example of "+key+" that shows the assumptions can all hold at once, by its full name")
		}
	case "none", "not_shown":
		if h.AssumptionsExample != nil {
			probs = append(probs, "assumptions_example: only assumptions that are shown have an example; leave it null")
		}
	default:
		probs = append(probs, "assumptions: must be none, shown or not_shown")
	}
	text := StatementText(number, check, assumptions, example)
	if len(text) > MaxStatementText {
		probs = append(probs, fmt.Sprintf("check: the owner reads the whole statement with its examples and close theorems before approving it, and here they take %d bytes of at most %d. Shorten the words, or leave out examples or close theorems, then check again and hand in the new key", len(text), MaxStatementText))
	}
	if strings.ContainsFunc(text, unreadable) {
		probs = append(probs, "check: the files or theorem names hold invisible or control characters, which can make a text read as something else. Remove them, then check again and hand in the new key")
	}
	return probs
}

// unreadable are the characters that show nothing or change how the text
// around them reads, such as a reversed direction.
func unreadable(r rune) bool {
	return r != '\n' && r != '\t' && (unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp))
}

// MaxStatementText is the longest Decision a statement may ask for. A longer
// one is refused at the hand-in: an approval never shows a cut text.
const MaxStatementText = 64 << 10

var newlines = strings.NewReplacer("\r\n", "\n", "\r", "\n")

// wordsWidth keeps every line of the words on a phone's screen, and in view in
// an app that scrolls code sideways.
const wordsWidth = 40

// wrap breaks each line of s at spaces, and a longer word anywhere, so that
// none is over width characters.
func wrap(s string, width int) string {
	var out []string
	for line := range strings.SplitSeq(newlines.Replace(s), "\n") {
		var row []rune
		for _, word := range strings.Fields(line) {
			w := []rune(word)
			if len(row) > 0 && len(row)+1+len(w) <= width {
				row = append(append(row, ' '), w...)
				continue
			}
			if len(row) > 0 {
				out = append(out, string(row))
			}
			for ; len(w) > width; w = w[width:] {
				out = append(out, string(w[:width]))
			}
			row = w
		}
		out = append(out, string(row))
	}
	return strings.Join(out, "\n")
}

// leanAlone is an entry's Lean without the doc comment it starts with, when
// that comment is exactly the words shown above it.
func leanAlone(e records.ProofEntry) string {
	source := newlines.Replace(e.Source)
	rest, ok := strings.CutPrefix(strings.TrimSpace(source), "/--")
	if !ok || e.Doc == "" {
		return source
	}
	if rest, ok = strings.CutPrefix(strings.TrimSpace(rest), newlines.Replace(e.Doc)); !ok {
		return source
	}
	if rest, ok = strings.CutPrefix(strings.TrimSpace(rest), "-/"); !ok {
		return source
	}
	return strings.TrimPrefix(strings.TrimLeft(rest, " \t"), "\n")
}

// Quote is outside text as a block of Markdown that nothing in it can end.
func Quote(s string) string {
	s = strings.Trim(newlines.Replace(s), "\n")
	return "\n    " + strings.ReplaceAll(s, "\n", "\n    ") + "\n\n"
}

// QuoteWords is Quote for prose, in lines that a phone shows whole.
func QuoteWords(s string) string { return Quote(wrap(s, wordsWidth)) }

// StatementParts are a file's entries in its order, each in words and in Lean.
func StatementParts(what string, list []records.ProofEntry) string {
	var b strings.Builder
	for i, e := range list {
		fmt.Fprintf(&b, "%s %d of %d", what, i+1, len(list))
		if e.Doc != "" {
			b.WriteString(", in words:\n" + QuoteWords(e.Doc) + "The same in Lean:\n")
		} else {
			b.WriteString(", in Lean, without words:\n")
		}
		b.WriteString(Quote(leanAlone(e)))
	}
	return b.String()
}

// StatementText is the Decision that asks for a statement's approval, whole and
// readable on its own. Older apps show it as Markdown or as plain text, so what
// agents wrote is indented: Markdown takes that for code, nothing inside can
// end it as it could a fence, and only Lykeion's lines start at the margin.
func StatementText(number int32, c records.ProofCheck, assumptions, example string) string {
	var b strings.Builder
	quote := func(s string) { b.WriteString(Quote(s)) }
	entries := func(what string, list []records.ProofEntry) { b.WriteString(StatementParts(what, list)) }
	fmt.Fprintf(&b, "Proof #%d needs your approval of its statement. Check that each part's words and Lean say what you mean.\n\n", number)
	entries("Statement, part", c.Entries)
	b.WriteString("The examples test the statement's definitions. Lean checked them.\n\n")
	entries("Examples, part", c.ExampleEntries)
	if len(c.Close) == 0 {
		b.WriteString("No close Mathlib theorem was named.\n\n")
	} else {
		b.WriteString("Close theorems that Mathlib already has:\n")
		var lines []string
		for _, m := range c.Close {
			lines = append(lines, m.Name+" : "+m.Statement)
		}
		quote(strings.Join(lines, "\n"))
	}
	switch assumptions {
	case "shown":
		b.WriteString("The agent says that this example shows that the assumptions can all hold at once. Lean checked the example, not that claim.\n")
		quote(example)
	case "not_shown":
		b.WriteString("It was not shown that the assumptions can all hold at once. If they can't, the statement says nothing.\n\n")
	default:
		b.WriteString("The agent says that the statement makes no assumptions.\n\n")
	}
	b.WriteString("An agent wrote the words.")
	return b.String()
}
