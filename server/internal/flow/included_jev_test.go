package flow

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"lykeion/server/internal/handin"
	"lykeion/server/internal/jev"
	"lykeion/server/internal/plan"
	"lykeion/server/internal/review"
)

// included gives the lab a plan with included Jev, answered by stub, and
// takes everybody's own key away.
func (l *lab) included(t *testing.T, limit int) *jevStub {
	t.Helper()
	stub := l.jev(t, 200, levels(nil))
	l.e.Plan = &plan.Service{Store: l.st, On: true, JevKey: "ours", JevURL: l.e.Jev.BaseURL, JevLimit: limit}
	l.e.Jev = nil
	if _, err := l.env.Owner.Exec(t.Context(), `INSERT INTO workspace_plan (workspace_id, plan, seats, jev_on_at) VALUES ($1, 'lab', 10, now())`, l.ws); err != nil {
		t.Fatal(err)
	}
	return stub
}

func (l *lab) jevUsed(t *testing.T) int {
	t.Helper()
	return l.count(t, "SELECT COALESCE(sum(requests), 0)::int FROM workspace_jev_usage WHERE workspace_id = $1", l.ws)
}

func TestWhichKey(t *testing.T) {
	l := newLab(t)
	l.included(t, 5)
	ours := l.e.Plan.JevURL
	var mine string
	var unreadable error
	l.e.JevKey = func(context.Context, uuid.UUID) (string, error) { return mine, unreadable }
	ask := func(j *jev.Client) {
		t.Helper()
		j.BaseURL = ours
		if _, err := j.Noul(t.Context(), "s", map[string]string{"q": "?"}); err != nil {
			t.Fatal(err)
		}
	}

	mine = "own"
	j, err := l.e.ownerJev(t.Context(), l.ws, l.owner)
	if err != nil || j.Key != "own" {
		t.Fatalf("own key: %+v %v", j, err)
	}
	ask(j)
	if n := l.jevUsed(t); n != 0 {
		t.Errorf("a request on the owner's key counted %d", n)
	}

	mine = ""
	if j, err = l.e.ownerJev(t.Context(), l.ws, l.owner); err != nil || j.Key != "ours" {
		t.Fatalf("no own key: %+v %v", j, err)
	}
	ask(j)
	if n := l.jevUsed(t); n != 1 {
		t.Errorf("a request on our key counted %d", n)
	}

	unreadable = errors.New("sealed")
	if j, err = l.e.ownerJev(t.Context(), l.ws, l.owner); j != nil || !errors.Is(err, errUnreadableJevKey) {
		t.Errorf("unreadable own key: %+v %v", j, err)
	}

	unreadable = nil
	if _, err := l.env.Owner.Exec(t.Context(), `UPDATE workspace_plan SET jev_on_at = NULL`); err != nil {
		t.Fatal(err)
	}
	if j, err = l.e.ownerJev(t.Context(), l.ws, l.owner); j != nil || !errors.Is(err, errNoJev) {
		t.Errorf("no key at all: %+v %v", j, err)
	}
}

// A refusal of our key or of one study must not be asked again on every tick.
func TestRefusalOnOurKeyWaits(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		l := newLab(t)
		l.legacy = legacy
		stub := l.included(t, 50)
		stub.status = 401
		l.e.Sources = stubSources{}
		now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
		l.e.Now = func() time.Time { return now }
		l.e.Plan.Now = l.e.Now
		c := l.groundingStudy(t)
		l.item(t, c.ID, review.KindPaper, paper(paperA))
		l.done(t, c.ID)
		for range 5 {
			l.e.Kick(l.ws, c.ID)
			now = now.Add(5 * time.Second)
		}
		if n := len(stub.calls()); n != 1 {
			t.Errorf("legacy %v: asked %d times in 25 seconds", legacy, n)
		}
		if n := l.jevUsed(t); n != 0 {
			t.Errorf("legacy %v: used %d", legacy, n)
		}
		now = now.Add(refusedWait)
		stub.status = 200
		l.e.Kick(l.ws, c.ID)
		if got := l.card(t, c.ID); got.BoardColumn == "grounding" && got.Round == c.Round {
			t.Errorf("legacy %v: not reviewed after the wait: %s", legacy, got.State)
		}
	}
}

func TestAllowanceAsksTheOwner(t *testing.T) {
	for name, tc := range map[string]struct {
		limit, used int
		legacy      bool
	}{"used up": {1, 1, false}, "halfway through a review": {1, 0, false}, "used up, old scoring": {1, 1, true}} {
		t.Run(name, func(t *testing.T) {
			l := newLab(t)
			l.legacy = tc.legacy
			stub := l.included(t, tc.limit)
			l.e.Sources = stubSources{}
			now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
			l.e.Now = func() time.Time { return now }
			l.e.Plan.Now = l.e.Now
			l.e.Retry = func() *jev.Retry {
				r := jev.NewRetry()
				r.Sleep = func(context.Context, time.Duration) error { t.Error("waited to try again"); return nil }
				return r
			}
			if tc.used > 0 {
				if _, err := l.env.Owner.Exec(t.Context(), `INSERT INTO workspace_jev_usage (workspace_id, month, requests) VALUES ($1, '2026-12-01', $2)`, l.ws, tc.used); err != nil {
					t.Fatal(err)
				}
			}
			c := l.groundingStudy(t)
			l.item(t, c.ID, review.KindPaper, paper(paperA))
			l.item(t, c.ID, review.KindPaper, paper(paperB))
			l.done(t, c.ID)
			l.e.Kick(l.ws, c.ID)
			if n := len(stub.calls()); n != tc.limit-tc.used {
				t.Errorf("Jev asked %d times", n)
			}
			if got := l.card(t, c.ID); got.BoardColumn != "grounding" || got.State != "blocked" {
				t.Fatalf("held: %s %s", got.BoardColumn, got.State)
			}
			items := l.inbox(t, c.ID, "needs_decision")
			if len(items) != 1 || !strings.Contains(items[0], "Jev didn't review this work because this lab's monthly Jev allowance is used up. It resets on 1 January 2027. Lykeion checked it on ") || !strings.HasSuffix(items[0], "Read the work, then approve the column or send it back.") {
				t.Fatalf("decision: %q", items)
			}
			var item uuid.UUID
			if err := l.env.Owner.QueryRow(t.Context(), "SELECT id FROM inbox_item WHERE card_id = $1 AND cause = 'no_jev' AND status = 'open'", c.ID).Scan(&item); err != nil {
				t.Fatal(err)
			}
			if err := l.e.Decide(t.Context(), l.ws, item, l.owner, "approve", ""); err != nil {
				t.Fatal(err)
			}
			if got := l.card(t, c.ID); got.BoardColumn != "hypotheses" || got.State != "working" {
				t.Errorf("after approving: %s %s", got.BoardColumn, got.State)
			}
		})
	}
}

// A report Jev could not finish judging is the report of a study without Jev.
func TestAllowanceLeavesTheReport(t *testing.T) {
	l := newLab(t)
	c, _ := l.finishedStudy(t)
	rep := l.studyReport(t, c)
	stub := l.included(t, 1)
	phrase := strings.Fields(rep.HandIn.Text)[0]
	l.settleReport(t, l.latestRun(t, c.ID, "reporter"), "completed", handin.ReportHandIn{Status: "done",
		Concepts: []handin.ReportConcept{{Key: "q", Label: "Q", Type: "other"}, {Key: "r", Label: "R", Type: "other"}},
		Facts: []handin.ReportFact{{Subject: "q", Relation: "mentioned_in", Object: "question", Quote: rep.Question, SourceNode: "question"},
			{Subject: "q", Relation: "associated_with", Object: "r", Quote: rep.Question, SourceNode: "question"}},
		Links: []handin.ReportLink{{Phrase: phrase, Occurrence: 1, Node: "question"}}})
	if n := len(stub.calls()); n != 1 {
		t.Fatalf("Jev asked %d times", n)
	}
	if b, ok := l.reportBuild(t, c.ID); !ok || b.Status != "done" {
		t.Errorf("report %+v", b)
	}
}
