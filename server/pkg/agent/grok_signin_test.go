//go:build unix

package agent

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
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// grokAuth is a made-up auth.json. Like the real one, key and refresh_token
// are the same value.
func grokAuth(token string, left time.Duration) string {
	return fmt.Sprintf(`{"cursor::session":{"auth_mode":"oidc","expires_at":%q,"key":%q,"refresh_token":%q}}`,
		time.Now().Add(left).UTC().Format(time.RFC3339), token, token)
}

// grokOwner makes an owner's home signed in with auth.
func grokOwner(t *testing.T, auth string) string {
	t.Helper()
	owner := t.TempDir()
	writeGrokAuth(t, owner, auth)
	return owner
}

func writeGrokAuth(t *testing.T, owner, auth string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(owner, ".grok"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writePrivate(filepath.Join(owner, ".grok", "auth.json"), []byte(auth)); err != nil {
		t.Fatal(err)
	}
}

// fakeGrokRenew replaces `grok models`, as if none had run yet.
func fakeGrokRenew(t *testing.T, renew func(ctx context.Context, bin, owner string) error) {
	t.Helper()
	old := grokRenew
	grokRenew, grokRenewed = renew, time.Time{}
	t.Cleanup(func() { grokRenew, grokRenewed = old, time.Time{} })
}

func setDuration(t *testing.T, v *time.Duration, d time.Duration) {
	old := *v
	*v = d
	t.Cleanup(func() { *v = old })
}

// lentKey is the key in a run home's auth.json, which must hold no
// refresh_token.
func lentKey(t *testing.T, home string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(home, "auth.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "refresh_token") {
		t.Errorf("a refresh_token was lent")
	}
	var entries map[string]struct{ Key string }
	if err := json.Unmarshal(b, &entries); err != nil {
		t.Fatal(err)
	}
	return entries["cursor::session"].Key
}

func TestGrokLentSignIn(t *testing.T) {
	soon, later := time.Unix(1_800_000_000, 0), time.Unix(1_800_009_000, 0)
	for name, c := range map[string]struct {
		in, want string
		expires  time.Time
	}{
		"text":         {`{"a":{"key":"k","refresh_token":"k","expires_at":"2027-01-15T08:00:00Z","n":12345678901234567890}}`, `{"a":{"expires_at":"2027-01-15T08:00:00Z","key":"k","n":12345678901234567890}}`, soon},
		"latest":       {`{"a":{"refresh_token":"k","expires_at":1800009000},"b":{"refresh_token":"l","expires_at":1800000000}}`, `{"a":{"expires_at":1800009000},"b":{"expires_at":1800000000}}`, later},
		"milliseconds": {`{"a":{"expires_at":1800000000000}}`, `{"a":{"expires_at":1800000000000}}`, soon},
		"no expiry":    {`{"a":{"key":"k","refresh_token":"k"},"version":2}`, `{"a":{"key":"k"},"version":2}`, time.Time{}},
		"odd expiry":   {`{"a":{"expires_at":"soon"},"b":{"expires_at":null},"c":{"expires_at":-1},"d":{"expires_at":1e300},"e":{"expires_at":{}}}`, `{"a":{"expires_at":"soon"},"b":{"expires_at":null},"c":{"expires_at":-1},"d":{"expires_at":1e300},"e":{"expires_at":{}}}`, time.Time{}},
	} {
		lent, expires, err := grokLentSignIn([]byte(c.in))
		if err != nil || string(lent) != c.want || !expires.Equal(c.expires) {
			t.Errorf("%s: %s, %v, %v", name, lent, expires, err)
		}
	}
	for _, bad := range []string{"", "{", "[]", "null", `"fake-secret"`, `{"a":{}} fake-secret`} {
		_, _, err := grokLentSignIn([]byte(bad))
		if err == nil {
			t.Errorf("%q was accepted", bad)
		} else if strings.Contains(err.Error(), "secret") {
			t.Errorf("the error shows the file: %v", err)
		}
	}
}

func TestLendGrokSignInRenewsFirst(t *testing.T) {
	for _, c := range []struct {
		name    string
		left    time.Duration
		renewed int
		want    string
	}{{"fresh", grokRenewBefore + time.Minute, 0, "old"}, {"near expiry", grokRenewBefore - time.Minute, 1, "new"}, {"expired", -time.Hour, 1, "new"}} {
		t.Run(c.name, func(t *testing.T) {
			owner, home := grokOwner(t, grokAuth("old", c.left)), t.TempDir()
			real := filepath.Join(owner, ".grok", "auth.json")
			want, _ := os.ReadFile(real)
			calls := 0
			fakeGrokRenew(t, func(_ context.Context, bin, home string) error {
				if bin != "/fake/grok" || home != owner {
					t.Errorf("renewed with %s for %s", bin, home)
				}
				calls++
				want = []byte(grokAuth("new", 60*24*time.Hour))
				writeGrokAuth(t, owner, string(want))
				return nil
			})
			for range 2 {
				if err := lendGrokSignIn(t.Context(), "/fake/grok", owner, home); err != nil {
					t.Fatal(err)
				}
			}
			if calls != c.renewed || lentKey(t, home) != c.want {
				t.Errorf("%d renewals, lent %q", calls, lentKey(t, home))
			}
			if fi, err := os.Lstat(filepath.Join(home, "auth.json")); err != nil || fi.Mode() != 0o600 {
				t.Errorf("auth.json: %v, %v", fi, err)
			}
			if got, _ := os.ReadFile(real); string(got) != string(want) {
				t.Error("the real file was changed")
			}
			if got := files(t, home); !slices.Equal(got, []string{"auth.json"}) {
				t.Errorf("home holds %v", got)
			}
		})
	}
}

func TestKeepGrokSignIn(t *testing.T) {
	setDuration(t, &grokKeepEvery, 10*time.Millisecond)
	owner, home := grokOwner(t, grokAuth("old", time.Hour)), t.TempDir()
	fakeGrokRenew(t, func(context.Context, string, string) error {
		writeGrokAuth(t, owner, grokAuth("new", time.Hour))
		return nil
	})
	if err := lendGrokSignIn(t.Context(), "grok", owner, home); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	writeFiles(t, outside, "keep")
	lent := filepath.Join(home, "auth.json")
	if err := os.Remove(lent); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "keep"), lent); err != nil {
		t.Fatal(err)
	}
	writeGrokAuth(t, owner, grokAuth("old", time.Minute))
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { keepGrokSignIn(ctx, "grok", owner, home); close(done) }()
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if fi, err := os.Lstat(lent); err == nil && fi.Mode().IsRegular() && lentKey(t, home) == "new" {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the new token never reached the run")
		}
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("still renewing after the run")
	}
	if b, err := os.ReadFile(filepath.Join(outside, "keep")); err != nil || string(b) != "fixture keep" {
		t.Errorf("the link's target: %q, %v", b, err)
	}
}

// What a run does to its home never leads the write out of it, and a write
// that can't be made leaves nothing behind.
func TestLendGrokSignInHostileHome(t *testing.T) {
	owner := grokOwner(t, grokAuth("old", time.Hour))
	t.Run("folder", func(t *testing.T) {
		home := t.TempDir()
		writeFiles(t, home, "auth.json/x")
		if err := lendGrokSignIn(t.Context(), "grok", owner, home); err == nil {
			t.Error("no error")
		}
		if got := files(t, home); !slices.Equal(got, []string{"auth.json/x"}) {
			t.Errorf("home holds %v", got)
		}
	})
	t.Run("home swapped for a link", func(t *testing.T) {
		tmp := t.TempDir()
		writeFiles(t, tmp, "other/auth.json")
		for _, to := range []string{"other", filepath.Join(tmp, "other")} {
			home := filepath.Join(tmp, "home")
			os.Remove(home)
			if err := os.Symlink(to, home); err != nil {
				t.Fatal(err)
			}
			if err := lendGrokSignIn(t.Context(), "grok", owner, home); err == nil {
				t.Errorf("link to %s: no error", to)
			}
			dropSignIn(home)
			if b, _ := os.ReadFile(filepath.Join(tmp, "other/auth.json")); string(b) != "fixture other/auth.json" {
				t.Errorf("link to %s was followed", to)
			}
		}
	})
}

func TestGrokRenewalsDoNotOverlap(t *testing.T) {
	owner := grokOwner(t, grokAuth("old", time.Minute))
	var running, calls atomic.Int32
	fakeGrokRenew(t, func(context.Context, string, string) error {
		if running.Add(1) > 1 {
			t.Error("two renewals at once")
		}
		calls.Add(1)
		time.Sleep(50 * time.Millisecond)
		writeGrokAuth(t, owner, grokAuth("new", time.Hour))
		running.Add(-1)
		return nil
	})
	var wg sync.WaitGroup
	for range 10 {
		home := t.TempDir()
		wg.Go(func() {
			if err := lendGrokSignIn(t.Context(), "grok", owner, home); err != nil {
				t.Error(err)
			} else if key := lentKey(t, home); key != "new" {
				t.Errorf("lent %q", key)
			}
		})
	}
	wg.Wait()
	if calls.Load() != 1 {
		t.Errorf("%d renewals", calls.Load())
	}
}

func TestGrokSignedOut(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	fakeGrokRenew(t, func(context.Context, string, string) error { t.Error("renewed"); return nil })
	o, out := acpOptions(t)
	if _, res := runACPFixture(t, "grok", "auth", o); res.Reason != ReasonSignIn {
		t.Fatalf("%+v", res)
	}
	if got := acpRecords(t, out)[0].GrokFiles; slices.Contains(got, "auth.json") {
		t.Errorf("the run started with %v", got)
	}
}

func TestGrokRenewFails(t *testing.T) {
	setDuration(t, &grokRenewTimeout, 100*time.Millisecond)
	for name, renew := range map[string]func(ctx context.Context) error{
		"fails": func(context.Context) error { return errors.New("exit status 1") },
		"hangs": func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() },
	} {
		t.Run(name, func(t *testing.T) {
			owner := grokOwner(t, grokAuth("old", time.Minute))
			t.Setenv("HOME", owner)
			calls := 0
			fakeGrokRenew(t, func(ctx context.Context, _, _ string) error { calls++; return renew(ctx) })
			// A second run soon after doesn't wait for the same failure.
			for range 2 {
				o, out := acpOptions(t)
				if _, res := runACPFixture(t, "grok", "ok", o); res.Err != nil {
					t.Fatal(res.Err)
				}
				if got := acpRecords(t, out)[0].GrokAuth; !strings.Contains(got, `"key":"old"`) {
					t.Errorf("the run's sign-in: %q", got)
				}
			}
			if calls != 1 {
				t.Errorf("%d renewals", calls)
			}
		})
	}
}

// The real renewal, with a script in Grok's place.
func TestGrokRenewCommand(t *testing.T) {
	t.Setenv("LYK_TOKEN", "fake")
	t.Setenv("LYKEION_X", "fake")
	t.Setenv("GROK_HOME", "/elsewhere")
	t.Setenv("GROK_AUTH_EARLY_INVALIDATION_SECS", "1")
	owner, out := t.TempDir(), filepath.Join(t.TempDir(), "out")
	t.Setenv("OUT", out)
	bin := script(t, `{ echo "args $*"; echo "files $(ls -A)"; echo "stdin $(cat)"; env | grep -E '^(HOME=|GROK_|LYK)' | sort; } > "$OUT"`)
	if err := grokRenew(t.Context(), bin, owner); err != nil {
		t.Fatal(err)
	}
	want := "args models\nfiles \nstdin \nGROK_AUTH_EARLY_INVALIDATION_SECS=600\nGROK_DISABLE_AUTOUPDATER=1\nHOME=" + owner + "\n"
	if b, _ := os.ReadFile(out); string(b) != want {
		t.Errorf("got\n%s\nwant\n%s", b, want)
	}

	// Out of time, all it started ends with it.
	bin = script(t, `sleep 60 & echo $! > "$OUT.pid"; wait`)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	start := time.Now()
	if err := grokRenew(ctx, bin, owner); err == nil || time.Since(start) > 10*time.Second {
		t.Fatalf("%v after %v", err, time.Since(start))
	}
	b, err := os.ReadFile(out + ".pid")
	if err != nil {
		t.Fatal(err)
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	for end := time.Now().Add(5 * time.Second); syscall.Kill(pid, 0) == nil; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			syscall.Kill(pid, syscall.SIGKILL)
			t.Fatal("a child outlived the renewal")
		}
	}
}

// Whatever a run put in its place, or did to the home, the sign-in goes by
// name and the rest stays.
func TestDropSignIn(t *testing.T) {
	cases := map[string]func(home string) error{
		"file":      func(string) error { return nil },
		"home 0500": func(home string) error { return os.Chmod(home, 0o500) },
		"folder": func(home string) error {
			if err := os.Remove(filepath.Join(home, "auth.json")); err != nil {
				return err
			}
			if err := os.MkdirAll(filepath.Join(home, "auth.json", "x"), 0o700); err != nil {
				return err
			}
			return os.Chmod(filepath.Join(home, "auth.json"), 0o500)
		},
	}
	if runtime.GOOS == "darwin" {
		for _, name := range []string{"auth.json", "."} {
			cases["uchg "+name] = func(home string) error {
				return exec.Command("chflags", "uchg", filepath.Join(home, name)).Run()
			}
		}
	}
	for name, lock := range cases {
		t.Run(name, func(t *testing.T) {
			home := filepath.Join(t.TempDir(), "home")
			writeFiles(t, home, "auth.json", "sessions/s")
			if err := lock(home); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { removeRunHome(home) })
			dropSignIn(home)
			if _, err := os.Lstat(filepath.Join(home, "auth.json")); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("auth.json kept: %v", err)
			}
			if got := files(t, home); !slices.Equal(got, []string{"sessions/s"}) {
				t.Errorf("home holds %v", got)
			}
		})
	}
}

// A home with something locked too deep to unlock stays, without the sign-in.
func TestUnremovableRunHomeKeepsNoSignIn(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root removes it anyway")
	}
	home := filepath.Join(t.TempDir(), "home")
	bottom := filepath.Join(home, strings.Repeat("d/", unlockMaxDepth+1))
	writeFiles(t, home, "auth.json")
	if err := os.MkdirAll(filepath.Join(bottom, "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(bottom, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(bottom, 0o700) })
	removeRunHome(home)
	if _, err := os.Lstat(home); err != nil {
		t.Fatalf("the home was removed: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(home, "auth.json")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("auth.json kept: %v", err)
	}
}
