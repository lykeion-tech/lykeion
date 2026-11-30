// Package paperdraft turns a study report into a LaTeX draft and a BibTeX file.
package paperdraft

import (
	"fmt"
	"path"
	"regexp"
	"strings"

	"lykeion/server/internal/report"
)

type Figure struct {
	Key, Name, ContentType string
	Size                   int64
}

type Source struct{ ID, Title, Text string }

type Input struct {
	Report   report.Report
	Template []byte
	Figures  []Figure
	Sources  []Source
	Notes    []string // each emitted as a "% TODO: <note>" line at the end of Results
}

type Output struct {
	MainTex, Bib string
	FigurePaths  map[string]string // Figure.Key -> "figures/<unique name>"
}

var escapes = map[rune]string{
	'%': `\%`, '$': `\$`, '&': `\&`, '#': `\#`, '_': `\_`, '{': `\{`, '}': `\}`,
	'~': `\textasciitilde{}`, '^': `\textasciicircum{}`, '\\': `\textbackslash{}`,
}

func init() {
	for k, v := range map[rune]string{
		'≥': `$\geq$`, '≤': `$\leq$`, '≈': `$\approx$`, '≠': `$\neq$`, '±': `$\pm$`, '×': `$\times$`,
		'→': `$\rightarrow$`, '←': `$\leftarrow$`, '∞': `$\infty$`, '−': "-", '–': "--", '—': "---",
		'‘': "`", '’': "'", '“': "``", '”': "''", '…': `\ldots{}`, 'µ': `$\mu$`,
	} {
		escapes[k] = v
	}
	lower := []rune("αβγδεζηθικλμνξπρστυφχψω")
	upper := []rune("ΑΒΓΔΕΖΗΘΙΚΛΜΝΞΠΡΣΤΥΦΧΨΩ")
	names := strings.Fields("alpha beta gamma delta epsilon zeta eta theta iota kappa lambda mu nu xi pi rho sigma tau upsilon phi chi psi omega")
	latin := map[string]string{"alpha": "A", "beta": "B", "epsilon": "E", "zeta": "Z", "eta": "H", "iota": "I", "kappa": "K", "mu": "M", "nu": "N", "tau": "T", "chi": "X", "rho": "P", "upsilon": "Y"}
	for i, n := range names {
		escapes[lower[i]] = `$\` + n + `$`
		if l, ok := latin[n]; ok {
			escapes[upper[i]] = l
		} else {
			escapes[upper[i]] = `$\` + strings.ToUpper(n[:1]) + n[1:] + `$`
		}
	}
	escapes['ς'] = `$\sigma$`
}

// Escape makes s safe to place in LaTeX text. Runes above U+00FF with no
// mapping become "?" because pdflatex cannot typeset them.
func Escape(s string) string {
	var b strings.Builder
	for _, r := range s {
		if e, ok := escapes[r]; ok {
			b.WriteString(e)
		} else if r > 0xFF {
			b.WriteByte('?')
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

var (
	nonAlnum = regexp.MustCompile(`[^a-z0-9]`)
	badName  = regexp.MustCompile(`[^A-Za-z0-9._-]`)
)

func bibKey(id string) string { return nonAlnum.ReplaceAllString(strings.ToLower(id), "_") }

func Draft(in Input) Output {
	rep := in.Report
	out := Output{FigurePaths: map[string]string{}}

	idKey := map[string]string{} // lower-cased source id -> bib key
	taken := map[string]bool{}
	var bib strings.Builder
	for _, s := range in.Sources {
		lid := strings.ToLower(s.ID)
		if idKey[lid] != "" {
			continue
		}
		k := bibKey(s.ID)
		for i := 2; taken[k]; i++ {
			k = fmt.Sprintf("%s_%d", bibKey(s.ID), i)
		}
		taken[k] = true
		idKey[lid] = k
		title := s.Title
		if title == "" {
			title = s.ID
		}
		fmt.Fprintf(&bib, "@misc{%s,\n  title={%s},\n", k, Escape(title))
		v := s.ID
		if i := strings.Index(v, ":"); i >= 0 {
			v = v[i+1:]
		}
		switch {
		case strings.HasPrefix(s.ID, "doi:"):
			fmt.Fprintf(&bib, "  doi={%s},\n", Escape(v))
		case strings.HasPrefix(s.ID, "arxiv:"):
			fmt.Fprintf(&bib, "  eprint={%s},\n  archivePrefix={arXiv},\n", Escape(v))
		case strings.HasPrefix(s.ID, "pmid:"):
			fmt.Fprintf(&bib, "  note={PMID %s},\n", Escape(v))
		}
		bib.WriteString("}\n\n")
	}
	out.Bib = bib.String()

	var body strings.Builder
	tmpl := string(in.Template)
	if strings.Contains(tmpl, `\maketitle`) {
		body.WriteString("\\maketitle\n\n")
	}

	var paras []string
	if rep.HandIn != nil {
		for _, p := range strings.Split(strings.TrimSpace(rep.HandIn.Text), "\n\n") {
			if p = strings.TrimSpace(p); p != "" {
				paras = append(paras, p)
			}
		}
	}
	body.WriteString("\\begin{abstract}\n")
	if len(paras) > 0 {
		body.WriteString(Markdown(paras[0], idKey) + "\n")
	} else {
		body.WriteString("% TODO: abstract\n")
	}
	body.WriteString("\\end{abstract}\n\n\\section{Introduction}\n")
	body.WriteString(Escape(rep.Question) + "\n% TODO: motivation\n\n")

	body.WriteString("\\section{Methods}\n")
	for _, n := range rep.Nodes {
		if n.Kind == "hypothesis" {
			fmt.Fprintf(&body, "\\paragraph{%s}\n%s\n\n", Escape(n.Label), Escape(n.Quote))
		}
	}
	if len(rep.Stages) > 0 {
		names := make([]string, len(rep.Stages))
		for i, s := range rep.Stages {
			names[i] = Escape(strings.ToUpper(s[:1]) + s[1:])
		}
		if len(names) == 1 {
			body.WriteString("This study ran the " + names[0] + " stage.\n")
		} else {
			body.WriteString("This study ran the " + strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1] + " stages.\n")
		}
	}
	body.WriteString("% TODO: methods\n\n")

	body.WriteString("\\section{Results}\n")
	// The first paragraph is the abstract; Results carries the rest.
	if len(paras) > 1 {
		body.WriteString(Markdown(strings.Join(paras[1:], "\n\n"), idKey) + "\n\n")
	}
	used := map[string]bool{}
	for _, f := range in.Figures {
		switch f.ContentType {
		case "image/png", "image/jpeg", "application/pdf":
		default:
			continue
		}
		name := badName.ReplaceAllString(path.Base(f.Name), "_")
		ext := path.Ext(name)
		stem := strings.TrimSuffix(name, ext)
		if strings.Trim(name, ".") == "" {
			stem, ext = "figure", map[string]string{"image/png": ".png", "image/jpeg": ".jpg", "application/pdf": ".pdf"}[f.ContentType]
			name = stem + ext
		}
		for i := 2; used[name]; i++ {
			name = fmt.Sprintf("%s-%d%s", stem, i, ext)
		}
		used[name] = true
		p := "figures/" + name
		out.FigurePaths[f.Key] = p
		fmt.Fprintf(&body, "\\begin{figure}[h]\n\\centering\n\\includegraphics[width=\\linewidth]{%s}\n\\caption{%s}\n\\end{figure}\n\n", p, Escape(f.Name))
	}

	adj := map[string][]string{}
	for _, e := range rep.Edges {
		adj[e.From] = append(adj[e.From], e.To)
		adj[e.To] = append(adj[e.To], e.From)
	}
	kind := map[string]report.Node{}
	for _, n := range rep.Nodes {
		kind[n.ID] = n
	}
	var items strings.Builder
	for _, n := range rep.Nodes {
		if n.Kind != "finding" {
			continue
		}
		cited := map[string]bool{}
		var cites []string
		add := func(id string) {
			if p := kind[id]; p.Kind == "paper" {
				if k := idKey[strings.ToLower(p.Label)]; k != "" && !cited[k] {
					cited[k] = true
					cites = append(cites, k)
				}
			}
		}
		for _, a := range adj[n.ID] {
			add(a)
			if kind[a].Kind == "hypothesis" {
				for _, b := range adj[a] {
					add(b)
				}
			}
		}
		line := "\\item " + Escape(n.Label)
		if n.Status != "" {
			line += " (" + Escape(n.Status) + ")"
		}
		if len(cites) > 0 {
			line += " \\cite{" + strings.Join(cites, ",") + "}"
		}
		items.WriteString(line + "\n")
	}
	if items.Len() > 0 {
		body.WriteString("\\begin{itemize}\n" + items.String() + "\\end{itemize}\n\n")
	}
	for _, n := range in.Notes {
		body.WriteString("% TODO: " + strings.ReplaceAll(n, "\n", " ") + "\n")
	}

	body.WriteString("\n\\section{Discussion}\n% TODO: discussion\n\n")
	if out.Bib != "" {
		// Lists every recorded source, cited in the text or not.
		body.WriteString("\\nocite{*}\n")
	}
	body.WriteString("\\bibliographystyle{plain}\n\\bibliography{references}\n")

	pre, _, _ := strings.Cut(tmpl, `\begin{document}`)
	out.MainTex = setTitle(pre, Escape(rep.Title)) + "\\begin{document}\n" + body.String() + "\\end{document}\n"
	return out
}

// setTitle replaces the preamble's \title{...} (brace-matched) or appends one.
func setTitle(pre, title string) string {
	i := strings.Index(pre, `\title{`)
	if i < 0 {
		if !strings.HasSuffix(pre, "\n") && pre != "" {
			pre += "\n"
		}
		return pre + `\title{` + title + "}\n"
	}
	depth, j := 0, i+len(`\title`)
	for ; j < len(pre); j++ {
		switch pre[j] {
		case '{':
			depth++
		case '}':
			depth--
		}
		if depth == 0 {
			break
		}
	}
	if j >= len(pre) {
		j = len(pre) - 1
	}
	return pre[:i] + `\title{` + title + "}" + pre[j+1:]
}
