package workspacemcp

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"lykeion/server/internal/plugins"
)

// OAuthBundle is the sign-in a workspace owner or admin granted to Lykeion for one remote MCP server. It lives
// inside the sealed Config, so it is encrypted at rest and never leaves the server.
type OAuthBundle struct {
	Issuer             string `json:"issuer,omitempty"`
	TokenEndpoint      string `json:"token_endpoint"`
	RevocationEndpoint string `json:"revocation_endpoint,omitempty"`
	ClientID           string `json:"client_id"`
	ClientSecret       string `json:"client_secret,omitempty"`
	// TokenEndpointAuthMethod is how the client authenticates at the token endpoint. Bundles saved before it was
	// recorded leave it empty, which means client_secret_basic with a secret and none without one.
	TokenEndpointAuthMethod string    `json:"token_endpoint_auth_method,omitempty"`
	Resource                string    `json:"resource"`
	Scope                   string    `json:"scope,omitempty"`
	AccessToken             string    `json:"access_token"`
	RefreshToken            string    `json:"refresh_token,omitempty"`
	ExpiresAt               time.Time `json:"expires_at"`
}

// Client is the OAuth client the bundle signs in with.
func (o *OAuthBundle) Client() plugins.Client {
	return plugins.Client{ID: o.ClientID, Secret: o.ClientSecret, TokenEndpointAuthMethod: o.TokenEndpointAuthMethod}
}

// refreshWindow is how long before expiry the broker already refreshes.
const refreshWindow = 60 * time.Second

// NeedsReconnect is the tool error for a plugin whose sign-in no longer works.
type NeedsReconnect struct{ Name string }

func (e *NeedsReconnect) Error() string {
	return e.Name + " needs to be reconnected by a workspace owner or admin."
}

// refresher renews one server's access token. mu is shared by every run that uses the server, so concurrent runs
// refresh once: a waiter re-reads the stored bundle after it gets the lock and finds the new token.
type refresher struct {
	mu     *sync.Mutex
	hc     *http.Client
	now    func() time.Time
	name   string
	load   func(ctx context.Context) (c Config, revision int64, needsReconnect bool, err error)
	save   func(ctx context.Context, c Config, revision int64) error
	expire func(ctx context.Context) error
	failed atomic.Pointer[NeedsReconnect]
	last   atomic.Pointer[string] // the access token token() handed out most recently, for scrub
}

// lastToken is the access token most recently handed to the transport, or "". r may be nil.
func (r *refresher) lastToken() string {
	if r == nil {
		return ""
	}
	if t := r.last.Load(); t != nil {
		return *t
	}
	return ""
}

func (r *refresher) issue(token string) (string, error) {
	r.last.Store(&token)
	return token, nil
}

func (r *refresher) fail(ctx context.Context) error {
	_ = r.expire(ctx)
	e := &NeedsReconnect{r.name}
	r.failed.Store(e)
	return e
}

// token returns a bearer token. rejected is the token the server just answered 401 to, or "".
func (r *refresher) token(ctx context.Context, rejected string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	c, revision, reconnect, err := r.load(ctx)
	if err != nil {
		slog.Warn("workspace MCP oauth load failed", "plugin", r.name, "operation", "oauth_load", "err", err.Error())
		return "", ErrBroker
	}
	if reconnect || c.OAuth == nil {
		e := &NeedsReconnect{r.name}
		r.failed.Store(e)
		return "", e
	}
	o := *c.OAuth
	valid := o.ExpiresAt.Sub(r.now()) > refreshWindow
	if valid && (rejected == "" || o.AccessToken != rejected) {
		return r.issue(o.AccessToken)
	}
	if o.RefreshToken == "" {
		return "", r.fail(ctx)
	}
	token, err := r.refresh(ctx, c, revision)
	if errors.Is(err, plugins.ErrInvalidGrant) {
		// Another server process may have refreshed first: the vendor rotated the refresh token we sent and that
		// process stored the new one. Use its sign-in, refreshing once more if it is already expiring, before
		// calling the sign-in dead.
		if cur, rev, reconnect, lerr := r.load(ctx); lerr == nil && !reconnect && cur.OAuth != nil && cur.OAuth.RefreshToken != o.RefreshToken {
			n := cur.OAuth
			switch {
			case n.ExpiresAt.Sub(r.now()) > refreshWindow && n.AccessToken != rejected:
				return r.issue(n.AccessToken)
			case n.RefreshToken != "":
				token, err = r.refresh(ctx, cur, rev)
			}
		}
	}
	if errors.Is(err, plugins.ErrInvalidGrant) {
		return "", r.fail(ctx)
	}
	if err != nil {
		return "", err
	}
	return r.issue(token)
}

// refresh redeems c's refresh token and stores the new bundle at revision. It returns plugins.ErrInvalidGrant when
// the vendor refused the refresh token and ErrBroker for any other failure.
func (r *refresher) refresh(ctx context.Context, c Config, revision int64) (string, error) {
	o := *c.OAuth
	t, err := plugins.Refresh(ctx, r.hc, o.TokenEndpoint, o.Resource, o.Client(), o.RefreshToken)
	if errors.Is(err, plugins.ErrInvalidGrant) {
		return "", err
	}
	if err != nil {
		slog.Warn("workspace MCP oauth refresh failed", "plugin", r.name, "operation", "oauth_refresh", "err", scrubError(err, c))
		return "", ErrBroker
	}
	o.AccessToken = t.AccessToken
	if t.RefreshToken != "" {
		o.RefreshToken = t.RefreshToken
	}
	if t.Scope != "" {
		o.Scope = t.Scope
	}
	o.ExpiresAt = t.ExpiresAt(r.now())
	c.OAuth = &o
	if err := r.save(ctx, c, revision); err != nil {
		// The vendor may already have rotated the refresh token. If an owner reconnected meanwhile, their fresh
		// sign-in supersedes ours; use it. Otherwise report the failure.
		if cur, rev, reconnect, lerr := r.load(ctx); lerr == nil && !reconnect && rev != revision && cur.OAuth != nil && cur.OAuth.ExpiresAt.Sub(r.now()) > refreshWindow {
			return cur.OAuth.AccessToken, nil
		}
		slog.Warn("workspace MCP oauth save failed", "plugin", r.name, "operation", "oauth_save", "err", scrubError(err, c))
		return "", ErrBroker
	}
	return o.AccessToken, nil
}

// oauthTransport sends the current bearer token with every request. A 401 refreshes once and retries once; a second
// 401 means the vendor no longer accepts the sign-in.
type oauthTransport struct {
	base http.RoundTripper
	src  *refresher
}

func (t oauthTransport) send(r *http.Request, token string) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+token)
	return t.base.RoundTrip(r)
}

func (t oauthTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	token, err := t.src.token(r.Context(), "")
	if err != nil {
		return nil, err
	}
	res, err := t.send(r, token)
	if err != nil || res.StatusCode != http.StatusUnauthorized {
		return res, err
	}
	retry := r
	if r.Body != nil && r.Body != http.NoBody {
		if r.GetBody == nil {
			return res, nil
		}
		body, err := r.GetBody()
		if err != nil {
			return res, nil
		}
		retry = r.Clone(r.Context())
		retry.Body = body
	}
	res.Body.Close()
	fresh, err := t.src.token(r.Context(), token)
	if err != nil {
		return nil, err
	}
	res, err = t.send(retry, fresh)
	if err == nil && res.StatusCode == http.StatusUnauthorized {
		res.Body.Close()
		return nil, t.src.fail(r.Context())
	}
	return res, err
}

// explain turns a transport failure into NeedsReconnect when the sign-in is what failed; src may be nil.
func (r *refresher) explain(err error) error {
	if r != nil {
		if e := r.failed.Load(); e != nil {
			return e
		}
	}
	return err
}
