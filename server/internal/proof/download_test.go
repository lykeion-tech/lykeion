package proof

import (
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
