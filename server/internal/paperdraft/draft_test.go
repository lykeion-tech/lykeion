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
	// Titles are double-braced so styles keep their capitals.
	has(t, out.Bib, "doi={10.1/X}", "title={{A}}", "eprint={2106.01234}", "title={{arxiv:2106.01234}}")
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
	got := Markdown("**Evidence** for *x*\n- one & two\n  - nested\n- three\n\n## Gaps\nSee [the paper](https://e.org/a_b%20c).", nil, false)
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
	got := Markdown("Born 2012 (doi:10.1/X). Other (doi:10.9/unrecorded).", keys, false)
	// A cite alone in parentheses drops them: plain style already brackets it.
	has(t, got, `Born 2012 \cite{doi_10_1_x}.`, `Other (doi:10.9/unrecorded).`)
	has(t, Markdown("Rasch (doi:10.1/x, 2013)", keys, false), `Rasch (\cite{doi_10_1_x}, 2013)`)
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

func TestStyleFor(t *testing.T) {
	for tmpl, want := range map[string]string{
		"arxiv": "apalike", "blank": "apalike", "thesis": "apalike",
		"neurips": "plainnat", "icml": "plainnat", "iclr": "plainnat", "acl": "plainnat",
		"cvpr": "ieeetr", "unknown": "plainnat",
	} {
		if got := StyleFor(tmpl); got != want {
			t.Errorf("%s: %s, want %s", tmpl, got, want)
		}
	}
}

func TestBibCarriesFullReference(t *testing.T) {
	src := Source{ID: "doi:10.1152/x", Title: "About Sleep's Role in Memory", Authors: []string{"Björn Rasch", "Jan Born"},
		Year: 2013, Venue: "Physiological Reviews", Volume: "93", Issue: "2", Pages: "681--766"}
	apa := Draft(Input{Template: []byte(blank), Style: "apalike", Report: report.Report{Title: "T"}, Sources: []Source{src}})
	has(t, apa.Bib, "@article{doi_10_1152_x,", "author={Björn Rasch and Jan Born}",
		"title={{About Sleep's Role in Memory}}", "journal={Physiological Reviews}", "year={2013}",
		"volume={93}", "number={2}", "pages={681--766}", "doi={10.1152/x}", "note={https://doi.org/10.1152/x}")
	has(t, apa.MainTex, `\bibliographystyle{apalike}`)
	nat := Draft(Input{Template: []byte(blank), Style: "plainnat", Report: report.Report{Title: "T"}, Sources: []Source{src}})
	if strings.Contains(nat.Bib, "note=") {
		t.Fatalf("plainnat prints doi itself; note repeats it:\n%s", nat.Bib)
	}
	has(t, nat.MainTex, `\bibliographystyle{plainnat}`)
	bare := Draft(Input{Template: []byte(blank), Style: "apalike", Report: report.Report{Title: "T"}, Sources: []Source{{ID: "doi:10.9/z"}}})
	has(t, bare.Bib, "@misc{doi_10_9_z,", "title={{doi:10.9/z}}")
	many := make([]string, 25)
	for i := range many {
		many[i] = "A" + string(rune('a'+i))
	}
	long := Draft(Input{Template: []byte(blank), Style: "apalike", Report: report.Report{Title: "T"}, Sources: []Source{{ID: "doi:10.1/m", Authors: many}}})
	if strings.Count(long.Bib, " and ") != 20 || !strings.Contains(long.Bib, " and others}") {
		t.Fatalf("authors not capped at 20 plus others:\n%s", long.Bib)
	}
}

func TestAuthorYearCitations(t *testing.T) {
	keys := map[string]string{"doi:10.1/x": "doi_10_1_x"}
	// The prose already names authors and year; the parenthesised id goes.
	has(t, Markdown("Born 2012 (doi:10.1/X). See doi:10.1/X.", keys, true), "Born 2012.", `See \citep{doi_10_1_x}.`)
	has(t, Markdown("Born 2012 (doi:10.1/X).", keys, false), `Born 2012 \cite{doi_10_1_x}.`)
}

func TestEscapesUnicodeHyphens(t *testing.T) {
	// OpenAlex spells some names with U+2010; it must not become "?".
	if got := Escape("Werkle\u2010Bergner, non\u2011breaking"); got != "Werkle-Bergner, non-breaking" {
		t.Fatalf("got %q", got)
	}
}

func TestNumberedStyleSwitchesNatbibToNumbers(t *testing.T) {
	tpl, _ := coresearch.TemplateByID("cvpr")
	cvpr := Draft(Input{Template: tpl.Files["main.tex"], Style: StyleFor("cvpr"), Report: report.Report{Title: "T"}})
	// natbib's default author-year mode refuses a numbered bibliography.
	if !strings.HasPrefix(cvpr.MainTex, `\PassOptionsToPackage{numbers}{natbib}`) {
		t.Fatalf("cvpr preamble:\n%s", cvpr.MainTex[:200])
	}
	arxiv, _ := coresearch.TemplateByID("arxiv")
	apa := Draft(Input{Template: arxiv.Files["main.tex"], Style: "apalike", Report: report.Report{Title: "T"}})
	if strings.Contains(apa.MainTex, `{numbers}{natbib}`) {
		t.Fatal("author-year style switched natbib to numbers")
	}
}
