package handler

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"html/template"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/v9"

	"lykeion/server/internal/auth"
	"lykeion/server/internal/seal"
	db "lykeion/server/pkg/db/generated"
)

// The phone app's browser Google sign-in returns to the app, never to the
// dashboard. The app sends the SHA-256 of a secret verifier when it starts;
// the callback hands it a one-time code on its own scheme (or the verified
// https return link), and only the holder of the verifier can exchange that
// code for a mobile session, so another app that claims the scheme gains
// nothing.
var mobileSchemes = map[string]bool{"lykeion://auth": true}

// appReturnPath is the https page app links open in the app; the browser
// shows it only when the app could not take the link.
const appReturnPath = "/auth/app-return"

func (h *H) mobileRedirectAllowed(redirect string) bool {
	return mobileSchemes[redirect] || (strings.HasPrefix(h.PublicURL, "https://") && redirect == h.PublicURL+appReturnPath)
}

const mobileGoogleTTL = 2 * time.Minute

func validChallenge(c string) bool {
	raw, err := base64.RawURLEncoding.DecodeString(c)
	return err == nil && len(raw) == sha256.Size && len(c) == 43
}

type mobileGoogleGrant struct {
	Challenge string  `json:"challenge"`
	User      db.User `json:"user"`
}

func mobileGoogleKey(code string) string { return "mobile-google:" + auth.Hash(code) }

func withQuery(base string, q url.Values) string { return base + "?" + q.Encode() }

// mobileGoogleComplete stores the verified identity under a one-time code and
// returns the browser to the app.
func (h *H) mobileGoogleComplete(w http.ResponseWriter, r *http.Request, challenge, redirect string, u db.User) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		writeErr(w, http.StatusInternalServerError, "google sign-in is unavailable")
		return
	}
	code := base64.RawURLEncoding.EncodeToString(raw)
	grant, err := json.Marshal(mobileGoogleGrant{Challenge: challenge, User: u})
	if err == nil {
		err = h.Limit.R.Set(r.Context(), mobileGoogleKey(code), grant, mobileGoogleTTL).Err()
	}
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, "google sign-in is unavailable")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	http.Redirect(w, r, withQuery(redirect, url.Values{"code": {code}}), http.StatusFound)
}

// mobileCallbackErrors runs the rest of a phone sign-in's callback and, when
// it fails, sends the browser back to the app with the reason instead of
// leaving an error page in the sign-in sheet.
func mobileCallbackErrors(w http.ResponseWriter, r *http.Request, redirect string, next func(http.ResponseWriter)) {
	rec := &capture{header: http.Header{}}
	next(rec)
	if rec.status < 400 {
		for k, v := range rec.header {
			w.Header()[k] = v
		}
		w.WriteHeader(rec.status)
		_, _ = w.Write(rec.body)
		return
	}
	var body struct{ Error string }
	_ = json.Unmarshal(rec.body, &body)
	reason := map[int]string{http.StatusTooManyRequests: "rate_limited", http.StatusUnauthorized: "google_failed",
		http.StatusServiceUnavailable: "unavailable"}[rec.status]
	if reason == "" {
		reason = "failed"
	}
	if r.URL.Query().Get("error") == "access_denied" {
		reason = "cancelled"
	}
	signInEvent(r, "google_browser", "refused", nil, reason)
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, withQuery(redirect, url.Values{"error": {reason}, "message": {body.Error}}), http.StatusFound)
}

type capture struct {
	header http.Header
	status int
	body   []byte
}

func (c *capture) Header() http.Header { return c.header }
func (c *capture) Write(b []byte) (int, error) {
	if c.status == 0 {
		c.status = http.StatusOK
	}
	c.body = append(c.body, b...)
	return len(b), nil
}
func (c *capture) WriteHeader(status int) {
	if c.status == 0 {
		c.status = status
	}
}

// mobileGoogleExchange trades the one-time code and the verifier for a mobile
// session, once.
func (h *H) mobileGoogleExchange(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Code     string `json:"code"`
		Verifier string `json:"verifier"`
	}
	if err := readJSON(r, &in); err != nil || in.Code == "" || len(in.Verifier) < 43 || len(in.Verifier) > 128 {
		writeErr(w, http.StatusBadRequest, "code and verifier required")
		return
	}
	if h.limited(w, r, map[string]int{"google:mobile:ip:" + h.clientIP(r): 30}) {
		return
	}
	raw, err := h.Limit.R.GetDel(r.Context(), mobileGoogleKey(in.Code)).Bytes()
	if errors.Is(err, redis.Nil) {
		signInEvent(r, "google_browser", "refused", nil, "unknown_code")
		writeErr(w, http.StatusUnauthorized, "sign-in expired; start again")
		return
	}
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, "google sign-in is unavailable")
		return
	}
	var grant mobileGoogleGrant
	if err := json.Unmarshal(raw, &grant); err != nil {
		fail(w, r, err)
		return
	}
	sum := sha256.Sum256([]byte(in.Verifier))
	if subtle.ConstantTimeCompare([]byte(base64.RawURLEncoding.EncodeToString(sum[:])), []byte(grant.Challenge)) != 1 {
		signInEvent(r, "google_browser", "refused", nil, "verifier")
		writeErr(w, http.StatusUnauthorized, "sign-in expired; start again")
		return
	}
	h.issueMobileSession(w, r, grant.User, "google_browser")
}

// mobileGoogleIDToken signs in with the ID token Google's native sign-in gives
// the app, with no browser involved.
func (h *H) mobileGoogleIDToken(w http.ResponseWriter, r *http.Request) {
	var in struct {
		IDToken string `json:"id_token"`
	}
	if err := readJSON(r, &in); err != nil || in.IDToken == "" {
		writeErr(w, http.StatusBadRequest, "id_token required")
		return
	}
	if !h.GoogleIDTokens.Enabled() {
		writeErr(w, http.StatusNotFound, "google sign-in is not configured")
		return
	}
	if h.limited(w, r, map[string]int{"google:native:ip:" + h.clientIP(r): 30}) {
		return
	}
	claims, err := h.GoogleIDTokens.Verify(r.Context(), in.IDToken)
	if err != nil {
		signInEvent(r, "google_native", "refused", nil, "token")
		writeErr(w, http.StatusUnauthorized, "google sign-in failed")
		return
	}
	email, _ := claims["email"].(string)
	if verified, _ := claims["email_verified"].(bool); !verified || email == "" {
		signInEvent(r, "google_native", "refused", nil, "unverified_email")
		writeErr(w, http.StatusUnauthorized, "verify your Google email address, then try again")
		return
	}
	if h.limited(w, r, map[string]int{"google:email:" + normEmail(email): 5}) {
		return
	}
	sub, _ := claims.GetSubject()
	name, _ := claims["name"].(string)
	u, err := h.googleUser(r.Context(), sub, email, name)
	if err != nil {
		fail(w, r, err)
		return
	}
	h.issueMobileSession(w, r, u, "google_native")
}

// mobileApple signs in with Sign in with Apple. The app sends the raw nonce
// whose SHA-256 it gave Apple, so a captured token cannot be replayed.
func (h *H) mobileApple(w http.ResponseWriter, r *http.Request) {
	var in struct {
		IdentityToken string `json:"identity_token"`
		Nonce         string `json:"nonce"`
		Name          string `json:"name"`
		// AuthorizationCode is Apple's one-time code, exchanged for the refresh
		// token that deleting the account revokes.
		AuthorizationCode string `json:"authorization_code"`
	}
	if err := readJSON(r, &in); err != nil || in.IdentityToken == "" || len(in.Nonce) < 16 {
		writeErr(w, http.StatusBadRequest, "identity_token and nonce required")
		return
	}
	if !h.AppleIDTokens.Enabled() {
		writeErr(w, http.StatusNotFound, "apple sign-in is not configured")
		return
	}
	if h.limited(w, r, map[string]int{"apple:ip:" + h.clientIP(r): 30}) {
		return
	}
	claims, err := h.AppleIDTokens.Verify(r.Context(), in.IdentityToken)
	if err != nil {
		signInEvent(r, "apple", "refused", nil, "token")
		writeErr(w, http.StatusUnauthorized, "apple sign-in failed")
		return
	}
	sum := sha256.Sum256([]byte(in.Nonce))
	nonce, _ := claims["nonce"].(string)
	if subtle.ConstantTimeCompare([]byte(hex.EncodeToString(sum[:])), []byte(nonce)) != 1 {
		signInEvent(r, "apple", "refused", nil, "nonce")
		writeErr(w, http.StatusUnauthorized, "apple sign-in failed")
		return
	}
	sub, _ := claims.GetSubject()
	email, _ := claims["email"].(string)
	u, err := h.appleUser(r.Context(), sub, email, strings.TrimSpace(in.Name))
	if errors.Is(err, errNoEmail) {
		signInEvent(r, "apple", "refused", nil, "no_email")
		writeErr(w, http.StatusUnauthorized, "Apple didn't share your email. In Settings, remove Lykeion from Sign in with Apple and try again.")
		return
	}
	if err != nil {
		fail(w, r, err)
		return
	}
	if in.AuthorizationCode != "" {
		aud, _ := claims.GetAudience()
		if len(aud) > 0 {
			h.keepAppleToken(r.Context(), u.ID, aud[0], in.AuthorizationCode)
		}
	}
	h.issueMobileSession(w, r, u, "apple")
}

// keepAppleToken exchanges Apple's authorization code and keeps the refresh
// token sealed. Sign-in goes on without it: only revocation would miss it.
func (h *H) keepAppleToken(ctx context.Context, user uuid.UUID, client, code string) {
	if h.SignInWithApple == nil || h.Connectors == nil || len(h.Connectors.Secret) == 0 {
		return
	}
	refresh, err := h.SignInWithApple.Exchange(ctx, client, code)
	if err != nil {
		slog.Error("Apple sign-in token not kept", "user", user, "err", err)
		return
	}
	sealed, err := seal.Seal(h.Connectors.Secret, []byte(refresh), appleTokenAD(user))
	if err == nil {
		err = h.Store.Global().SetUserAppleToken(ctx, db.SetUserAppleTokenParams{UserID: user, Client: client, Ciphertext: sealed})
	}
	if err != nil {
		slog.Error("Apple sign-in token not kept", "user", user, "err", err)
	}
}

func appleTokenAD(user uuid.UUID) []byte { return []byte("apple-token/" + user.String()) }

// revokeAppleToken revokes the person's Sign in with Apple token, if one was
// kept. A failure is logged and doesn't stop the deletion: the person's right
// to delete comes first, and the token dies with the account's data anyway.
func (h *H) revokeAppleToken(ctx context.Context, user uuid.UUID) {
	row, err := h.Store.Global().GetUserAppleToken(ctx, user)
	if errors.Is(err, pgx.ErrNoRows) || h.SignInWithApple == nil {
		return
	}
	var refresh []byte
	if err == nil {
		if h.Connectors == nil {
			err = seal.ErrNoKey
		} else {
			refresh, err = seal.Open(h.Connectors.Secret, row.Ciphertext, appleTokenAD(user))
		}
	}
	if err == nil {
		err = h.SignInWithApple.Revoke(ctx, row.Client, string(refresh))
	}
	if err != nil {
		slog.Error("Apple sign-in token not revoked", "user", user, "err", err)
	}
}

var appReturnPage = template.Must(template.New("return").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="referrer" content="no-referrer"><title>Return to Lykeion</title>
<style>body{font:17px/1.5 system-ui,sans-serif;margin:0;display:grid;place-items:center;min-height:100vh;background:#fafaf8;color:#181816}
main{max-width:340px;padding:24px;text-align:center}a{display:inline-block;margin-top:16px;padding:12px 22px;border-radius:999px;background:#006dd5;color:#fff;text-decoration:none;font-weight:600}</style>
</head><body><main><h1 style="font-size:22px">Return to Lykeion</h1>
<p>{{if .Error}}Sign-in didn't finish. Open the app and try again.{{else}}You're signed in. Open the app to continue.{{end}}</p>
<a href="{{.Link}}">Open Lykeion</a></main></body></html>`))

// appReturn is the https sign-in return link. App links open it in the app;
// a browser that lands here instead offers to open the app with the same code.
func (h *H) appReturn(w http.ResponseWriter, r *http.Request) {
	q := url.Values{}
	for _, k := range []string{"code", "error"} {
		if v := r.URL.Query().Get(k); v != "" {
			q.Set(k, v)
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = appReturnPage.Execute(w, map[string]any{"Link": template.URL(withQuery("lykeion://auth", q)), "Error": q.Get("error") != ""})
}

// AppLinks names the apps allowed to open this domain's sign-in return link.
type AppLinks struct {
	AppleAppIDs     []string // TEAMID.bundle
	AndroidPackages []string
	AndroidCerts    []string // SHA-256 signing certificate fingerprints
}

func (h *H) appleAppSiteAssociation(w http.ResponseWriter, r *http.Request) {
	if len(h.AppLinks.AppleAppIDs) == 0 {
		http.NotFound(w, r)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"applinks": map[string]any{"details": []map[string]any{{
		"appIDs": h.AppLinks.AppleAppIDs, "components": []map[string]string{{"/": appReturnPath, "comment": "Sign-in returns to the app"}},
	}}}})
}

func (h *H) assetLinks(w http.ResponseWriter, r *http.Request) {
	if len(h.AppLinks.AndroidPackages) == 0 || len(h.AppLinks.AndroidCerts) == 0 {
		http.NotFound(w, r)
		return
	}
	out := []map[string]any{}
	for _, p := range h.AppLinks.AndroidPackages {
		out = append(out, map[string]any{"relation": []string{"delegate_permission/common.handle_all_urls"},
			"target": map[string]any{"namespace": "android_app", "package_name": p, "sha256_cert_fingerprints": h.AppLinks.AndroidCerts}})
	}
	writeJSON(w, http.StatusOK, out)
}
