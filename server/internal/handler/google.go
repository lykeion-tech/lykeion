package handler

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

const oauthCookie = "lyk_oauth"

func validCLIPort(port string) (string, bool) {
	if port == "" {
		return "", true
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1024 || n > 65535 {
		return "", false
	}
	return strconv.Itoa(n), true
}

func validCLIState(state, port string) bool {
	if state == "" {
		return true
	}
	if port == "" || len(state) != 43 {
		return false
	}
	b, err := base64.RawURLEncoding.DecodeString(state)
	return err == nil && len(b) == 32 && base64.RawURLEncoding.EncodeToString(b) == state
}

func oauthSignature(key []byte, state, port string, cliState ...string) []byte {
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(state))
	_, _ = mac.Write([]byte{0})
	_, _ = mac.Write([]byte(port))
	for _, part := range cliState {
		if part != "" {
			_, _ = mac.Write([]byte{0})
			_, _ = mac.Write([]byte(part))
		}
	}
	return mac.Sum(nil)
}

func (h *H) googleStart(w http.ResponseWriter, r *http.Request) {
	h.googleStartWithDesktop(w, r, false)
}

func (h *H) googleStartWithDesktop(w http.ResponseWriter, r *http.Request, allowDesktop bool) {
	if !h.Google.Enabled() {
		writeErr(w, http.StatusNotFound, "google sign-in is not configured")
		return
	}
	if h.limited(w, r, map[string]int{"google:start:ip:" + h.clientIP(r): 30}) {
		return
	}
	desktopTicket := r.URL.Query().Get("desktop_ticket")
	if desktopTicket != "" {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if !allowDesktop {
			writeErr(w, http.StatusServiceUnavailable, "desktop Google sign-in is unavailable")
			return
		}
		if r.URL.Query().Get("cli_port") != "" || r.URL.Query().Get("cli_state") != "" {
			writeErr(w, http.StatusBadRequest, "invalid sign-in request")
			return
		}
		if !h.desktopGoogleBegin(w, r, desktopTicket) {
			return
		}
	}
	challenge, redirect := r.URL.Query().Get("mobile_challenge"), r.URL.Query().Get("mobile_redirect")
	mobile := challenge != "" || redirect != ""
	if mobile && (desktopTicket != "" || r.URL.Query().Get("cli_port") != "" || r.URL.Query().Get("cli_state") != "" ||
		!validChallenge(challenge) || !h.mobileRedirectAllowed(redirect)) {
		writeErr(w, http.StatusBadRequest, "invalid sign-in request")
		return
	}
	port, ok := validCLIPort(r.URL.Query().Get("cli_port"))
	if !ok {
		writeErr(w, http.StatusBadRequest, "cli_port must be between 1024 and 65535")
		return
	}
	cliState := r.URL.Query().Get("cli_state")
	if !validCLIState(cliState, port) {
		writeErr(w, http.StatusBadRequest, "invalid CLI callback state")
		return
	}
	if len(h.JWT.Secret) == 0 {
		writeErr(w, http.StatusInternalServerError, "google sign-in is unavailable")
		return
	}

	rawState := make([]byte, 32)
	if _, err := rand.Read(rawState); err != nil {
		writeErr(w, http.StatusInternalServerError, "google sign-in is unavailable")
		return
	}
	state := base64.RawURLEncoding.EncodeToString(rawState)
	signature := base64.RawURLEncoding.EncodeToString(oauthSignature(h.JWT.Secret, state, port, cliState, desktopTicket))
	cookieValue := state + "|" + port + "|" + signature
	if mobile {
		signature = base64.RawURLEncoding.EncodeToString(oauthSignature(h.JWT.Secret, state, "", "mobile", challenge, redirect))
		cookieValue = state + "||mobile|" + challenge + "|" + redirect + "|" + signature
	} else if desktopTicket != "" {
		cookieValue = state + "||desktop|" + desktopTicket + "|" + signature
	} else if cliState != "" {
		cookieValue = state + "|" + port + "|" + cliState + "|" + signature
	}
	http.SetCookie(w, &http.Cookie{Name: oauthCookie, Value: cookieValue, Path: "/auth/google",
		HttpOnly: true, Secure: h.Secure, SameSite: http.SameSiteLaxMode, MaxAge: 600})
	http.Redirect(w, r, h.Google.AuthCodeURL(state), http.StatusFound)
}

func (h *H) googleCallback(w http.ResponseWriter, r *http.Request) {
	h.googleCallbackWithDesktop(w, r, false)
}

func (h *H) googleCallbackWithDesktop(w http.ResponseWriter, r *http.Request, allowDesktop bool) {
	// A phone sign-in that fails goes back to the app with the reason; the
	// redirect is only ever one of the app's own allowed addresses.
	if c, err := r.Cookie(oauthCookie); err == nil {
		if parts := strings.Split(c.Value, "|"); len(parts) == 6 && parts[2] == "mobile" && h.mobileRedirectAllowed(parts[4]) {
			mobileCallbackErrors(w, r, parts[4], func(w http.ResponseWriter) { h.googleCallbackFlow(w, r, allowDesktop) })
			return
		}
	}
	h.googleCallbackFlow(w, r, allowDesktop)
}

func (h *H) googleCallbackFlow(w http.ResponseWriter, r *http.Request, allowDesktop bool) {
	if h.limited(w, r, map[string]int{"google:callback:ip:" + h.clientIP(r): 60}) {
		return
	}
	c, err := r.Cookie(oauthCookie)
	if err != nil || len(h.JWT.Secret) == 0 {
		writeErr(w, http.StatusBadRequest, "sign-in expired; start again")
		return
	}
	parts := strings.Split(c.Value, "|")
	if (len(parts) < 3 || len(parts) > 6) || parts[0] == "" || parts[len(parts)-1] == "" {
		writeErr(w, http.StatusBadRequest, "sign-in expired; start again")
		return
	}
	state, port := parts[0], parts[1]
	cliState := ""
	desktopTicket := ""
	challenge, redirect := "", ""
	if len(parts) == 6 {
		if parts[1] != "" || parts[2] != "mobile" || !validChallenge(parts[3]) || !h.mobileRedirectAllowed(parts[4]) {
			writeErr(w, http.StatusBadRequest, "sign-in expired; start again")
			return
		}
		challenge, redirect = parts[3], parts[4]
	}
	if len(parts) == 5 {
		if !allowDesktop {
			writeErr(w, http.StatusServiceUnavailable, "desktop Google sign-in is unavailable")
			return
		}
		if parts[1] != "" || parts[2] != "desktop" || !desktopSecret(parts[3]) {
			writeErr(w, http.StatusBadRequest, "sign-in expired")
			return
		}
		desktopTicket = parts[3]
	}
	if len(parts) == 4 {
		cliState = parts[2]
		if cliState == "" {
			writeErr(w, http.StatusBadRequest, "invalid CLI callback state")
			return
		}
	}
	if !validCLIState(cliState, port) {
		writeErr(w, http.StatusBadRequest, "invalid CLI callback state")
		return
	}
	providedSignature, err := base64.RawURLEncoding.DecodeString(parts[len(parts)-1])
	expectedSignature := oauthSignature(h.JWT.Secret, state, port, cliState, desktopTicket)
	if challenge != "" {
		expectedSignature = oauthSignature(h.JWT.Secret, state, "", "mobile", challenge, redirect)
	}
	if err != nil || subtle.ConstantTimeCompare(providedSignature, expectedSignature) != 1 {
		writeErr(w, http.StatusBadRequest, "state mismatch")
		return
	}
	queryState := r.URL.Query().Get("state")
	if queryState == "" || subtle.ConstantTimeCompare([]byte(state), []byte(queryState)) != 1 {
		writeErr(w, http.StatusBadRequest, "state mismatch")
		return
	}
	port, ok := validCLIPort(port)
	if !ok {
		writeErr(w, http.StatusBadRequest, "invalid CLI callback port")
		return
	}
	code := r.URL.Query().Get("code")
	if strings.TrimSpace(code) == "" {
		writeErr(w, http.StatusBadRequest, "authorization code required")
		return
	}

	http.SetCookie(w, &http.Cookie{Name: oauthCookie, Path: "/auth/google", MaxAge: -1})
	gu, err := h.Google.Exchange(r.Context(), code)
	if err != nil {
		signInEvent(r, "google", "refused", nil, err.Error())
		writeErr(w, http.StatusUnauthorized, "google sign-in failed")
		return
	}
	if h.limited(w, r, map[string]int{"google:email:" + normEmail(gu.Email): 5}) {
		return
	}
	u, err := h.googleUser(r.Context(), gu.Sub, gu.Email, gu.Name)
	if err != nil {
		fail(w, r, err)
		return
	}
	if desktopTicket != "" {
		h.desktopGoogleComplete(w, r, desktopTicket, u.ID, u.Email)
		return
	}
	if challenge != "" {
		h.mobileGoogleComplete(w, r, challenge, redirect, u)
		return
	}
	issuer := h.JWT
	if port == "" {
		issuer = h.sessionIssuer(r)
	}
	tok, err := issuer.Issue(u.ID, u.Email)
	if err != nil {
		fail(w, r, err)
		return
	}
	if port != "" {
		query := url.Values{"token": {tok}}
		if cliState != "" {
			query.Set("state", cliState)
		}
		callbackURL := "http://127.0.0.1:" + port + "/callback?" + query.Encode()
		http.Redirect(w, r, callbackURL, http.StatusFound)
		return
	}
	h.setSession(w, r, tok)
	http.Redirect(w, r, h.dashboardURL(), http.StatusFound)
}

// dashboardURL is where a browser sign-in lands. PUBLIC_URL is the site root
// (the landing page); the dashboard is served under /app/.
func (h *H) dashboardURL() string {
	return h.PublicURL + "/app/"
}
