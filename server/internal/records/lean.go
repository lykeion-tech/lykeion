package records

import "slices"

// A Lean check's recorded output is one of these lines and nothing else.
const LeanAccepted, LeanRejected = "Lean check: accepted", "Lean check: rejected"

// LeanDeclaration is what a checked Lean file states under one name.
type LeanDeclaration struct {
	Name string `json:"name"`
	// FullName is Lean's own name, which differs for a private declaration.
	FullName string   `json:"-"`
	Doc      string   `json:"doc,omitempty"`
	Source   string   `json:"source"`
	Sorry    bool     `json:"sorry"`
	Axioms   []string `json:"axioms"`
}

// LeanAxiomsPermitted reports whether a proof resting on axioms rests only on
// Lean's own three.
func LeanAxiomsPermitted(axioms []string) bool {
	return !slices.ContainsFunc(axioms, func(a string) bool {
		return a != "propext" && a != "Quot.sound" && a != "Classical.choice"
	})
}
