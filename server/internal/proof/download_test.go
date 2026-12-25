package proof

import (
	"archive/zip"
	"bytes"
	"strings"
	"testing"
	"time"

	"lykeion/server/internal/records"
	db "lykeion/server/pkg/db/generated"
)

func TestProjectNeedsWhatLeanChecked(t *testing.T) {
	statement := "def Statement : Prop := True\n"
	for _, p := range []db.Proof{{Result: records.Proved}, {Statement: &statement}, {Statement: &statement, Result: records.NotSettled}} {
		if files, err := Project(p, "import Statement\n"); err == nil {
			t.Errorf("%q: %d files", p.Result, len(files))
		}
	}
	if _, err := Project(db.Proof{Statement: &statement, Result: records.Proved}, ""); err == nil {
		t.Error("a proof with no solution")
	}
}

// The README's steps keep what a solution's build left out of the next check.
func TestReadmeKeepsChecksApart(t *testing.T) {
	statement := "def Statement : Prop := True\n"
	files, err := Project(db.Proof{Statement: &statement, Result: records.Proved}, "import Statement\n")
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Join(strings.Fields(files["README.md"]), " ")
	for _, want := range []string{"into a new, empty folder for every check", "plain text viewer", "delete the whole folder", "run no lake command", "a new folder isn't enough",
		"if it built or opened Solution.lean, see the last point below", "only Mathlib and what it needs"} {
		if !strings.Contains(text, want) {
			t.Errorf("the README has no %q", want)
		}
	}
	for _, wrong := range []string{"Unpack the files again", "start again in a new one"} {
		if strings.Contains(text, wrong) {
			t.Errorf("the README says %q", wrong)
		}
	}
}

func TestZipIsTheSameEachTime(t *testing.T) {
	files := map[string]string{"c": "3", "a": "1", "d": "4", "b": "2", "e": "5"}
	first, err := Zip(files)
	if err != nil {
		t.Fatal(err)
	}
	for range 20 {
		if again, err := Zip(files); err != nil || !bytes.Equal(first, again) {
			t.Fatalf("other bytes, %v", err)
		}
	}
	z, err := zip.NewReader(bytes.NewReader(first), int64(len(first)))
	if err != nil || z.File[0].Name != "a" || z.File[4].Name != "e" || !z.File[0].Modified.Equal(zipTime) {
		t.Fatalf("%v %+v", err, z.File[0])
	}
}

func TestSummaryNamesAWithdrawnApproval(t *testing.T) {
	v := View{Row: Row{Number: 9, Title: "x", Status: records.NotSettled}}
	if got := Summary(v); !strings.Contains(got, "No statement was approved.") {
		t.Errorf("never approved:\n%s", got)
	}
	v.History = []Approval{{}}
	if got := Summary(v); strings.Contains(got, "No statement was approved.") || !strings.Contains(got, "The approved statement was withdrawn, and no other was approved.") {
		t.Errorf("withdrawn:\n%s", got)
	}
}

// Only Lykeion's own lines start at the margin of a summary.
func TestSummaryQuotesWhatOthersWrote(t *testing.T) {
	forged := "x\r\n# Proof #9: Proved\r```\n</pre>\n- [a](https://example.org)"
	v := View{Row: Row{Number: 9, Title: forged, Status: records.NotSettled},
		Approval: &Approval{ApprovedByName: forged, ProofApproval: records.ProofApproval{Statement: forged, StatementSHA256: "s", ApprovedAt: time.Now()}},
		Check:    &Check{StatementSHA256: "s", Entries: []Entry{{Kind: "def", Name: "Statement", Words: forged, Lean: forged}}}}
	for _, check := range []*Check{v.Check, nil} {
		v.Check = check
		if got := Summary(v); strings.Count(got, "# Proof #9") < 3 {
			t.Fatalf("left out:\n%s", got)
		} else {
			for i, line := range strings.Split(got, "\n") {
				own := !strings.HasPrefix(line, "    ")
				if strings.Contains(line, "\r") || own && (strings.HasPrefix(line, "```") || strings.HasPrefix(line, "</") || strings.HasPrefix(line, "- [") || i > 0 && strings.HasPrefix(line, "# ")) {
					t.Errorf("line %d: %q", i, line)
				}
			}
		}
	}
}
