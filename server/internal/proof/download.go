package proof

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode"

	"lykeion/server/internal/handin"
	"lykeion/server/internal/records"
	db "lykeion/server/pkg/db/generated"
)

// zipTime dates every file, so that a proof always packs to the same bytes.
var zipTime = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)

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

Lean runs code from the files it builds or opens, and an agent wrote these. Read
them in a plain text viewer, not in an editor with Lean. Read Statement.lean
first: Lean checks the solution against that statement, and can't tell whether
the statement says what you mean.

## What you need

Linux, with git, bubblewrap and Lean's installer, elan
(https://github.com/leanprover/elan). On Windows use WSL 2, on a Mac a Linux
virtual machine. Mathlib takes several gigabytes. Don't work as root.

Unpack these files into a new, empty folder for every check.

## Get Mathlib

In that folder:

    lake update
    lake exe cache get

These download Lean, and Mathlib at the commit in lakefile.toml with its built
files. They run Mathlib's code and none of the solution's.

Lean's help asks for no .lake folder before a check. These commands make one,
but in a new folder it holds only Mathlib and what it needs, which the check
trusts anyway.

## Check

    lake comparator --paranoid

It builds the statement and the challenge, then the solution, and compares the
two. It ends with "Your solution is okay!" when the check passes.

## After the check

Whatever it said, delete the whole folder, and run no lake command and no editor
with Lean in it again. The solution is built in a sandbox, as Lykeion did, but
that build can change everything in .lake, Mathlib's own programs included. The
next lake command or editor would run them without a sandbox.

## Without a sandbox

- lake build and editors with Lean have none. If you used one here, delete
  the whole folder; if it built or opened Solution.lean, see the last point
  below.
- lake comparator stops where it has none. Its option --inadvisably-no-sandbox
  goes on, and the solution's code could then forge the outcome. Use it only on
  a virtual machine that holds nothing of yours, and don't rely on what it says
  of code you don't trust.
- If the solution was ever built without a sandbox, by any of these, a new folder
  isn't enough. Its code had all your rights and could have changed any of your
  files, Lean included. Check on another machine.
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
	for _, name := range slices.Sorted(maps.Keys(files)) {
		w, err := z.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: zipTime})
		if err == nil {
			_, err = w.Write([]byte(files[name]))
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
		if len(v.History) > 0 {
			b.WriteString("The approved statement was withdrawn, and no other was approved.\n\n")
		} else {
			b.WriteString("No statement was approved.\n\n")
		}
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
