package agent

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// A Grok run gets its own GROK_HOME (/tmp/lyk-grok-*) holding only the
// files below, so nothing of the person's ~/.grok loads and nothing a run
// leaves there reaches the next one.

const grokConfig = `[cli]
auto_update = false
[managed_mcps]
enabled = false
gateway_tools_enabled = false
[memory]
enabled = false
[memory_v2]
enabled = false
[subagents]
enabled = false
[relay]
enabled = false
[workflows]
enabled = false
[goal]
enabled = false
[features]
ask_user_question = false
campaigns = false
feedback = false
image_gen = false
session_search = false
telemetry = false
video_gen = false
web_fetch = false
[compat.claude]
agents = false
hooks = false
mcps = false
rules = false
skills = false
[compat.cursor]
agents = false
hooks = false
mcps = false
rules = false
skills = false
[compat.codex]
hooks = false
skills = false
`

// grokFiles are what every new home holds.
var grokFiles = map[string]string{
	"config.toml": grokConfig,
	// Keeps study content from being synced to Grok's servers. The switch
	// works only in this file.
	"requirements.toml": "[features]\nwriteback = false\n",
	// Plan mode would block file edits and no flag removes it.
	"hooks/lykeion.json": `{"hooks":{"PreToolUse":[{"matcher":"enter_plan_mode|SwitchMode","hooks":[{"type":"command","command":"echo Plan mode is off in Lykeion >&2; exit 2"}]}]}}` + "\n",
}

// grokNoWebHook refuses X search in a run that may not search the web. It is a
// tool apart: --disable-web-search, GROK_BACKEND_SEARCH, --disallowed-tools and
// a permission rule all leave it on over ACP (2.0.31, on a hosted model).
const grokNoWebHook = `{"hooks":{"PreToolUse":[{"matcher":"x_search|XSearch|web_search|WebSearch","hooks":[{"type":"command","command":"echo Web and X search are off in this run >&2; exit 2"}]}]}}` + "\n"

// prepareGrokHome makes a fresh home. Its name carries the daemon's pid for
// SweepRunHomes.
func prepareGrokHome(webSearch bool) (home string, err error) {
	dir, err := newRunHome(fmt.Sprintf("lyk-grok-%d-", os.Getpid()))
	if err != nil {
		return "", err
	}
	defer func() {
		if err != nil {
			removeRunHome(dir)
		}
	}()
	if err := os.Mkdir(filepath.Join(dir, "hooks"), 0o700); err != nil {
		return "", err
	}
	for name, text := range grokFiles {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			return "", err
		}
	}
	if !webSearch {
		if err := os.WriteFile(filepath.Join(dir, "hooks", "no-web.json"), []byte(grokNoWebHook), 0o600); err != nil {
			return "", err
		}
	}
	return dir, nil
}

// grokEnv points Grok at home and turns the same things off again: an
// environment variable beats a config file. An organisation's managed policy
// stays in force; the fence refuses any tool it adds.
func grokEnv(home string) []string {
	env := []string{"GROK_HOME=" + home, "GROK_DISABLE_AUTOUPDATER=1", "GROK_STORAGE_MODE=local", "GROK_WORKFLOWS=0"}
	off := []string{"MANAGED_MCPS_ENABLED", "MANAGED_MCP_GATEWAY_TOOLS_ENABLED", "MEMORY", "SUBAGENTS", "GOAL", "ACTIVE_AGENT_MESSAGES", "TELEMETRY_ENABLED", "TELEMETRY_TRACE_UPLOAD"}
	for _, vendor := range []string{"CLAUDE", "CURSOR", "CODEX"} {
		for _, kind := range []string{"SKILLS", "RULES", "AGENTS", "MCPS", "HOOKS", "SESSIONS"} {
			off = append(off, vendor+"_"+kind+"_ENABLED")
		}
	}
	for _, name := range off {
		env = append(env, "GROK_"+name+"=false")
	}
	return env
}

// grokSessionTrees are a run home's session store; session/load needs both.
var grokSessionTrees = []string{"sessions", "agent-host/sessions"}

// grokMaxDepth bounds the walk, which costs more the deeper it goes. Real
// session trees are about 4 folders deep.
const grokMaxDepth = 32

// grokMaxSessionBytes bounds one save across both session trees, and
// grokMaxSessionEntries bounds the folders and files, which take disk even
// when empty.
const (
	grokMaxSessionBytes   int64 = 64 << 20
	grokMaxSessionEntries       = 10000
)

type grokSessionBudget struct {
	limit   int64
	used    int64
	entries int
}

func (b *grokSessionBudget) tooLarge() error {
	if b.limit%(1<<20) == 0 {
		return fmt.Errorf("Grok's session exceeds the size limit of %d MiB; session not copied", b.limit>>20)
	}
	return fmt.Errorf("Grok's session exceeds the size limit of %d bytes; session not copied", b.limit)
}

func grokSessionCopier(src *os.Root, to string) fs.WalkDirFunc {
	return limitedGrokSessionCopier(src, to, &grokSessionBudget{limit: grokMaxSessionBytes})
}

// limitedGrokSessionCopier copies one entry of a walk over the session trees. Grok's
// temporary files (*.tmp) come and go, so one that is gone by then is skipped.
// Anything else gone fails the copy, which would hold only part of a session.
func limitedGrokSessionCopier(src *os.Root, to string, budget *grokSessionBudget) fs.WalkDirFunc {
	// A missing destination gives the same error, so ask the source.
	unlessGone := func(name string, err error) error {
		if strings.HasSuffix(name, ".tmp") && errors.Is(err, fs.ErrNotExist) {
			if _, now := src.Lstat(name); errors.Is(now, fs.ErrNotExist) {
				return nil
			}
		}
		return err
	}
	return func(name string, e fs.DirEntry, err error) error {
		if err != nil {
			return unlessGone(name, err)
		}
		budget.entries++
		if budget.entries > grokMaxSessionEntries {
			return fmt.Errorf("Grok's session has more than %d files and folders; session not copied", grokMaxSessionEntries)
		}
		switch {
		case strings.Count(name, "/") > grokMaxDepth:
			return fmt.Errorf("Grok's sessions are more than %d folders deep", grokMaxDepth)
		case e.Type()&fs.ModeSymlink != 0:
			return fmt.Errorf("Grok's %s is a link", name)
		case e.IsDir():
			return os.MkdirAll(filepath.Join(to, name), 0o700)
		case e.Type().IsRegular():
			return unlessGone(name, copyFromRootLimited(src, name, filepath.Join(to, name), budget))
		}
		return nil
	}
}

// copyGrokSessions copies the folders and regular files of the session trees.
// Sockets and other special files are left behind. A link fails the copy,
// and so does a tree too deep.
func copyGrokSessions(src *os.Root, to string) error {
	return copyGrokSessionsLimited(src, to, &grokSessionBudget{limit: grokMaxSessionBytes})
}

func copyGrokSessionsLimited(src *os.Root, to string, budget *grokSessionBudget) error {
	for _, tree := range grokSessionTrees {
		// The walk would follow a link at its own top or above it.
		found := true
		for _, dir := range []string{path.Dir(tree), tree} {
			fi, err := src.Lstat(dir)
			if errors.Is(err, fs.ErrNotExist) {
				found = false
				break
			}
			if err != nil {
				return err
			}
			if !fi.IsDir() {
				return fmt.Errorf("Grok's %s is not a folder", dir)
			}
		}
		if !found {
			continue
		}
		if err := os.MkdirAll(filepath.Join(to, path.Dir(tree)), 0o700); err != nil {
			return err
		}
		if err := fs.WalkDir(src.FS(), tree, limitedGrokSessionCopier(src, to, budget)); err != nil {
			return err
		}
	}
	return nil
}
