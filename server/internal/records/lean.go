package records

import (
	"bytes"
	"cmp"
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// A Lean check's recorded output is one of these lines and nothing else.
const LeanAccepted, LeanRejected = "Lean check: accepted", "Lean check: rejected"

var leanVersion = regexp.MustCompile(`^leanprover/lean4:v(\d+)\.(\d+)\.(\d+)(-[0-9A-Za-z.\-]+)?$`)

// MathlibRevision is a revision a daemon installs Mathlib by, a version tag or
// a hash, and MathlibCommit the full commit it is at.
var (
	MathlibRevision = regexp.MustCompile(`^([0-9a-f]{7,40}|v[0-9A-Za-z.\-]+)$`)
	MathlibCommit   = regexp.MustCompile(`^[0-9a-f]{40}$`)
)

// parseLean reads a toolchain's version and its suffix, such as -rc1.
func parseLean(toolchain string) ([]int, string, bool) {
	m := leanVersion.FindStringSubmatch(toolchain)
	if m == nil {
		return nil, "", false
	}
	v := make([]int, 3)
	for i := range v {
		v[i], _ = strconv.Atoi(m[i+1])
	}
	return v, m[4], true
}

// CompareLean orders toolchains by version, a release after its candidates.
func CompareLean(a, b string) int {
	va, sa, _ := parseLean(a)
	vb, sb, _ := parseLean(b)
	if c := slices.Compare(va, vb); c != 0 {
		return c
	}
	if (sa == "") != (sb == "") {
		return cmp.Compare(len(sb), len(sa))
	}
	return cmp.Or(cmp.Compare(len(sa), len(sb)), strings.Compare(sa, sb)) // rc2 before rc10
}

// LeanChecks reports whether toolchain can check proofs: Lean 4.35.0 or later.
func LeanChecks(toolchain string) bool {
	return leanVersion.MatchString(toolchain) && CompareLean(toolchain, "leanprover/lean4:v4.35.0") >= 0
}

// LeanDeclaration is what a checked Lean file states under one name.
type LeanDeclaration struct {
	Name string `json:"name"`
	// FullName is Lean's own name, which differs for a private declaration.
	FullName string `json:"-"`
	// Unsafe marks what Lean does not check.
	Unsafe bool `json:"-"`
	// Exportable marks a FullName that Lean's exporter reads as this one.
	Exportable bool     `json:"-"`
	Doc        string   `json:"doc,omitempty"`
	Source     string   `json:"source"`
	Sorry      bool     `json:"sorry"`
	Axioms     []string `json:"axioms"`
}

// LeanAxiomsPermitted reports whether a proof resting on axioms rests only on
// Lean's own three.
func LeanAxiomsPermitted(axioms []string) bool {
	return !slices.ContainsFunc(axioms, func(a string) bool {
		return a != "propext" && a != "Quot.sound" && a != "Classical.choice"
	})
}

// MaxLeanDeclarationsSize is the most a check's declarations may hold, as
// LeanDeclarationsSize counts them.
const MaxLeanDeclarationsSize = 1 << 20

// LeanDeclarationsSize is the length of decls as JSON that leaves <, > and &,
// common in Lean, as they are.
func LeanDeclarationsSize(decls []LeanDeclaration) int {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(decls) // strings and booleans always encode
	return b.Len()
}
