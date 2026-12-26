package flow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"lykeion/server/internal/board"
	"lykeion/server/internal/fence"
	"lykeion/server/internal/jev"
	"lykeion/server/internal/pack"
	"lykeion/server/internal/plan"
	"lykeion/server/internal/records"
	"lykeion/server/internal/review"
	"lykeion/server/internal/service"
	"lykeion/server/internal/store"
	db "lykeion/server/pkg/db/generated"
)

// coreCriteria are asked of every column, word for word and in this order.
var coreCriteria = []string{
	"Does the work cite where its facts came from?",
	"Does it answer what the researcher asked?",
	"Does it say what it couldn't do?",
}

// scoreLevels are the five levels of each criterion, low to high; Jev's
// score s is level s+1.
var scoreLevels = []string{"Not at all", "Barely", "Partly", "Mostly", "Fully"}

// maxJevInput is Jev's limit for the state and the questions together: 32k
// tokens, estimated at 3 bytes a token, since escaped JSON packs more tokens
// per byte than prose. Jev refusing a state as too long halves the budget,
// down to minJevInput.
const (
	maxJevInput = 32 << 10 * 3
	minJevInput = 8 << 10
)

// scoringLease keeps other passes from scoring a column while one asks Jev:
// longer than the retry's waits plus three timed-out requests. A crashed pass
// lets go when it runs out.
const scoringLease = 10 * time.Minute

// refusedWait is how long a study waits after TypeSafe refuses a request on
// the server's key. Asking again at once would spend the lab's allowance.
const refusedWait = time.Hour

var errUnreadableJevKey = errors.New("the server could not read the study owner’s saved TypeSafe key")

var errNoJev = errors.New("the study's owner has saved no TypeSafe key")

// weakCriterion names the criterion a blocked study scored lowest on, as its
// Decisions item says it.
func weakCriterion(text string, level float64) string {
	return fmt.Sprintf("“%s” (level %s of 5)", text, strconv.FormatFloat(level, 'g', 3, 64))
}

func blockedText(number int32, column, weak string) string {
	if weak == "" {
		return fmt.Sprintf("Study #%d's %s column: Jev scored the column low twice. Redo this stage with guidance to tell the Team what to fix.", number, title(column))
	}
	return fmt.Sprintf("Study #%d scored low twice in its %s column, lowest on %s. Redo this stage with guidance to tell the Team what to fix.", number, title(column), weak)
}

// runFailedText says why a column stopped when its lead's runs failed: the
// failure's reason and the first line of what it reported.
func runFailedText(number int32, column, reason, detail string) string {
	return fmt.Sprintf("Study #%d's %s column stopped: %s. Redo this stage to try again.", number, title(column), failedTwice(reason, detail))
}

func failedTwice(reason, detail string) string {
	why := "the agent's run failed"
	switch reason {
	case "hand_in_invalid":
		why = "the agent's hand-in still had problems after two corrections"
	case "context_exhausted":
		why = "the agent ran out of context"
	}
	first, _, _ := strings.Cut(detail, "\n")
	if first == "" {
		first = "no detail was recorded"
	}
	if r := []rune(first); len(r) > 300 {
		first = string(r[:300]) + "…"
	}
	return fmt.Sprintf("%s, twice (%s)", why, first)
}

func couldNotDoText(number int32, reason string) string {
	return fmt.Sprintf("Study #%d: the agent could not do this column: %s", number, reason)
}

func allWithdrawnText(column string, reasons []string) string {
	noun, left := "items", "Nothing is left to review."
	switch column {
	case "hypotheses":
		noun, left = "hypotheses", "Nothing is left to test."
	case "validation":
		noun, left = "verdicts and flagged errors", "Nothing is left to check."
	}
	if len(reasons) == 1 {
		noun = map[string]string{"items": "item", "hypotheses": "hypothesis", "verdicts and flagged errors": "verdict or flagged error"}[noun]
	}
	return fmt.Sprintf("The Team withdrew all %d %s: %s. %s Redo this stage with guidance, or close the study as a negative result.", len(reasons), noun, strings.TrimRight(strings.Join(reasons, "; "), "."), left)
}

func doneText(number int32, column string) string {
	return fmt.Sprintf("Study #%d is done, in its %s column.", number, title(column))
}

// noJevText asks the owner to judge in Jev's place, saying why they must.
func noJevText(number int32, column, checks string, cause error, now time.Time) string {
	why := "you haven't saved a TypeSafe key."
	if errors.Is(cause, jev.ErrAllowance) {
		why = "this lab's monthly Jev allowance is used up. It resets on " + plan.NextMonth(now).Format("2 January 2006") + "."
	}
	return fmt.Sprintf("Study #%d, %s: Jev didn't review this work because %s %s Read the work, then approve the column or send it back.", number, title(column), why, checks)
}

func unavailableText(number int32, column string) string {
	return fmt.Sprintf("Scoring is unavailable for study #%d's %s column. It stays there, and Lykeion keeps retrying.", number, title(column))
}

// Verdict reads a column's criterion levels: high when every level is 4 or
// more, low when any is 2 or less, middle otherwise.
func Verdict(levels []float64) string {
	high := true
	for _, l := range levels {
		if l <= 2 {
			return "low"
		}
		if l < 4 {
			high = false
		}
	}
	if high {
		return "high"
	}
	return "middle"
}

type criterion struct{ ID, Text, Source string }

func criteria(m *pack.Manifest) []criterion {
	var out []criterion
	for i, c := range coreCriteria {
		out = append(out, criterion{fmt.Sprintf("core%d", i+1), c, "core"})
	}
	if m != nil {
		for i, c := range m.Criteria {
			out = append(out, criterion{fmt.Sprintf("team%02d", i+1), c, "team"})
		}
	}
	return out
}

// afterDone runs once a column holds runs: on a Team column declared done it
// enqueues the auditor, once, and it says whether the column is ready to
// score, which is when the auditor has settled or no Team works the column.
func (e *Engine) afterDone(ctx context.Context, tx *store.Tx, c db.Card, runs []db.AgentRun) (bool, error) {
	summary, ok, err := roundSummary(ctx, tx, c)
	if err != nil || !ok {
		return false, err
	}
	packID, m, err := columnTeam(ctx, tx, c.ID, c.BoardColumn)
	if errors.Is(err, pgx.ErrNoRows) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	runs = currentLeadRuns(runs)
	if i := latestAuditor(runs); i >= 0 {
		return !inFlight(runs[i].Status) && !accessInterrupted(runs[i]), nil
	}
	a, err := teamAgent(ctx, tx, packID, c.OwnerID, m.Auditor.Name)
	if err != nil {
		return false, err
	}
	note, err := auditNote(ctx, tx, c, summary)
	if err != nil {
		return false, err
	}
	_, err = e.enqueue(ctx, tx, c, "auditor", m, a, note)
	return false, err
}

// auditNote is what the auditor is asked to audit: the leader's answer and
// the items this attempt handed in, by their ids.
func auditNote(ctx context.Context, tx *store.Tx, c db.Card, summary db.Record) (string, error) {
	text := records.Body[struct{ Text string }](summary).Text
	recs, err := tx.Q.ListRecords(ctx, db.ListRecordsParams{WorkspaceID: tx.WS, CardID: c.ID, BoardColumn: c.BoardColumn})
	if err != nil {
		return "", err
	}
	var grounding []db.Record
	if c.BoardColumn == board.Grounding {
		grounding = recs
	} else if grounding, err = tx.Q.ListRecords(ctx, db.ListRecordsParams{WorkspaceID: tx.WS, CardID: c.ID, BoardColumn: board.Grounding}); err != nil {
		return "", err
	}
	round := slices.DeleteFunc(slices.Clone(recs), func(r db.Record) bool { return r.Round != c.Round })
	items := itemLines(standing(round), recs, grounding)
	if len(items) == 0 {
		items = []string{"(none)"}
	}
	return "The leader handed the column in. Audit its answer and the items it handed in:\n\n" +
		fence.Untrusted("The leader's answer", text) + fence.Untrusted("The items it handed in", capped(items, maxEarlierWork)), nil
}

// Audit hands a column declared done to its auditor, or, on a column no Team
// works, straight to scoring. It goes through Advance, which Tick repeats, so
// a crash between declaring done and auditing loses nothing.
func (e *Engine) Audit(_ context.Context, ws, card uuid.UUID) error {
	e.Kick(ws, card)
	return nil
}

// roundSummary is the summary that declared the study's current column and
// attempt done.
func roundSummary(ctx context.Context, tx *store.Tx, c db.Card) (db.Record, bool, error) {
	recs, err := tx.Q.ListRecords(ctx, db.ListRecordsParams{WorkspaceID: tx.WS, CardID: c.ID, BoardColumn: c.BoardColumn})
	if err != nil {
		return db.Record{}, false, err
	}
	for _, r := range slices.Backward(recs) {
		if r.Round == c.Round && r.Kind == "summary" {
			return r, true, nil
		}
	}
	return db.Record{}, false, nil
}

func citedRecords(ctx context.Context, tx *store.Tx, c db.Card, summary db.Record) ([]db.Record, error) {
	keys := records.Body[struct{ Cites []string }](summary).Cites
	if len(keys) == 0 {
		return nil, nil
	}
	keys = slices.Clone(keys)
	for i, k := range keys {
		keys[i] = strings.TrimPrefix(k, "call:")
	}
	recs, err := tx.Q.LiveRecordsByKeys(ctx, db.LiveRecordsByKeysParams{WorkspaceID: tx.WS, CardID: c.ID, Keys: keys})
	return slices.DeleteFunc(recs, func(r db.Record) bool { return r.Kind == "call" && records.Body[struct{ Error string }](r).Error != "" }), err
}

// scoring is what one pass read to score a column, with no transaction open.
type scoring struct {
	card            db.Card
	criteria        []criterion
	summary         string
	cited           []db.Record
	work            []db.Record // the records whose quotes and values are checked
	calls           []db.Record // the call records they cite
	runs            []db.Record // the run records they cite
	audit           string
	auditNote       string // why there is no audit
	attempt         int
	recheck         bool
	decision        uuid.UUID
	checks          string
	evidence        string
	checkedAt       time.Time
	checkDetails    any
	recheckStanding bool
}

var (
	callCite = regexp.MustCompile(`"call:([a-z0-9]+)"`)
	runCite  = regexp.MustCompile(`"run:(x[0-9]+)"`)
)

// Score asks Jev to score the study's current column once it is declared
// done and its auditor settled, then moves the study on, redoes the column or
// blocks it. A column reviewed item by item goes to reviewColumn instead, and
// Validation to reviewValidation. Jev
// is asked with no transaction open. When Jev cannot be reached the study
// stays where it is and the next pass retries.
func (e *Engine) Score(ctx context.Context, ws, card uuid.UUID) (resultErr error) {
	if frozen, err := e.Plan.ReadOnly(ctx, ws); err != nil || frozen {
		return err
	}
	in, ok, err := e.readScoring(ctx, ws, card, false)
	if err != nil || !ok {
		return err
	}
	activity := &reviewActivity{engine: e, workspace: ws, card: in.card, pass: uuid.New(), attempt: in.attempt}
	ctx = context.WithValue(ctx, reviewActivityKey{}, activity)
	ctx = jev.WithStart(ctx, func() { markReviewStarted(ctx) })
	defer func() { activity.finish(ctx, resultErr) }()
	if usesReview(in.card) {
		if in.card.BoardColumn == board.Validation {
			return e.reviewValidation(ctx, ws, in)
		}
		return e.reviewColumn(ctx, ws, in)
	}
	checks, err := e.legacyChecks(ctx, in)
	var answers map[string]jev.ScoreAnswer
	if err == nil {
		in.checks, in.checkedAt, in.checkDetails = checks.summary(), e.now(), checks
		if err = e.persistChecks(ctx, ws, in, checks); errors.Is(err, ErrNotWaiting) {
			return nil
		}
	}
	if err == nil {
		answers, err = e.askJev(ctx, ws, in, checks.Quotes, checks.Values)
	}
	markReviewFailed(ctx, err)
	moved, werr := e.applyScore(ctx, ws, in, answers, err)
	if werr != nil {
		return werr
	}
	if moved {
		e.Kick(ws, card)
	}
	return nil
}

func (e *Engine) retry() *jev.Retry {
	if e.Retry != nil {
		return e.Retry()
	}
	return jev.NewRetry()
}

func (e *Engine) now() time.Time {
	if e.Now != nil {
		return e.Now()
	}
	return time.Now()
}

func (e *Engine) readScoring(ctx context.Context, ws, id uuid.UUID, recheck bool) (scoring, bool, error) {
	var in scoring
	ok := false
	err := e.Store.InWorkspace(ctx, ws, uuid.Nil, func(tx *store.Tx) error {
		c, err := lockCard(ctx, tx, id)
		if err != nil || c.Kind == "proof" || !recheck && (!working(c) || c.GatingUntil != nil && c.GatingUntil.After(e.now())) || recheck && c.State != "blocked" {
			return err
		}
		recs, err := tx.Q.ListRecords(ctx, db.ListRecordsParams{WorkspaceID: tx.WS, CardID: c.ID, BoardColumn: c.BoardColumn})
		if err != nil {
			return err
		}
		var summary *db.Record
		in = scoring{card: c, attempt: 1, recheck: recheck}
		for _, r := range recs {
			switch {
			case r.Kind == "outcome" && r.Round == c.Round:
				return nil // already scored
			case r.Kind == "outcome":
				in.attempt++
			case r.Round != c.Round:
			case r.Kind == "summary":
				summary = &r
			case r.Kind == "audit":
				in.audit = string(r.Body)
			case !bookkeeping(r.Kind):
				in.work = append(in.work, r)
			}
		}
		if summary == nil {
			return nil
		}
		_, m, err := columnTeam(ctx, tx, c.ID, c.BoardColumn)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			in.auditNote = "No auditor checked this column: no Team works it."
		case err != nil:
			return err
		default:
			runs, err := tx.Q.RoundAgentRuns(ctx, db.RoundAgentRunsParams{WorkspaceID: tx.WS, CardID: c.ID, BoardColumn: c.BoardColumn, Round: c.Round})
			if err != nil {
				return err
			}
			runs = currentLeadRuns(runs)
			i := latestAuditor(runs)
			if i < 0 || inFlight(runs[i].Status) || accessInterrupted(runs[i]) {
				return nil
			} else if in.audit == "" {
				in.auditNote = fmt.Sprintf("The auditor's run ended %s without writing findings; this column is scored without an audit.", runs[i].Status)
			}
		}
		in.criteria = criteria(m)
		in.summary = records.Body[struct{ Text string }](*summary).Text
		if in.cited, err = citedRecords(ctx, tx, c, *summary); err != nil {
			return err
		}
		callKeys, runKeys := []string{}, []string{}
		for _, r := range in.cited {
			if r.Kind == "call" {
				callKeys = append(callKeys, r.Key)
			} else if r.Kind == "run" {
				runKeys = append(runKeys, r.Key)
			} else if !slices.ContainsFunc(in.work, func(w db.Record) bool { return w.ID == r.ID }) {
				in.work = append(in.work, r)
			}
		}
		for _, r := range in.work {
			for _, m := range callCite.FindAllStringSubmatch(string(r.Body), -1) {
				callKeys = append(callKeys, m[1])
			}
			for _, m := range runCite.FindAllStringSubmatch(string(r.Body), -1) {
				runKeys = append(runKeys, m[1])
			}
		}
		if len(callKeys) > 0 {
			if in.calls, err = tx.Q.LiveRecordsByKeys(ctx, db.LiveRecordsByKeysParams{WorkspaceID: tx.WS, CardID: c.ID, Keys: callKeys}); err != nil {
				return err
			}
			in.calls = slices.DeleteFunc(in.calls, func(r db.Record) bool { return r.Kind != "call" })
		}
		if len(runKeys) > 0 {
			if in.runs, err = tx.Q.LiveRecordsByKeys(ctx, db.LiveRecordsByKeysParams{WorkspaceID: tx.WS, CardID: c.ID, Keys: runKeys}); err != nil {
				return err
			}
			in.runs = slices.DeleteFunc(in.runs, func(r db.Record) bool { return r.Kind != "run" })
		}
		ok = true
		if recheck {
			return nil
		}
		in.evidence, err = approvalEvidence(ctx, tx, c.ID)
		if err != nil {
			return err
		}
		until := e.now().Add(scoringLease)
		return tx.Q.SetGatingLease(ctx, db.SetGatingLeaseParams{GatingUntil: &until, ID: c.ID, WorkspaceID: tx.WS})
	})
	return in, ok, err
}

func (e *Engine) askJev(ctx context.Context, ws uuid.UUID, in scoring, quotes []QuoteMatch, values []ValueMatch) (map[string]jev.ScoreAnswer, error) {
	j, err := e.ownerJev(ctx, ws, in.card.OwnerID)
	if err != nil {
		return nil, err
	}
	qs := map[string]jev.ScoreQuestion{}
	for _, c := range in.criteria {
		qs[c.ID] = jev.ScoreQuestion{Instructions: c.Text, Levels: scoreLevels}
	}
	asked, err := json.Marshal(qs)
	if err != nil {
		return nil, err
	}
	retry := e.retry()
	var out map[string]jev.ScoreAnswer
	for budget := maxJevInput - len(asked) - 256; ; budget /= 2 {
		state := scoringState(in, quotes, values, budget)
		err = retry.Do(ctx, func() (err error) {
			out, err = j.Score(ctx, state, qs)
			return err
		})
		if err == nil {
			return out, nil
		}
		if !errors.Is(err, jev.ErrTooLong) || budget/2 < minJevInput {
			return nil, jevFailed(err)
		}
	}
}

// labelRule asks Jev to check what code cannot: that each item's kind fits
// its content and that its numbers sit where the value check finds them.
const labelRule = "\nItems of the kinds prediction, explanation, plan and limitation need no source. " +
	"Every other item states facts: its quotes cite the calls they come from, and its reported numbers sit in value fields and cite the script run that printed them. " +
	"Judge whether each item's kind fits its content, and whether its results sit in value fields.\n"

const cutMark = "\n[cut: the rest is left out to stay within Jev's limit]"

// scoringState is what Jev reads: the study, the leader's summary and the
// records it cites, the code's quote and value checks and the audit, at most
// budget bytes. Every agent's text is fenced as data.
func scoringState(in scoring, quotes []QuoteMatch, values []ValueMatch, budget int) string {
	var head, tail strings.Builder
	question, cut := Excerpt(asked(in.card), budget/8)
	if cut {
		question += cutMark
	}
	fmt.Fprintf(&head, "Lykeion study #%d, its %s column.\n%s\n", in.card.Number, title(in.card.BoardColumn), fence.Untrusted("What the researcher asked", question))

	tail.WriteString("\nQuote check, done by Lykeion's code: each quoted passage looked up word for word, ignoring whitespace, in the answers of the database calls its record cites.\n")
	if len(quotes) == 0 {
		tail.WriteString("No record quotes a passage.\n")
	}
	var qb strings.Builder
	for _, q := range quotes {
		text, cut := Excerpt(q.Quote, 300)
		if cut {
			text += "…"
		}
		if q.Matched {
			fmt.Fprintf(&qb, "- %s: found in call %s: %s\n", q.Record, q.Call, strconv.Quote(text))
		} else if q.Unchecked != "" {
			fmt.Fprintf(&qb, "- %s: could not be checked: call %s's full answer is unreadable: %s\n", q.Record, q.Unchecked, strconv.Quote(text))
		} else {
			fmt.Fprintf(&qb, "- %s: not found in any call it cites: %s\n", q.Record, strconv.Quote(text))
		}
	}
	if qb.Len() > 0 {
		list, cut := Excerpt(qb.String(), budget/8)
		if cut {
			list += cutMark + "\n"
		}
		tail.WriteString(fence.Untrusted("The quotes, as the agents wrote them", list))
	}

	tail.WriteString("\nValue check, done by Lykeion's code: each reported value looked up in the output of the runs its item cites, " +
		"every printed number rounded to the decimal places the value states; an integer must be printed exactly.\n")
	if len(values) == 0 {
		tail.WriteString("No record reports a value.\n")
	}
	var vb strings.Builder
	for _, v := range values {
		text, cut := Excerpt(v.Value, 100)
		if cut {
			text += "…"
		}
		switch {
		case v.Matched:
			fmt.Fprintf(&vb, "- %s: found in script run %s: %s\n", v.Record, v.Run, strconv.Quote(text))
		case v.Unchecked != "":
			fmt.Fprintf(&vb, "- %s: could not be checked: run %s's full output is unreadable: %s\n", v.Record, v.Unchecked, strconv.Quote(text))
		case v.Failed:
			fmt.Fprintf(&vb, "- %s: found only in a script run that failed (exit status %d) %s: %s\n", v.Record, v.ExitStatus, v.Run, strconv.Quote(text))
		case v.Exploration:
			fmt.Fprintf(&vb, "- %s: found only in exploration (run_code) %s, not in a script run: %s\n", v.Record, v.Run, strconv.Quote(text))
		case v.CallsOnly:
			fmt.Fprintf(&vb, "- %s: cites only database calls; values are checked against script runs only: %s\n", v.Record, strconv.Quote(text))
		case v.Uncited:
			fmt.Fprintf(&vb, "- %s: cites no run: %s\n", v.Record, strconv.Quote(text))
		default:
			fmt.Fprintf(&vb, "- %s: not found in any run it cites: %s\n", v.Record, strconv.Quote(text))
		}
	}
	if vb.Len() > 0 {
		list, cut := Excerpt(vb.String(), budget/8)
		if cut {
			list += cutMark + "\n"
		}
		tail.WriteString(fence.Untrusted("The values, as the agents wrote them", list))
	}
	var ob strings.Builder
	for _, r := range in.work {
		if r.Kind != "output" {
			continue
		}
		o := records.Body[struct {
			Name        string `json:"name"`
			SizeBytes   int64  `json:"size_bytes"`
			SHA256      string `json:"sha256"`
			ContentType string `json:"content_type"`
		}](r)
		fmt.Fprintf(&ob, "- %s: %d bytes, sha256 %s, %s\n", strconv.Quote(o.Name), o.SizeBytes, o.SHA256, o.ContentType)
	}
	if ob.Len() > 0 {
		list, cut := Excerpt(ob.String(), budget/8)
		if cut {
			list += cutMark + "\n"
		}
		tail.WriteString("\nFiles the run saved, listed by name only; their content is not shown:\n")
		tail.WriteString(fence.Untrusted("The saved files", list))
	}
	tail.WriteString(labelRule)
	tail.WriteString("\nThe auditor's findings:\n")
	if in.audit != "" {
		audit, cut := Excerpt(in.audit, budget/8)
		if cut {
			audit += cutMark
		}
		tail.WriteString(fence.Untrusted("The auditor's findings", audit))
	} else {
		tail.WriteString(in.auditNote + "\n")
	}
	return head.String() + evidence(in.summary, in.cited, budget-head.Len()-tail.Len()) + tail.String()
}

// evidence is the leader's summary and the records it cites, each fenced, in
// at most budget bytes: the longest records are cut first, to a common
// length, and each cut is marked. A summary too long to leave the records
// room is cut inside its fence, and when even empty fences overflow, the
// last cited records are left out, saying how many.
func evidence(summary string, cited []db.Record, budget int) string {
	dropped := 0
	build := func(summary string, limit int) string {
		var b strings.Builder
		b.WriteString(fence.Untrusted("The summary declaring the column done", summary))
		if len(cited) == 0 && dropped == 0 {
			b.WriteString("The summary cites no records.\n")
		} else {
			b.WriteString("\nThe records it cites:\n")
		}
		for _, r := range cited {
			body := string(r.Body)
			if cut, more := Excerpt(body, limit); more {
				body = cut + fmt.Sprintf("\n[cut: %d of %d bytes left out to stay within Jev's limit]", len(body)-len(cut), len(body))
			}
			b.WriteString(fence.Untrusted(fmt.Sprintf("Record %s (%s, written by the %s)", r.Key, r.Kind, r.Role), body))
		}
		if dropped > 0 {
			fmt.Fprintf(&b, "[%d more cited records left out to stay within Jev's limit]\n", dropped)
		}
		return b.String()
	}
	for len(cited) > 0 && len(build(cutMark, 0)) > budget {
		cited = cited[:len(cited)-1]
		dropped++
	}
	if room := (budget - len(build("", 0)) - len(cutMark)) / 2; len(summary) > room {
		summary, _ = Excerpt(summary, max(room, 0))
		summary += cutMark
	}
	longest := 0
	for _, r := range cited {
		longest = max(longest, len(r.Body))
	}
	if s := build(summary, longest); len(s) <= budget {
		return s
	}
	lo, hi := 0, longest
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if len(build(summary, mid)) <= budget {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return build(summary, lo)
}

// applyScore writes the scores and the verdict, and moves the study on,
// restarts its column or blocks it. It re-reads the study first: a study that
// left the column, or a column scored meanwhile, is left alone. It says
// whether a column now waits to start.
func (e *Engine) applyScore(ctx context.Context, ws uuid.UUID, in scoring, answers map[string]jev.ScoreAnswer, jerr error) (bool, error) {
	moved, finished := false, false
	err := e.Store.InWorkspace(ctx, ws, uuid.Nil, func(tx *store.Tx) error {
		c, err := lockCard(ctx, tx, in.card.ID)
		if err != nil || c.ID == uuid.Nil {
			return err
		}
		if c.Version != in.card.Version {
			return nil
		}
		if err := tx.Q.SetGatingLease(ctx, db.SetGatingLeaseParams{ID: c.ID, WorkspaceID: tx.WS}); err != nil {
			return err
		}
		if !current(c, in.card.BoardColumn, in.card.Round) {
			return nil
		}
		if pending, err := e.deferScoringForComments(ctx, tx, c); err != nil || pending {
			return err
		}
		if n, err := tx.Q.CountRoundKindRecords(ctx, db.CountRoundKindRecordsParams{WorkspaceID: tx.WS, CardID: c.ID,
			BoardColumn: c.BoardColumn, Round: c.Round, Kind: "outcome"}); err != nil || n > 0 {
			return err
		}
		if jerr != nil {
			return e.gateUnjudged(ctx, tx, c, in, jerr, in.checks, in.checkDetails)
		}
		if err := resolveInbox(ctx, tx, c.ID, "scoring_unavailable"); err != nil {
			return err
		}
		var levels []float64
		lowest := in.criteria[0]
		lowestLevel := 6.0
		for _, cr := range in.criteria {
			a := answers[cr.ID]
			level := a.Score + 1
			levels = append(levels, level)
			if level < lowestLevel {
				lowest, lowestLevel = cr, level
			}
			if err := writeServer(ctx, tx, c, "score", map[string]any{"criterion": cr.Text, "source": cr.Source,
				"level": level, "probabilities": a.Probabilities}); err != nil {
				return err
			}
		}
		verdict := Verdict(levels)
		if err := writeServer(ctx, tx, c, "outcome", map[string]any{"verdict": verdict, "attempt": in.attempt}); err != nil {
			return err
		}
		weak := weakCriterion(lowest.Text, lowestLevel)
		next := db.SaveCardFlowParams{ID: c.ID, WorkspaceID: tx.WS, BoardColumn: c.BoardColumn, State: c.State,
			BlockKind: c.BlockKind, Round: c.Round, Redos: c.Redos}
		switch {
		case verdict == "low" && c.Redos == 0:
			next.Redos, next.Round = 1, c.Round+1
			next.HandoffNote = fmt.Sprintf("Jev scored the last attempt at this column low on %s. Redo the column, and fix that first.", weak)
		case verdict == "low":
			next.State, next.BlockKind = "blocked", "low_score"
			if err := holdForDecision(ctx, tx, c, "blocked", "low_score", blockedText(c.Number, c.BoardColumn, weak), e.now()); err != nil {
				return err
			}
		default:
			finished = advance(c, &next)
		}
		if err := tx.Q.SaveCardFlow(ctx, next); err != nil {
			return err
		}
		if finished {
			if err := e.finishStudy(ctx, tx, c); err != nil {
				return err
			}
		}
		moved = next.State == board.Working
		return tx.Emit(ctx, "card.steered", &c.ID, store.System, map[string]any{"column": next.BoardColumn, "state": next.State, "verdict": verdict})
	})
	if err == nil && finished {
		e.goReport("check report", ws, in.card.ID, e.checkReport)
	}
	return moved, err
}

// advance moves next past c's column, or marks the study done on its last
// column, and says whether the study finished.
func advance(c db.Card, next *db.SaveCardFlowParams) bool {
	if i := board.StageIndex(c.BoardColumn); i < board.StageIndex(c.ScopeTo) {
		next.BoardColumn, next.Round, next.Redos = board.Stages[i+1], c.Round+1, 0
		return false
	}
	next.State = "done"
	return true
}

// gateUnjudged settles a column Jev could not judge. When the study's owner
// has no Jev to ask the study blocks on the owner's decision to approve
// the column, redo it, close or park the study; otherwise it waits as
// scoringUnavailable says.
func (e *Engine) gateUnjudged(ctx context.Context, tx *store.Tx, c db.Card, in scoring, cause error, checks string, details any) error {
	if !errors.Is(cause, errNoJev) {
		return scoringUnavailable(ctx, tx, c, cause, e.now())
	}
	evidence, err := approvalEvidence(ctx, tx, c.ID)
	if err != nil {
		return err
	}
	if evidence != in.evidence || in.checkedAt.IsZero() {
		return nil // the lease has cleared; the next tick rereads the study
	}
	if err := resolveInbox(ctx, tx, c.ID, "scoring_unavailable"); err != nil {
		return err
	}
	if err := tx.Q.SaveCardFlow(ctx, db.SaveCardFlowParams{ID: c.ID, WorkspaceID: tx.WS, BoardColumn: c.BoardColumn,
		State: "blocked", Round: c.Round, Redos: c.Redos, HandoffNote: c.HandoffNote}); err != nil {
		return err
	}
	if err := holdForDecision(ctx, tx, c, "needs_decision", "no_jev", noJevText(c.Number, c.BoardColumn, checkedText(checks, in.checkedAt), cause, e.now()), e.now()); err != nil {
		return err
	}
	item, err := tx.Q.OpenKeylessDecisionID(ctx, db.OpenKeylessDecisionIDParams{WorkspaceID: tx.WS, CardID: c.ID})
	if err != nil {
		return err
	}
	snapshot := approvalSnapshot{Decision: item, Revision: evidence, CheckedAt: in.checkedAt, Complete: true, Checks: details}
	if err := writeServer(ctx, tx, c, "server_checks", snapshot); err != nil {
		return err
	}
	if err := tx.Emit(ctx, "inbox.created", &c.ID, store.System, map[string]any{"card_id": c.ID}); err != nil {
		return err
	}
	return emitSteered(ctx, tx, c.ID, store.System)
}

// scoringUnavailable leaves the study where it is and records that once, in
// an item Decisions does not show; the next pass retries.
func scoringUnavailable(ctx context.Context, tx *store.Tx, c db.Card, cause error, now time.Time) error {
	if errors.Is(cause, jev.ErrServerRefused) {
		until := now.Add(refusedWait)
		if err := tx.Q.SetGatingLease(ctx, db.SetGatingLeaseParams{GatingUntil: &until, ID: c.ID, WorkspaceID: tx.WS}); err != nil {
			return err
		}
	}
	text := unavailableText(c.Number, c.BoardColumn) + scoringUnavailableReason(cause)
	same, err := tx.Q.HasOpenScoringNotice(ctx, db.HasOpenScoringNoticeParams{WorkspaceID: tx.WS, CardID: c.ID, Text: text})
	if err != nil || same {
		return err
	}
	if err := resolveInbox(ctx, tx, c.ID, "scoring_unavailable"); err != nil {
		return err
	}
	slog.Warn("scoring unavailable", "card", c.ID, "column", c.BoardColumn, "err", cause)
	if err := tx.Q.InsertInboxItem(ctx, db.InsertInboxItemParams{WorkspaceID: tx.WS, CardID: c.ID, UserID: c.OwnerID, Kind: "scoring_unavailable", Text: text}); err != nil {
		return err
	}
	return tx.Emit(ctx, "inbox.created", &c.ID, store.System, map[string]any{"card_id": c.ID})
}

func scoringUnavailableReason(cause error) string {
	switch {
	case errors.Is(cause, errUnreadableJevKey):
		return " The server could not read your saved TypeSafe key. Jev did not judge this work."
	case errors.Is(cause, errSourceLookup) && errors.Is(cause, errRecallLookup):
		return " The source lookup and recall search could not finish."
	case errors.Is(cause, errRecallLookup):
		return " The recall search could not finish."
	case errors.Is(cause, errSourceLookup), errors.Is(cause, errNoSources):
		return " The source lookup could not finish."
	case errors.Is(cause, errJevUnavailable):
		return " TypeSafe could not complete Jev's judgment."
	}
	return ""
}

// writeServer stores a record the server writes itself, under the study's
// next key, on its current column and round.
func writeServer(ctx context.Context, tx *store.Tx, c db.Card, kind string, body any) error {
	_, err := writeServerKey(ctx, tx, c, kind, body)
	return err
}

// writeServerKey is writeServer, saying the key the record got.
func writeServerKey(ctx context.Context, tx *store.Tx, c db.Card, kind string, body any) (string, error) {
	b, err := json.Marshal(body)
	if err != nil {
		return "", err
	}
	if activity, ok := ctx.Value(reviewActivityKey{}).(*reviewActivity); kind == "review" && ok && !activity.invokedAt.IsZero() {
		var fields map[string]any
		if err := json.Unmarshal(b, &fields); err != nil {
			return "", err
		}
		fields["jev_pass_id"] = activity.pass.String()
		fields["jev_started_at"] = activity.invokedAt
		b, err = json.Marshal(fields)
		if err != nil {
			return "", err
		}
	}
	key, err := records.NextRecordKey(ctx, tx, c.ID)
	if err != nil {
		return "", err
	}
	rec, err := tx.Q.InsertRecord(ctx, db.InsertRecordParams{WorkspaceID: tx.WS, CardID: c.ID, BoardColumn: c.BoardColumn,
		Round: c.Round, Kind: kind, Role: "server", Key: key, Body: b})
	if err != nil {
		return "", err
	}
	return key, tx.Emit(ctx, "record.created", &c.ID, store.System, map[string]any{"record_id": rec.ID, "kind": kind, "key": key, "role": "server"})
}

func resolveInbox(ctx context.Context, tx *store.Tx, card uuid.UUID, kind string) error {
	ids, err := tx.Q.ResolveCardInboxKind(ctx, db.ResolveCardInboxKindParams{WorkspaceID: tx.WS, CardID: card, Kind: kind})
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := tx.Emit(ctx, "inbox.resolved", &card, store.System, map[string]string{"inbox_item_id": id.String()}); err != nil {
			return err
		}
	}
	return nil
}

// bookkeeping says whether a record kind is the run's own bookkeeping rather
// than its work: the calls and runs the daemon recorded, the raw hand-in, a
// declined reply, a comment's delivery and the objector's objections. None of
// it is shown to Jev as work; review reads a declined reply as the Team's
// reason for leaving a paper out, and judges objections on their own.
func bookkeeping(kind string) bool {
	switch kind {
	case "call", "run", "hand_in", "declined", "comment_delivery", "objection", "server_checks":
		return true
	}
	return false
}

// redo restarts the column of a blocked study: one blocked by a second low
// score or by its lead's failed runs (block kind low_score or none), held
// because its lead could not do the column, or parked. The guidance becomes
// the leader's (or agent's) note, and the redo count stays. The study's
// stops are answered with the redo, and runs its machines kept failing in
// the old round are cancelled with the item that asked about them. A study
// held because a Lean file failed its recheck goes back to Experimentation
// instead, as Validation itself would send it: Validation can't change the
// file. It says false for a study that is not blocked.
func (e *Engine) Redo(ctx context.Context, tx *store.Tx, c db.Card, author uuid.UUID, comment string) (bool, error) {
	if !board.Redoable(c) {
		return false, nil
	}
	note, column := "The researcher asked for this column to be redone:\n"+comment, c.BoardColumn
	if c.Kind == "proof" {
		p, err := tx.Q.GetProof(ctx, db.GetProofParams{WorkspaceID: tx.WS, CardID: c.ID})
		if err != nil || p.Result != "" {
			return false, err
		}
		if c, err = e.adopt(ctx, tx, c, author); err != nil {
			return false, err
		}
		note = "The researcher asked for changes to this stage's work:\n" + comment
		if err := tx.Q.RenewProofRounds(ctx, db.RenewProofRoundsParams{WorkspaceID: tx.WS, CardID: c.ID}); err != nil {
			return false, err
		}
		if column == board.Validation { // no agent works there to read the note
			column = board.Experimentation
		}
	}
	still, lean, err := stillFailing(ctx, tx, c)
	if err != nil {
		return false, err
	}
	next := db.SaveCardFlowParams{ID: c.ID, WorkspaceID: tx.WS, BoardColumn: column, State: board.Working, Round: c.Round + 1, Redos: c.Redos}
	if len(lean) > 0 {
		next.BoardColumn, next.Redos = board.Experimentation, 0
		note = "The researcher sent this study back from Validation to Experimentation:\n" + comment
		if err := writeServer(ctx, tx, c, "route_back", routeBackBody{From: c.BoardColumn, To: next.BoardColumn, Reasons: lean, Owner: true}); err != nil {
			return false, err
		}
	}
	if still != "" {
		note += "\n\n" + still
	}
	next.HandoffNote = note
	if err := tx.Q.SaveCardFlow(ctx, next); err != nil {
		return false, err
	}
	ids, err := tx.Q.RedoCardStops(ctx, db.RedoCardStopsParams{WorkspaceID: tx.WS, CardID: c.ID, Guidance: comment, DecidedBy: author})
	if err != nil {
		return false, err
	}
	dismissed, err := tx.Q.DismissMachineFailures(ctx, db.DismissMachineFailuresParams{WorkspaceID: tx.WS, CardID: c.ID})
	if err != nil {
		return false, err
	}
	for _, id := range append(ids, dismissed...) {
		if err := tx.Emit(ctx, "inbox.resolved", &c.ID, store.User(author), map[string]string{"inbox_item_id": id.String()}); err != nil {
			return false, err
		}
	}
	held, err := service.ParkedRuns(ctx, tx, c.ID)
	if err != nil {
		return false, err
	}
	if err := e.cancelInTx(ctx, tx, held); err != nil {
		return false, err
	}
	return true, tx.Emit(ctx, "card.steered", &c.ID, store.User(author), map[string]any{"column": next.BoardColumn, "state": board.Working})
}

// stillFailing is what the review that held the study's round sent back,
// for the run its owner's comment restarts: the failed items and missed
// papers it may answer in its replies, or the hypotheses Validation found
// invalid and the Lean checks that failed their recheck, which it also gives
// one by one. Empty when the round has no review, or nothing in it failed.
func stillFailing(ctx context.Context, tx *store.Tx, c db.Card) (string, []string, error) {
	recs, err := tx.Q.ListRecords(ctx, db.ListRecordsParams{WorkspaceID: tx.WS, CardID: c.ID, BoardColumn: c.BoardColumn})
	if err != nil {
		return "", nil, err
	}
	res, err := lastReview(recs, c.Round+1)
	if err != nil || res.Column == "" || review.AllWithdrawn(res) {
		return "", nil, err
	}
	var invalid []string
	for _, r := range recs {
		if r.Kind != "validation_status" || r.Round != c.Round {
			continue
		}
		if s := records.Body[statusBody](r); s.Final && s.Status == review.Invalid {
			invalid = append(invalid, oneLine(s.Hypothesis)+": "+strings.Join(s.Reasons, "; "))
		}
	}
	// Validation reviews an observation only when it is a failed Lean check.
	var lean, parts []string
	unchecked := false
	for _, it := range res.Items {
		if c.BoardColumn == board.Validation && it.Kind == review.KindObservation {
			lean = append(lean, it.Label)
			unchecked = unchecked || it.Status == review.Inconclusive
		}
	}
	if len(invalid) > 0 {
		parts = append(parts, "Validation found these hypotheses invalid:\n- "+strings.Join(invalid, "\n- "))
	}
	if len(lean) > 0 {
		parts = append(parts, "Validation could not accept these Lean files:\n- "+strings.Join(lean, "\n- "))
	}
	if unchecked {
		parts = append(parts, "A Lean file that could not be rechecked may be too much for the machine or for Lean's checker, not wrong. "+
			"Split it into smaller files, import only the Mathlib modules it uses, and avoid macros and derived instances. Then check it again.")
	}
	if len(parts) > 0 {
		return strings.Join(parts, "\n\n"), lean, nil
	}
	if d := review.Decide(res, 0); d != review.DecideRedo {
		return "", nil, nil
	}
	note, err := redoNote(ctx, tx, c, res)
	return note, nil, err
}

func latestAuditor(runs []db.AgentRun) int {
	for i := len(runs) - 1; i >= 0; i-- {
		if runs[i].Role == "auditor" {
			return i
		}
	}
	return -1
}

// Auditors from before the latest lead cannot audit its new hand-in.
func currentLeadRuns(runs []db.AgentRun) []db.AgentRun {
	for i := len(runs) - 1; i >= 0; i-- {
		if leads(runs[i].Role) {
			return runs[i:]
		}
	}
	return runs
}

func (in scoring) isCurrent(c db.Card) bool {
	if in.recheck {
		return c.State == "blocked" && c.BoardColumn == in.card.BoardColumn && c.Round == in.card.Round && c.Ending == ""
	}
	return current(c, in.card.BoardColumn, in.card.Round)
}

type legacyDiagnostics struct {
	Quotes []QuoteMatch `json:"quotes"`
	Values []ValueMatch `json:"values"`
}

func (e *Engine) legacyChecks(ctx context.Context, in scoring) (legacyDiagnostics, error) {
	calls, err := LoadCalls(ctx, e.Blobs, in.calls)
	if err != nil {
		return legacyDiagnostics{}, err
	}
	runs, err := LoadRuns(ctx, e.Blobs, in.runs)
	if err != nil {
		return legacyDiagnostics{}, err
	}
	quotes := MatchQuotes(in.work, calls)
	values := MatchValues(in.work, runs)
	slices.SortStableFunc(quotes, func(a, b QuoteMatch) int {
		return strings.Compare(a.Record+" "+a.Quote, b.Record+" "+b.Quote)
	})
	slices.SortStableFunc(values, func(a, b ValueMatch) int {
		return strings.Compare(a.Record+" "+a.Value, b.Record+" "+b.Value)
	})
	return legacyDiagnostics{quotes, values}, nil
}

func (d legacyDiagnostics) summary() string {
	text := fmt.Sprintf("Server diagnostics checked %d quote(s) and %d reported value(s).", len(d.Quotes), len(d.Values))
	var warnings []string
	for _, q := range d.Quotes {
		if !q.Matched {
			if q.Unchecked != "" {
				warnings = append(warnings, fmt.Sprintf("\n- %s: quote could not be checked because the cited call is unreadable.", q.Record))
			} else {
				warnings = append(warnings, fmt.Sprintf("\n- %s: quote did not match any cited call.", q.Record))
			}
		}
	}
	for _, v := range d.Values {
		if !v.Matched {
			value, _ := Excerpt(v.Value, 100)
			if v.Unchecked != "" {
				warnings = append(warnings, fmt.Sprintf("\n- %s: value %q could not be checked because the cited run is unreadable.", v.Record, value))
			} else {
				warnings = append(warnings, fmt.Sprintf("\n- %s: value %q did not match a successful cited script run.", v.Record, value))
			}
		}
	}
	slices.Sort(warnings)
	return text + strings.Join(warnings, "")
}
