package plugins

import (
	"bytes"
	"context"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

var (
	ErrNotOAuth                = errors.New("the server does not ask for OAuth sign-in")
	ErrUnsupportedAuthServer   = errors.New("the authorization server does not support authorization code with S256")
	ErrRegistrationUnsupported = errors.New("the authorization server does not offer dynamic client registration")
	ErrInvalidGrant            = errors.New("the refresh token was rejected")
	ErrInvalidState            = errors.New("invalid state")
)

const (
	requestTimeout = 10 * time.Second
	bodyLimit      = 1 << 20
)

var resourceMetadata = regexp.MustCompile("resource_metadata=\"([^\"]+)\"")

// Discovery is what start needs to know about a vendor's MCP server and its authorization server.
type Discovery struct {
	Resource              string   `json:"resource"`
	Issuer                string   `json:"issuer"`
	AuthorizationEndpoint string   `json:"authorization_endpoint"`
	TokenEndpoint         string   `json:"token_endpoint"`
	RegistrationEndpoint  string   `json:"registration_endpoint,omitempty"`
	RevocationEndpoint    string   `json:"revocation_endpoint,omitempty"`
	Scopes                []string `json:"scopes,omitempty"`
	AuthMethods           []string `json:"token_endpoint_auth_methods_supported,omitempty"`
}

const maxRedirects = 5

// safeRedirects never follows a redirect of a non-GET/HEAD request, so a 307 or 308 cannot resend a body that
// carries tokens or client secrets. Metadata GETs follow at most maxRedirects hops and only to https URLs.
func safeRedirects(req *http.Request, via []*http.Request) error {
	if m := via[0].Method; m != http.MethodGet && m != http.MethodHead {
		return http.ErrUseLastResponse
	}
	if req.URL.Scheme != "https" {
		return fmt.Errorf("refusing redirect to non-https URL %q", req.URL.Redacted())
	}
	if len(via) > maxRedirects {
		return errors.New("too many redirects")
	}
	return nil
}

func do(ctx context.Context, hc *http.Client, req *http.Request) (*http.Response, []byte, error) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	guarded := *hc
	guarded.CheckRedirect = safeRedirects
	res, err := guarded.Do(req.WithContext(ctx))
	if err != nil {
		return nil, nil, err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, bodyLimit))
	return res, body, err
}

func getJSON(ctx context.Context, hc *http.Client, target string, into any) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Accept", "application/json")
	res, body, err := do(ctx, hc, req)
	if err != nil {
		return 0, err
	}
	if res.StatusCode != http.StatusOK {
		return res.StatusCode, fmt.Errorf("GET %s: status %d", target, res.StatusCode)
	}
	return res.StatusCode, json.Unmarshal(body, into)
}

// sameURL compares two URLs, ignoring one trailing slash.
func sameURL(a, b string) bool {
	return a != "" && strings.TrimSuffix(a, "/") == strings.TrimSuffix(b, "/")
}

func httpsURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return nil, fmt.Errorf("%q is not an https URL", raw)
	}
	return u, nil
}

type asMeta struct {
	Issuer                string   `json:"issuer"`
	AuthorizationEndpoint string   `json:"authorization_endpoint"`
	TokenEndpoint         string   `json:"token_endpoint"`
	RegistrationEndpoint  string   `json:"registration_endpoint"`
	RevocationEndpoint    string   `json:"revocation_endpoint"`
	ResponseTypes         []string `json:"response_types_supported"`
	CodeChallengeMethods  []string `json:"code_challenge_methods_supported"`
	AuthMethods           []string `json:"token_endpoint_auth_methods_supported"`
}

type protectedResource struct {
	Resource             string   `json:"resource"`
	AuthorizationServers []string `json:"authorization_servers"`
	Scopes               []string `json:"scopes_supported"`
}

// protectedResourceURLs lists the RFC 9728 section 3.1 well-known metadata URLs for a resource: path-scoped, then root.
func protectedResourceURLs(su *url.URL) []string {
	root := su.Scheme + "://" + su.Host + "/.well-known/oauth-protected-resource"
	if p := strings.Trim(su.Path, "/"); p != "" {
		return []string{root + "/" + p, root}
	}
	return []string{root}
}

// Discover follows RFC 9728 (protected resource metadata) and RFC 8414 (authorization server metadata).
func Discover(ctx context.Context, hc *http.Client, serverURL string) (Discovery, error) {
	var d Discovery
	su, err := httpsURL(serverURL)
	if err != nil {
		return d, err
	}
	init := bytes.NewBufferString(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"lykeion","version":"1"}}}`)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, serverURL, init)
	if err != nil {
		return d, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	res, _, err := do(ctx, hc, req)
	if err != nil {
		return d, err
	}
	var resource protectedResource
	challenge := res.Header.Get("WWW-Authenticate")
	m := resourceMetadata.FindStringSubmatch(challenge)
	if res.StatusCode == http.StatusUnauthorized && strings.HasPrefix(strings.ToLower(challenge), "bearer") && m != nil {
		// RFC 9728 section 5.1: the server named its metadata document.
		if _, err := httpsURL(m[1]); err != nil {
			return d, err
		}
		if _, err := getJSON(ctx, hc, m[1], &resource); err != nil {
			return d, err
		}
	} else {
		// RFC 9728 section 3.1: servers that answer initialize without a challenge (Google's MCP servers only
		// demand a token on tools/call), or challenge without resource_metadata, still publish metadata at the
		// well-known URL, path-scoped first.
		found := false
		for _, metaURL := range protectedResourceURLs(su) {
			var r protectedResource
			if _, err := getJSON(ctx, hc, metaURL, &r); err == nil && len(r.AuthorizationServers) > 0 {
				resource, found = r, true
				break
			}
		}
		if !found {
			return d, ErrNotOAuth
		}
	}
	// RFC 9728 section 3.3: the metadata must describe the resource it was fetched for.
	if !sameURL(resource.Resource, serverURL) || len(resource.AuthorizationServers) == 0 {
		return d, ErrUnsupportedAuthServer
	}
	issuer, err := httpsURL(resource.AuthorizationServers[0])
	if err != nil {
		return d, err
	}
	var meta asMeta
	base := issuer.Scheme + "://" + issuer.Host
	path := strings.TrimSuffix(issuer.Path, "/")
	if _, err := getJSON(ctx, hc, base+"/.well-known/oauth-authorization-server"+path, &meta); err != nil {
		meta = asMeta{}
		if _, err := getJSON(ctx, hc, base+path+"/.well-known/openid-configuration", &meta); err != nil {
			return d, err
		}
	}
	// RFC 8414 section 3.3: the issuer must equal the authorization server URL the metadata was fetched for.
	if !sameURL(meta.Issuer, resource.AuthorizationServers[0]) {
		return d, ErrUnsupportedAuthServer
	}
	if !slices.Contains(meta.CodeChallengeMethods, "S256") || !slices.Contains(meta.ResponseTypes, "code") {
		return d, ErrUnsupportedAuthServer
	}
	for _, e := range []string{meta.AuthorizationEndpoint, meta.TokenEndpoint} {
		if _, err := httpsURL(e); err != nil {
			return d, err
		}
	}
	for _, e := range []string{meta.RegistrationEndpoint, meta.RevocationEndpoint} {
		if e != "" {
			if _, err := httpsURL(e); err != nil {
				return d, err
			}
		}
	}
	return Discovery{Resource: serverURL, Issuer: meta.Issuer, AuthorizationEndpoint: meta.AuthorizationEndpoint, TokenEndpoint: meta.TokenEndpoint,
		RegistrationEndpoint: meta.RegistrationEndpoint, RevocationEndpoint: meta.RevocationEndpoint, Scopes: resource.Scopes, AuthMethods: meta.AuthMethods}, nil
}

// Client is a registered OAuth client.
type Client struct {
	ID     string `json:"client_id"`
	Secret string `json:"client_secret,omitempty"`
	// TokenEndpointAuthMethod is client_secret_basic, client_secret_post or none. Empty means client_secret_basic
	// when there is a secret and none otherwise.
	TokenEndpointAuthMethod string `json:"token_endpoint_auth_method,omitempty"`
}

// authMethod is the token endpoint auth method Lykeion registers with: client_secret_basic, then
// client_secret_post, then none. RFC 8414 section 2: a server that lists no methods takes client_secret_basic.
func authMethod(supported []string) (string, bool) {
	if len(supported) == 0 {
		return "client_secret_basic", true
	}
	for _, m := range []string{"client_secret_basic", "client_secret_post", "none"} {
		if slices.Contains(supported, m) {
			return m, true
		}
	}
	return "", false
}

func (c Client) method() string {
	switch {
	case c.TokenEndpointAuthMethod != "":
		return c.TokenEndpointAuthMethod
	case c.Secret != "":
		return "client_secret_basic"
	default:
		return "none"
	}
}

// Register performs RFC 7591 dynamic client registration for Lykeion's redirect URI.
func Register(ctx context.Context, hc *http.Client, d Discovery, redirectURI string) (Client, error) {
	var c Client
	if d.RegistrationEndpoint == "" {
		return c, ErrRegistrationUnsupported
	}
	method, ok := authMethod(d.AuthMethods)
	if !ok {
		return c, ErrRegistrationUnsupported
	}
	body, _ := json.Marshal(map[string]any{
		"client_name": "Lykeion", "redirect_uris": []string{redirectURI}, "grant_types": []string{"authorization_code", "refresh_token"},
		"response_types": []string{"code"}, "token_endpoint_auth_method": method,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.RegistrationEndpoint, bytes.NewReader(body))
	if err != nil {
		return c, err
	}
	req.Header.Set("Content-Type", "application/json")
	res, raw, err := do(ctx, hc, req)
	if err != nil {
		return c, err
	}
	if res.StatusCode != http.StatusOK && res.StatusCode != http.StatusCreated {
		return c, fmt.Errorf("registration: status %d%s", res.StatusCode, registrationDetail(raw))
	}
	if err := json.Unmarshal(raw, &c); err != nil || c.ID == "" {
		return Client{}, errors.New("registration returned no client_id")
	}
	if c.TokenEndpointAuthMethod == "" { // RFC 7591 section 3.2.1: the server echoes the method; fall back to ours
		c.TokenEndpointAuthMethod = method
	}
	return c, nil
}

// NewPKCE returns a 64-byte code verifier and its S256 challenge.
func NewPKCE() (verifier, challenge string) {
	b := make([]byte, 64)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	verifier = base64.RawURLEncoding.EncodeToString(b)
	return verifier, Challenge(verifier)
}

func Challenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func stateKey(secret []byte) ([]byte, error) {
	return hkdf.Key(sha256.New, secret, nil, "lykeion plugin oauth state", 32)
}

// SignState returns base64url(workspace || state id) "." base64url(HMAC-SHA256).
func SignState(secret []byte, ws, id uuid.UUID) (string, error) {
	key, err := stateKey(secret)
	if err != nil {
		return "", err
	}
	payload := append(ws[:], id[:]...)
	mac := hmac.New(sha256.New, key)
	mac.Write(payload)
	return base64.RawURLEncoding.EncodeToString(payload) + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}

// VerifyState checks the HMAC in constant time and returns the workspace and state ids.
func VerifyState(secret []byte, state string) (ws, id uuid.UUID, err error) {
	left, right, ok := strings.Cut(state, ".")
	if !ok {
		return ws, id, ErrInvalidState
	}
	payload, err1 := base64.RawURLEncoding.DecodeString(left)
	sig, err2 := base64.RawURLEncoding.DecodeString(right)
	key, err3 := stateKey(secret)
	if err1 != nil || err2 != nil || err3 != nil || len(payload) != 32 {
		return ws, id, ErrInvalidState
	}
	mac := hmac.New(sha256.New, key)
	mac.Write(payload)
	if !hmac.Equal(sig, mac.Sum(nil)) {
		return ws, id, ErrInvalidState
	}
	copy(ws[:], payload[:16])
	copy(id[:], payload[16:])
	return ws, id, nil
}

// AuthorizeParams are the inputs of the authorization URL.
type AuthorizeParams struct {
	Endpoint, ClientID, RedirectURI, Scope, State, Challenge, Resource string
	Google                                                             bool
}

func AuthorizeURL(p AuthorizeParams) string {
	q := url.Values{}
	q.Set("response_type", "code")
	q.Set("client_id", p.ClientID)
	q.Set("redirect_uri", p.RedirectURI)
	if p.Scope != "" {
		q.Set("scope", p.Scope)
	}
	q.Set("state", p.State)
	q.Set("code_challenge", p.Challenge)
	q.Set("code_challenge_method", "S256")
	q.Set("resource", p.Resource)
	if p.Google {
		q.Set("access_type", "offline")
		q.Set("prompt", "consent")
	}
	sep := "?"
	if strings.Contains(p.Endpoint, "?") {
		sep = "&"
	}
	return p.Endpoint + sep + q.Encode()
}

// Token is a token endpoint answer.
type Token struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	TokenType    string `json:"token_type"`
	Scope        string `json:"scope"`
	ExpiresIn    int    `json:"expires_in"`
}

func (t Token) ExpiresAt(now time.Time) time.Time {
	if t.ExpiresIn <= 0 {
		return now.Add(time.Hour)
	}
	return now.Add(time.Duration(t.ExpiresIn) * time.Second)
}

func form(ctx context.Context, hc *http.Client, endpoint string, c Client, v url.Values) (*http.Response, []byte, error) {
	basic := false
	switch c.method() {
	case "client_secret_post":
		v.Set("client_id", c.ID)
		v.Set("client_secret", c.Secret)
	case "none":
		v.Set("client_id", c.ID)
	default:
		basic = true
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(v.Encode()))
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	if basic { // RFC 6749 section 2.3.1: both parts are form-urlencoded before Basic encoding
		req.SetBasicAuth(url.QueryEscape(c.ID), url.QueryEscape(c.Secret))
	}
	return do(ctx, hc, req)
}

func tokenAnswer(res *http.Response, raw []byte) (Token, error) {
	var t Token
	if res.StatusCode != http.StatusOK {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(raw, &e)
		if e.Error == "invalid_grant" {
			return t, ErrInvalidGrant
		}
		return t, fmt.Errorf("token endpoint: status %d", res.StatusCode)
	}
	if err := json.Unmarshal(raw, &t); err != nil || t.AccessToken == "" {
		return Token{}, errors.New("token endpoint returned no access_token")
	}
	return t, nil
}

func Exchange(ctx context.Context, hc *http.Client, d Discovery, c Client, code, verifier, redirectURI string) (Token, error) {
	res, raw, err := form(ctx, hc, d.TokenEndpoint, c, url.Values{"grant_type": {"authorization_code"}, "code": {code}, "code_verifier": {verifier}, "redirect_uri": {redirectURI}, "resource": {d.Resource}})
	if err != nil {
		return Token{}, err
	}
	return tokenAnswer(res, raw)
}

func Refresh(ctx context.Context, hc *http.Client, tokenEndpoint, resource string, c Client, refreshToken string) (Token, error) {
	res, raw, err := form(ctx, hc, tokenEndpoint, c, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refreshToken}, "resource": {resource}})
	if err != nil {
		return Token{}, err
	}
	t, err := tokenAnswer(res, raw)
	if err == nil && t.RefreshToken == "" {
		t.RefreshToken = refreshToken
	}
	return t, err
}

// Revoke implements RFC 7009. Callers log a failure without secrets and carry on.
func Revoke(ctx context.Context, hc *http.Client, endpoint string, c Client, token, hint string) error {
	res, _, err := form(ctx, hc, endpoint, c, url.Values{"token": {token}, "token_type_hint": {hint}})
	if err != nil {
		return err
	}
	if res.StatusCode >= 300 {
		return fmt.Errorf("revocation: status %d", res.StatusCode)
	}
	return nil
}

const registrationDetailLimit = 200

// secretLike matches runs that may be tokens: long opaque strings with a digit (JWTs, keys). Short words and
// snake_case error codes such as registration_not_supported carry no digit, so they stay readable.
var secretLike = regexp.MustCompile(`[A-Za-z0-9_\-.]*[0-9][A-Za-z0-9_\-.]*`)

const secretLikeMin = 20

// registrationDetail summarises a refused dynamic client registration response for logs: the RFC 7591
// "error" code and "error_description" when the body is JSON, otherwise a short snippet of the body.
// The result is scrubbed of token-shaped strings, stripped of control characters and capped, and starts
// with ": " when it is not empty. It never changes which error the caller maps the failure to.
func registrationDetail(raw []byte) string {
	var body struct {
		Error       string `json:"error"`
		Description string `json:"error_description"`
	}
	var detail string
	if err := json.Unmarshal(raw, &body); err == nil && (body.Error != "" || body.Description != "") {
		detail = strings.TrimSpace(body.Error)
		if d := strings.TrimSpace(body.Description); d != "" {
			if detail != "" {
				detail += ": "
			}
			detail += d
		}
	} else if err != nil {
		detail = string(raw)
	}
	detail = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, detail)
	detail = secretLike.ReplaceAllStringFunc(detail, func(s string) string {
		if len(s) >= secretLikeMin {
			return "[redacted]"
		}
		return s
	})
	detail = strings.Join(strings.Fields(detail), " ")
	if len(detail) > registrationDetailLimit {
		cut := registrationDetailLimit
		for cut > 0 && !utf8.RuneStart(detail[cut]) {
			cut--
		}
		detail = detail[:cut] + "…"
	}
	if detail == "" {
		return ""
	}
	return ": " + detail
}
