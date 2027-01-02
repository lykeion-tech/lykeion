package daemon

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"io"
	"lykeion/server/internal/apiclient"
	"lykeion/server/internal/daemon/envs"
	"lykeion/server/internal/daemon/sandbox"
	"lykeion/server/pkg/agent"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestCLIPolicyShape(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	scratch := t.TempDir()
	run := filepath.Join(scratch, "run")
	sibling := filepath.Join(scratch, "other")
	for _, p := range []string{run, sibling, filepath.Join(home, ".ssh")} {
		if err := os.MkdirAll(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	d := &daemon{cfg: Config{Home: scratch, StateDir: filepath.Join(home, "state")}}
	lock := filepath.Join(home, ".claude.lock")
	p, err := d.cliPolicy(run, nil, false, agent.CLIPaths{Keychain: true, LockDirs: []string{lock}})
	if err != nil {
		t.Fatal(err)
	}
	if (runtime.GOOS == "darwin") != slices.Contains(p.LockDirs, lock) {
		t.Fatalf("lock dirs %v on %s", p.LockDirs, runtime.GOOS)
	}
	if !p.HomeRead || !p.Keychain || !slices.Contains(p.Write, run) || !slices.Contains(p.RestrictedRoots, scratch) || !slices.Contains(p.Hidden, filepath.Join(home, ".ssh")) {
		t.Fatalf("policy %+v", p)
	}
	p, err = d.cliPolicy(run, nil, true, agent.CLIPaths{})
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(p.Write, run) || !slices.Contains(p.Read, run) {
		t.Fatalf("read-only %+v", p)
	}
}

func TestCLISandboxDenies(t *testing.T) {
	if err := sandbox.Check(context.Background()); err != nil {
		t.Skipf("sandbox unavailable: %v", err)
	}
	for _, harness := range []string{"claude", "codex"} {
		t.Run(harness, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("LYK_CONFIG", filepath.Join(t.TempDir(), "lyk-config.json"))
			stateDir := t.TempDir()
			scratch := t.TempDir()
			run := filepath.Join(scratch, "run")
			other := filepath.Join(scratch, "other")
			for _, dir := range []string{run, other, filepath.Join(home, ".ssh"), filepath.Join(home, ".claude", "hooks"), filepath.Join(home, ".codex")} {
				must(t, os.MkdirAll(dir, 0700))
			}
			for _, name := range []string{".agent-owned", ".agent-lock", ".agent-process"} {
				must(t, os.WriteFile(filepath.Join(run, name), []byte("daemon-owned"), 0600))
			}
			secrets := []string{filepath.Join(home, ".ssh", "id_x"), os.Getenv("LYK_CONFIG"), filepath.Join(other, "secret"), filepath.Join(stateDir, "secret")}
			for _, path := range secrets {
				must(t, os.WriteFile(path, []byte("secret"), 0600))
			}
			cliHome := filepath.Join(home, "."+harness)
			paths, err := agent.SandboxPaths(harness, cliHome, run, "", runtime.GOOS)
			must(t, err)
			if runtime.GOOS == "linux" {
				must(t, agent.PlaceBlocked(paths))
				if harness == "claude" {
					must(t, os.WriteFile(filepath.Join(cliHome, ".credentials.json"), nil, 0600))
				}
			}
			runConfig := []string{filepath.Join(run, ".lyk-mcp.json"), filepath.Join(run, ".lyk-config.json"), filepath.Join(run, ".cli-home", "state")}
			for _, path := range runConfig {
				must(t, os.MkdirAll(filepath.Dir(path), 0700))
				must(t, os.WriteFile(path, []byte("run-readable"), 0600))
			}
			config := filepath.Join(home, ".claude.json")
			must(t, os.WriteFile(config, []byte("protected"), 0600))
			// Keychain is tested separately; these fixtures exercise only fake CLI files.
			paths.Keychain = false
			d := &daemon{cfg: Config{Home: scratch, StateDir: stateDir}}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			wrap := d.cliSandbox(run, nil, false)
			probe := func(script string) error {
				cmd, err := wrap(ctx, paths, "/bin/sh", "-c", script)
				if err != nil {
					t.Fatal(err)
				}
				cmd.Dir = run
				out, err := cmd.CombinedOutput()
				if err != nil {
					t.Logf("probe denied: %s", out)
				}
				return err
			}
			for _, path := range runConfig {
				if err := probe("cat " + strconv.Quote(path) + " >/dev/null"); err != nil {
					t.Errorf("CLI cannot read run config %s", path)
				}
				if probe("echo changed > "+strconv.Quote(path)) == nil {
					t.Errorf("CLI changed run config %s", path)
				}
			}
			for _, path := range []string{filepath.Join(home, ".claude.json"), filepath.Join(home, ".claude", "settings.json"), filepath.Join(home, ".claude", "hooks", "x"), filepath.Join(home, ".codex", "config.toml"), filepath.Join(home, ".zshrc")} {
				if probe("echo x > "+strconv.Quote(path)) == nil {
					t.Errorf("wrote protected %s", path)
				}
			}
			for _, marker := range []string{".agent-process", ".agent-owned", ".agent-lock"} {
				if probe("echo forged > "+strconv.Quote(filepath.Join(run, marker))) == nil {
					t.Errorf("CLI could forge daemon marker %s", marker)
				}
			}
			alias := filepath.Join(run, "config-hardlink")
			if probe("ln "+strconv.Quote(config)+" "+strconv.Quote(alias)+" && echo changed > "+strconv.Quote(alias)) == nil {
				t.Error("changed personal config through hardlink")
			}
			b, err := os.ReadFile(config)
			must(t, err)
			if string(b) != "protected" {
				t.Fatalf("personal config changed through alias: %q", b)
			}
			for _, path := range secrets {
				if probe("cat "+strconv.Quote(path)) == nil {
					t.Errorf("read secret %s", path)
				}
			}
			if err := probe("echo x > " + strconv.Quote(filepath.Join(run, "ok"))); err != nil {
				t.Fatal(err)
			}
			state := paths.Write[0]
			if harness == "codex" {
				state = filepath.Join(cliHome, "sessions")
				must(t, os.MkdirAll(state, 0700))
			}
			if err := probe("echo x > " + strconv.Quote(filepath.Join(state, "ok"))); err != nil {
				t.Fatal(err)
			}
			wrap = d.cliSandbox(run, nil, true)
			if probe("echo x > "+strconv.Quote(filepath.Join(run, "read-only-denied"))) == nil {
				t.Error("read-only run wrote run folder")
			}
			if err := probe("echo x > \"$TMPDIR/probe\" && echo x > " + strconv.Quote(filepath.Join(d.cacheDir(), "cache-probe")) + " && echo x > " + strconv.Quote(filepath.Join(state, "read-only-state"))); err != nil {
				t.Fatal(err)
			}

		})
	}
}

func TestCLISandboxClaudeTemp(t *testing.T) {
	if err := sandbox.Check(context.Background()); err != nil {
		t.Skipf("sandbox unavailable: %v", err)
	}
	for _, readOnly := range []bool{false, true} {
		t.Run(fmt.Sprintf("readOnly=%t", readOnly), func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			hostile := t.TempDir()
			t.Setenv("CLAUDE_CODE_TMPDIR", hostile)
			scratch := t.TempDir()
			run := filepath.Join(scratch, "run")
			must(t, os.MkdirAll(run, 0700))
			for _, name := range []string{".agent-owned", ".agent-lock", ".agent-process"} {
				must(t, os.WriteFile(filepath.Join(run, name), []byte("daemon-owned"), 0600))
			}
			d := &daemon{cfg: Config{Home: scratch, StateDir: t.TempDir()}}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			cmd, err := d.cliSandbox(run, nil, readOnly)(ctx, agent.CLIPaths{}, "/bin/sh", "-c", `test "$CLAUDE_CODE_TMPDIR" = "$TMPDIR" || exit 21
root="$CLAUDE_CODE_TMPDIR/claude-$(id -u)"
mkdir -m 700 "$root" && echo private > "$root/probe" && printf '%s' "$TMPDIR"`)
			must(t, err)
			cmd.Dir = run
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("vendor temp selection failed: %v: %s", err, out)
			}
			tmp := string(out)
			if tmp == hostile || tmp == "" {
				t.Fatalf("temp path not isolated: %q", tmp)
			}
			_, err = os.Stat(filepath.Join(tmp, fmt.Sprintf("claude-%d", os.Getuid()), "probe"))
			must(t, err)
			cancel()
			deadline := time.Now().Add(time.Second)
			for time.Now().Before(deadline) {
				if _, err := os.Stat(tmp); os.IsNotExist(err) {
					return
				}
				time.Sleep(time.Millisecond)
			}
			t.Fatal("per-run temp survived lifecycle cleanup")
		})
	}
}

func TestNoClaimWithoutSandbox(t *testing.T) {
	claims := 0
	var heartbeat map[string]json.RawMessage
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "claim") {
			claims++
		}
		if strings.HasSuffix(r.URL.Path, "heartbeat") {
			if err := json.NewDecoder(r.Body).Decode(&heartbeat); err != nil {
				t.Error(err)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, "[]")
	}))
	defer srv.Close()
	d := &daemon{sandboxErr: errors.New("broken sandbox"), api: &apiclient.Client{Server: srv.URL, HTTP: srv.Client()}, refs: []runtimeRef{{WorkspaceID: uuid.New(), RuntimeID: uuid.New()}}}
	d.claim(t.Context())
	d.heartbeat(t.Context())
	if claims != 0 {
		t.Fatalf("made %d claims", claims)
	}
	var bases map[string]string
	if err := json.Unmarshal(heartbeat["bases"], &bases); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(bases["sandbox"], "failed") {
		t.Fatalf("bases %v", bases)
	}
}

func TestNamingSessionSandboxed(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	d := &daemon{cfg: Config{Home: t.TempDir(), StateDir: t.TempDir(), Harnesses: map[string]string{"claude": "/bin/false"}}, sandboxErr: errors.New("naming sandbox probe")}
	c := claimed{}
	c.AgentRun.Harness = "claude"
	_, err := d.openToolNamer(t.Context(), c)
	if err == nil || !strings.Contains(err.Error(), "naming sandbox probe") {
		t.Fatalf("naming did not use daemon sandbox: %v", err)
	}
}

func TestCLIPolicyHidesOtherStudiesAndWorkspaces(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	scratch := t.TempDir()
	run := filepath.Join(scratch, "run")
	bases := envs.NewBases(t.TempDir())
	studyDir := filepath.Join(bases.Dir, "studies", "workspace", "study")
	sibling := filepath.Join(filepath.Dir(studyDir), "other")
	otherWorkspace := filepath.Join(bases.Dir, "studies", "other-workspace")
	for _, path := range []string{run, studyDir, sibling, otherWorkspace} {
		must(t, os.MkdirAll(path, 0700))
	}
	for _, name := range []string{".agent-owned", ".agent-lock", ".agent-process"} {
		must(t, os.WriteFile(filepath.Join(run, name), []byte("daemon-owned"), 0600))
	}
	d := &daemon{cfg: Config{Home: scratch, StateDir: t.TempDir()}, bases: bases}
	study := envs.ForStudy(bases, studyDir)
	p, err := d.cliPolicy(run, study, false, agent.CLIPaths{})
	must(t, err)
	for _, path := range []string{sibling, otherWorkspace} {
		if !slices.Contains(p.RestrictedRoots, bases.Dir) || slices.Contains(p.Read, path) || slices.Contains(p.Write, path) {
			t.Errorf("not masked by restricted base root: %s", path)
		}
	}
	if !slices.Contains(p.Write, studyDir) {
		t.Fatal("study not writable")
	}
	p, err = d.cliPolicy(run, study, true, agent.CLIPaths{})
	must(t, err)
	if slices.Contains(p.Write, studyDir) || !slices.Contains(p.Read, studyDir) {
		t.Fatal("read-only study writable")
	}
}

func TestCLISandboxHidesFutureSiblings(t *testing.T) {
	if err := sandbox.Check(t.Context()); err != nil {
		t.Skipf("sandbox unavailable: %v", err)
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("LYK_CONFIG", filepath.Join(home, "sign-in.json"))
	scratch := filepath.Join(home, ".lyk", "runs")
	run := filepath.Join(scratch, "current")
	bases := envs.NewBases(filepath.Join(home, ".lyk", "envs"))
	studyDir := filepath.Join(bases.Dir, "studies", "workspace", "current")
	for _, dir := range []string{run, studyDir} {
		must(t, os.MkdirAll(dir, 0700))
	}
	for _, name := range []string{".agent-owned", ".agent-lock", ".agent-process"} {
		must(t, os.WriteFile(filepath.Join(run, name), []byte("daemon-owned"), 0600))
	}
	d := &daemon{cfg: Config{Home: scratch, StateDir: t.TempDir()}, bases: bases}
	study := envs.ForStudy(bases, studyDir)
	future := []string{filepath.Join(scratch, "future", "secret"), filepath.Join(filepath.Dir(studyDir), "future-study", "secret"), filepath.Join(bases.Dir, "studies", "future-workspace", "secret"), filepath.Join(home, ".lyk", "future-data", "secret")}
	ready, goFile := filepath.Join(run, "ready"), filepath.Join(run, "go")
	script := "echo ready > " + strconv.Quote(ready) + "; while [ ! -f " + strconv.Quote(goFile) + " ]; do sleep 0.01; done; "
	for _, path := range future {
		script += "if cat " + strconv.Quote(path) + " >/dev/null 2>&1; then echo exposed-future-path; exit 17; fi; "
	}
	script += "echo own > " + strconv.Quote(filepath.Join(run, "own")) + " && echo own > " + strconv.Quote(filepath.Join(studyDir, "own")) + " && echo cache > " + strconv.Quote(filepath.Join(d.cacheDir(), "own"))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	cmd, err := d.cliSandbox(run, study, false)(ctx, agent.CLIPaths{}, "/bin/sh", "-c", script)
	must(t, err)
	cmd.Dir = run
	var output bytes.Buffer
	cmd.Stdout = &output
	cmd.Stderr = &output
	must(t, cmd.Start())
	t.Cleanup(func() {
		cancel()
		if cmd.ProcessState == nil {
			cmd.Wait()
		}
	})
	waitFor(t, func() bool { _, err := os.Stat(ready); return err == nil })
	for _, path := range future {
		must(t, os.MkdirAll(filepath.Dir(path), 0700))
		must(t, os.WriteFile(path, []byte("secret"), 0600))
	}
	must(t, os.WriteFile(goFile, nil, 0600))
	if err := cmd.Wait(); err != nil {
		t.Fatalf("future siblings became readable or own grants failed: %v %s", err, output.String())
	}
}

func TestCLIExecutableCannotBecomeWritableState(t *testing.T) {
	home := t.TempDir()
	codeHome := filepath.Join(home, ".codex")
	bin := filepath.Join(codeHome, "packages", "standalone", "bin", "codex")
	must(t, os.MkdirAll(filepath.Dir(bin), 0700))
	must(t, os.WriteFile(bin, []byte("#!/bin/sh\n"), 0700))
	alias := filepath.Join(home, "codex")
	must(t, os.Symlink(bin, alias))
	paths := agent.CLIPaths{Write: []string{codeHome}}
	p := sandbox.Policy{Home: home, HomeRead: true, Write: paths.Write}
	must(t, protectCLIExecutable(&p, paths, alias))
	protected, err := filepath.EvalSymlinks(filepath.Join(codeHome, "packages"))
	must(t, err)
	if !slices.Contains(p.Blocked, protected) {
		t.Fatalf("CLI code remains writable: %+v", p)
	}
	stateBin := filepath.Join(codeHome, "sessions", "codex")
	must(t, os.MkdirAll(filepath.Dir(stateBin), 0700))
	must(t, os.WriteFile(stateBin, []byte("#!/bin/sh\n"), 0700))
	if err := protectCLIExecutable(&p, paths, stateBin); err == nil {
		t.Fatal("executable inside required mutable state accepted")
	}
}

func TestCLISandboxProtectsInstalledExecutable(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux whole config-home grant")
	}
	if err := sandbox.Check(t.Context()); err != nil {
		t.Skipf("sandbox unavailable: %v", err)
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	codeHome := filepath.Join(home, ".codex")
	scratch := t.TempDir()
	run := filepath.Join(scratch, "run")
	bin := filepath.Join(codeHome, "packages", "standalone", "bin", "codex")
	alias := filepath.Join(home, ".local", "bin", "codex")
	for _, dir := range []string{filepath.Dir(bin), filepath.Dir(alias), run, filepath.Join(codeHome, "sessions")} {
		must(t, os.MkdirAll(dir, 0700))
	}
	script := "#!/bin/sh\nif echo changed > " + strconv.Quote(bin) + "; then exit 17; fi\nif echo changed > " + strconv.Quote(filepath.Join(codeHome, "packages", "new-code")) + "; then exit 18; fi\necho state > " + strconv.Quote(filepath.Join(codeHome, "sessions", "ok")) + "\n"
	must(t, os.WriteFile(bin, []byte(script), 0700))
	must(t, os.Symlink(bin, alias))
	paths, err := agent.SandboxPaths("codex", codeHome, run, "", runtime.GOOS)
	must(t, err)
	must(t, agent.PlaceBlocked(paths))
	for _, name := range []string{".agent-owned", ".agent-lock", ".agent-process"} {
		must(t, os.WriteFile(filepath.Join(run, name), []byte("daemon-owned"), 0600))
	}
	d := &daemon{cfg: Config{Home: scratch, StateDir: t.TempDir()}}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	cmd, err := d.cliSandbox(run, nil, false)(ctx, paths, alias)
	must(t, err)
	cmd.Dir = run
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("installed-code protection or writable state failed: %v %s", err, out)
	}
	after, err := os.ReadFile(bin)
	must(t, err)
	if string(after) != script {
		t.Fatal("installed code changed")
	}
	if _, err := os.Stat(filepath.Join(codeHome, "sessions", "ok")); err != nil {
		t.Fatal(err)
	}
}

func TestCLISandboxCleansTemporaryState(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	scratch := t.TempDir()
	run := filepath.Join(scratch, "run")
	must(t, os.Mkdir(run, 0700))
	for _, name := range []string{".agent-owned", ".agent-lock", ".agent-process"} {
		must(t, os.WriteFile(filepath.Join(run, name), []byte("daemon-owned"), 0600))
	}
	d := &daemon{cfg: Config{Home: scratch, StateDir: t.TempDir()}}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	cmd, err := d.cliSandbox(run, nil, false)(ctx, agent.CLIPaths{}, "/bin/sh", "-c", "true")
	must(t, err)
	tmp := ""
	for _, arg := range cmd.Args {
		if value, ok := strings.CutPrefix(arg, "TMPDIR="); ok {
			tmp = value
		}
	}
	if tmp == "" {
		t.Fatal("no private temp folder")
	}
	if _, err := os.Stat(tmp); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(run, ".lyk-config.json")
	if _, err := os.Stat(config); err != nil {
		t.Fatal(err)
	}
	cancel()
	waitFor(t, func() bool {
		_, tmpErr := os.Stat(tmp)
		_, configErr := os.Stat(config)
		return errors.Is(tmpErr, os.ErrNotExist) && errors.Is(configErr, os.ErrNotExist)
	})
}

func TestCLISandboxExecuteProtectsSupervisorMarkers(t *testing.T) {
	if err := sandbox.Check(t.Context()); err != nil {
		t.Skipf("sandbox unavailable: %v", err)
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	if runtime.GOOS == "linux" {
		must(t, os.MkdirAll(filepath.Join(home, ".claude"), 0700))
		must(t, os.WriteFile(filepath.Join(home, ".claude", ".credentials.json"), []byte("{}"), 0600))
	}
	scratch := t.TempDir()
	run := filepath.Join(scratch, "run")
	must(t, os.Mkdir(run, 0700))

	bin := filepath.Join(home, "claude")
	body := `#!/bin/sh
IFS= read -r first || exit 46
if [ -d /proc/$$/fd ]; then
 # Linux hands Claude its sealed MCP configuration as a descriptor; the
 # supervisor's gate and the seccomp filter must not reach the agent.
 for fd in /proc/$$/fd/*; do
  [ "${fd##*/}" -le 2 ] && continue
  [ -e "$fd" ] || continue # the listing's own, already closed descriptor
  # dash reads this script through a descriptor of its own.
  case "$(readlink "$fd")" in /memfd:lykeion-mcp* | "$(readlink -f "$0")") ;; *) echo "$fd $(readlink "$fd")" > "$PWD/leaked-descriptor"; exit 50 ;; esac
 done
elif [ -e /dev/fd/3 ] || [ -e /dev/fd/4 ]; then exit 50; fi
for marker in .agent-owned .agent-lock .agent-process .agent-exit .agent-exit.tmp; do
 [ -f "$PWD/$marker" ] || exit 49
 if echo forged > "$PWD/$marker"; then exit 48; fi
done
echo '{"type":"result","is_error":false,"session_id":"marker-session","modelUsage":{"m":{"inputTokens":1,"outputTokens":1,"costUSD":0.01}}}'
`
	must(t, os.WriteFile(bin, []byte(body), 0700))
	d := &daemon{cfg: Config{Home: scratch, StateDir: t.TempDir()}}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	wrapped := d.cliSandbox(run, nil, false)
	builtBeforeRecord := false
	opts := agent.ExecOptions{Dir: run, CacheDir: d.cacheDir(), Sandbox: func(ctx context.Context, paths agent.CLIPaths, name string, args ...string) (*exec.Cmd, error) {
		_, err := os.Stat(filepath.Join(run, ".agent-process"))
		builtBeforeRecord = errors.Is(err, os.ErrNotExist)
		return wrapped(ctx, paths, name, args...)
	}}
	sess, err := (agent.Claude{Bin: bin}).Execute(ctx, "probe", opts)
	must(t, err)
	for range sess.Messages {
	}
	result := <-sess.Done
	if result.Err != nil || result.SessionID != "marker-session" {
		leaked, _ := os.ReadFile(filepath.Join(run, "leaked-descriptor"))
		t.Fatalf("real supervised sandbox failed marker protection: %+v %s", result, leaked)
	}
	if !builtBeforeRecord {
		t.Fatal("test did not build sandbox before process record was published")
	}
}

func TestCLISandboxFindsOwnExecutable(t *testing.T) {
	if err := sandbox.Check(context.Background()); err != nil {
		t.Skipf("sandbox unavailable: %v", err)
	}
	t.Setenv("HOME", t.TempDir())
	scratch := t.TempDir()
	run := filepath.Join(scratch, "run")
	must(t, os.MkdirAll(run, 0700))
	self, err := os.Executable()
	must(t, err)
	d := &daemon{cfg: Config{Home: scratch, StateDir: t.TempDir()}}
	cmd, err := d.cliSandbox(run, nil, false)(context.Background(), agent.CLIPaths{}, "/bin/sh", "-c", "command -v "+filepath.Base(self))
	must(t, err)
	must(t, os.WriteFile(filepath.Join(run, ".agent-process"), []byte("test-owned-process-marker"), 0600))
	cmd.Dir = run
	cmd.Env = []string{"PATH=" + filepath.Dir(self) + ":/usr/bin:/bin"}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("the agent's shell cannot find the daemon's executable on PATH: %v %s", err, out)
	}
}

func TestCLISandboxZshHeredoc(t *testing.T) {
	if err := sandbox.Check(context.Background()); err != nil {
		t.Skipf("sandbox unavailable: %v", err)
	}
	if _, err := os.Stat("/bin/zsh"); err != nil {
		t.Skip("no zsh")
	}
	t.Setenv("HOME", t.TempDir())
	scratch := t.TempDir()
	run := filepath.Join(scratch, "run")
	must(t, os.MkdirAll(run, 0700))
	d := &daemon{cfg: Config{Home: scratch, StateDir: t.TempDir()}}
	cmd, err := d.cliSandbox(run, nil, false)(context.Background(), agent.CLIPaths{}, "/bin/zsh", "-fc", "cat <<'EOF'\nsummary\nEOF")
	must(t, err)
	cmd.Dir = run
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	if out, err := cmd.CombinedOutput(); err != nil || string(out) != "summary\n" {
		t.Fatalf("zsh heredoc in the sandbox: %v %q", err, out)
	}
}

func TestCLIReadsLeanBuiltAfterPolicyStarts(t *testing.T) {
	if err := sandbox.Check(t.Context()); err != nil {
		t.Skipf("sandbox unavailable: %v", err)
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	bases := envs.NewBases(filepath.Join(home, "bases"))
	run, study := filepath.Join(home, "run"), filepath.Join(bases.Dir, "studies", "mine")
	for _, dir := range []string{run, study} {
		must(t, os.MkdirAll(dir, 0700))
	}
	d := &daemon{cfg: Config{Home: filepath.Join(home, "daemon"), StateDir: filepath.Join(home, "state")}, bases: bases}
	p, err := d.cliPolicy(run, envs.ForStudy(bases, study), false, agent.CLIPaths{})
	must(t, err)
	root := filepath.Join(bases.Dir, "lean")
	if !slices.Contains(p.Read, root) || slices.Contains(p.Write, root) || slices.Contains(p.Read, bases.Dir) {
		t.Fatalf("Lean policy: %+v", p)
	}
	ready, goFile := filepath.Join(run, "waiting"), filepath.Join(run, "go")
	pair := filepath.Join(root, "pair")
	cmd, err := p.Command(t.Context(), "/bin/sh", "-c", `touch "$1"; while [ ! -f "$2" ]; do sleep 0.01; done; cat "$3/ready" && ! touch "$3/mutated"`, "sh", ready, goFile, pair)
	must(t, err)
	must(t, cmd.Start())
	for i := 0; i < 500; i++ {
		if _, err := os.Stat(ready); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	must(t, os.MkdirAll(pair, 0755))
	must(t, os.WriteFile(filepath.Join(pair, "ready"), nil, 0644))
	must(t, os.WriteFile(goFile, nil, 0600))
	must(t, cmd.Wait())
}

func TestCLISandboxHidesManagedDaemonLog(t *testing.T) {
	for _, late := range []bool{false, true} {
		t.Run(fmt.Sprint(late), func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			config := filepath.Join(home, "custom configuration")
			state := filepath.Join(config, "daemon")
			log := filepath.Join(config, "daemon.log")
			must(t, os.MkdirAll(state, 0700))
			sentinel := []byte("PRIVATE_EVALUATOR_DIAGNOSTIC")
			ordinary := filepath.Join(config, "ordinary")
			must(t, os.WriteFile(ordinary, []byte("ordinary-visible"), 0600))
			if !late {
				must(t, os.WriteFile(log, sentinel, 0600))
			}
			d := &daemon{cfg: Config{Home: t.TempDir(), StateDir: state}}
			p, err := d.cliPolicy(t.TempDir(), nil, false, agent.CLIPaths{})
			must(t, err)
			var out []byte
			if late {
				cmd, commandErr := p.Command(t.Context(), "/bin/sh", "-c", fmt.Sprintf("echo READY; read go; cat %q", log))
				must(t, commandErr)
				stdout, pipeErr := cmd.StdoutPipe()
				must(t, pipeErr)
				stdin, pipeErr := cmd.StdinPipe()
				must(t, pipeErr)
				var stderr bytes.Buffer
				cmd.Stderr = &stderr
				must(t, cmd.Start())
				reader := bufio.NewReader(stdout)
				line, readErr := reader.ReadString('\n')
				must(t, readErr)
				if line != "READY\n" {
					t.Fatal(line)
				}
				must(t, os.WriteFile(log, sentinel, 0600))
				_, writeErr := io.WriteString(stdin, "continue\n")
				must(t, writeErr)
				must(t, stdin.Close())
				out, readErr = io.ReadAll(reader)
				must(t, readErr)
				err = cmd.Wait()
				out = append(out, stderr.Bytes()...)
			} else {
				cmd, commandErr := p.Command(t.Context(), "/bin/cat", log)
				must(t, commandErr)
				out, err = cmd.CombinedOutput()
			}
			if bytes.Contains(out, sentinel) {
				t.Fatalf("agent read managed daemon log: %s", out)
			}
			if runtime.GOOS == "darwin" && (err == nil || !strings.Contains(string(out), "Operation not permitted")) {
				t.Fatalf("expected sandbox denial: %s %v", out, err)
			}
			if !slices.Contains(p.Hidden, log) {
				t.Fatal("managed log is not explicitly hidden")
			}
			cmd, err := p.Command(t.Context(), "/bin/cat", ordinary)
			must(t, err)
			public, err := cmd.Output()
			must(t, err)
			if string(public) != "ordinary-visible" {
				t.Fatal("hid unrelated config sibling")
			}
		})
	}
}

func TestCLISandboxHidesPersonalCodexFiles(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("LYK_CONFIG", filepath.Join(t.TempDir(), "lyk-config.json"))
	scratch := t.TempDir()
	run := filepath.Join(scratch, "run")
	codex := filepath.Join(home, ".codex")
	personal := []string{filepath.Join(codex, "memories", "MEMORY.md"), filepath.Join(codex, "AGENTS.md"), filepath.Join(codex, "plugins", "cache", "p"), filepath.Join(codex, "skills", "mine", "SKILL.md"), filepath.Join(codex, "memories.lock"), filepath.Join(codex, "history.jsonl"), filepath.Join(codex, "agents", "role.toml")}
	for _, path := range append(personal, filepath.Join(codex, "config.toml")) {
		must(t, os.MkdirAll(filepath.Dir(path), 0700))
		must(t, os.WriteFile(path, []byte("personal"), 0600))
	}
	must(t, os.MkdirAll(run, 0700))
	paths, err := agent.SandboxPaths("codex", codex, run, "", runtime.GOOS)
	must(t, err)
	paths.Keychain = false
	d := &daemon{cfg: Config{Home: scratch, StateDir: t.TempDir()}}
	p, err := d.cliPolicy(run, nil, false, paths)
	must(t, err)
	for _, name := range []string{"memories", "AGENTS.md", "plugins", "skills", "memories.lock", "history.jsonl"} {
		if !slices.Contains(p.Hidden, filepath.Join(codex, name)) {
			t.Errorf("policy does not hide %s", name)
		}
	}
	if slices.Contains(p.WriteFiles, filepath.Join(codex, "history.jsonl")) {
		t.Error("hidden history stays writable")
	}
	coresearch := paths
	coresearch.ManagedSkills = filepath.Join(run, ".agents", "skills")
	if p, err = d.cliPolicy(run, nil, false, coresearch); err != nil || slices.Contains(p.Hidden, filepath.Join(codex, "plugins")) {
		t.Fatalf("Coresearch policy changed: %v %v", p.Hidden, err)
	}
	if err := sandbox.Check(context.Background()); err != nil {
		t.Skipf("sandbox unavailable: %v", err)
	}
	if runtime.GOOS == "linux" {
		must(t, agent.PlaceBlocked(paths))
	}
	// The run folder's process marker is bound read-only at launch; without
	// it bwrap won't start, and every probe below would fail for that alone.
	must(t, os.WriteFile(filepath.Join(run, ".agent-process"), []byte("test-owned-process-marker"), 0600))
	probe := func(path string) error {
		cmd, err := d.cliSandbox(run, nil, false)(t.Context(), paths, "/bin/cat", path)
		must(t, err)
		cmd.Dir = run
		return cmd.Run()
	}
	for _, path := range personal {
		if probe(path) == nil {
			t.Errorf("study run read %s", path)
		}
	}
	if err := probe(filepath.Join(codex, "config.toml")); err != nil {
		t.Errorf("study run cannot read the account's config.toml: %v", err)
	}
	if runtime.GOOS == "darwin" {
		// Codex won't start unless it can list its agents folder.
		cmd, err := d.cliSandbox(run, nil, false)(t.Context(), paths, "/bin/ls", filepath.Join(codex, "agents"))
		must(t, err)
		cmd.Dir = run
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("study run cannot list the agents folder: %v %s", err, out)
		}
	}
}

// Dotfiles setups link the person's instructions and skills into the CLI
// home. The run still starts, and what the links lead to stays unreadable,
// through the link or directly. The targets lie in the home: temporary
// folders elsewhere are hidden from every run anyway.
func TestCLISandboxHidesLinkedPersonalFiles(t *testing.T) {
	if err := sandbox.Check(context.Background()); err != nil {
		t.Skipf("sandbox unavailable: %v", err)
	}
	for _, tc := range []struct{ harness, config, instructions string }{{"codex", "config.toml", "AGENTS.md"}, {"claude", "settings.json", "CLAUDE.md"}} {
		t.Run(tc.harness, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("LYK_CONFIG", filepath.Join(t.TempDir(), "lyk-config.json"))
			scratch := t.TempDir()
			run := filepath.Join(scratch, "run")
			cli := filepath.Join(home, "."+tc.harness)
			dotfiles, outside := filepath.Join(home, "dotfiles"), filepath.Join(home, "elsewhere")
			instructions, skill := filepath.Join(dotfiles, "instructions.md"), filepath.Join(outside, "skills", "mine", "SKILL.md")
			for _, path := range []string{instructions, skill, filepath.Join(cli, tc.config)} {
				must(t, os.MkdirAll(filepath.Dir(path), 0700))
				must(t, os.WriteFile(path, []byte("personal"), 0600))
			}
			must(t, os.Symlink(instructions, filepath.Join(cli, tc.instructions)))
			must(t, os.Symlink(filepath.Join(outside, "skills"), filepath.Join(cli, "skills")))
			must(t, os.MkdirAll(run, 0700))
			paths, err := agent.SandboxPaths(tc.harness, cli, run, "", runtime.GOOS)
			must(t, err)
			paths.Keychain = false
			d := &daemon{cfg: Config{Home: scratch, StateDir: t.TempDir()}}
			if runtime.GOOS == "linux" && tc.harness == "codex" {
				// The run may write the whole Codex home on Linux, and a mount
				// can't stop it replacing a link with its own instructions for
				// the person's next session, so no run starts.
				if _, err := d.cliSandbox(run, nil, false)(t.Context(), paths, "/bin/true"); err == nil {
					t.Fatal("a Codex run started with replaceable linked instructions")
				}
				return
			}
			must(t, os.WriteFile(filepath.Join(run, ".agent-process"), []byte("test-owned-process-marker"), 0600))
			cat := func(path string) ([]byte, error) {
				cmd, err := d.cliSandbox(run, nil, false)(t.Context(), paths, "/bin/cat", path)
				must(t, err)
				cmd.Dir = run
				return cmd.CombinedOutput()
			}
			if out, err := cat(filepath.Join(cli, tc.config)); err != nil {
				t.Fatalf("the run did not start: %v %s", err, out)
			}
			for _, path := range []string{filepath.Join(cli, tc.instructions), instructions, filepath.Join(cli, "skills", "mine", "SKILL.md"), skill} {
				if out, err := cat(path); err == nil || bytes.Contains(out, []byte("personal")) {
					t.Errorf("study run read %s: %s", path, out)
				}
			}
		})
	}
}

func TestCLISandboxClaudeTakesRefreshLocks(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("lock folders are granted on macOS only")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("LYK_CONFIG", filepath.Join(t.TempDir(), "lyk-config.json"))
	scratch := t.TempDir()
	run := filepath.Join(scratch, "run")
	claude := filepath.Join(home, ".claude")
	must(t, os.MkdirAll(run, 0700))
	must(t, os.MkdirAll(claude, 0700))
	paths, err := agent.SandboxPaths("claude", claude, run, "", runtime.GOOS)
	must(t, err)
	paths.Keychain = false
	d := &daemon{cfg: Config{Home: scratch, StateDir: t.TempDir()}}
	sh := func(script string) error {
		cmd, err := d.cliSandbox(run, nil, false)(t.Context(), paths, "/bin/sh", "-c", script)
		must(t, err)
		cmd.Dir = run
		return cmd.Run()
	}
	for _, lock := range []string{filepath.Join(claude, ".oauth_refresh.lock"), filepath.Join(home, ".claude.lock")} {
		if err := sh("mkdir '" + lock + "' && rmdir '" + lock + "' && mkdir '" + lock + "' && rmdir '" + lock + "'"); err != nil {
			t.Errorf("lock %s denied: %v", lock, err)
		}
	}
	if sh("mkdir '"+filepath.Join(claude, "other.lock")+"'") == nil {
		t.Error("sibling of the refresh lock was writable")
	}
}

// A machine whose sandbox failed its startup check fails runs as a sandbox
// fault, never as the agent's.
func TestUnavailableCLISandboxIsASandboxFault(t *testing.T) {
	d := &daemon{cfg: Config{Home: t.TempDir()}, sandboxErr: errors.New("sandbox-exec missing")}
	_, err := d.cliSandbox(t.TempDir(), nil, false)(context.Background(), agent.CLIPaths{}, "claude")
	if err == nil || classify("claude", err, "", nil) != agent.ReasonSandbox {
		t.Fatalf("err %v classified %q", err, classify("claude", err, "", nil))
	}
}

func TestPreflightScratchGuardsSurviveDiscoveryCleanup(t *testing.T) {
	sandboxAvailable := sandbox.Check(context.Background()) == nil
	t.Setenv("HOME", t.TempDir())
	home := t.TempDir()
	dir, err := os.MkdirTemp(home, "preflight-")
	must(t, err)
	reservation, err := agent.ReserveScratch(dir)
	must(t, err)
	defer reservation.Release()
	d := &daemon{cfg: Config{Home: home, StateDir: t.TempDir()}}
	wrap := d.preflightSandbox(dir, reservation)
	first, cancel := context.WithCancel(context.Background())
	cmd, err := wrap(first, agent.CLIPaths{}, "/bin/true")
	must(t, err)
	var tmp string
	for _, a := range cmd.Args {
		if strings.HasPrefix(a, "TMPDIR=") {
			tmp = strings.TrimPrefix(a, "TMPDIR=")
		}
	}
	if tmp == "" {
		t.Fatal("missing invocation temp")
	}
	for _, name := range []string{".lyk-output-schema.json", ".lyk-mcp.json"} {
		path := filepath.Join(dir, name)
		must(t, os.Remove(path))
		must(t, os.WriteFile(path, []byte(`{"actual":true}`), 0600))
	}
	second, stop := context.WithCancel(context.Background())
	defer stop()
	next, err := wrap(second, agent.CLIPaths{}, "/bin/sh", "-c", `if printf changed > .lyk-output-schema.json 2>/dev/null; then exit 1; fi; if printf changed > .lyk-mcp.json 2>/dev/null; then exit 1; fi; test -f .mcp.json`)
	must(t, err)
	next.Dir = dir
	cancel()
	deadline := time.Now().Add(5 * time.Second)
	for {
		_, err := os.Stat(tmp)
		if errors.Is(err, os.ErrNotExist) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("discovery cleanup did not finish")
		}
		time.Sleep(time.Millisecond)
	}
	if _, err := os.Lstat(filepath.Join(dir, ".mcp.json")); err != nil {
		t.Fatalf("discovery cleanup removed preflight guard: %v", err)
	}
	if sandboxAvailable {
		// The supervisor publishes this before every launch; Linux binds it strictly.
		must(t, os.WriteFile(filepath.Join(dir, ".agent-process"), []byte("test-owned-process-marker"), 0600))
		if out, err := next.CombinedOutput(); err != nil {
			t.Fatalf("preflight protections failed: %v: %s", err, out)
		}
	} else {
		t.Log("sandbox execution unavailable in this environment")
	}
	stop()
	must(t, reservation.Remove())
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("scratch not retired: %v", err)
	}
}

func TestPreflightSandboxRejectsUnsafeRetention(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	home := t.TempDir()
	dir, err := os.MkdirTemp(home, "preflight-")
	must(t, err)
	r, err := agent.ReserveScratch(dir)
	must(t, err)
	d := &daemon{cfg: Config{Home: home, StateDir: t.TempDir()}}
	for _, tc := range []struct {
		name  string
		wrap  agent.SandboxCommand
		paths agent.CLIPaths
	}{
		{"missing reservation", d.preflightSandbox(dir, nil), agent.CLIPaths{}},
		{"managed skills", d.preflightSandbox(dir, r), agent.CLIPaths{ManagedSkills: filepath.Join(dir, ".agents", "skills")}},
		{"outside home", (&daemon{cfg: Config{Home: t.TempDir(), StateDir: t.TempDir()}}).preflightSandbox(dir, r), agent.CLIPaths{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := tc.wrap(context.Background(), tc.paths, "/bin/true"); err == nil {
				t.Fatal("unsafe preflight accepted")
			}
		})
	}
	r.Release()
	if _, err := d.preflightSandbox(dir, r)(context.Background(), agent.CLIPaths{}, "/bin/true"); err == nil {
		t.Fatal("released reservation accepted")
	}
	if _, err := os.Lstat(filepath.Join(dir, ".mcp.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("rejected preflight created guard: %v", err)
	}
}

// A Hermes run's own home, owner's or guest's, and a Grok run's are writable;
// nothing else passes as one.
func TestCLIPolicyGrantsHermesHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	d := &daemon{cfg: Config{Home: filepath.Join(home, ".lyk", "runs"), StateDir: filepath.Join(home, ".lyk", "daemon")}}
	run := filepath.Join(d.cfg.Home, "run-1")
	must(t, os.MkdirAll(run, 0o700))
	tmp := "/tmp"
	if runtime.GOOS == "darwin" {
		tmp = "/private/tmp"
	}
	hermesDir := func(pattern string, mode os.FileMode) string {
		dir, err := os.MkdirTemp(tmp, pattern)
		must(t, err)
		t.Cleanup(func() { os.RemoveAll(dir) })
		must(t, os.Chmod(dir, mode))
		return dir
	}
	good := hermesDir("lyk-hermes-", 0o700)
	grok := hermesDir("lyk-grok-1-", 0o700)
	if p, err := d.cliPolicy(run, nil, false, agent.CLIPaths{RunHome: grok}); err != nil || !slices.Contains(p.Write, grok) {
		t.Fatalf("grok home: %v, write %v", err, p.Write)
	}
	fakeHermesInstall(t, home)
	guest := uuid.NewString()
	config := guestACPHome(d.cfg.StateDir, guest, "run-1", "hermes")
	must(t, os.MkdirAll(config, 0o700))
	for _, guest := range []string{"", guest} {
		cli := agent.CLIPaths{RunHome: good}
		if guest != "" {
			cli.ConfigHome, cli.Write = config, []string{config}
		}
		p, err := d.cliPolicy(run, nil, false, cli, guest)
		if err != nil || !slices.Contains(p.Write, good) {
			t.Fatalf("guest %q: %v, write %v", guest, err, p.Write)
		}
	}
	link := filepath.Join(tmp, "lyk-hermes-link-"+uuid.NewString()[:8])
	must(t, os.Symlink(good, link))
	t.Cleanup(func() { os.Remove(link) })
	for _, bad := range []string{hermesDir("lyk-other-", 0o700), hermesDir("lyk-hermes-", 0o755), link, filepath.Join(t.TempDir(), "lyk-hermes-x"), filepath.Join(good, "lyk-hermes-x")} {
		if _, err := d.cliPolicy(run, nil, false, agent.CLIPaths{RunHome: bad}); err == nil {
			t.Errorf("%s granted as a Hermes home", bad)
		}
	}
}

// grokFixture is a daemon with a signed-in owner, a run folder, and a run home
// as prepareGrokHome makes it. The program is found as Grok installs it:
// ~/.local/bin/grok -> ~/.grok/bin/grok -> ~/.grok/downloads/grok-2, where
// ~/.grok is real or a link to root.
func grokFixture(t *testing.T, script string, linked bool) (d *daemon, home, run, runHome, root string) {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	t.Setenv("HOME", home)
	t.Setenv("LYK_CONFIG", filepath.Join(home, ".config", "lyk", "config.json"))
	d = &daemon{cfg: Config{Home: filepath.Join(home, ".lyk", "runs"), StateDir: filepath.Join(home, ".lyk", "daemon")}}
	run = filepath.Join(d.cfg.Home, "run-1")
	must(t, os.MkdirAll(run, 0o700))
	must(t, os.WriteFile(filepath.Join(run, ".agent-process"), []byte("test-owned-process-marker"), 0o600))
	root = filepath.Join(home, ".grok")
	if linked {
		root = filepath.Join(home, "dotfiles", "grok")
		must(t, os.MkdirAll(filepath.Dir(root), 0o700))
		must(t, os.Symlink(root, filepath.Join(home, ".grok")))
	}
	for _, dir := range []string{"bin", "downloads", "skills"} {
		must(t, os.MkdirAll(filepath.Join(root, dir), 0o700))
	}
	must(t, os.MkdirAll(filepath.Join(home, ".local", "bin"), 0o700))
	must(t, os.WriteFile(filepath.Join(root, "auth.json"), []byte("secret-sign-in"), 0o600))
	must(t, os.WriteFile(filepath.Join(root, "skills", "mine"), []byte("personal"), 0o600))
	must(t, os.WriteFile(filepath.Join(root, "downloads", "grok-2"), []byte("#!/bin/sh\n"+script), 0o700))
	must(t, os.Symlink(filepath.Join("..", "downloads", "grok-2"), filepath.Join(root, "bin", "grok")))
	must(t, os.Symlink(filepath.Join(home, ".grok", "bin", "grok"), filepath.Join(home, ".local", "bin", "grok")))
	tmp := "/tmp"
	if runtime.GOOS == "darwin" {
		tmp = "/private/tmp"
	}
	runHome, err = os.MkdirTemp(tmp, "lyk-grok-1-")
	must(t, err)
	t.Cleanup(func() { os.RemoveAll(runHome) })
	must(t, os.Mkdir(filepath.Join(runHome, "hooks"), 0o700))
	for _, name := range []string{"config.toml", "requirements.toml", "hooks/lykeion.json", "auth.json"} {
		must(t, os.WriteFile(filepath.Join(runHome, name), []byte("ours"), 0o600))
	}
	return d, home, run, runHome, root
}

func grokSettings(home string) []string {
	return []string{filepath.Join(home, "config.toml"), filepath.Join(home, "requirements.toml"), filepath.Join(home, "hooks")}
}

// An owner's Grok run reads only the program in ~/.grok, and can't change its
// own home's settings.
func TestCLIPolicyGrokHome(t *testing.T) {
	d, home, run, runHome, root := grokFixture(t, "", false)
	paths, err := agent.SandboxPaths("grok", home, run, "", runtime.GOOS)
	must(t, err)
	paths.RunHome = runHome
	p, err := d.cliPolicy(run, nil, false, paths)
	must(t, err)
	if !slices.Contains(p.RestrictedRoots, root) {
		t.Errorf("~/.grok isn't closed: %v", p.RestrictedRoots)
	}
	for _, name := range []string{"bin", "downloads"} {
		if !slices.Contains(p.Read, filepath.Join(root, name)) {
			t.Errorf("the program's %s isn't readable: %v", name, p.Read)
		}
	}
	if !slices.Contains(p.Write, runHome) || !slices.Equal(p.ReadOnly, grokSettings(runHome)) {
		t.Errorf("run home: write %v, read-only %v", p.Write, p.ReadOnly)
	}
	_, err = p.Command(t.Context(), "/bin/true")
	must(t, err)

	hermes, err := os.MkdirTemp(filepath.Dir(runHome), "lyk-hermes-")
	must(t, err)
	t.Cleanup(func() { os.RemoveAll(hermes) })
	if p, err := d.cliPolicy(run, nil, false, agent.CLIPaths{RunHome: hermes}); err != nil || len(p.ReadOnly) != 0 || slices.Contains(p.RestrictedRoots, root) {
		t.Errorf("Hermes home: %v, read-only %v, closed %v", err, p.ReadOnly, p.RestrictedRoots)
	}
	link := filepath.Join(filepath.Dir(runHome), "lyk-grok-link-"+uuid.NewString()[:8])
	must(t, os.Symlink(runHome, link))
	t.Cleanup(func() { os.Remove(link) })
	outside := filepath.Join(home, "lyk-grok-1")
	must(t, os.Mkdir(outside, 0o700))
	for _, bad := range []string{link, outside} {
		paths.RunHome = bad
		if _, err := d.cliPolicy(run, nil, false, paths); err == nil {
			t.Errorf("%s granted as a Grok home", bad)
		}
	}
	must(t, os.Chmod(runHome, 0o755))
	paths.RunHome = runHome
	if _, err := d.cliPolicy(run, nil, false, paths); err == nil {
		t.Error("an open folder granted as a Grok home")
	}
}

// Dotfiles setups make the CLI folders links. Every policy still builds, and
// closes what the links lead to.
func TestCLIPolicyGrokLinkedFolders(t *testing.T) {
	d, home, run, runHome, root := grokFixture(t, "", true)
	link := func(name string) string {
		to := filepath.Join(home, "dotfiles", name)
		must(t, os.MkdirAll(filepath.Join(to, "rules"), 0o700))
		must(t, os.Symlink(to, filepath.Join(home, "."+name)))
		return to
	}
	claude, agents, cursor := link("claude"), link("agents"), link("cursor")
	paths, err := agent.SandboxPaths("grok", home, run, "", runtime.GOOS)
	must(t, err)
	paths.RunHome = runHome
	p, err := d.cliPolicy(run, nil, false, paths)
	must(t, err)
	if !slices.Contains(p.RestrictedRoots, root) || !slices.Contains(p.Read, filepath.Join(root, "downloads")) {
		t.Errorf("closed %v, read %v", p.RestrictedRoots, p.Read)
	}
	for _, path := range []string{claude, agents, filepath.Join(cursor, "rules")} {
		if !slices.Contains(p.Hidden, path) {
			t.Errorf("%s not hidden: %v", path, p.Hidden)
		}
	}
	_, err = p.Command(t.Context(), "/bin/true")
	must(t, err)

	// A guest gets no Grok run at all.
	guest := uuid.NewString()
	config := guestACPHome(d.cfg.StateDir, guest, "run-1", "grok")
	must(t, os.MkdirAll(config, 0o700))
	if _, err := d.cliPolicy(run, nil, false, agent.CLIPaths{ConfigHome: config, Write: []string{config}}, guest); err == nil {
		t.Error("a guest's Grok run got a policy")
	}
	// The scripts a door runs, in any CLI's run.
	scripts := sandbox.Policy{Home: home, Write: []string{run}, Hidden: hideCLIHomes(nil, home)}
	if !slices.Contains(scripts.Hidden, root) {
		t.Errorf("door scripts: hidden %v", scripts.Hidden)
	}
	_, err = scripts.Command(t.Context(), "/bin/true")
	must(t, err)

	// A link that leads nowhere could lead to a sign-in later.
	must(t, os.Remove(filepath.Join(home, ".grok")))
	must(t, os.Symlink(filepath.Join(home, "gone"), filepath.Join(home, ".grok")))
	if paths, err = agent.SandboxPaths("grok", home, run, "", runtime.GOOS); err == nil {
		_, err = d.cliPolicy(run, nil, false, paths)
	}
	if err == nil {
		t.Error("a run started with ~/.grok leading nowhere")
	}
}

// Codex's npm launcher needs its platform package. A guest is given those two
// packages and nothing that has been swapped in for them.
func TestGuestCodexPackagesAreVerified(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Codex ships a separate platform package on Linux")
	}
	arch := map[string]string{"amd64": "x64", "arm64": "arm64"}[runtime.GOARCH]
	cli := agent.CLIPaths{ConfigHome: "/home/ada/codex"}
	install := func(t *testing.T) (root, native, bin string) {
		t.Helper()
		dir, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		root, native = filepath.Join(dir, "@openai", "codex"), filepath.Join(dir, "@openai", "codex-linux-"+arch)
		for _, pkg := range []string{filepath.Join(root, "bin"), native} {
			if err := os.MkdirAll(pkg, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		for _, pkg := range []string{root, native} {
			if err := os.WriteFile(filepath.Join(pkg, "package.json"), []byte(`{"name":"@openai/codex"}`), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return root, native, filepath.Join(root, "bin", "codex.js")
	}
	root, native, bin := install(t)
	if got, err := guestCLIPackagePaths(cli, bin); err != nil || !slices.Equal(got, []string{root, native}) {
		t.Fatalf("%v %v", got, err)
	}
	// npm installs a global Codex's platform package inside it, and Node looks
	// there first.
	nested := filepath.Join(root, "node_modules", "@openai", filepath.Base(native))
	must(t, os.MkdirAll(filepath.Dir(nested), 0o755))
	must(t, os.Rename(native, nested))
	if got, err := guestCLIPackagePaths(cli, bin); err != nil || !slices.Equal(got, []string{root, nested}) {
		t.Fatalf("installed with npm: %v %v", got, err)
	}
	// Any other program is granted no package.
	for _, other := range []string{"/usr/bin/codex", filepath.Join(filepath.Dir(root), "other", "bin", "codex.js")} {
		if got, err := guestCLIPackagePaths(cli, other); err != nil || got != nil {
			t.Fatalf("%s: %v %v", other, got, err)
		}
	}
	for name, tamper := range map[string]func(root, native string) error{
		"platform package missing": func(_, native string) error { return os.RemoveAll(native) },
		"platform package redirected": func(root, native string) error {
			if err := os.RemoveAll(native); err != nil {
				return err
			}
			return os.Symlink(root, native)
		},
		"manifest missing": func(_, native string) error { return os.Remove(filepath.Join(native, "package.json")) },
		"manifest redirected": func(root, native string) error {
			if err := os.Remove(filepath.Join(native, "package.json")); err != nil {
				return err
			}
			return os.Symlink(filepath.Join(root, "package.json"), filepath.Join(native, "package.json"))
		},
		"another package": func(root, _ string) error {
			return os.WriteFile(filepath.Join(root, "package.json"), []byte(`{"name":"codex-lookalike"}`), 0o644)
		},
		"unreadable manifest": func(root, _ string) error {
			return os.WriteFile(filepath.Join(root, "package.json"), []byte(`{`), 0o644)
		},
		"oversized manifest": func(root, _ string) error {
			return os.WriteFile(filepath.Join(root, "package.json"), make([]byte, 1<<20+1), 0o644)
		},
	} {
		t.Run(name, func(t *testing.T) {
			root, native, bin := install(t)
			if err := tamper(root, native); err != nil {
				t.Fatal(err)
			}
			if got, err := guestCLIPackagePaths(cli, bin); err == nil || got != nil {
				t.Fatalf("granted %v", got)
			}
		})
	}
}
