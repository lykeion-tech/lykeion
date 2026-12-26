package share

import (
	"encoding/json"
	"regexp"
	"strings"
)

// A port of apps/dashboard/src/features/runs/tool-step-title.ts. Keep the two
// in step: the parity fixture in handler/testdata/share-transcript.json pins
// them together.

var (
	shellToken   = regexp.MustCompile(`"(?:\\.|[^"\\])*"|'[^']*'|&&|[^\s]+`)
	assignment   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)
	shellCFlag   = regexp.MustCompile(`^-[a-z]*c[a-z]*$`)
	versionTail  = regexp.MustCompile(`\d+(?:\.\d+)*$`)
	mcpAddress   = regexp.MustCompile(`^mcp(?:__|\.)[^.]+?(?:__|\.)`)
	notebookCell = regexp.MustCompile(`(?i)^execute_([a-z][a-z0-9+_-]*)_cell$`)
	shellTool    = regexp.MustCompile(`(?i)^(bash|shell|run_command|exec_command|command_execution)$`)
	readTool     = regexp.MustCompile(`(?i)^(read|read_file|view_file|read_file_tool)$`)
	editTool     = regexp.MustCompile(`(?i)^(edit|edit_file|multiedit|notebookedit|replace_file_content|apply_patch)$`)
	writeTool    = regexp.MustCompile(`(?i)^(write|write_file|write_to_file)$`)
	searchFiles  = regexp.MustCompile(`(?i)^(grep|glob|find|grep_search|find_by_name)$`)
	searchInfo   = regexp.MustCompile(`(?i)^(search|web_search|search_query)$`)
	fetchTool    = regexp.MustCompile(`(?i)^(fetch|webfetch|open_url|browse_page)$`)
)

var shellNames = map[string]string{
	"rg": "Search files", "grep": "Search files", "find": "Find files", "ls": "List files",
	"cat": "Read a file", "head": "Read file contents", "tail": "Read file contents",
	"python": "Run a Python script", "Rscript": "Run an R script", "node": "Run a JavaScript script",
	"pytest": "Run tests", "go": "Run a Go command", "git": "Inspect or update repository",
	"curl": "Request remote data", "wget": "Download remote data", "pwd": "Show working directory",
	"mkdir": "Create a directory", "cp": "Copy files", "mv": "Move files", "rm": "Remove files",
}

var notebookLanguages = map[string]string{
	"python": "a Python", "r": "an R", "shell": "a shell", "sql": "an SQL", "julia": "a Julia", "javascript": "a JavaScript",
}

func text(v any) string { s, _ := v.(string); return s }

// record reads an object, or JSON text holding one.
func record(v any) map[string]any {
	if s, ok := v.(string); ok {
		var parsed any
		if json.Unmarshal([]byte(s), &parsed) != nil {
			return map[string]any{}
		}
		return record(parsed)
	}
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return map[string]any{}
}

func unquote(s string) string {
	if len(s) >= 2 && (s[0] == '"' || s[0] == '\'') && s[len(s)-1] == s[0] {
		return s[1 : len(s)-1]
	}
	return s
}

// shellTitle classifies a command. No token is ever returned.
func shellTitle(command string) string {
	tokens := shellToken.FindAllString(command, -1)
	for len(tokens) > 0 {
		executable := unquote(tokens[0])
		tokens = tokens[1:]
		executable = executable[strings.LastIndex(executable, "/")+1:]
		if executable == "env" || assignment.MatchString(executable) {
			continue
		}
		if executable == "cd" {
			next := -1
			for i, t := range tokens {
				if t == "&&" {
					next = i
					break
				}
			}
			if next < 0 {
				return "Change working directory"
			}
			tokens = tokens[next+1:]
			continue
		}
		switch executable {
		case "bash", "sh", "zsh", "fish":
			for i, t := range tokens {
				if shellCFlag.MatchString(t) {
					if i+1 < len(tokens) {
						return shellTitle(unquote(tokens[i+1]))
					}
					break
				}
			}
			return "Run a shell command"
		}
		executable = versionTail.ReplaceAllString(executable, "")
		if executable == "lyk" {
			var subject, verb string
			if len(tokens) > 0 {
				subject = tokens[0]
			}
			if len(tokens) > 1 {
				verb = tokens[1]
			}
			object := map[string]string{"record": "research record", "output": "run output", "run": "research run"}[subject]
			if object == "" {
				return "Use the Lykeion CLI"
			}
			switch verb {
			case "put":
				return "Save a " + object
			case "get":
				return "Read a " + object
			case "list":
				return "List " + object + "s"
			}
			if subject == "run" {
				return "Manage research runs"
			}
			return "Manage " + object + "s"
		}
		if name, ok := shellNames[executable]; ok {
			return name
		}
		return "Run a shell command"
	}
	return "Run a shell command"
}

// ToolStepTitle names a tool call generically, from its tool name and the
// shape of its input. It never returns any part of the input.
func ToolStepTitle(tool string, input map[string]any) string {
	name := mcpAddress.ReplaceAllString(strings.TrimSuffix(tool, "ToolCall"), "")
	if name == "call_tool" {
		name = mcpAddress.ReplaceAllString(text(input["tool"]), "")
		input = record(nullish(input["args"], input["arguments"]))
	}
	notebook := notebookCell.FindStringSubmatch(name)
	if notebook != nil || name == "run_code" {
		lang := text(input["language"])
		if notebook != nil {
			lang = notebook[1]
		}
		if article, ok := notebookLanguages[strings.ToLower(lang)]; ok {
			return "Run " + article + " notebook cell"
		}
		return "Run a notebook cell"
	}
	switch name {
	case "check_lean":
		return "Check a Lean file"
	case "check_statement":
		return "Check a Lean statement"
	case "check_proof":
		return "Check a Lean proof"
	}
	command := firstString(text(input["command"]), text(input["CommandLine"]), text(input["cmd"]))
	switch {
	case command != "" || shellTool.MatchString(name):
		return shellTitle(command)
	case readTool.MatchString(name):
		return "Read a file"
	case editTool.MatchString(name):
		return "Edit a file"
	case writeTool.MatchString(name):
		return "Write a file"
	case searchFiles.MatchString(name):
		return "Search files"
	case searchInfo.MatchString(name):
		return "Search for information"
	case fetchTool.MatchString(name):
		return "Read a web page"
	}
	return "Use research tool"
}

// nullish is JavaScript's a ?? b for decoded JSON.
func nullish(a, b any) any {
	if a == nil {
		return b
	}
	return a
}

// firstString is the first non-empty string value, as the dashboard's string().
func firstString(values ...any) string {
	for _, v := range values {
		if s, ok := v.(string); ok && s != "" {
			return s
		}
	}
	return ""
}
