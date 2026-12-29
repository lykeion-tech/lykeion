package share

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"
)

// skillLoad marks the text Claude records when it loads a skill: the skill's
// folder on the runner, then the skill's full instructions.
const skillLoad = "Base directory for this skill:"

// IsSkillLoad reports whether a text entry is a loaded skill's instructions
// rather than the agent's own writing.
func IsSkillLoad(text string) bool {
	return strings.HasPrefix(strings.TrimSpace(text), skillLoad)
}

var (
	// An absolute path: starts at the text's start or after a character that
	// cannot be part of a path, so URLs ("https://…") and relative paths stay.
	absolutePath = regexp.MustCompile("(^|[\\s\"'`(\\[{<=,;|])(/(?:[^/\\s\"'`)\\]}>,;|]+/)*[^/\\s\"'`)\\]}>,;|]+/?)")
	// Runner scratch roots: macOS per-user temp, the daemon's workspaces root,
	// and the usual Unix and Windows temp and home folders.
	runnerRoot = regexp.MustCompile(`^/(?:private/)?(?:var/folders/|tmp/|var/tmp/)|^/[^/]*lykeion-[^/]*workspaces/|^/(?:Users|home|root)/|^[A-Za-z]:[\\/]`)
	// The run folder inside the daemon's workspaces root: "<run id>-<attempt>".
	runFolder = regexp.MustCompile(`^[0-9a-fA-F-]{36}-\d+$`)
)

// RedactHostPaths replaces absolute runner paths in s. A path inside a run
// folder under the daemon's workspaces root keeps the part relative to that
// folder; any other runner path becomes "[local path]".
func RedactHostPaths(s string) string {
	return absolutePath.ReplaceAllStringFunc(s, func(m string) string {
		parts := absolutePath.FindStringSubmatch(m)
		prefix, path := parts[1], parts[2]
		trimmed := strings.TrimRight(path, ".:")
		tail := path[len(trimmed):]
		path = trimmed
		if !runnerRoot.MatchString(path) && !strings.Contains(path, "-workspaces/") && !strings.Contains(path, "lykeion-") {
			return m
		}
		if i := strings.Index(path, "-workspaces/"); i >= 0 {
			rest := path[i+len("-workspaces/"):]
			if slash := strings.Index(rest, "/"); slash >= 0 && runFolder.MatchString(rest[:slash]) {
				if rel := rest[slash+1:]; rel != "" {
					return prefix + rel + tail
				}
			}
		}
		return prefix + "[local path]" + tail
	})
}

type snapshotEntry struct {
	Type   string   `json:"type"`
	Text   string   `json:"text,omitempty"`
	Titles []string `json:"titles,omitempty"`
}

// RedactSnapshot removes from a stored share snapshot what outside readers
// should not see: text entries that are a loaded skill's instructions, and
// absolute runner paths in any text. It is applied when a snapshot is served,
// so shares stored before the fix are cleaned too. A snapshot it cannot parse
// is returned unchanged only if it holds neither; otherwise an error.
func RedactSnapshot(raw []byte) ([]byte, error) {
	var snap map[string]json.RawMessage
	if err := json.Unmarshal(raw, &snap); err != nil {
		return nil, err
	}
	changed := false
	if runsRaw, ok := snap["runs"]; ok {
		var runs []map[string]json.RawMessage
		if err := json.Unmarshal(runsRaw, &runs); err != nil {
			return nil, err
		}
		for _, run := range runs {
			if entriesRaw, ok := run["entries"]; ok {
				var entries []snapshotEntry
				if err := json.Unmarshal(entriesRaw, &entries); err != nil {
					return nil, err
				}
				kept := make([]snapshotEntry, 0, len(entries))
				for _, e := range entries {
					if e.Type == "text" && IsSkillLoad(e.Text) {
						changed = true
						continue
					}
					if t := RedactHostPaths(e.Text); t != e.Text {
						e.Text, changed = t, true
					}
					for i, title := range e.Titles {
						if t := RedactHostPaths(title); t != title {
							e.Titles[i], changed = t, true
						}
					}
					kept = append(kept, e)
				}
				b, err := marshal(kept)
				if err != nil {
					return nil, err
				}
				run["entries"] = b
			}
			for _, field := range []string{"finding", "agent"} {
				if err := redactField(run, field, &changed); err != nil {
					return nil, err
				}
			}
			if sourcesRaw, ok := run["sources"]; ok {
				var sources []map[string]json.RawMessage
				if err := json.Unmarshal(sourcesRaw, &sources); err != nil {
					return nil, err
				}
				for _, src := range sources {
					if err := redactField(src, "title", &changed); err != nil {
						return nil, err
					}
				}
				b, err := marshal(sources)
				if err != nil {
					return nil, err
				}
				run["sources"] = b
			}
		}
		b, err := marshal(runs)
		if err != nil {
			return nil, err
		}
		snap["runs"] = b
	}
	if msgsRaw, ok := snap["messages"]; ok {
		var msgs []map[string]json.RawMessage
		if err := json.Unmarshal(msgsRaw, &msgs); err != nil {
			return nil, err
		}
		for _, m := range msgs {
			if err := redactField(m, "body", &changed); err != nil {
				return nil, err
			}
		}
		b, err := marshal(msgs)
		if err != nil {
			return nil, err
		}
		snap["messages"] = b
	}
	if err := redactField(snap, "title", &changed); err != nil {
		return nil, err
	}
	if !changed {
		return raw, nil
	}
	return marshal(snap)
}

func redactField(obj map[string]json.RawMessage, field string, changed *bool) error {
	raw, ok := obj[field]
	if !ok || string(raw) == "null" {
		return nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return err
	}
	t := RedactHostPaths(s)
	if t == s {
		return nil
	}
	b, err := marshal(t)
	if err != nil {
		return err
	}
	obj[field] = b
	*changed = true
	return nil
}

// marshal encodes without HTML-escaping, as the snapshot was stored.
func marshal(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}
