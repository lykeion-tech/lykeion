// Package proof says what a proof is to the people who read it: its versions,
// its status and its page.
package proof

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"lykeion/server/internal/board"
	"lykeion/server/internal/handin"
	"lykeion/server/internal/records"
	"lykeion/server/internal/store"
	db "lykeion/server/pkg/db/generated"
)

// ApprovalCause marks the Decision that asks for a statement's approval.
const ApprovalCause = "statement_approval"

// Version is a Lean toolchain and the Mathlib it is paired with.
type Version struct {
	LeanVersion     string `json:"lean_version"`
	MathlibRevision string `json:"mathlib_revision"`
	MathlibCommit   string `json:"mathlib_commit"`
	Default         bool   `json:"default"`
	Ready           bool   `json:"ready"` // installed on a machine, so no setup comes first
}

// Default is the pair a proof uses unless its owner picks another.
var Default = Version{LeanVersion: "leanprover/lean4:v4.37.1", MathlibRevision: "v4.37.1",
	MathlibCommit: "58f6e1abecd1dd1ec62c854c5c1d0aa266502bcf", Default: true}

// ReadyVersions reads the pairs a daemon reported, leaving out what no proof
// can use. It never returns nil.
func ReadyVersions(reported json.RawMessage) []Version {
	out := []Version{}
	var entries []json.RawMessage
	_ = json.Unmarshal(reported, &entries)
	for _, e := range entries[:min(len(entries), 64)] {
		var v Version
		if json.Unmarshal(e, &v) == nil && len(v.LeanVersion) <= 100 && records.LeanChecks(v.LeanVersion) &&
			len(v.MathlibRevision) <= 100 && records.MathlibRevision.MatchString(v.MathlibRevision) && records.MathlibCommit.MatchString(v.MathlibCommit) {
			v.Default, v.Ready = false, true
			out = append(out, v)
		}
	}
	return out
}

// Status is where a proof stands: background, statement, approval, proving,
// rechecking, parked, waiting, proved, disproved, not_settled or stopped. open
// is the question it waits on, waiting why a queued run can't start, and step
// the role of the run at work: one waiting run doesn't hide another's work.
func Status(c db.Card, p db.Proof, open *db.InboxItem, waiting, step string) string {
	switch {
	case p.Result != "":
		return p.Result
	case c.Ending != "":
		return "stopped"
	case c.State == "blocked" && c.BlockKind == "parked":
		return "parked"
	case open != nil && open.Cause != nil && *open.Cause == ApprovalCause:
		return "approval"
	case open != nil, c.State == "blocked", c.Flag != "", waiting != "" && step == "":
		return "waiting"
	}
	switch c.BoardColumn {
	case board.Grounding:
		return "background"
	case board.Hypotheses:
		return "statement"
	case board.Experimentation:
		return "proving"
	case board.Validation:
		return "rechecking"
	}
	return "stopped" // over with no result: never says it was proved
}

// Approver answers, for user, whose proof's statement they may approve or
// change: their own, or, for a workspace owner or admin, one whose owner is no
// longer a member. One read serves any number of proofs.
func Approver(ctx context.Context, tx *store.Tx, user uuid.UUID) (func(db.Card) bool, error) {
	members, err := tx.Q.ListMembers(ctx, tx.WS)
	if err != nil {
		return nil, err
	}
	roles := map[uuid.UUID]string{}
	for _, m := range members {
		roles[m.UserID] = m.Role
	}
	return func(c db.Card) bool {
		if roles[c.OwnerID] != "" {
			return c.OwnerID == user
		}
		return roles[user] == "owner" || roles[user] == "admin"
	}, nil
}

// MayApprove is Approver for one proof.
func MayApprove(ctx context.Context, tx *store.Tx, c db.Card, user uuid.UUID) (bool, error) {
	may, err := Approver(ctx, tx, user)
	if err != nil {
		return false, err
	}
	return may(c), nil
}

// Row is a proof in GET /api/proofs. Every key is always present.
type Row struct {
	ID         uuid.UUID  `json:"id"` // its card's, so the card routes take it
	Number     int32      `json:"number"`
	Title      string     `json:"title"`
	Status     string     `json:"status"`  // see Status
	Waiting    string     `json:"waiting"` // why a queued run can't start, or ""
	OwnerID    uuid.UUID  `json:"owner_id"`
	OwnerName  string     `json:"owner_name"` // also of an owner who has left
	Assignee   *Assignee  `json:"assignee"`
	ResearchID *uuid.UUID `json:"research_id"`
	Steps      StepCount  `json:"steps"` // of the approved statement's latest check
	UpdatedAt  time.Time  `json:"updated_at"`
	MayApprove bool       `json:"may_approve"` // whether this person decides on the statement
}

// Assignee is who works the proof: a "team" or an "agent".
type Assignee struct {
	Type string    `json:"type"`
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

type StepCount struct {
	Done  int32 `json:"done"`
	Total int32 `json:"total"`
}

// View is GET /api/proofs/{id} and the answer to creating a proof: the row,
// with the steps themselves in place of their count. Every key is always
// present; what doesn't exist yet is null, or an empty list.
type View struct {
	Row
	Stage           string          `json:"stage"` // the card's column: grounding, hypotheses, experimentation, validation or done
	Asked           string          `json:"asked"`
	AskedIn         string          `json:"asked_in"` // words or lean
	LeanVersion     string          `json:"lean_version"`
	MathlibRevision string          `json:"mathlib_revision"`
	MathlibCommit   string          `json:"mathlib_commit"`
	SourceCardID    *uuid.UUID      `json:"source_card_id"` // the study it came from
	Check           *Check          `json:"check"`          // the latest check of a statement
	Approval        *Approval       `json:"approval"`       // the statement in force
	Steps           []Step          `json:"steps"`          // of the newest version that builds
	Refused         *Refused        `json:"refused"`        // a newer version, which doesn't build
	Goals           []string        `json:"goals"`          // what is left to prove, over all steps
	Recheck         *Recheck        `json:"recheck"`
	OpenDecision    json.RawMessage `json:"open_decision"`   // as GET /api/decisions lists it
	History         []Approval      `json:"history"`         // every approved statement, oldest first
	SolutionSHA256  string          `json:"solution_sha256"` // of the version whose steps are shown, or ""
	Solution        string          `json:"-"`               // the text the recheck accepted, once proved or disproved
	// Attachments are the files attached when the proof was created, never their storage.
	Attachments []Attachment `json:"attachments"`
}

// Attachment is a file attached when a proof was created, as a study lists its own.
type Attachment struct {
	RecordKey   string    `json:"record_key,omitempty"`
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	SizeBytes   int64     `json:"size_bytes"`
	ContentType string    `json:"content_type"`
}

// Check is a statement and its examples as a machine checked them.
type Check struct {
	Key             string                 `json:"key"`
	At              time.Time              `json:"at"`
	Accepted        bool                   `json:"accepted"`
	Statement       string                 `json:"statement"`
	StatementSHA256 string                 `json:"statement_sha256"`
	Entries         []Entry                `json:"entries"` // in the file's order
	Examples        []Entry                `json:"examples"`
	Close           []records.MathlibMatch `json:"close"`
	Messages        string                 `json:"messages"`
	// What the done hand-in that rests on the check says of the statement's
	// assumptions: none, shown (by AssumptionsExample) or not_shown; "" before one.
	Assumptions        string `json:"assumptions"`
	AssumptionsExample string `json:"assumptions_example"`
}

// Entry is one command of a file: a declaration, or a line such as open or
// variable that applies to what follows.
type Entry struct {
	Kind  string `json:"kind"`
	Name  string `json:"name"`
	Words string `json:"words"`
	Lean  string `json:"lean"`
}

type Approval struct {
	records.ProofApproval
	ApprovedByName string `json:"approved_by_name"`
}

// Step is a theorem of the latest solution. Used is true only once the proof is
// proved or disproved and its final theorem rests on the step.
type Step struct {
	Key   string   `json:"key"`
	Name  string   `json:"name"`
	Words string   `json:"words"`
	Lean  string   `json:"lean"`
	Done  bool     `json:"done"`
	Used  bool     `json:"used"`
	Goals []string `json:"goals"`
}

// Refused is a check of a solution that Lean refused to build.
type Refused struct {
	Key      string    `json:"key"`
	At       time.Time `json:"at"`
	Messages string    `json:"messages"`
}

type Recheck struct {
	records.ProofRecheck
	At time.Time `json:"at"`
}

// NewRow is the row of a proof; open is the question it waits on, or nil.
func NewRow(r db.ProofRowsRow, open *db.InboxItem) Row {
	c := r.Card
	out := Row{ID: c.ID, Number: c.Number, Title: c.Title, Status: Status(c, r.Proof, open, r.Waiting, r.Step), Waiting: r.Waiting,
		OwnerID: c.OwnerID, OwnerName: r.OwnerName, ResearchID: c.ResearchID,
		Steps: StepCount{Done: r.StepsDone, Total: r.StepsTotal}, UpdatedAt: r.UpdatedAt}
	if c.AssigneeID != nil {
		out.Assignee = &Assignee{Type: "agent", ID: *c.AssigneeID, Name: r.AssigneeName}
	} else if r.TeamID != nil {
		out.Assignee = &Assignee{Type: "team", ID: *r.TeamID, Name: r.AssigneeName}
	}
	return out
}

// Current reads a proof and the Decision it waits on, if any.
func Current(ctx context.Context, tx *store.Tx, id uuid.UUID) (db.ProofRowsRow, *db.InboxItem, error) {
	rows, err := tx.Q.ProofRows(ctx, db.ProofRowsParams{WorkspaceID: tx.WS, CardID: &id})
	if err != nil {
		return db.ProofRowsRow{}, nil, err
	}
	if len(rows) == 0 {
		return db.ProofRowsRow{}, nil, pgx.ErrNoRows
	}
	items, err := tx.Q.OpenProofDecisions(ctx, db.OpenProofDecisionsParams{WorkspaceID: tx.WS, CardID: &id})
	if err != nil || len(items) == 0 {
		return rows[0], nil, err
	}
	return rows[0], &items[0], nil
}

// Load reads a proof's page as user sees it; open is the Decision to show.
func Load(ctx context.Context, tx *store.Tx, r db.ProofRowsRow, open *db.InboxItem, user uuid.UUID) (View, error) {
	c, p := r.Card, r.Proof
	v := View{Row: NewRow(r, open), Stage: c.BoardColumn, Asked: c.Question, AskedIn: p.AskedIn,
		LeanVersion: p.LeanVersion, MathlibRevision: p.MathlibRevision, MathlibCommit: p.MathlibCommit, SourceCardID: p.SourceCardID,
		Steps: []Step{}, Goals: []string{}, History: []Approval{}, Attachments: []Attachment{}}
	var err error
	files, err := tx.Q.CardAttachments(ctx, db.CardAttachmentsParams{WorkspaceID: tx.WS, CardID: &c.ID})
	if err != nil {
		return v, err
	}
	for _, f := range files {
		a := Attachment{ID: f.ID, Name: f.Name, SizeBytes: f.SizeBytes, ContentType: f.ContentType}
		if f.BlobKey == tx.WS.String()+"/attachments/"+f.ID.String() {
			a.RecordKey = f.RecordKey
		}
		v.Attachments = append(v.Attachments, a)
	}
	if v.MayApprove, err = MayApprove(ctx, tx, c, user); err != nil {
		return v, err
	}
	names := map[uuid.UUID]string{}
	approval := func(a records.ProofApproval) (Approval, error) {
		if _, ok := names[a.ApprovedBy]; !ok {
			u, err := tx.Q.GetUser(ctx, a.ApprovedBy)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return Approval{}, err
			}
			if names[a.ApprovedBy] = u.Name; u.Name == "" {
				names[a.ApprovedBy] = u.Email
			}
		}
		return Approval{ProofApproval: a, ApprovedByName: names[a.ApprovedBy]}, nil
	}
	approved := ""
	if p.StatementSha256 != nil {
		approved = *p.StatementSha256
		a := records.ProofApproval{Statement: *p.Statement, StatementSHA256: approved, ApprovedAt: *p.ApprovedAt,
			LeanVersion: p.LeanVersion, MathlibCommit: p.MathlibCommit}
		if p.StatementCheck != nil {
			a.Check = *p.StatementCheck
		}
		if p.ApprovedBy != nil {
			a.ApprovedBy = *p.ApprovedBy
		}
		x, err := approval(a)
		if err != nil {
			return v, err
		}
		v.Approval = &x
	}
	recs, err := tx.Q.ProofRecords(ctx, db.ProofRecordsParams{WorkspaceID: tx.WS, CardID: c.ID})
	if err != nil {
		return v, err
	}
	var solution *records.ProofCheck
	checks := map[string]*records.ProofCheck{} // by their solution's hash
	for _, rec := range recs {
		switch rec.Kind {
		case "proof_approval":
			x, err := approval(records.Body[records.ProofApproval](rec))
			if err != nil {
				return v, err
			}
			v.History = append(v.History, x)
		case "proof_check":
			b := records.Body[records.ProofCheck](rec)
			if b.Solution == "" {
				v.Check = &Check{Key: rec.Key, At: rec.CreatedAt, Accepted: b.Accepted, Statement: b.Statement, StatementSHA256: b.StatementSHA256,
					Entries: entries(b.Entries), Examples: entries(b.ExampleEntries), Close: append([]records.MathlibMatch{}, b.Close...), Messages: b.Messages}
			} else if approved != "" && b.StatementSHA256 == approved {
				if b.Steps == nil && !b.Accepted {
					v.Refused = &Refused{Key: rec.Key, At: rec.CreatedAt, Messages: b.Messages}
				} else {
					solution, v.Refused = &b, nil
				}
				checks[records.StatementSHA256(b.Solution)] = &b
			}
		case "proof_recheck":
			b := records.Body[records.ProofRecheck](rec)
			if approved != "" && b.StatementSHA256 == approved {
				b.Used = append([]string{}, b.Used...)
				v.Recheck = &Recheck{ProofRecheck: b, At: rec.CreatedAt}
			}
		}
	}
	if v.Check != nil {
		handIns, err := tx.Q.CardKindRecords(ctx, db.CardKindRecordsParams{WorkspaceID: tx.WS, CardID: c.ID, Kind: "hand_in"})
		if err != nil {
			return v, err
		}
		for _, rec := range handIns {
			h := records.Body[struct {
				HandIn struct {
					Status             string `json:"status"`
					Check              string `json:"check"`
					Assumptions        string `json:"assumptions"`
					AssumptionsExample string `json:"assumptions_example"`
				} `json:"hand_in"`
			}](rec).HandIn
			if handin.Leads(rec.Role) && h.Status == "done" && h.Check == v.Check.Key {
				v.Check.Assumptions, v.Check.AssumptionsExample = h.Assumptions, h.AssumptionsExample
			}
		}
	}
	settled := (p.Result == records.Proved || p.Result == records.Disproved) && v.Recheck != nil && v.Recheck.Verdict == "accepted"
	if settled {
		solution, v.Refused = checks[v.Recheck.SolutionSHA256], nil // whatever was checked later
	}
	if solution == nil {
		return v, nil
	}
	v.SolutionSHA256 = records.StatementSHA256(solution.Solution)
	if settled {
		v.Solution = solution.Solution
	}
	for _, s := range solution.Steps {
		v.Steps = append(v.Steps, Step{Key: s.Key, Name: s.Name, Words: s.Doc, Lean: s.Source, Done: s.Done,
			Used: settled && slices.Contains(v.Recheck.Used, s.Key), Goals: append([]string{}, s.Goals...)})
		v.Goals = append(v.Goals, s.Goals...)
	}
	return v, nil
}

func entries(in []records.ProofEntry) []Entry {
	out := []Entry{}
	for _, e := range in {
		out = append(out, Entry{Kind: e.Kind, Name: e.Name, Words: e.Doc, Lean: e.Source})
	}
	return out
}
