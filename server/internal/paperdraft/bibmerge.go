package paperdraft

import (
	"fmt"
	"regexp"
	"strings"
)

var (
	bibStart = regexp.MustCompile(`(?m)^@\w+\{([^,\s]+),`)
	idPrefix = regexp.MustCompile(`^(doi|arxiv|pmid):`)
)

// MergeBib appends the entries an existing references.bib does not already
// hold. An entry is known when a file entry has its key and mentions its
// source; a key held by a different source is re-keyed with a "_N" suffix.
// It returns the new file text and the key each lower-cased id ended up with.
func MergeBib(existing string, entries []BibEntry) (string, map[string]string) {
	type have struct{ key, text string }
	var haves []have
	locs := bibStart.FindAllStringSubmatchIndex(existing, -1)
	taken := map[string]bool{}
	for i, l := range locs {
		end := len(existing)
		if i+1 < len(locs) {
			end = locs[i+1][0]
		}
		haves = append(haves, have{existing[l[2]:l[3]], strings.ToLower(existing[l[0]:end])})
		taken[strings.ToLower(existing[l[2]:l[3]])] = true
	}
	out := existing
	keys := map[string]string{}
	for _, e := range entries {
		src := strings.ToLower(idPrefix.ReplaceAllString(strings.ToLower(e.ID), ""))
		lid := strings.ToLower(e.ID)
		found := ""
		for _, h := range haves {
			if (h.key == e.Key || strings.HasPrefix(h.key, e.Key+"_")) && strings.Contains(h.text, src) {
				found = h.key
				break
			}
		}
		if found != "" {
			keys[lid] = found
			continue
		}
		key, text := e.Key, e.Text
		for i := 2; taken[strings.ToLower(key)]; i++ {
			key = fmt.Sprintf("%s_%d", e.Key, i)
		}
		if key != e.Key {
			text = strings.Replace(text, "{"+e.Key+",", "{"+key+",", 1)
		}
		taken[strings.ToLower(key)] = true
		keys[lid] = key
		if out != "" && !strings.HasSuffix(out, "\n\n") {
			out = strings.TrimRight(out, "\n") + "\n\n"
		}
		out += text
	}
	return out, keys
}
