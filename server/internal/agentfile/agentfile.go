// Package agentfile reads the agent files other providers keep on a person's
// computer. Such a file can hold keys, so nothing here returns a value the form
// does not need, and errors never repeat what the file says.
package agentfile

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/pelletier/go-toml/v2"
	"go.yaml.in/yaml/v3"

	"lykeion/server/pkg/agent"
)

const (
	MaxBytes        = 256 << 10
	MaxInstructions = 64 << 10
)

// Agent is what one file says, as the Create Agent form needs it.
type Agent struct {
	Name          string   `json:"name"`
	Description   string   `json:"description"`
	Instructions  string   `json:"instructions"`
	Model         string   `json:"model"` // empty when the file names none
	Skills        []string `json:"skills"`
	Connectors    []string `json:"connectors"`     // names of its MCP servers
	LeftOut       []string `json:"left_out"`       // names of the fields not brought over
	PromptMissing bool     `json:"prompt_missing"` // the prompt is in another file
	PromptFile    string   `json:"-"`              // that file, for a reader on the same computer
}

// ErrNotAgent marks a readable file that describes no agent, such as a README.
var ErrNotAgent = errors.New("This file has no agent details.")

// format is how a provider names the fields the form uses.
type format struct {
	endings []string // the longest first
	folder  []string // file names that hold an agent inside its own folder
	prompt  string   // "" when the prompt is the Markdown body
	mcp     string
	skills  string
}

var formats = map[string]format{
	"claude":      {endings: []string{".md"}, mcp: "mcpServers", skills: "skills"},
	"codex":       {endings: []string{".toml"}, prompt: "developer_instructions", mcp: "mcp_servers", skills: "skills"},
	"opencode":    {endings: []string{".md"}},
	"copilot":     {endings: []string{".agent.md"}, mcp: "mcp-servers"},
	"kiro":        {endings: []string{".json", ".md"}, prompt: "prompt", mcp: "mcpServers", skills: "resources"},
	"qwen":        {endings: []string{".md"}},
	"kimi":        {endings: []string{".md"}},
	"antigravity": {endings: []string{".md"}, folder: []string{"agent.md"}, mcp: "mcpServers", skills: "skills"},
	"devin":       {endings: []string{".md"}, folder: []string{"AGENT.md", "AGENTS.md", "agent.md", "agents.md"}},
}

// Providers lists the providers whose files can be read, in registry order.
func Providers() []string {
	var keys []string
	for _, p := range agent.Providers {
		if _, ok := formats[p.Key]; ok {
			keys = append(keys, p.Key)
		}
	}
	return keys
}

func ending(f format, filename string) string {
	for _, end := range f.endings {
		if len(filename) > len(end) && strings.EqualFold(filename[len(filename)-len(end):], end) {
			return end
		}
	}
	return ""
}

// Matches reports whether a provider would load a file at this slash-separated
// path inside its agents folder.
func Matches(provider, filename string) bool {
	f, ok := formats[provider]
	if !ok || ending(f, filename) == "" {
		return false
	}
	if f.folder == nil || !strings.Contains(filename, "/") {
		return true
	}
	return strings.Count(filename, "/") == 1 && slices.Contains(f.folder, path.Base(filename))
}

// Read turns a file into an Agent. filename is a name, or a path inside the
// provider's agents folder.
func Read(provider, filename string, data []byte) (Agent, error) {
	f, ok := formats[provider]
	if !ok {
		return Agent{}, errors.New("This provider is not supported.")
	}
	end := ending(f, filename)
	if end == "" {
		p, _ := agent.ProviderByKey(provider)
		return Agent{}, fmt.Errorf("This is not a %s agent file.", p.Name)
	}
	if len(data) > MaxBytes {
		return Agent{}, errors.New("This file is larger than 256 KB.")
	}
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return Agent{}, errors.New("This file is not plain text.")
	}
	data = bytes.ReplaceAll(bytes.TrimPrefix(data, []byte("\ufeff")), []byte("\r\n"), []byte("\n"))

	var fields map[string]any
	var prompt string
	var err error
	switch end {
	case ".toml":
		fields, err = readTOML(data)
	case ".json":
		fields, err = readJSON(data)
	default:
		fields, prompt, err = readMarkdown(data)
	}
	if err != nil {
		return Agent{}, err
	}
	if end == ".toml" || end == ".json" {
		if fields["name"] == nil && fields["description"] == nil && fields[f.prompt] == nil {
			return Agent{}, ErrNotAgent
		}
		prompt = text(fields[f.prompt])
	}

	a := Agent{Name: strings.TrimSpace(text(fields["name"])), Description: strings.TrimSpace(text(fields["description"])), Model: model(provider, text(fields["model"]))}
	if a.Name == "" {
		a.Name = path.Base(filename)[:len(path.Base(filename))-len(end)]
		if strings.Contains(filename, "/") && slices.Contains(f.folder, path.Base(filename)) {
			a.Name = path.Base(path.Dir(filename))
		}
	}
	if provider == "kiro" && strings.HasPrefix(prompt, "file://") {
		a.PromptFile, a.PromptMissing, prompt = prompt, true, ""
	}
	a.Instructions = strings.TrimSpace(prompt)
	// An escape can write what the check above refuses.
	if strings.ContainsRune(a.Name+a.Description+a.Instructions+a.Model, 0) {
		return Agent{}, errors.New("This file is not plain text.")
	}
	if len(a.Instructions) > MaxInstructions {
		return Agent{}, errors.New("This agent's instructions are longer than 64 KB.")
	}

	var whole bool
	taken := []string{"name", "description", "model"}
	if end == ".toml" || end == ".json" {
		taken = append(taken, f.prompt)
	}
	if a.Connectors, whole = names(serverNames(fields[f.mcp])); whole && f.mcp != "" {
		taken = append(taken, f.mcp)
	}
	if a.Skills, whole = names(skillNames(provider, fields[f.skills])); whole && f.skills != "" {
		taken = append(taken, f.skills)
	}
	a.LeftOut = []string{}
	other := false
	for key := range fields {
		if slices.Contains(taken, key) {
			continue
		}
		if plainName.MatchString(key) {
			a.LeftOut = append(a.LeftOut, key)
		} else {
			other = true
		}
	}
	slices.Sort(a.LeftOut)
	if other {
		a.LeftOut = append(a.LeftOut, "other fields")
	}
	if provider == "kimi" && strings.Contains(a.Instructions, "${") {
		a.LeftOut = append(a.LeftOut, "${…} placeholders")
	}
	return a, nil
}

func model(provider, name string) string {
	name = strings.TrimSpace(name)
	switch provider {
	case "opencode": // provider/model#variant
		name, _, _ = strings.Cut(name, "#")
	case "qwen": // authType:model
		if _, after, ok := strings.Cut(name, ":"); ok {
			name = after
		}
	}
	if name == "inherit" || name == "default" {
		return ""
	}
	return name
}

func text(v any) string {
	switch v := v.(type) {
	case nil, map[string]any, map[any]any, []any:
		return ""
	case string:
		return v
	default:
		return fmt.Sprint(v)
	}
}

var plainName = regexp.MustCompile(`^[\pL\pN_][\pL\pN ._@/-]{0,99}$`)

// names keeps what can be shown as a name, and whether that was everything.
func names(all []string, whole bool) ([]string, bool) {
	kept := []string{}
	for _, n := range all {
		if !plainName.MatchString(n) {
			whole = false
		} else if !slices.Contains(kept, n) {
			kept = append(kept, n)
		}
	}
	return kept, whole
}

// serverNames reads a map of servers, or a list whose entries are a name, a
// map with one server, or a server with its name inside.
func serverNames(v any) ([]string, bool) {
	var found []string
	whole := true
	keys := func(m map[string]any) {
		for k := range m {
			found = append(found, k)
		}
		slices.Sort(found)
	}
	switch v := v.(type) {
	case nil:
	case map[string]any:
		keys(v)
	case []any:
		for _, entry := range v {
			switch entry := entry.(type) {
			case string:
				// A command line is no name, and can hold a key.
				if strings.ContainsAny(entry, " \t") {
					whole = false
				} else {
					found = append(found, entry)
				}
			case map[string]any:
				if name, ok := entry["name"].(string); ok {
					found = append(found, name)
				} else if len(entry) == 1 {
					for k := range entry {
						found = append(found, k)
					}
				} else {
					whole = false
				}
			default:
				whole = false
			}
		}
	default:
		whole = false
	}
	return found, whole
}

func skillNames(provider string, v any) ([]string, bool) {
	if table, ok := v.(map[string]any); ok && provider == "codex" {
		rows, _ := table["config"].([]any)
		var found []string
		for _, row := range rows {
			row, _ := row.(map[string]any)
			if on, set := row["enabled"].(bool); !set || on {
				found = append(found, skillName(text(row["path"])))
			}
		}
		return found, len(table) == 1
	}
	if list, ok := v.(string); ok {
		var found []string
		for _, name := range strings.Split(list, ",") {
			if name = strings.TrimSpace(name); name != "" {
				found = append(found, skillName(name))
			}
		}
		return found, true
	}
	var found []string
	list, ok := v.([]any)
	whole := ok || v == nil
	for _, entry := range list {
		name, ok := entry.(string)
		if provider == "kiro" && ok {
			name, ok = strings.CutPrefix(name, "skill://")
		}
		if !ok {
			whole = false
			continue
		}
		found = append(found, skillName(name))
	}
	return found, whole
}

// skillName is the folder that holds SKILL.md, however the file points at it.
func skillName(p string) string {
	p = strings.TrimSuffix(strings.ReplaceAll(p, `\`, "/"), "/")
	if strings.EqualFold(path.Base(p), "SKILL.md") {
		p = path.Dir(p)
	}
	return path.Base(p)
}

func unreadable(line int) error {
	if line < 1 {
		return errors.New("This file could not be read.")
	}
	return fmt.Errorf("This file could not be read (line %d).", line)
}

func readTOML(data []byte) (map[string]any, error) {
	fields := map[string]any{}
	if err := toml.Unmarshal(data, &fields); err != nil {
		var at *toml.DecodeError
		if errors.As(err, &at) {
			line, _ := at.Position()
			return nil, unreadable(line)
		}
		return nil, unreadable(0)
	}
	return fields, nil
}

func readJSON(data []byte) (map[string]any, error) {
	var fields map[string]any
	if err := json.Unmarshal(data, &fields); err != nil {
		var at *json.SyntaxError
		if errors.As(err, &at) {
			return nil, unreadable(1 + bytes.Count(data[:min(int(at.Offset), len(data))], []byte("\n")))
		}
		return nil, unreadable(0)
	}
	return fields, nil
}

var yamlLine = regexp.MustCompile(`line (\d+)`)

func readMarkdown(data []byte) (map[string]any, string, error) {
	rest, ok := strings.CutPrefix(string(data), "---\n")
	if !ok {
		return nil, "", ErrNotAgent
	}
	head, body, ok := strings.Cut("\n"+rest+"\n", "\n---\n")
	if !ok {
		return nil, "", unreadable(0)
	}
	head = strings.TrimPrefix(head, "\n")
	var fields map[string]any
	err := yaml.Unmarshal([]byte(head), &fields)
	if err != nil {
		// Providers accept plain text YAML would refuse, such as a description
		// with a colon in it.
		var again map[string]any
		if yaml.Unmarshal([]byte(quoteText(head)), &again) == nil {
			fields, err = again, nil
		}
	}
	if err != nil {
		line := 0
		if at := yamlLine.FindStringSubmatch(err.Error()); at != nil {
			line, _ = strconv.Atoi(at[1])
			line++ // the opening ---
		}
		return nil, "", unreadable(line)
	}
	if len(fields) == 0 {
		return nil, "", ErrNotAgent
	}
	return fields, body, nil
}

var plainText = regexp.MustCompile(`(?m)^([A-Za-z_-]+):[ \t]+([^\s"'\[{|>&*!].*)$`)

func quoteText(head string) string {
	return plainText.ReplaceAllStringFunc(head, func(line string) string {
		m := plainText.FindStringSubmatch(line)
		return m[1] + ": '" + strings.ReplaceAll(strings.TrimRight(m[2], " \t"), "'", "''") + "'"
	})
}
