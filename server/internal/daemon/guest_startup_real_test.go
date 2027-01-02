package daemon

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"lykeion/server/pkg/agent"
)

func TestRealGuestCLIVersions(t *testing.T) {
	if runtime.GOOS != "linux" || os.Getenv("LYK_REAL_CLI") != "1" {
		t.Skip("set LYK_REAL_CLI=1 inside Linux to check installed CLIs")
	}
	for _, harness := range []string{"claude", "codex"} {
		t.Run(harness, func(t *testing.T) {
			bin, err := exec.LookPath(harness)
			must(t, err)
			d := &daemon{cfg: Config{Home: t.TempDir(), StateDir: t.TempDir()}}
			run := filepath.Join(d.cfg.Home, "run")
			must(t, os.Mkdir(run, 0700))
			must(t, os.WriteFile(filepath.Join(run, ".agent-process"), []byte("test-owned-process-marker"), 0600))
			guest := uuid.NewString()
			t.Setenv("HOME", t.TempDir())
			saveGuestKeys(t)
			config := guestKeyHome(d.cfg.StateDir, guest, harness, guestKeys[harness])
			must(t, os.MkdirAll(config, 0700))
			paths, err := agent.SandboxPaths(harness, config, run, "", "linux")
			must(t, err)
			must(t, agent.PlaceBlocked(paths))
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			cmd, err := d.cliSandbox(run, nil, false, guest)(ctx, paths, bin, "--version")
			must(t, err)
			cmd.Dir = run
			cmd.Env = agent.ChildEnv(agent.ExecOptions{Guest: true, Dir: run, ConfigHome: config, CacheDir: d.runCacheDir(guest)})
			output, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("installed guest CLI: %v %s", err, output)
			}
			if len(output) == 0 {
				t.Fatal("CLI version did not execute")
			}
			t.Logf("guest %s --version: %s", harness, output)
		})
	}
}

func guestCredentialExposure(roots, needles []string) ([]string, error) {
	var exposed []string
	for _, root := range roots {
		err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !entry.Type().IsRegular() {
				return nil
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			for _, needle := range needles {
				if bytes.Contains(data, []byte(needle)) {
					exposed = append(exposed, path)
					break
				}
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return exposed, nil
}
func TestGuestPersistedCredentialProbeHasPositiveControl(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "fixture")
	must(t, os.WriteFile(path, []byte("non-secret-credential-fixture"), 0600))
	exposed, err := guestCredentialExposure([]string{root}, []string{"non-secret-credential-fixture"})
	must(t, err)
	if len(exposed) != 1 || exposed[0] != path {
		t.Fatal("credential persistence control was not observable")
	}
	must(t, os.Remove(path))
	exposed, err = guestCredentialExposure([]string{root}, []string{"non-secret-credential-fixture"})
	must(t, err)
	if len(exposed) != 0 {
		t.Fatal("removed control is still exposed")
	}
}

// A guest's Hermes run starts on the lent model settings and key, and a
// resumed run finds the guest's own session again.
func TestRealGuestHermesRunResumes(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("shared CLI execution requires Linux")
	}
	if os.Getenv("LYK_REAL_CLI") != "1" {
		t.Skip("set LYK_REAL_CLI=1 to run signed-in CLIs")
	}
	bin, err := exec.LookPath("hermes")
	if err != nil {
		t.Skip("Hermes not installed")
	}
	base, err := os.UserHomeDir()
	must(t, err)
	// Not under /tmp, which Linux's sandbox replaces with an empty one.
	root, err := os.MkdirTemp(base, ".lyk-guest-hermes-")
	must(t, err)
	t.Cleanup(func() { os.RemoveAll(root) })
	d := &daemon{cfg: Config{Home: filepath.Join(root, "home"), StateDir: filepath.Join(root, "state")}}
	must(t, os.MkdirAll(d.cfg.Home, 0o700))
	must(t, os.MkdirAll(d.cfg.StateDir, 0o700))
	guest := uuid.NewString()
	run := filepath.Join(d.cfg.Home, "run")
	must(t, os.Mkdir(run, 0o700))
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Minute)
	defer cancel()
	backend, err := agent.New("hermes", bin)
	must(t, err)
	var transcript strings.Builder
	turn := func(prompt, resume string) agent.Result {
		t.Helper()
		config := guestACPHome(d.cfg.StateDir, guest, filepath.Base(run), "hermes")
		os.RemoveAll(filepath.Dir(config))
		defer os.RemoveAll(filepath.Dir(config))
		provider, key, err := d.guestKey("hermes")
		must(t, err)
		proxy, err := agent.StartKeyProxy(provider, func() string { return key })
		must(t, err)
		defer proxy.Close()
		must(t, agent.PrepareGuestHome("hermes", agent.AccountHome("hermes"), config, proxy.URL(), proxy.Key()))
		opts := agent.ExecOptions{Guest: true, Dir: run, ConfigHome: config, CacheDir: d.runCacheDir(guest), HomeSessions: d.homeSessions("hermes", guest),
			Resume: resume, Sandbox: d.cliSandbox(run, nil, false, guest),
			OnMessage: func(m agent.Message) error {
				if m.Type == "text" {
					transcript.Write(m.Content)
				}
				return nil
			}}
		transcript.Reset()
		session, err := backend.Execute(ctx, prompt, opts)
		must(t, err)
		res := <-session.Done
		if res.Err != nil {
			t.Fatalf("guest turn (resume %q): %v", resume, res.Err)
		}
		return res
	}
	marker := "guest-memory-" + uuid.NewString()
	first := turn("Remember this marker: "+marker+". Use no tools. Reply only with ok.", "")
	if first.SessionID == "" {
		t.Fatal("the first guest turn named no session")
	}
	turn("What marker did I ask you to remember? Use no tools. Reply only with that marker.", first.SessionID)
	if !strings.Contains(transcript.String(), marker) {
		t.Fatalf("resumed guest turn lost the marker: %q", transcript.String())
	}
	if _, err := os.Stat(d.homeSessions("hermes", "")); err == nil {
		t.Fatal("a guest's session was kept among the owner's")
	}
}
