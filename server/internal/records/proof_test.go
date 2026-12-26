package records

import "testing"

func TestProofEntryDeclares(t *testing.T) {
	for _, kind := range []string{"def", "abbrev", "structure", "inductive", "instance", "theorem"} {
		if !(ProofEntry{Kind: kind}).Declares() {
			t.Errorf("%s declares something", kind)
		}
	}
	for _, kind := range []string{"import", "namespace", "section", "end", "open", "variable", ""} {
		if (ProofEntry{Kind: kind}).Declares() {
			t.Errorf("%q declares nothing", kind)
		}
	}
}

func TestStatementSHA256(t *testing.T) {
	if got := StatementSHA256("abc"); got != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Fatal(got)
	}
}
