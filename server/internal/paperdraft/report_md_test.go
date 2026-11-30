package paperdraft

import (
	"strings"
	"testing"

	"lykeion/server/internal/report"
)

func TestDraftFigureDir(t *testing.T) {
	out := Draft(Input{Template: []byte(blank), FigureDir: "figures/study-2",
		Figures: []Figure{{Key: "k", Name: "plot.png", ContentType: "image/png"}}})
	if out.FigurePaths["k"] != "figures/study-2/plot.png" {
		t.Fatalf("path %q", out.FigurePaths["k"])
	}
	has(t, out.MainTex, `\includegraphics[width=\linewidth]{figures/study-2/plot.png}`)
}

func TestDraftExposesEntriesAndKeys(t *testing.T) {
	out := Draft(Input{Template: []byte(blank), Sources: []Source{{ID: "doi:10.1/a", Title: "A"}, {ID: "doi:10.1/b", Title: "B"}}})
	if len(out.Entries) != 2 || out.Entries[0].Key != out.Keys["doi:10.1/a"] {
		t.Fatalf("entries %+v keys %v", out.Entries, out.Keys)
	}
	var texts []string
	for _, e := range out.Entries {
		texts = append(texts, e.Text)
	}
	if strings.Join(texts, "") != out.Bib {
		t.Fatal("entries do not join to Bib")
	}
}

func TestReportMarkdown(t *testing.T) {
	rep := report.Report{Title: "Sleep", Question: "How does sleep affect memory?", Stages: []string{"Grounding"},
		HandIn: &report.HandIn{Text: "Sleep helps (doi:10.1/a)."},
		Nodes: []report.Node{{ID: "f", Kind: "finding", Label: "Slow-wave sleep consolidates", Status: "supported"},
			{ID: "p", Kind: "paper", Label: "doi:10.1/a"}},
		Edges: []report.Edge{{From: "f", To: "p"}}}
	got := ReportMarkdown(rep, map[string]string{"doi:10.1/a": "doi_10_1_a"},
		[]Figure{{Key: "k", Name: "plot.png"}}, map[string]string{"k": "figures/study-1/plot.png"})
	last := -1
	for _, s := range []string{"# Sleep", "**Question:** How does sleep affect memory?", "**Stages:** Grounding", "## Answer",
		"Sleep helps (doi:10.1/a).", "## Findings", "- Slow-wave sleep consolidates (supported) [doi_10_1_a]", "## Sources",
		"- doi_10_1_a — doi:10.1/a", "## Figures", "- figures/study-1/plot.png — plot.png"} {
		i := strings.Index(got, s)
		if i < last {
			t.Fatalf("%q missing or out of order in:\n%s", s, got)
		}
		last = i
	}
	if strings.Contains(ReportMarkdown(report.Report{Title: "T"}, nil, nil, nil), "##") {
		t.Fatal("empty sections should be omitted")
	}
}
