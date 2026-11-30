package paperdraft

import (
	"regexp"
	"strings"
)

// inline matches, in order: **bold**, [text](url), and a source id such as doi:10.1/x.
var inline = regexp.MustCompile(`\*\*(.+?)\*\*|\[([^\]]+)\]\(([^)\s]+)\)|\b((?:doi|arxiv|pmid):[^\s,;()]+[^\s,;().])`)

var bullet = regexp.MustCompile(`^( *)[-*] +(.*)$`)

// Markdown converts the Markdown subset agents write in hand-ins (paragraphs,
// headings, "-" lists nested by two spaces, **bold**, links) to LaTeX. Text is
// escaped; a source id found in keys (lower-cased id -> bib key) becomes a
// citation. In author-year styles the prose already names authors and year,
// so an id alone in parentheses is dropped and the reference list carries it.
func Markdown(text string, keys map[string]string, authorYear bool) string {
	var b strings.Builder
	depth := 0
	closeLists := func(to int) {
		for ; depth > to; depth-- {
			b.WriteString("\\end{itemize}\n")
		}
	}
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		if m := bullet.FindStringSubmatch(line); m != nil {
			level := len(m[1])/2 + 1
			for ; depth < level; depth++ {
				b.WriteString("\\begin{itemize}\n")
			}
			closeLists(level)
			b.WriteString("\\item " + inlineLatex(m[2], keys, authorYear) + "\n")
			continue
		}
		closeLists(0)
		trimmed := strings.TrimSpace(line)
		switch {
		case trimmed == "":
			b.WriteString("\n")
		case strings.HasPrefix(trimmed, "#"):
			b.WriteString("\\paragraph{" + inlineLatex(strings.TrimSpace(strings.TrimLeft(trimmed, "#")), keys, authorYear) + "}\n")
		default:
			b.WriteString(inlineLatex(trimmed, keys, authorYear) + "\n")
		}
	}
	closeLists(0)
	return strings.TrimSpace(b.String())
}

func inlineLatex(s string, keys map[string]string, authorYear bool) string {
	var b strings.Builder
	last := 0
	for _, m := range inline.FindAllStringSubmatchIndex(s, -1) {
		if m[0] < last {
			continue
		}
		gap := s[last:m[0]]
		end := m[1]
		dropped := false
		if m[8] >= 0 && keys[strings.ToLower(s[m[8]:m[9]])] != "" &&
			strings.HasSuffix(gap, "(") && end < len(s) && s[end] == ')' {
			gap, end = strings.TrimRight(strings.TrimSuffix(gap, "("), " "), end+1
			if !authorYear {
				gap += " "
			} else {
				dropped = true
			}
		}
		b.WriteString(Escape(gap))
		switch {
		case m[2] >= 0:
			b.WriteString(`\textbf{` + inlineLatex(s[m[2]:m[3]], keys, authorYear) + "}")
		case m[4] >= 0:
			b.WriteString(`\href{` + escapeURL(s[m[6]:m[7]]) + "}{" + Escape(s[m[4]:m[5]]) + "}")
		default:
			id := s[m[8]:m[9]]
			if k := keys[strings.ToLower(id)]; dropped {
				// The parenthesised id is dropped; \nocite{*} lists the source.
			} else if k != "" && authorYear {
				b.WriteString(`\citep{` + k + "}")
			} else if k != "" {
				b.WriteString(`\cite{` + k + "}")
			} else {
				b.WriteString(Escape(id))
			}
		}
		last = end
	}
	b.WriteString(Escape(s[last:]))
	return b.String()
}

// escapeURL escapes only what \href needs; underscores and tildes stay literal.
func escapeURL(u string) string {
	return strings.NewReplacer(`\`, "", "%", `\%`, "#", `\#`, "{", "", "}", "").Replace(u)
}
