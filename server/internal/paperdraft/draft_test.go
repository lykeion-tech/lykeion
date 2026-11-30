package paperdraft

import (
	"strings"
	"testing"

	"lykeion/server/internal/coresearch"
	"lykeion/server/internal/report"
)

const blank = `\documentclass{article}\usepackage{x}\begin{document}hello\end{document}`

func has(t *testing.T, s string, subs ...string) {
	t.Helper()
	for _, sub := range subs {
		if !strings.Contains(s, sub) {
			t.Errorf("missing %q in:\n%s", sub, s)
		}
	}
}

func TestEscapesSpecials(t *testing.T) {
	got := Escape("50% of $x & y_1 #2 {a} ~ ^ \\")
	want := `50\% of \$x \& y\_1 \#2 \{a\} \textasciitilde{} \textasciicircum{} \textbackslash{}`
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestFillsSections(t *testing.T) {
	tpl, _ := coresearch.TemplateByID("arxiv")
	out := Draft(Input{
		Template: tpl.Files["main.tex"],
		Report:   report.Report{Title: "T", Question: "Q?", HandIn: &report.HandIn{Text: "Para one.\n\nPara two."}},
	})
	has(t, out.MainTex, `\title{T}`, "\\begin{abstract}\nPara one.\n\\end{abstract}", `\section{Introduction}`, "Q?",
		`\section{Results}`, "Para two.", `\section{Discussion}`, `\bibliography{references}`)
}

func TestNoHandIn(t *testing.T) {
	out := Draft(Input{Template: []byte(blank), Report: report.Report{Title: "T"}})
	has(t, out.MainTex, "% TODO: abstract")
}

func TestBlankTemplateKeepsPreamble(t *testing.T) {
	out := Draft(Input{Template: []byte(blank), Report: report.Report{Title: "T"}})
	if !strings.HasPrefix(out.MainTex, `\documentclass{article}\usepackage{x}`) {
		t.Errorf("preamble lost: %s", out.MainTex)
	}
	if strings.Contains(out.MainTex, "hello") || strings.Contains(out.MainTex, `\maketitle`) {
		t.Errorf("unexpected body: %s", out.MainTex)
	}
	tpl, _ := coresearch.TemplateByID("neurips")
	out = Draft(Input{Template: tpl.Files["main.tex"], Report: report.Report{Title: "T"}})
	has(t, out.MainTex, `\maketitle`)
}

func TestFigureNamesUnique(t *testing.T) {
	out := Draft(Input{Template: []byte(blank), Figures: []Figure{
		{Key: "a", Name: "out/plot.png", ContentType: "image/png"},
		{Key: "b", Name: "plot.png", ContentType: "image/png"},
	}})
	if out.FigurePaths["a"] != "figures/plot.png" || out.FigurePaths["b"] != "figures/plot-2.png" {
		t.Fatalf("paths %v", out.FigurePaths)
	}
	has(t, out.MainTex, "{figures/plot.png}", "{figures/plot-2.png}")
}

func TestBibFromSourcesOnly(t *testing.T) {
	out := Draft(Input{Template: []byte(blank), Sources: []Source{
		{ID: "doi:10.1/X", Title: "A"}, {ID: "arxiv:2106.01234"}, {ID: "doi:10.1/X", Title: "A"},
	}})
	if n := strings.Count(out.Bib, "@misc"); n != 2 {
		t.Errorf("entries %d:\n%s", n, out.Bib)
	}
	has(t, out.Bib, "doi={10.1/X}", "title={A}", "eprint={2106.01234}", "title={arxiv:2106.01234}")
	out = Draft(Input{Template: []byte(blank)})
	if out.Bib != "" || strings.Contains(out.MainTex, `\cite`) {
		t.Errorf("expected no bib/cite")
	}
}

func TestCitesLinkedPapers(t *testing.T) {
	r := report.Report{
		Nodes: []report.Node{
			{ID: "f1", Kind: "finding", Label: "F one", Status: "supported"},
			{ID: "f2", Kind: "finding", Label: "F two", Status: "caveated"},
			{ID: "p1", Kind: "paper", Label: "doi:10.1/X"},
			{ID: "p2", Kind: "paper", Label: "doi:10.2/Y"},
			{ID: "p3", Kind: "paper", Label: "doi:10.3/Z"},
			{ID: "h", Kind: "hypothesis", Label: "H"},
		},
		Edges: []report.Edge{{From: "p1", To: "f1"}, {From: "f2", To: "h"}, {From: "p2", To: "h"}},
	}
	out := Draft(Input{Template: []byte(blank), Report: r, Sources: []Source{{ID: "doi:10.1/X"}, {ID: "doi:10.2/Y"}, {ID: "doi:10.3/Z"}}})
	var one, two string
	for _, l := range strings.Split(out.MainTex, "\n") {
		if strings.Contains(l, "F one") {
			one = l
		}
		if strings.Contains(l, "F two") {
			two = l
		}
	}
	has(t, one, `\cite{doi_10_1_x}`)
	if strings.Contains(one, "10_2") || strings.Contains(one, "10_3") {
		t.Errorf("wrong cites: %s", one)
	}
	has(t, two, `\cite{doi_10_2_y}`)
	if strings.Contains(two, "10_3") {
		t.Errorf("unlinked cited: %s", two)
	}
}

func TestNotesBecomeTodos(t *testing.T) {
	out := Draft(Input{Template: []byte(blank), Notes: []string{"figure plot.png was not copied"}})
	r := strings.Index(out.MainTex, `\section{Results}`)
	d := strings.Index(out.MainTex, `\section{Discussion}`)
	n := strings.Index(out.MainTex, "% TODO: figure plot.png was not copied")
	if !(r < n && n < d) {
		t.Errorf("note not in Results: %s", out.MainTex)
	}
}

func TestEscapesUnicode(t *testing.T) {
	got := Escape("p ≥ 0.05, α→β Δ 😀 é")
	want := `p $\geq$ 0.05, $\alpha$$\rightarrow$$\beta$ $\Delta$ ? é`
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestOddFigureNames(t *testing.T) {
	out := Draft(Input{Template: []byte(blank), Figures: []Figure{
		{Key: "a", Name: "..", ContentType: "image/png"},
		{Key: "b", Name: "", ContentType: "image/png"},
		{Key: "c", Name: ".", ContentType: "application/pdf"},
	}})
	if out.FigurePaths["a"] != "figures/figure.png" || out.FigurePaths["b"] != "figures/figure-2.png" || out.FigurePaths["c"] != "figures/figure.pdf" {
		t.Fatalf("paths %v", out.FigurePaths)
	}
}

func TestBibKeyCollision(t *testing.T) {
	out := Draft(Input{
		Template: []byte(blank),
		Sources:  []Source{{ID: "doi:10.1/a-b"}, {ID: "doi:10.1/a.b"}, {ID: "DOI:10.1/A-B"}},
		Report: report.Report{
			Nodes: []report.Node{{ID: "f", Kind: "finding", Label: "F"}, {ID: "p1", Kind: "paper", Label: "doi:10.1/a-b"}, {ID: "p2", Kind: "paper", Label: "doi:10.1/a.b"}},
			Edges: []report.Edge{{From: "f", To: "p1"}, {From: "f", To: "p2"}},
		},
	})
	if n := strings.Count(out.Bib, "@misc"); n != 2 {
		t.Fatalf("entries %d:\n%s", n, out.Bib)
	}
	has(t, out.Bib, "@misc{doi_10_1_a_b,", "@misc{doi_10_1_a_b_2,")
	has(t, out.MainTex, `\cite{doi_10_1_a_b,doi_10_1_a_b_2}`)
}

func TestMarkdownBecomesLatex(t *testing.T) {
	got := Markdown("**Evidence** for *x*\n- one & two\n  - nested\n- three\n\n## Gaps\nSee [the paper](https://e.org/a_b%20c).", nil)
	has(t, got,
		`\textbf{Evidence} for *x*`,
		"\\begin{itemize}\n\\item one \\& two\n\\begin{itemize}\n\\item nested\n\\end{itemize}\n\\item three\n\\end{itemize}",
		`\paragraph{Gaps}`,
		`\href{https://e.org/a_b\%20c}{the paper}`)
	if strings.Contains(got, "**") || strings.Contains(got, "\n- ") {
		t.Fatalf("markdown left in:\n%s", got)
	}
}

func TestMarkdownCitesRecordedSources(t *testing.T) {
	keys := map[string]string{"doi:10.1/x": "doi_10_1_x"}
	got := Markdown("Born 2012 (doi:10.1/X). Other (doi:10.9/unrecorded).", keys)
	// A cite alone in parentheses drops them: plain style already brackets it.
	has(t, got, `Born 2012 \cite{doi_10_1_x}.`, `Other (doi:10.9/unrecorded).`)
	has(t, Markdown("Rasch (doi:10.1/x, 2013)", keys), `Rasch (\cite{doi_10_1_x}, 2013)`)
}

func TestNoRepeatAndAllSourcesListed(t *testing.T) {
	out := Draft(Input{
		Template: []byte(blank),
		Report:   report.Report{Title: "T", Stages: []string{"grounding"}, HandIn: &report.HandIn{Text: "First para.\n\nSecond para."}},
		Sources:  []Source{{ID: "doi:10.1/x", Title: "X"}},
	})
	if strings.Count(out.MainTex, "First para.") != 1 {
		t.Fatalf("abstract paragraph repeated:\n%s", out.MainTex)
	}
	has(t, out.MainTex, `\nocite{*}`, "This study ran the Grounding stage.")
	noSources := Draft(Input{Template: []byte(blank), Report: report.Report{Title: "T"}})
	if strings.Contains(noSources.MainTex, `\nocite`) {
		t.Fatal("nocite without a bibliography")
	}
}
