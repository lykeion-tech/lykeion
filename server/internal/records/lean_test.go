package records

import (
	"strings"
	"testing"
)

func TestLeanChecksFrom4_35(t *testing.T) {
	for tag, want := range map[string]bool{"v4.34.9": false, "v4.35.0-rc1": false, "v---": false, "v4.35.0;rm": false, "v4.35.0\n": false, "v4.36.0-;rm": false,
		"v4.35.0": true, "v4.36.0-rc1": true, "v4.35.1": true, "v5.0.0": true} {
		if got := LeanChecks("leanprover/lean4:" + tag); got != want {
			t.Errorf("%q: %v", tag, got)
		}
	}
	if LeanChecks("evil/lean4:v4.35.0") || LeanChecks("v4.35.0") {
		t.Error("accepted another toolchain")
	}
}

func TestLeanDeclarationsSizeCountsTextUnescaped(t *testing.T) {
	size := func(source string) int { return LeanDeclarationsSize([]LeanDeclaration{{Name: "a", Source: source}}) }
	if got := size(strings.Repeat("<>&", 1000)) - size(""); got != 3000 {
		t.Errorf("3,000 bytes of source count as %d", got)
	}
}

func TestCompareLean(t *testing.T) {
	order := []string{"v4.35.0", "v4.36.0-rc2", "v4.36.0-rc10", "v4.36.0", "v4.99.0", "v4.100.0"}
	for i, a := range order {
		for j, b := range order {
			got := CompareLean("leanprover/lean4:"+a, "leanprover/lean4:"+b)
			if got < 0 != (i < j) || got > 0 != (i > j) {
				t.Errorf("%s and %s: %d", a, b, got)
			}
		}
	}
}
