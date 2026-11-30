package paperdraft

import (
	"fmt"
	"strings"

	"lykeion/server/internal/report"
)

// ReportMarkdown renders a study report as plain Markdown for an agent to read.
// keys maps lower-cased source ids to bib keys; paths maps Figure.Key to the
// figure's project path.
func ReportMarkdown(rep report.Report, keys map[string]string, figures []Figure, paths map[string]string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n**Question:** %s\n\n", rep.Title, rep.Question)
	if len(rep.Stages) > 0 {
		fmt.Fprintf(&b, "**Stages:** %s\n\n", strings.Join(rep.Stages, ", "))
	}
	if rep.HandIn != nil && strings.TrimSpace(rep.HandIn.Text) != "" {
		fmt.Fprintf(&b, "## Answer\n\n%s\n\n", strings.TrimSpace(rep.HandIn.Text))
	}
	var findings strings.Builder
	cites := findingCites(rep, keys)
	for _, n := range rep.Nodes {
		if n.Kind != "finding" {
			continue
		}
		line := "- " + n.Label
		if n.Status != "" {
			line += " (" + n.Status + ")"
		}
		if c := cites[n.ID]; len(c) > 0 {
			line += " [" + strings.Join(c, ", ") + "]"
		}
		findings.WriteString(line + "\n")
	}
	if findings.Len() > 0 {
		b.WriteString("## Findings\n\n" + findings.String() + "\n")
	}
	var sources strings.Builder
	seen := map[string]bool{}
	for _, n := range rep.Nodes {
		if k := keys[strings.ToLower(n.Label)]; n.Kind == "paper" && k != "" && !seen[k] {
			seen[k] = true
			fmt.Fprintf(&sources, "- %s — %s\n", k, n.Label)
		}
	}
	if sources.Len() > 0 {
		b.WriteString("## Sources\n\n" + sources.String() + "\n")
	}
	var figs strings.Builder
	for _, f := range figures {
		if p := paths[f.Key]; p != "" {
			fmt.Fprintf(&figs, "- %s — %s\n", p, f.Name)
		}
	}
	if figs.Len() > 0 {
		b.WriteString("## Figures\n\n" + figs.String() + "\n")
	}
	return strings.TrimRight(b.String(), "\n") + "\n"
}
