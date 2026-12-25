package records

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
)

// ProofEntry is one command of a proof's statement or examples file. A file's
// entries come in its order and leave out only blank space, so comments and
// lines such as open and variable are never lost.
type ProofEntry struct {
	Kind   string `json:"kind"`           // def abbrev structure inductive instance theorem | import namespace section end open variable
	Name   string `json:"name,omitempty"` // a declaration's full name, and none for an unnamed instance
	Doc    string `json:"doc,omitempty"`
	Source string `json:"source"`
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
