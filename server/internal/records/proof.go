package records

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"time"

	"github.com/google/uuid"
)

// ProofEntry is one command of a proof's statement or examples file. A file's
// entries come in its order and leave out only blank space, so comments and
// lines such as open and variable are never lost.
type ProofEntry struct {
	Kind   string `json:"kind"`           // def abbrev structure inductive instance theorem | import namespace section end open variable
	Name   string `json:"name,omitempty"` // a declaration's full name, and none for an unnamed instance
	Doc    string `json:"doc,omitempty"`
	Source string `json:"source"`
	// Also are the namespaces that an open would open too if the file it is
	// built with had them.
	Also []string `json:"-"`
}

// Declares reports whether the entry adds a definition or a theorem.
func (e ProofEntry) Declares() bool {
	return slices.Contains([]string{"def", "abbrev", "structure", "inductive", "instance", "theorem"}, e.Kind)
}

// StatementSHA256 identifies the exact text of a statement.
func StatementSHA256(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// Proved and Disproved are what a proof's final theorem can state: Statement or
// ¬ Statement.
const Proved, Disproved = "proved", "disproved"

// Challenge is the file that states what a solution with result must prove, for
// Lean's comparator to compare it with. A name with _root_ is never one that the
// statement declares in Lykeion. The recheck and the download share it.
func Challenge(result string) (string, bool) {
	final, ok := map[string]string{Proved: "_root_.Statement", Disproved: "¬ _root_.Statement"}[result]
	return "import Statement\ntheorem Lykeion.result : " + final + " := sorry\n", ok
}

// ComparatorConfig is comparator.json, for the recheck and the download alike.
const ComparatorConfig = `{"challenge_module":"Challenge","solution_module":"Solution","theorem_names":["Lykeion.result"],"permitted_axioms":["propext","Quot.sound","Classical.choice"]}
`

// NotSettled is the result of a proof its owner ended without one.
const NotSettled = "not_settled"

// MathlibMatch is a Mathlib theorem close to a statement.
type MathlibMatch struct {
	Name      string `json:"name"`
	Statement string `json:"statement"` // Lean's own print of its type
}

// ProofStep is a commented theorem of a solution.
type ProofStep struct {
	// Key identifies the theorem: a recheck lists the Key of each step that the
	// final theorem uses, to be compared as plain strings. It is Lean's exact
	// name, private prefix included, with \ before a dot inside a part. Name is
	// for display only: two steps can share one.
	Key    string   `json:"key"`
	Name   string   `json:"name"`
	Doc    string   `json:"doc"`
	Source string   `json:"source"`
	Done   bool     `json:"done"`            // it rests on no sorry and on no axiom but the permitted three
	Used   bool     `json:"used"`            // the final theorem depends on it; set by a recheck
	Goals  []string `json:"goals,omitempty"` // what trace_state or "unsolved goals" printed inside it
}

// ProofCheck is the body of a proof_check record: a statement and its
// examples, or a solution, as the daemon checked them.
type ProofCheck struct {
	Tool            string `json:"tool"`
	Statement       string `json:"statement"`
	StatementSHA256 string `json:"statement_sha256"`
	Examples        string `json:"examples,omitempty"`
	Solution        string `json:"solution,omitempty"`
	// Accepted is never final for a solution: only a recheck is.
	Accepted       bool           `json:"accepted"`
	Finished       string         `json:"finished,omitempty"` // Proved or Disproved: what the final theorem states with no sorry
	Entries        []ProofEntry   `json:"entries,omitempty"`
	ExampleEntries []ProofEntry   `json:"example_entries,omitempty"`
	Close          []MathlibMatch `json:"close,omitempty"`
	Steps          []ProofStep    `json:"steps,omitzero"` // of a solution that builds, empty when it has none; absent when it doesn't
	Messages       string         `json:"messages,omitempty"`
	LeanVersion    string         `json:"lean_version"`
	MathlibCommit  string         `json:"mathlib_commit"`
}

// ProofApproval is the body of a proof_approval record: a statement as a person
// approved it. The proof row holds the one in force.
type ProofApproval struct {
	Statement       string    `json:"statement"`
	StatementSHA256 string    `json:"statement_sha256"`
	Check           string    `json:"check"` // the key of its proof_check record
	LeanVersion     string    `json:"lean_version"`
	MathlibCommit   string    `json:"mathlib_commit"`
	ApprovedBy      uuid.UUID `json:"approved_by"`
	ApprovedAt      time.Time `json:"approved_at"`
}

// ProofRecheck is the body of a proof_recheck record: what a machine reported
// for the final check of a solution against the approved statement.
type ProofRecheck struct {
	Verdict         string   `json:"verdict"` // accepted, rejected, timeout or unreplayable
	Reason          string   `json:"reason"`
	Messages        string   `json:"messages"`
	Used            []string `json:"used"` // the Key of each step the final theorem uses
	StatementSHA256 string   `json:"statement_sha256"`
	SolutionSHA256  string   `json:"solution_sha256"`
}
