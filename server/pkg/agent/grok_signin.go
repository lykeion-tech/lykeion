package agent

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// A Grok run never sees the person's ~/.grok/auth.json. The daemon puts a copy
// in the run's home and is the one place that renews: it has the person's own
// `grok` renew the real file, then replaces the copies.

// grokRenewBefore is how long before the sign-in expires it is renewed. Grok
// renews by itself only in the last 300 s.
const grokRenewBefore = 10 * time.Minute

var (
	grokRenewTimeout = 30 * time.Second
	// grokKeepEvery is how often a run's copy is replaced, and the least time
	// between two renewals: runs don't wait one after another for the same
	// failure.
	grokKeepEvery = time.Minute

	// grokSignInLock is held through check, renewal and re-read, so who waits
	// for it sees the new token. A channel, so that a run that ends can stop
	// waiting.
	grokSignInLock = make(chan struct{}, 1)
	grokRenewed    time.Time // the last renewal's end, under the lock
)

// errGrokSignIn stands for the JSON error, which can quote the file.
var errGrokSignIn = errors.New("Grok's auth.json is not a JSON object")

// grokLentSignIn is auth.json without any entry's refresh_token, so a run's
// Grok never renews on its own. expires is the latest entry's expiry, zero
// when none has one.
func grokLentSignIn(data []byte) (lent []byte, expires time.Time, err error) {
	var entries map[string]json.RawMessage
	if json.Unmarshal(data, &entries) != nil || entries == nil {
		return nil, time.Time{}, errGrokSignIn
	}
	for name, raw := range entries {
		var entry map[string]json.RawMessage
		if json.Unmarshal(raw, &entry) != nil {
			continue // not a sign-in entry
		}
		delete(entry, "refresh_token")
		if at := grokExpiry(entry["expires_at"]); at.After(expires) {
			expires = at
		}
		if entries[name], err = json.Marshal(entry); err != nil {
			return nil, time.Time{}, errGrokSignIn
		}
	}
	if lent, err = json.Marshal(entries); err != nil {
		return nil, time.Time{}, errGrokSignIn
	}
	return lent, expires, nil
}

// grokExpiry reads RFC 3339 text, or a Unix time in seconds or milliseconds.
// Anything else is no expiry.
func grokExpiry(raw json.RawMessage) time.Time {
	var at time.Time
	if json.Unmarshal(raw, &at) == nil {
		return at
	}
	const maxSeconds = 1e11 // past the year 5000
	var n float64
	if json.Unmarshal(raw, &n) != nil || n <= 0 || n > maxSeconds*1000 {
		return time.Time{}
	}
	if n > maxSeconds {
		n /= 1000
	}
	return time.Unix(int64(math.Round(n)), 0)
}

// grokRenew has the person's own grok renew their sign-in, outside the
// sandbox. Its output is dropped: it could hold account details.
var grokRenew = func(ctx context.Context, bin, owner string) error {
	dir, err := os.MkdirTemp("", "lyk-renew-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	cmd := exec.CommandContext(ctx, bin, "models")
	if err := configureGroup(cmd); err != nil {
		return err
	}
	cmd.WaitDelay = time.Second
	cmd.Dir = dir
	for _, entry := range os.Environ() {
		u := strings.ToUpper(entry)
		if !strings.HasPrefix(u, "LYK_") && !strings.HasPrefix(u, "LYKEION_") && !strings.HasPrefix(u, "GROK_") {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	cmd.Env = append(cmd.Env, "HOME="+owner, "GROK_DISABLE_AUTOUPDATER=1",
		"GROK_AUTH_EARLY_INVALIDATION_SECS="+strconv.Itoa(int(grokRenewBefore.Seconds())))
	return cmd.Run()
}

// currentGrokSignIn is what to lend now, renewed first if it expires soon. A
// failed renewal is logged, and the token still at hand is lent.
func currentGrokSignIn(ctx context.Context, bin, owner string) ([]byte, error) {
	select {
	case grokSignInLock <- struct{}{}:
		defer func() { <-grokSignInLock }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	read := func() ([]byte, time.Time, error) {
		data, err := readRegular(filepath.Join(owner, ".grok", "auth.json"))
		if err != nil {
			return nil, time.Time{}, err
		}
		return grokLentSignIn(data)
	}
	lent, expires, err := read()
	if err != nil || expires.IsZero() || time.Until(expires) >= grokRenewBefore || time.Since(grokRenewed) < grokKeepEvery {
		return lent, err
	}
	// The end of a run doesn't cut the renewal short: grok may be writing the
	// person's file.
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), grokRenewTimeout)
	defer cancel()
	if err := grokRenew(rctx, bin, owner); err != nil {
		slog.Warn("renew Grok sign-in", "err", err)
	}
	grokRenewed = time.Now()
	if renewed, _, err := read(); err == nil {
		lent = renewed
	}
	return lent, nil
}

// lendGrokSignIn puts a copy of the owner's sign-in in a run's home, renewed
// first if it expires soon. Signed out, it does nothing, and Grok itself asks
// for the sign-in.
func lendGrokSignIn(ctx context.Context, bin, owner, home string) error {
	lent, err := currentGrokSignIn(ctx, bin, owner)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	// The run can change its home meanwhile, even swap it for a link.
	parent, err := os.OpenRoot(filepath.Dir(home))
	if err != nil {
		return err
	}
	defer parent.Close()
	r, err := openDirRoot(parent, filepath.Base(home))
	if err != nil {
		return err
	}
	defer r.Close()
	return writePrivateIn(r, "auth.json", lent)
}

// keepGrokSignIn lends the sign-in again every minute until ctx ends, so a
// long run always holds a valid one.
func keepGrokSignIn(ctx context.Context, bin, owner, home string) {
	tick := time.NewTicker(grokKeepEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		if err := lendGrokSignIn(ctx, bin, owner, home); err != nil && ctx.Err() == nil {
			slog.Warn("lend Grok sign-in", "path", home, "err", err)
		}
	}
}
