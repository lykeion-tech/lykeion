package proof

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"lykeion/server/internal/handin"
	"lykeion/server/internal/records"
	db "lykeion/server/pkg/db/generated"
)

const mathlibRepository = "https://github.com/leanprover-community/mathlib4"

// lakefile builds each file as Lykeion did: with autoImplicit, a misspelt name
// would become a variable.
const lakefile = `name = "proof"
defaultTargets = ["Statement"]

[leanOptions]
autoImplicit = false

[[require]]
name = "mathlib"
git = "` + mathlibRepository + `.git"
rev = "%s"

[[lean_lib]]
name = "Statement"

[[lean_lib]]
name = "Challenge"

[[lean_lib]]
name = "Solution"
`

// readme takes the final theorem's meaning. Its indented lines are the
// commands, in order, and TestRealProofDownload runs them.
const readme = `# Repeat this check

Lean's comparator checked that Solution.lean %s Statement.lean. You can repeat
that check without Lykeion.

- Statement.lean: the statement as a person approved it.
- Challenge.lean: what the final theorem must state. Lykeion wrote it.
- Solution.lean: the solution as an agent wrote it.
- comparator.json: what is compared, and the three axioms allowed.

Read Statement.lean first. Lean checks the solution against that statement. It
can't tell whether the statement says what you mean.

## What you need

Linux, with git, bubblewrap and Lean's installer, elan
(https://github.com/leanprover/elan). On Windows use WSL 2, on a Mac a Linux
virtual machine. Mathlib takes several gigabytes. Don't work as root.

## Get Mathlib

In this folder:

    lake update
    lake exe cache get

These download Lean, and Mathlib at the commit in lakefile.toml with its built
files. They run Mathlib's code and none of the solution's.

## Check

    lake comparator --paranoid

It builds the statement and the challenge, then the solution, and compares the
two. It ends with "Your solution is okay!" when the check passes.

## Whose code runs

Building Solution.lean runs code that its author wrote. Opening it in an editor
with Lean does too. lake comparator builds it in a sandbox, as Lykeion did, so:

- Don't run lake build or open Solution.lean in an editor first. Neither has a
  sandbox, and what they leave in .lake could change the check. Unpack the files
  again if you did.
- lake comparator stops where it has no sandbox. Its option
  --inadvisably-no-sandbox goes on without one: the solution's code then has all
  your rights and could forge the outcome. Use it only on a virtual machine that
  holds nothing of yours, and don't rely on what it says of code you don't trust.
`

// Project is a proved or disproved proof as a Lean project that repeats the
// check anywhere. solution is the text that the recheck accepted.
func Project(p db.Proof, solution string) (map[string]string, error) {
	challenge, ok := records.Challenge(p.Result)
	if !ok || p.Statement == nil || solution == "" {
		return nil, errors.New("only a proved or disproved proof has a Lean project")
	}
	does := "proves the statement in"
	if p.Result == records.Disproved {
		does = "disproves the statement in"
	}
	return map[string]string{
		"lakefile.toml":   fmt.Sprintf(lakefile, p.MathlibCommit),
		"lean-toolchain":  p.LeanVersion + "\n",
		"Statement.lean":  *p.Statement,
		"Challenge.lean":  challenge,
		"Solution.lean":   solution,
		"comparator.json": records.ComparatorConfig,
		"README.md":       fmt.Sprintf(readme, does),
	}, nil
}

// Zip packs a project's files.
func Zip(files map[string]string) ([]byte, error) {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for name, text := range files {
		w, err := z.Create(name)
		if err == nil {
			_, err = w.Write([]byte(text))
		}
		if err != nil {
			return nil, err
		}
	}
	err := z.Close()
	return b.Bytes(), err
}

// FileName is the name of a proof's download, without its extension. The title
// adds only letters and digits to it.
func FileName(number int32, title string) string {
	words := strings.FieldsFunc(strings.ToLower(title), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	name := []rune(fmt.Sprintf("proof-%d-%s", number, strings.Join(words, "-")))
	return strings.TrimRight(string(name[:min(len(name), 80)]), "-")
}

// Summary is one page of Markdown about a proof with a result. What people and
// agents wrote is quoted, so that only Lykeion's own lines start at the margin.
func Summary(v View) string {
	var b strings.Builder
	label := map[string]string{records.Proved: "Proved", records.Disproved: "Disproved", records.NotSettled: "Not settled"}[v.Status]
	fmt.Fprintf(&b, "# Proof #%d: %s\n%s", v.Number, label, handin.QuoteWords(v.Title))
	switch v.Status {
	case records.Proved:
		b.WriteString("Lean's comparator accepted a proof of the statement below.\n\n")
	case records.Disproved:
		b.WriteString("Lean's comparator accepted a proof that the statement below is false.\n\n")
	default:
		b.WriteString("The owner ended this proof without a result. The statement is neither proved nor disproved, and no solution passed the final check.\n\n")
	}
	b.WriteString("## Statement\n\n")
	if a := v.Approval; a == nil {
		b.WriteString("No statement was approved.\n\n")
	} else {
		if v.Check != nil && v.Check.StatementSHA256 == a.StatementSHA256 {
			var parts []records.ProofEntry
			for _, e := range v.Check.Entries {
				parts = append(parts, records.ProofEntry{Kind: e.Kind, Name: e.Name, Doc: e.Words, Source: e.Lean})
			}
			b.WriteString(handin.StatementParts("Part", parts) + "An agent wrote the words.\n\n")
		} else {
			b.WriteString("In Lean:\n" + handin.Quote(a.Statement))
		}
		fmt.Fprintf(&b, "Approved on %s (UTC) by:\n%s", a.ApprovedAt.UTC().Format("2 January 2006, 15:04"), handin.QuoteWords(a.ApprovedByName))
	}
	b.WriteString("## Check\n\n")
	if v.Status != records.NotSettled && v.Recheck != nil {
		fmt.Fprintf(&b, "The final theorem was compared with the statement you approved. The steps are shown as the agent wrote them. They are in Solution.lean, among the proof's Lean files.\n\n"+
			"Checked on %s (UTC). The proof rests on no axioms but propext, Quot.sound and Classical.choice.\n\n", v.Recheck.At.UTC().Format("2 January 2006, 15:04"))
	}
	fmt.Fprintf(&b, "- Lean: %s\n- Mathlib: %s, commit %s\n- Mathlib's source: %s/tree/%s\n", v.LeanVersion, v.MathlibRevision, v.MathlibCommit, mathlibRepository, v.MathlibCommit)
	return b.String()
}
