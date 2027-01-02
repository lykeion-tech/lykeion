package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"lykeion/server/internal/configpath"
	"lykeion/server/internal/daemon/envs"
	"lykeion/server/internal/daemon/sandbox"
	"lykeion/server/pkg/agent"
)

func (d *daemon) cacheDir() string { return filepath.Join(d.cfg.Home, ".caches") }

// sourcesURL is the sources server on the API this daemon reaches. The URL the
// server names is built from the dashboard's public origin, which need not
// serve the API (a separate dev server, a static host).
func (d *daemon) labURL() string { return strings.TrimRight(d.cfg.Server, "/") + "/mcp/lab" }

func (d *daemon) sourcesURL() string { return strings.TrimRight(d.cfg.Server, "/") + "/mcp/sources" }

// privatePaths remain excluded even when this run starts no services: another
// run can write private service state or diagnostics while this one is active.
func (d *daemon) privatePaths() ([]string, error) {
	paths, err := configpath.Private()
	if err != nil {
		return nil, err
	}
	if d.cfg.StateDir != "" {
		paths = append([]string{filepath.Join(d.cfg.StateDir, "services"), filepath.Join(filepath.Dir(d.cfg.StateDir), "daemon.log"), d.cfg.StateDir}, paths...)
	}
	return paths, nil
}

func (d *daemon) cliPolicy(runDir string, study *envs.Study, readOnly bool, cli agent.CLIPaths, guests ...string) (sandbox.Policy, error) {
	guest := ""
	if len(guests) > 0 {
		guest = guests[0]
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return sandbox.Policy{}, err
	}
	p := sandbox.Policy{Home: home, HomeRead: true, Write: append([]string{d.cacheDir()}, cli.Write...), WriteData: cli.WriteData, WriteFiles: cli.WriteFiles, WriteSQLite: cli.WriteSQLite, Blocked: cli.Blocked, Keychain: cli.Keychain}
	// bubblewrap cannot grant a path that does not exist yet without opening
	// its whole folder, so on Linux the lock folders stay closed.
	if runtime.GOOS == "darwin" {
		p.LockDirs = cli.LockDirs
	}
	cache := d.runCacheDir(guest)
	if guest != "" {
		harness := guestCLI(cli)
		want := guestACPHome(d.cfg.StateDir, guest, filepath.Base(runDir), harness)
		if !agent.IsACP(harness) {
			_, key, err := d.guestKey(harness)
			if err != nil {
				return p, err
			}
			want = guestKeyHome(d.cfg.StateDir, guest, harness, key)
		}
		if d.cfg.StateDir == "" || !agent.TakesAPIKey(harness) || cli.ConfigHome != want {
			return p, errors.New("guest CLI home does not match responsible user")
		}
		p = sandbox.Policy{StrictRead: true, Home: home, Write: []string{cache, cli.ConfigHome}, Blocked: cli.Blocked}
	}
	if cli.MCPConfig != "" {
		dir := filepath.Dir(cli.MCPConfig)
		if runtime.GOOS != "darwin" || filepath.Dir(dir) != "/private/tmp" || !strings.HasPrefix(filepath.Base(dir), "lyk-mcp-") || filepath.Base(cli.MCPConfig) != "config.json" {
			return p, errors.New("invalid private MCP configuration path")
		}
		di, de := os.Lstat(dir)
		fi, fe := os.Lstat(cli.MCPConfig)
		if de != nil || fe != nil || !di.IsDir() || di.Mode().Perm() != 0700 || !fi.Mode().IsRegular() || fi.Mode().Perm() != 0400 {
			return p, errors.New("invalid private MCP configuration")
		}
		p.Read = append(p.Read, cli.MCPConfig)
	}
	if cli.RunHome != "" {
		if err := checkRunHome(cli.RunHome); err != nil {
			return p, err
		}
		p.Write = append(p.Write, cli.RunHome)
		if strings.HasPrefix(filepath.Base(cli.RunHome), "lyk-grok-") {
			// Or a run could turn history sync or plan mode back on.
			for _, name := range []string{"config.toml", "requirements.toml", "hooks"} {
				p.ReadOnly = append(p.ReadOnly, filepath.Join(cli.RunHome, name))
			}
		}
	}
	if err = os.MkdirAll(cache, 0700); err != nil {
		return p, err
	}
	fi, err := os.Lstat(cache)
	if err != nil {
		return p, err
	}
	if !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 {
		return p, errors.New("cache folder is not a real directory")
	}
	if err = os.Chmod(cache, 0700); err != nil {
		return p, err
	}
	folders := []string{runDir}
	if study != nil {
		if err := study.Bases.EnsureLeanRoot(); err != nil {
			return p, err
		}
		folders = append(folders, study.Dir)
		for _, base := range study.Bases.Folders() {
			if isDir(base) {
				p.Read = append(p.Read, base)
			}
		}
	}
	if readOnly {
		p.Read = append(p.Read, folders...)
	} else {
		p.Write = append(p.Write, folders...)
	}
	p.Hidden = append(p.Hidden, configpath.CredentialPaths(home)...)
	private, err := d.privatePaths()
	if err != nil {
		return p, err
	}
	roots := []string{d.cfg.Home, filepath.Join(home, ".lyk")}
	if guest != "" {
		private = slices.DeleteFunc(private, func(path string) bool { return path == d.cfg.StateDir })
		roots = append(roots, d.cfg.StateDir, d.cacheDir())
		p.Hidden = hideCLIHomes(p.Hidden, home)
		if filepath.Base(cli.ConfigHome) == "hermes" {
			if p.Hidden, p.Read, err = guestHermesInstall(p.Hidden, p.Read, home); err != nil {
				return p, err
			}
		}
	}
	if cli.ClosedRoot != "" {
		// Closed, not hidden: a hidden folder's programs couldn't be read.
		p.Hidden = slices.DeleteFunc(p.Hidden, func(path string) bool { return path == cli.ClosedRoot })
		roots = append(roots, cli.ClosedRoot)
		p.Read = append(p.Read, cli.Programs...)
	} else if guest == "" {
		// No other CLI's run reads anything of Grok's, so the whole folder is
		// hidden. An absent folder is hidden as well: the person may sign in
		// during the run. Only a link that leads nowhere is left out, which
		// the sandbox would refuse.
		absent := func(err error) bool { return errors.Is(err, fs.ErrNotExist) }
		root := agent.InHome(home, ".grok")
		_, linkErr := os.Lstat(root)
		if _, err := os.Stat(root); !absent(err) || absent(linkErr) {
			p.Hidden = append(p.Hidden, root)
		}
		// auth.json may be a link out of the folder.
		signIn := agent.InHome(home, ".grok/auth.json")
		if _, err := os.Stat(signIn); !absent(err) {
			p.Hidden = append(p.Hidden, signIn)
		}
	}
	p.Hidden = append(p.Hidden, private...)
	p.Hidden = append(p.Hidden, cli.OtherSignIn...)
	if guest == "" && cli.ManagedSkills == "" {
		// Coresearch projects the account's customizations itself. A hidden
		// file stays hidden even where the CLI would otherwise write it.
		p.Hidden = append(p.Hidden, cli.Hidden...)
		p.WriteFiles = slices.DeleteFunc(slices.Clone(p.WriteFiles), func(path string) bool { return slices.Contains(cli.Hidden, path) })
	}
	if d.bases != nil {
		roots = append(roots, d.bases.Dir)
	}
	for _, root := range roots {
		if err := sandbox.PrepareRestrictedRoot(home, root); err != nil {
			return p, err
		}
		p.RestrictedRoots = append(p.RestrictedRoots, root)
	}
	// lyk is on the CLI's PATH as this executable. Running it needs no read
	// grant, but a shell looking it up (which, command -v) stats it, so it is
	// readable wherever the person's own reads don't already reach it.
	if self, err := os.Executable(); err == nil {
		if self, err = filepath.EvalSymlinks(self); err == nil && ((guest != "" && !slices.ContainsFunc(p.Write, func(dir string) bool { return insideStorage(dir, self) })) || (guest == "" && !insideStorage(home, self) &&
			!slices.ContainsFunc(slices.Concat(p.RestrictedRoots, p.Write), func(dir string) bool { return insideStorage(dir, self) }))) {
			p.Read = append(p.Read, self)
		}
	}
	if root := filepath.Join(home, agent.KeychainDir); p.Keychain && runtime.GOOS == "darwin" && !slices.Contains(p.Hidden, root) {
		err = filepath.WalkDir(root, func(path string, e os.DirEntry, err error) error {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			if err != nil {
				return err
			}
			if e.Type().IsRegular() && !(filepath.Dir(path) == root && sandbox.KeychainFile(e.Name())) {
				p.WriteData = append(p.WriteData, path)
			}
			return nil
		})
		if err != nil {
			return p, fmt.Errorf("keychain files: %w", err)
		}
	}
	return p, nil
}

// checkRunHome accepts only a run home as the agent package makes it: a
// real, private lyk-hermes-* or lyk-grok-* folder directly in the platform's
// /tmp.
func checkRunHome(dir string) error {
	tmp := "/tmp"
	if runtime.GOOS == "darwin" {
		tmp = "/private/tmp"
	}
	name := filepath.Base(dir)
	fi, err := os.Lstat(dir)
	if filepath.Dir(dir) != tmp || !strings.HasPrefix(name, "lyk-hermes-") && !strings.HasPrefix(name, "lyk-grok-") || err != nil || !fi.IsDir() || fi.Mode().Perm() != 0700 {
		return errors.New("invalid run home")
	}
	return nil
}

func (d *daemon) runCacheDir(guest string) string {
	if guest != "" {
		return filepath.Join(d.cacheDir(), "guests", guest)
	}
	return d.cacheDir()
}

// homeSessions keeps the sessions of runs with a private home between runs,
// in the state folder no run can read; each guest has its own.
// Grok prunes its stores on each save.
// ponytail: Hermes stores are never pruned (a small database per session).
func (d *daemon) homeSessions(harness, guest string) string {
	if d.cfg.StateDir == "" || harness != "hermes" && harness != "grok" {
		return ""
	}
	if guest != "" {
		return filepath.Join(d.cfg.StateDir, harness+"-sessions", "guests", guest)
	}
	return filepath.Join(d.cfg.StateDir, harness+"-sessions", "own")
}

func (d *daemon) preflightSandbox(runDir string, reservation *agent.ScratchReservation) agent.SandboxCommand {
	if reservation == nil {
		return func(context.Context, agent.CLIPaths, string, ...string) (*exec.Cmd, error) {
			return nil, errors.New("preflight scratch reservation is required")
		}
	}
	return d.cliSandboxWithRetention(runDir, nil, false, "", reservation)
}

func (d *daemon) cliSandbox(runDir string, study *envs.Study, readOnly bool, guests ...string) agent.SandboxCommand {
	guest := ""
	if len(guests) > 0 {
		guest = guests[0]
	}
	return d.cliSandboxWithRetention(runDir, study, readOnly, guest, nil)
}

func (d *daemon) cliSandboxWithRetention(runDir string, study *envs.Study, readOnly bool, guest string, reservation *agent.ScratchReservation, extraReads ...string) agent.SandboxCommand {
	return func(ctx context.Context, cli agent.CLIPaths, name string, args ...string) (*exec.Cmd, error) {
		if reservation != nil {
			if cli.ManagedSkills != "" || guest != "" || readOnly || study != nil {
				return nil, errors.New("invalid preflight sandbox options")
			}
			parent, err := filepath.EvalSymlinks(d.cfg.Home)
			if err != nil {
				return nil, err
			}
			actual, err := filepath.EvalSymlinks(runDir)
			if err != nil {
				return nil, err
			}
			if err := reservation.ValidateDirectory(actual); err != nil {
				return nil, err
			}
			if filepath.Dir(actual) != parent || !strings.HasPrefix(filepath.Base(actual), "preflight-") {
				return nil, errors.New("preflight scratch is outside the reserved home")
			}
		}
		chat := d.hostForFolder(runDir)
		if chat != nil {
			if err := d.checkChat(ctx, chat.work); err != nil {
				return nil, err
			}
			if err := d.markChatWriter(chat); err != nil {
				return nil, err
			}
		}
		if err := d.sandboxStatus(); err != nil {
			return nil, sandbox.PolicyError(fmt.Errorf("CLI sandbox unavailable: %w", err))
		}
		p, err := d.cliPolicy(runDir, study, readOnly, cli, guest)
		if err != nil {
			return nil, err
		}
		p.Read = append(p.Read, extraReads...)
		if runtime.GOOS == "linux" {
			if err := protectCLIExecutable(&p, cli, name); err != nil {
				return nil, err
			}
		}
		tempRoot := ""
		if guest != "" {
			bin, err := exec.LookPath(name)
			if err != nil {
				return nil, err
			}
			bin, err = filepath.EvalSymlinks(bin)
			if err != nil {
				return nil, err
			}
			p.Read = append(p.Read, bin)
			code, err := guestCLIPackagePaths(cli, bin)
			if err != nil {
				return nil, err
			}
			p.Read = append(p.Read, code...)
			// Hermes starts on a venv's interpreter, a link that must be
			// started through its own name (granted with its venv).
			if filepath.Base(cli.ConfigHome) != "hermes" {
				name = bin
			}
			tempRoot = runDir
		}
		tmp, err := os.MkdirTemp(tempRoot, "lyk-cli-")
		if err != nil {
			return nil, err
		}
		var placeholders []placeholder
		cleanup := func() {
			// Guest helpers and reserved preflights share immutable configuration guards.
			// Retain them until scratch retirement so an earlier helper's
			// canceled context cannot remove a later launch's bind targets.
			if guest == "" && reservation == nil {
				for _, ph := range placeholders {
					ph.remove()
				}
			}
			os.RemoveAll(tmp)
		}
		if !readOnly {
			if err = protectRunFolder(&p, runDir, false, &placeholders); err != nil {
				cleanup()
				return nil, err
			}
		}
		if !readOnly && chat != nil {
			protectChatCLI(&p, runDir)
		}
		if cli.ManagedSkills != "" {
			if err = protectCoresearchSkills(&p, runDir, cli, &placeholders); err != nil {
				cleanup()
				return nil, err
			}
		}
		p.Write = append(p.Write, tmp)
		envArgs := []string{"TMPDIR=" + tmp, "TMP=" + tmp, "TEMP=" + tmp, "TMPPREFIX=" + filepath.Join(tmp, "zsh"), "CLAUDE_CODE_TMPDIR=" + tmp, "npm_config_cache=" + filepath.Join(d.runCacheDir(guest), "npm"), "UV_CACHE_DIR=" + filepath.Join(d.runCacheDir(guest), "uv"), "UV_PYTHON_INSTALL_DIR=" + filepath.Join(d.runCacheDir(guest), "uv-python"), "UV_TOOL_DIR=" + filepath.Join(d.runCacheDir(guest), "uv-tools"), name}
		cmd, err := p.Command(ctx, "/usr/bin/env", append(envArgs, args...)...)
		if err != nil {
			cleanup()
			return nil, err
		}
		context.AfterFunc(ctx, cleanup)
		return cmd, nil
	}
}

// protectCLIExecutable keeps an installed CLI's code read-only when its own
// config home is writable. The protected child is an immutable bind on Linux.
func protectCLIExecutable(p *sandbox.Policy, cli agent.CLIPaths, name string) error {
	bin, err := exec.LookPath(name)
	if err != nil {
		return err
	}
	bin, err = filepath.EvalSymlinks(bin)
	if err != nil {
		return err
	}
	for _, raw := range cli.Write {
		root, err := filepath.EvalSymlinks(raw)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, bin)
		if err != nil {
			return err
		}
		if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		child := strings.Split(rel, string(filepath.Separator))[0]
		if slices.Contains([]string{"sessions", "cache", "tmp", ".tmp", "shell_snapshots", "thread-writer-locks", "plugins", "auth.json", "models_cache.json", "history.jsonl", "session_index.jsonl", "installation_id", ".sqlite-maintenance.lock", "version.json"}, child) {
			return fmt.Errorf("CLI executable is inside required writable state %q", child)
		}
		if child == "." {
			return errors.New("CLI executable is a writable state root")
		}
		protected := filepath.Join(root, child)
		if !slices.Contains(p.Blocked, protected) {
			p.Blocked = append(p.Blocked, protected)
		}
	}
	return nil
}

// Codex's npm wrapper resolves a separate platform package at runtime. Grant
// those verified code packages individually, never their node_modules parent.
func guestCLIPackagePaths(cli agent.CLIPaths, bin string) ([]string, error) {
	if runtime.GOOS != "linux" || guestCLI(cli) != "codex" || filepath.Base(bin) != "codex.js" || filepath.Base(filepath.Dir(bin)) != "bin" {
		return nil, nil
	}
	root := filepath.Dir(filepath.Dir(bin))
	if filepath.Base(root) != "codex" || filepath.Base(filepath.Dir(root)) != "@openai" {
		return nil, nil
	}
	arch := ""
	switch runtime.GOARCH {
	case "amd64":
		arch = "x64"
	case "arm64":
		arch = "arm64"
	default:
		return nil, errors.New("unsupported Codex platform package")
	}
	// Inside Codex's own package, as npm installs it globally, or next to it.
	native := filepath.Join(root, "node_modules", "@openai", "codex-linux-"+arch)
	if _, err := os.Lstat(native); errors.Is(err, os.ErrNotExist) {
		native = filepath.Join(filepath.Dir(root), "codex-linux-"+arch)
	}
	for path, name := range map[string]string{root: "@openai/codex", native: "@openai/codex"} {
		resolved, err := filepath.EvalSymlinks(path)
		if err != nil {
			return nil, fmt.Errorf("CLI code package: %w", err)
		}
		if resolved != path {
			return nil, errors.New("CLI code package must not be redirected")
		}
		manifest := filepath.Join(path, "package.json")
		info, err := os.Lstat(manifest)
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() || info.Size() > 1<<20 {
			return nil, errors.New("invalid CLI code package manifest")
		}
		data, err := os.ReadFile(manifest)
		if err != nil {
			return nil, err
		}
		var pkg struct {
			Name string `json:"name"`
		}
		if json.Unmarshal(data, &pkg) != nil || pkg.Name != name {
			return nil, errors.New("unexpected CLI code package")
		}
	}
	return []string{root, native}, nil
}

// protectCoresearchSkills exposes the managed skill folder without exposing
// project settings or customizations from the account and ancestor folders.
func protectCoresearchSkills(p *sandbox.Policy, run string, cli agent.CLIPaths, placeholders *[]placeholder) error {
	run, err := filepath.EvalSymlinks(run)
	if err != nil {
		return err
	}
	configHome, err := filepath.EvalSymlinks(cli.ConfigHome)
	if err != nil {
		return err
	}
	claude, codex := filepath.Join(run, ".claude", "skills"), filepath.Join(run, ".agents", "skills")
	if cli.ManagedSkills != claude && cli.ManagedSkills != codex {
		return errors.New("managed skills must belong to the chat folder")
	}

	hide := func(path string) {
		if !slices.Contains(p.Hidden, path) {
			p.Hidden = append(p.Hidden, path)
		}
	}
	// The managed configuration parent is read-only already. Mask every
	// existing sibling of skills; no new sibling can be planted by the run.
	for _, name := range []string{".claude", ".codex", ".agents"} {
		path := filepath.Join(run, name)
		if name == ".codex" && cli.ManagedSkills == codex {
			// Configuration itself stays unreadable; the separate agent-definition
			// directory uses an empty projection for CLI discovery.
			config := filepath.Join(path, "config.toml")
			if _, err := os.Lstat(config); err == nil {
				hide(config)
			} else if !errors.Is(err, os.ErrNotExist) {
				return err
			}
			continue
		}
		if !insideStorage(path, cli.ManagedSkills) {
			hide(path)
			continue
		}
		entries, err := os.ReadDir(path)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if entry.Name() != "skills" {
				hide(filepath.Join(path, entry.Name()))
			}
		}
	}
	accountEntries := []string{"settings.json", "settings.local.json", "commands", "agents", "hooks", "rules", "output-styles", "workflows", "CLAUDE.md", "AGENTS.md"}
	// exec's --ignore-user-config suppresses Codex's config.toml. Leaving the
	// account file readable preserves auth and config-loader compatibility.
	if cli.ManagedSkills == claude {
		accountEntries = append(accountEntries, "config.toml", "plugins", "skills")
	}
	accountWritable := slices.Contains(p.Write, cli.ConfigHome) || slices.Contains(p.WriteSQLite, cli.ConfigHome)
	for _, entry := range accountEntries {
		if cli.ManagedSkills == codex && entry == "agents" {
			continue
		}
		target := filepath.Join(configHome, entry)
		if accountWritable {
			if _, err := os.Lstat(target); errors.Is(err, os.ErrNotExist) {
				ph, err := makePlaceholder(target, filepath.Ext(entry) == "")
				if err != nil {
					return err
				}
				*placeholders = append(*placeholders, ph)
			} else if err != nil {
				return err
			}
		}
		hide(target)
	}

	if cli.ManagedSkills == codex {
		// Project the whole customization sources so newly created siblings stay
		// excluded. Native bundled skills are excluded too; only the existing
		// plugin runtime cache keeps its state grant.

		skills := filepath.Join(configHome, "skills")
		if err := agent.PrepareCLIStateDir(configHome, skills); err != nil {
			return err
		}
		p.CarvedRoots = append(p.CarvedRoots, skills)
		p.Blocked = slices.DeleteFunc(p.Blocked, func(path string) bool {
			canonical, err := filepath.EvalSymlinks(path)
			return err == nil && canonical == skills
		})
		plugins := filepath.Join(configHome, "plugins")
		cache := filepath.Join(plugins, "cache")
		if err := agent.PrepareCLIStateDir(configHome, cache); err != nil {
			return err
		}
		p.CarvedRoots = append(p.CarvedRoots, plugins)
		if !slices.Contains(p.Write, cache) {
			p.Write = append(p.Write, cache)
		}

		agents := filepath.Join(configHome, "agents")
		if err := agent.PrepareCLIStateDir(configHome, agents); err != nil {
			return err
		}
		p.CarvedRoots = append(p.CarvedRoots, agents)
		p.Blocked = slices.DeleteFunc(p.Blocked, func(path string) bool {
			canonical, err := filepath.EvalSymlinks(path)
			return err == nil && canonical == agents
		})
		root, err := os.OpenRoot(run)
		if err != nil {
			return err
		}
		err = root.MkdirAll(filepath.Join(".codex", "agents"), 0700)
		root.Close()
		if err != nil {
			return err
		}
		p.CarvedRoots = append(p.CarvedRoots, filepath.Join(run, ".codex", "agents"))
	}

	maskParent := func(dir string) {
		for _, name := range []string{".claude", ".codex", ".agents"} {
			path := filepath.Join(dir, name)
			if path == configHome {
				continue
			}
			if name == ".agents" {
				hide(path)
				continue
			}
			// CLI installations can live inside the account's .codex or .claude
			// folder. Hide configuration entries without masking installed code.
			for _, entry := range append(accountEntries, "config.toml", "CLAUDE.md", "skills") {

				hide(filepath.Join(path, entry))
			}
		}
		for _, name := range []string{"CLAUDE.md", "CLAUDE.local.md", "AGENTS.md", "AGENTS.override.md", ".mcp.json"} {
			hide(filepath.Join(dir, name))
		}
	}

	for dir := filepath.Dir(run); ; dir = filepath.Dir(dir) {
		if dir == filepath.Dir(dir) {
			// Only root can create entries in the filesystem root, and the
			// Linux sandbox refuses to project it to hide an absent one, so
			// hide just what exists there.
			before := len(p.Hidden)
			maskParent(dir)
			kept := p.Hidden[:before]
			for _, path := range p.Hidden[before:] {
				if _, err := os.Lstat(path); err == nil {
					kept = append(kept, path)
				} else if !errors.Is(err, os.ErrNotExist) {
					return err
				}
			}
			p.Hidden = kept
			break
		}
		maskParent(dir)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	maskParent(home)
	return nil
}

// guestACPHome is a guest ACP run's own CLI home, made for the run and
// removed after it, so nothing one guest run leaves there reaches the next.
func guestACPHome(stateDir, guest, run, harness string) string {
	return filepath.Join(stateDir, "guests", guest, "runs", run, harness)
}

// guestHermesInstall lets a guest's Hermes run the owner's install, read
// only: the checkout, the tool store whose Python the install's interpreter
// links to, and the one dependency environment the run starts on
// (agent.HermesInstall). The checkout's own .env, which Hermes loads, stays
// hidden when there is one. The rest of ~/.hermes, the owner's sign-in, setup and other
// install state, is never granted: a guest's home has no ambient read, so
// lifting the folder's hide exposes only these.
func guestHermesInstall(hidden, read []string, home string) ([]string, []string, error) {
	checkout, generation, err := agent.HermesInstall(home)
	if err != nil {
		return hidden, read, err
	}
	root := agent.InHome(home, ".hermes") // as hideCLIHomes lists it
	hidden = slices.DeleteFunc(hidden, func(path string) bool { return path == root })
	// Hidden only when present: an absent one would show as an unreadable
	// placeholder, which Hermes fails to load.
	env := filepath.Join(checkout, ".env")
	if _, err := os.Lstat(env); !errors.Is(err, fs.ErrNotExist) {
		hidden = append(hidden, env)
	}
	read = append(read, checkout, generation)
	if tools := filepath.Join(root, "tools"); isDir(tools) {
		read = append(read, tools)
	}
	return hidden, read, nil
}

// hideCLIHomes adds the CLIs' homes, which hold the person's sign-ins and
// config wherever they live, to hidden.
func hideCLIHomes(hidden []string, home string) []string {
	paths := []string{filepath.Join(home, ".claude"), filepath.Join(home, ".claude.json"), filepath.Join(home, ".codex"), agent.AccountHome("claude"), agent.AccountHome("codex")}
	for _, p := range agent.Providers {
		if p.Protocol != agent.ProtocolACP {
			continue
		}
		paths = append(paths, filepath.Join(home, p.ConfigDir))
		for _, rel := range p.State {
			paths = append(paths, filepath.Join(home, rel))
		}
	}
	for _, path := range paths {
		if rel, err := filepath.Rel(home, path); err == nil {
			path = agent.InHome(home, rel)
		}
		if path != "" && !slices.Contains(hidden, path) {
			hidden = append(hidden, path)
		}
	}
	return hidden
}
