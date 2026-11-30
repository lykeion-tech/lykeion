package paperdraft

import (
	"strings"
	"testing"
)

func ents() []BibEntry {
	return []BibEntry{
		{"doi_10_1_a", "doi:10.1/a", "@article{doi_10_1_a,\n  doi={10.1/a},\n}\n\n"},
		{"doi_10_1_b", "doi:10.1/b", "@article{doi_10_1_b,\n  doi={10.1/b},\n}\n\n"},
	}
}

func TestMergeBibAppendsNewAndSkipsKnown(t *testing.T) {
	ex := "@article{doi_10_1_a,\n  doi={10.1/a},\n}\n\n"
	bib, keys := MergeBib(ex, ents())
	if !strings.HasPrefix(bib, ex) || strings.Count(bib, "doi_10_1_a,") != 1 || !strings.Contains(bib, "@article{doi_10_1_b,") {
		t.Fatalf("bib:\n%s", bib)
	}
	if keys["doi:10.1/a"] != "doi_10_1_a" || keys["doi:10.1/b"] != "doi_10_1_b" {
		t.Fatalf("keys %v", keys)
	}
}

func TestMergeBibRekeysClash(t *testing.T) {
	ex := "@misc{doi_10_1_a,\n  title={other},\n}\n"
	bib, keys := MergeBib(ex, ents()[:1])
	if !strings.Contains(bib, "@article{doi_10_1_a_2,") || keys["doi:10.1/a"] != "doi_10_1_a_2" {
		t.Fatalf("keys %v bib:\n%s", keys, bib)
	}
}

func TestMergeBibEmptyExisting(t *testing.T) {
	bib, _ := MergeBib("", ents())
	if bib != ents()[0].Text+ents()[1].Text {
		t.Fatalf("bib:\n%s", bib)
	}
}

func TestMergeBibIdempotentAfterRekey(t *testing.T) {
	ex := "@misc{doi_10_1_a,\n  title={other},\n}\n"
	once, _ := MergeBib(ex, ents()[:1])
	twice, keys := MergeBib(once, ents()[:1])
	if twice != once || keys["doi:10.1/a"] != "doi_10_1_a_2" {
		t.Fatalf("keys %v bib:\n%s", keys, twice)
	}
}
