package agent

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// CLIPaths are the person's own CLI files a run may change.
type CLIPaths struct {
	// ManagedSkills limits Coresearch customizations to this chat skill folder.
	// Discovery probes leave it empty.
	ManagedSkills string
	// Scratch identifies the temporary discovery folder for a sandbox factory.
	Scratch string
	// ConfigHome identifies the account store behind these state grants.
	ConfigHome string
	// MCPConfig is the private, read-only Claude configuration file.
	MCPConfig string
	// RunHome is a Hermes or Grok run's own home (/tmp/lyk-hermes-* or
	// lyk-grok-*), writable.
	RunHome   string
	Write     []string
	WriteData []string
	// WriteFiles permits creation and replacement of these exact filenames.
	WriteFiles []string
	// LockDirs are exact lock folders the CLI creates and removes.
	LockDirs []string
	// WriteSQLite permits numeric-version SQLite stores and their side files.
	WriteSQLite []string
	Blocked     []string
	// Hidden are the person's own CLI files a study run may not read.
	Hidden []string
	// OtherSignIn are other CLIs' sign-in files and folders, unreadable to
	// every run of this one, Coresearch chats included.
	OtherSignIn []string
	Keychain    bool
	// ClosedRoot is the person's ~/.grok in a Grok run, unreadable but for
	// Programs, whatever appears there later.
	ClosedRoot string
	// Programs are the folders in ClosedRoot the run may read.
	Programs []string
}

// ClaudeProjectDir encodes a working folder as Claude's project store name.
func ClaudeProjectDir(home, cwd string) string {
	return filepath.Join(home, "projects", strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			return r
		}
		return '-'
	}, cwd))
}

// personalCodexFiles are the Codex home entries a study run may not read,
// besides the memories stores.
var personalCodexFiles = []string{"AGENTS.md", "AGENTS.override.md", "plugins", "skills", "rules", "hooks", "agents", "history.jsonl", "archived_sessions", "prompts", "transcription-history.jsonl"}

// personalClaudeFiles are the Claude home entries a study run may not read.
// Project memories are not among them: Claude loads only the run folder's
// own, and a person may keep thousands, more than a sandbox profile can list.
var personalClaudeFiles = []string{"CLAUDE.md", "rules", "plugins", "skills", "agents", "commands", "output-styles", "workflows", "routines", "history.jsonl"}

// SandboxPaths selects state paths without creating empty CLI state files.
func SandboxPaths(harness, home, runDir, resume, goos string) (CLIPaths, error) {
	p := CLIPaths{ConfigHome: home, Keychain: goos == "darwin"}
	if goos != "darwin" && goos != "linux" {
		return p, fmt.Errorf("no CLI sandbox paths on %s", goos)
	}
	if !filepath.IsAbs(home) || !filepath.IsAbs(runDir) {
		return p, fmt.Errorf("CLI paths must be absolute")
	}
	switch harness {
	case "claude":
		p.Write = []string{ClaudeProjectDir(home, runDir)}
		if resume != "" {
			if !sessionToken.MatchString(resume) {
				return p, fmt.Errorf("invalid resumed session")
			}
			matches, err := filepath.Glob(filepath.Join(home, "projects", "*", resume+".jsonl"))
			if err != nil {
				return p, err
			}
			if len(matches) == 0 {
				return p, fmt.Errorf("resumed Claude session not found")
			}
			fi, err := os.Lstat(matches[0])
			if err != nil {
				return p, err
			}
			if !fi.Mode().IsRegular() {
				return p, fmt.Errorf("resumed Claude transcript is not a regular file")
			}
			old := filepath.Dir(matches[0])
			if !slices.Contains(p.Write, old) {
				p.Write = append(p.Write, old)
			}
		}
		// A signed-out person has no sign-in file. The sandbox can't grant an
		// absent one, and the CLI must still run to report the sign-out.
		if credentials := filepath.Join(home, ".credentials.json"); goos == "linux" {
			if _, err := os.Lstat(credentials); err == nil {
				p.WriteData = []string{credentials}
			} else if !os.IsNotExist(err) {
				return p, err
			}
		}
		// Claude takes these lock folders before refreshing its sign-in, and
		// without them it keeps the expired token. The second is the legacy
		// lock beside the home, named after it.
		p.LockDirs = []string{filepath.Join(home, ".oauth_refresh.lock"), home + ".lock"}
		// The person's own instructions, customizations and prompt history
		// stay unreadable; the sign-in stays. As for Codex, only existing
		// entries are listed.
		for _, name := range personalClaudeFiles {
			if err := p.hide(filepath.Join(home, name)); err != nil {
				return p, err
			}
		}
	case "codex":
		if goos == "linux" {
			p.Write = []string{home}
			for _, name := range []string{"config.toml", "AGENTS.md", "hooks", "rules", "agents", "skills"} {
				p.Blocked = append(p.Blocked, filepath.Join(home, name))
			}
		} else {
			for _, name := range []string{"sessions", "cache", "tmp", ".tmp", "shell_snapshots", "thread-writer-locks"} {
				p.Write = append(p.Write, filepath.Join(home, name))
			}
			for _, name := range []string{"auth.json", "models_cache.json", "history.jsonl", "session_index.jsonl", "installation_id", ".sqlite-maintenance.lock", "version.json"} {
				p.WriteFiles = append(p.WriteFiles, filepath.Join(home, name))
			}
			p.WriteSQLite = []string{home}
		}
		// The person's own instructions, memories, history and customizations
		// stay unreadable: a run brings its own role, skills and tools. An
		// absent entry holds nothing personal, and the sandbox refuses absent
		// hidden paths beside writable state, so only existing ones are listed.
		entries, err := os.ReadDir(home)
		if err != nil && !os.IsNotExist(err) {
			return p, err
		}
		for _, e := range entries {
			// Codex opens its memories databases even with memories off, and
			// cannot resume a session without them, so they stay readable.
			memories := strings.HasPrefix(e.Name(), "memories") && !strings.Contains(e.Name(), ".sqlite")
			if !memories && !slices.Contains(personalCodexFiles, e.Name()) {
				continue
			}
			// Codex will not start when Seatbelt refuses to list its agents
			// folder, so on macOS the folder stays listable and what is in it
			// is hidden.
			// A link to a folder counts as the folder. If its contents can't
			// be listed they can't be hidden one by one either, and hiding
			// the folder whole would stop Codex, so the run doesn't start.
			if agents := filepath.Join(home, e.Name()); e.Name() == "agents" && goos == "darwin" {
				if e.Type()&os.ModeSymlink != 0 {
					// A link that can't be followed is left to hide below.
					agents, _ = filepath.EvalSymlinks(agents)
				}
				if fi, err := os.Stat(agents); err == nil && fi.IsDir() {
					inside, err := os.ReadDir(agents)
					if err != nil {
						return p, fmt.Errorf("cannot list the Codex agents folder to hide what is in it: %w", err)
					}
					for _, a := range inside {
						if err := p.hide(filepath.Join(agents, a.Name())); err != nil {
							return p, err
						}
					}
					continue
				}
			}
			if err := p.hide(filepath.Join(home, e.Name())); err != nil {
				return p, err
			}
		}
	default:
		// An ACP provider runs on the account's own config folder, as Claude
		// and Codex do, with narrow grants: its declared state folders that
		// exist, and its sign-in files so a refresh reaches the account.
		// Nothing else there can be created or changed, so a run can't plant
		// MCP servers or instructions the person's own CLI would load later.
		// The registry's personal paths stay unreadable.
		prov, ok := ProviderByKey(harness)
		if !ok || prov.Protocol != ProtocolACP {
			return p, fmt.Errorf("unsupported CLI %q", harness)
		}
		p.ConfigHome = filepath.Join(home, prov.ConfigDir)
		for _, rel := range prov.State {
			path := filepath.Join(home, rel)
			fi, err := os.Lstat(path)
			switch {
			case err == nil && fi.IsDir():
				p.Write = append(p.Write, path)
			case err == nil && fi.Mode().IsRegular() && strings.HasSuffix(rel, ".db"):
				// An existing SQLite database and its WAL files, written in
				// place only: a grant to create or unlink one would let a
				// run swap in a link, or plant a rollback journal, that the
				// person's own unsandboxed CLI then writes through. Only
				// regular files that exist now; never a journal.
				for _, side := range []string{"", "-wal", "-shm"} {
					if fi, err := os.Lstat(path + side); err == nil && fi.Mode().IsRegular() {
						p.WriteData = append(p.WriteData, path+side)
					}
				}
			case err != nil && !os.IsNotExist(err):
				return p, err
			}
		}
		// Hermes signs in from its active profile, which may be a folder
		// under its config folder; that profile's state is hidden too.
		signIn, hidden := p.ConfigHome, prov.Hidden
		if prov.Key == "hermes" {
			root, err := hermesProfileRoot(home)
			if err != nil {
				return p, err
			}
			signIn = root
			if root != p.ConfigHome {
				hidden = slices.Clone(hidden)
				for _, rel := range prov.Hidden {
					if after, ok := strings.CutPrefix(rel, prov.ConfigDir+"/"); ok {
						rel, _ := filepath.Rel(home, filepath.Join(root, after))
						hidden = append(hidden, rel)
					}
				}
			}
		}
		if prov.Key == "grok" {
			p.ClosedRoot, p.Programs = InHome(home, prov.ConfigDir), GrokPrograms(home)
		}
		for _, name := range prov.SignIn {
			file := filepath.Join(signIn, name)
			if slices.ContainsFunc(p.Write, func(dir string) bool { return strings.HasPrefix(file, dir+string(filepath.Separator)) }) {
				continue
			}
			fi, err := os.Lstat(file)
			switch {
			case err == nil && fi.Mode().IsRegular() && goos == "linux":
				// bubblewrap writes only an existing file, in place.
				p.WriteData = append(p.WriteData, file)
			case goos == "darwin" && (err == nil && fi.Mode().IsRegular() || os.IsNotExist(err)) && isDir(filepath.Dir(file)):
				p.WriteFiles = append(p.WriteFiles, file)
			case err != nil && !os.IsNotExist(err):
				return p, err
			}
		}
		for _, rel := range hidden {
			if err := p.hide(InHome(home, rel)); err != nil {
				return p, err
			}
		}
		if err := p.HideOtherSignIns(home, prov.Key); err != nil {
			return p, err
		}
	}
	for _, dir := range p.Write {
		if err := PrepareCLIStateDir(home, dir); err != nil {
			return p, err
		}
	}
	return p, nil
}

// InHome is rel's path in home or, when it passes a link there, where that
// leads: the sandbox refuses paths through links in the home. A path that
// can't be resolved is returned as it is.
func InHome(home, rel string) string {
	path := filepath.Join(home, rel)
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return path
	}
	if base, err := filepath.EvalSymlinks(home); err == nil && real == filepath.Join(base, rel) {
		return path
	}
	return real
}

// GrokPrograms are the folders of ~/.grok that hold Grok's code. One that is
// a link isn't listed: it could lead to anything of the person's.
func GrokPrograms(home string) []string {
	var dirs []string
	for _, name := range []string{"bin", "downloads", "runtime"} {
		if dir := filepath.Join(InHome(home, ".grok"), name); isDir(dir) {
			dirs = append(dirs, dir)
		}
	}
	return dirs
}

func isDir(path string) bool {
	fi, err := os.Lstat(path)
	return err == nil && fi.IsDir()
}

// hide lists an existing personal entry as hidden. The sandbox refuses links
// in the home, and a read through a link reaches what it leads to, so a link
// is hidden by its target, wherever that lies. A link that leads nowhere
// holds nothing to hide.
func (p *CLIPaths) hide(path string) error { return hideIn(&p.Hidden, path) }

func hideIn(list *[]string, path string) error {
	fi, err := os.Lstat(path)
	if err == nil && fi.Mode()&os.ModeSymlink != 0 {
		path, err = filepath.EvalSymlinks(path)
	}
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !slices.Contains(*list, path) {
		*list = append(*list, path)
	}
	return nil
}

// KeychainDir holds the person's macOS keychains, relative to their home.
const KeychainDir = "Library/Keychains"

// HideOtherSignIns hides every other CLI's sign-in from a run of key, even one
// made during the run. home is the person's own, not the CLI's. Claude and
// Codex runs are also kept from the whole folders of CLIs whose sign-in the
// registry can't name.
// ponytail: an ACP run still reads those folders; Hermes may sign in through
// another CLI's, so check it before hiding them there too.
func (p *CLIPaths) HideOtherSignIns(home, key string) error {
	// Grok's own is listed for Grok too: a run has a copy, and the real one may
	// be a link out of the closed ~/.grok.
	others := []string{".grok/auth.json"}
	for harness, name := range map[string]string{"claude": ".credentials.json", "codex": "auth.json"} {
		if harness == key {
			continue
		}
		others = append(others, filepath.Join("."+harness, name))
		// The person may keep the account elsewhere (CLAUDE_CONFIG_DIR, CODEX_HOME).
		if dir := accountHome(harness); filepath.IsAbs(dir) {
			rel, err := filepath.Rel(home, filepath.Join(dir, name))
			if err != nil {
				return err
			}
			others = append(others, rel)
		}
	}
	for _, q := range Providers {
		if q.Key == key || q.Protocol != ProtocolACP {
			continue
		}
		if len(q.SignIn) == 0 && !IsACP(key) {
			others = append(append(others, q.ConfigDir), q.Private...)
		}
		for _, name := range q.SignIn {
			others = append(others, filepath.Join(q.ConfigDir, name))
			// Hermes's active profile signs in too; one that can't be
			// resolved holds no sign-in Hermes would use.
			if q.Key == "hermes" {
				if root, err := hermesProfileRoot(home); err == nil {
					rel, _ := filepath.Rel(home, filepath.Join(root, name))
					others = append(others, rel)
				}
			}
		}
	}
	// The macOS login keychain holds Claude's sign-in and others'. Codex needs
	// it only when its own isn't in auth.json. The Keychain service itself stays
	// reachable: Codex can check no certificate without it.
	if key == "codex" && p.Keychain {
		if fi, err := os.Stat(filepath.Join(p.ConfigHome, "auth.json")); err == nil && fi.Mode().IsRegular() {
			others = append(others, KeychainDir)
		}
	}
	slices.Sort(others)
	for _, rel := range slices.Compact(others) {
		if err := hideSignIn(&p.OtherSignIn, home, rel); err != nil {
			return err
		}
	}
	return nil
}

// hideSignIn lists rel in home as hidden even when absent: the person may sign
// in during the run. A link above an absent file is followed, as the sandbox
// refuses links in the home; one that leads nowhere is left out.
func hideSignIn(list *[]string, home, rel string) error {
	path := filepath.Join(home, rel)
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		return hideIn(list, InHome(home, rel))
	}
	for dir := filepath.Dir(path); ; dir = filepath.Dir(dir) {
		if _, err := os.Lstat(dir); errors.Is(err, os.ErrNotExist) && dir != home {
			continue
		}
		real, err := filepath.EvalSymlinks(dir)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		base, err := filepath.EvalSymlinks(home)
		if errors.Is(err, os.ErrNotExist) {
			base, err = home, nil // no link to follow
		}
		if err != nil {
			return err
		}
		below, err := filepath.Rel(home, dir)
		if err != nil {
			return err
		}
		if real != filepath.Join(base, below) {
			path = filepath.Join(real, strings.TrimPrefix(path, dir))
		}
		break
	}
	if !slices.Contains(*list, path) {
		*list = append(*list, path)
	}
	return nil
}

// PlaceBlocked creates inert Linux bind targets without replacing existing data.
func PlaceBlocked(p CLIPaths) error {
	for _, path := range p.Blocked {
		if _, err := os.Lstat(path); err == nil {
			continue
		} else if !os.IsNotExist(err) {
			return err
		}
		switch filepath.Base(path) {
		case "config.toml", "AGENTS.md":
			f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if os.IsExist(err) {
				continue
			}
			if err != nil {
				return err
			}
			if err = f.Close(); err != nil {
				return err
			}
		case "hooks", "rules", "agents", "skills":
			if err := os.Mkdir(path, 0700); err != nil && !os.IsExist(err) {
				return err
			}
		default:
			return fmt.Errorf("unsupported blocked placeholder %q", path)
		}
	}
	return nil
}

// PrepareCLIStateDir refuses redirected state directories before creating children.
func PrepareCLIStateDir(home, dir string) error {
	if strings.ContainsFunc(home, func(r rune) bool { return r < 0x20 || r == 0x7f }) || slices.Contains(strings.Split(home, string(filepath.Separator)), "..") {
		return fmt.Errorf("invalid CLI home")
	}
	if err := os.MkdirAll(home, 0700); err != nil {
		return err
	}
	rel, err := filepath.Rel(home, dir)
	if err != nil || rel == ".." || strings.HasPrefix(rel, "../") {
		return fmt.Errorf("CLI state directory escapes home")
	}
	current := home
	parts := []string{""}
	if rel != "." {
		parts = append(parts, strings.Split(rel, string(filepath.Separator))...)
	}
	for _, part := range parts {
		current = filepath.Join(current, part)
		fi, err := os.Lstat(current)
		if os.IsNotExist(err) {
			if err = os.Mkdir(current, 0700); err != nil {
				return err
			}
			continue
		}
		if err != nil {
			return err
		}
		if !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("CLI state path %q is not a real directory", current)
		}
	}
	return nil
}
