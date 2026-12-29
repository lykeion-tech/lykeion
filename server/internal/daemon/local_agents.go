package daemon

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"lykeion/server/internal/agentfile"
)

const (
	maxLocalAgents = 200 // what the server accepts
	// ponytail: a folder with more candidate files than this is listed in part.
	maxLocalAgentFiles = 2000
	maxListedText      = 300
)

// These sentences reach the person who asked.
var (
	errAgentGone   = errors.New("This agent is no longer there.")
	errAgentFolder = errors.New("This folder could not be read.")
)

type localAgentSummary struct {
	Key         string `json:"key"` // the root's position, then the path inside it
	Name        string `json:"name"`
	Description string `json:"description"`
	SourcePath  string `json:"source_path"`
	Error       string `json:"error,omitempty"`
}

func localAgentRoots(provider, home string, env func(string) string) ([]string, error) {
	in := func(parts ...string) string { return filepath.Join(append([]string{home}, parts...)...) }
	from := func(variable, folder string) string {
		if dir := strings.TrimSpace(env(variable)); dir != "" {
			return filepath.Join(dir, "agents")
		}
		return in(folder, "agents")
	}
	switch provider {
	case "claude":
		return []string{in(".claude", "agents")}, nil
	case "codex":
		return []string{from("CODEX_HOME", ".codex")}, nil
	case "opencode":
		return []string{in(".config", "opencode", "agents"), in(".config", "opencode", "agent")}, nil
	case "copilot":
		return []string{in(".copilot", "agents")}, nil
	case "kiro":
		return []string{in(".kiro", "agents")}, nil
	case "qwen":
		return []string{in(".qwen", "agents")}, nil
	case "kimi":
		return []string{from("KIMI_CODE_HOME", ".kimi-code"), in(".agents", "agents")}, nil
	case "antigravity":
		return []string{in(".gemini", "config", "agents")}, nil
	case "devin":
		return []string{in(".config", "devin", "agents")}, nil
	}
	return nil, errors.New("This provider's agents cannot be imported.")
}

func localAgentDepth(provider string) int {
	if provider == "antigravity" || provider == "devin" {
		return 1
	}
	return 4
}

// readPinnedFile reads a regular file through its folder's handle, which no
// link can lead out of.
func readPinnedFile(root *os.Root, name string, limit int64) ([]byte, error) {
	info, err := root.Stat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fs.ErrInvalid
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if info, err = f.Stat(); err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fs.ErrInvalid
	}
	return io.ReadAll(io.LimitReader(f, limit+1))
}

func listLocalAgents(provider, home string, env func(string) string) ([]localAgentSummary, error) {
	roots, err := localAgentRoots(provider, home, env)
	if err != nil {
		return nil, err
	}
	out := []localAgentSummary{}
	failed, left := false, maxLocalAgentFiles
	for i, dir := range roots {
		root, err := os.OpenRoot(dir)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			failed = true
			continue
		}
		var walk func(string, int)
		walk = func(rel string, depth int) {
			entries, err := fs.ReadDir(root.FS(), rel)
			failed = failed || err != nil
			for _, e := range entries {
				name := path.Join(rel, e.Name())
				if e.IsDir() {
					if depth < localAgentDepth(provider) {
						walk(name, depth+1)
					}
					continue
				}
				if !agentfile.Matches(provider, name) || !localSkillKey(name) || left == 0 || len(out) == maxLocalAgents {
					continue
				}
				left--
				a := localAgentSummary{Key: strconv.Itoa(i) + "/" + name, Name: e.Name(), SourcePath: skillSourcePath(home, filepath.Join(dir, filepath.FromSlash(name)))}
				info, err := root.Stat(name)
				if err == nil && !info.Mode().IsRegular() {
					continue
				}
				var data []byte
				if err == nil {
					data, err = readPinnedFile(root, name, agentfile.MaxBytes)
				}
				if err != nil {
					a.Error = "This file could not be read."
					if e.Type()&fs.ModeSymlink != 0 {
						a.Error = "This file is a link out of this folder."
					}
					out = append(out, a)
					continue
				}
				file, err := agentfile.Read(provider, name, data)
				if errors.Is(err, agentfile.ErrNotAgent) {
					continue
				}
				if err != nil {
					a.Error = err.Error()
				} else {
					a.Name, a.Description = listed(file.Name), listed(file.Description)
				}
				out = append(out, a)
			}
		}
		walk(".", 0)
		root.Close()
	}
	if failed && len(out) == 0 {
		return nil, errAgentFolder
	}
	slices.SortFunc(out, func(a, b localAgentSummary) int {
		if c := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); c != 0 {
			return c
		}
		return strings.Compare(a.Key, b.Key)
	})
	return out, nil
}

func listed(s string) string {
	if r := []rune(s); len(r) > maxListedText {
		return string(r[:maxListedText]) + "…"
	}
	return s
}

func loadLocalAgent(provider, home string, env func(string) string, key string) (agentfile.Agent, error) {
	roots, err := localAgentRoots(provider, home, env)
	if err != nil {
		return agentfile.Agent{}, err
	}
	position, name, _ := strings.Cut(key, "/")
	i, err := strconv.Atoi(position)
	if err != nil || i < 0 || i >= len(roots) || !localSkillKey(name) || strings.Count(name, "/") > localAgentDepth(provider) || !agentfile.Matches(provider, name) {
		return agentfile.Agent{}, errAgentGone
	}
	root, err := os.OpenRoot(roots[i])
	if err != nil {
		return agentfile.Agent{}, errAgentGone
	}
	defer root.Close()
	data, err := readPinnedFile(root, name, agentfile.MaxBytes)
	if err != nil {
		return agentfile.Agent{}, errAgentGone
	}
	a, err := agentfile.Read(provider, name, data)
	if err == nil && provider == "kiro" && a.PromptFile != "" {
		if prompt, ok := kiroPrompt(home, filepath.Dir(filepath.Join(roots[i], filepath.FromSlash(name))), a.PromptFile); ok {
			a.Instructions, a.PromptMissing = prompt, false
		}
	}
	return a, err
}

// kiroPrompt reads the text file an agent points at. Only text inside ~/.kiro
// is read: an agent file from elsewhere must not bring in private files.
func kiroPrompt(home, dir, uri string) (string, bool) {
	file := filepath.FromSlash(strings.TrimPrefix(uri, "file://"))
	if rest, ok := strings.CutPrefix(file, "~"+string(filepath.Separator)); ok {
		file = filepath.Join(home, rest)
	} else if !filepath.IsAbs(file) {
		file = filepath.Join(dir, file)
	}
	kiro := filepath.Join(home, ".kiro")
	rel, err := filepath.Rel(kiro, file)
	if err != nil || !filepath.IsLocal(rel) || !slices.Contains([]string{".md", ".txt"}, strings.ToLower(filepath.Ext(rel))) {
		return "", false
	}
	root, err := os.OpenRoot(kiro)
	if err != nil {
		return "", false
	}
	defer root.Close()
	data, err := readPinnedFile(root, rel, agentfile.MaxBytes)
	prompt := strings.TrimSpace(string(data))
	if err != nil || prompt == "" || len(prompt) > agentfile.MaxInstructions || !utf8.ValidString(prompt) || strings.ContainsRune(prompt, 0) {
		return "", false
	}
	return prompt, true
}
