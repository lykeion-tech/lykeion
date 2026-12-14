package auth

import (
	"context"
	"crypto/ecdsa"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// SignInWithApple exchanges the one-time authorization code from Sign in with
// Apple for a refresh token, and revokes that token when the account is
// deleted, as Apple requires. Base is Apple's address; empty means
// https://appleid.apple.com.
type SignInWithApple struct {
	Key           *ecdsa.PrivateKey
	KeyID, TeamID string
	Base          string
}

var siwaHTTP = &http.Client{Timeout: 10 * time.Second}

// secret is the client secret Apple asks for: a short-lived ES256 JWT.
func (a *SignInWithApple) secret(client string) (string, error) {
	now := time.Now()
	t := jwt.NewWithClaims(jwt.SigningMethodES256, jwt.MapClaims{
		"iss": a.TeamID, "iat": now.Unix(), "exp": now.Add(5 * time.Minute).Unix(),
		"aud": "https://appleid.apple.com", "sub": client,
	})
	t.Header["kid"] = a.KeyID
	return t.SignedString(a.Key)
}

func (a *SignInWithApple) post(ctx context.Context, path, client string, form url.Values) ([]byte, error) {
	secret, err := a.secret(client)
	if err != nil {
		return nil, errors.New("sign in with apple: client secret not signed")
	}
	form.Set("client_id", client)
	form.Set("client_secret", secret)
	base := a.Base
	if base == "" {
		base = "https://appleid.apple.com"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+path, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := siwaHTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("sign in with apple: %s did not answer", path)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 1<<16))
	if res.StatusCode != http.StatusOK {
		// Apple's error body names only an error code, never a token.
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(body, &e)
		return nil, fmt.Errorf("sign in with apple: %s answered %d %s", path, res.StatusCode, e.Error)
	}
	return body, nil
}

// Exchange turns an authorization code for client (the app's bundle id) into
// a refresh token.
func (a *SignInWithApple) Exchange(ctx context.Context, client, code string) (string, error) {
	body, err := a.post(ctx, "/auth/token", client, url.Values{"code": {code}, "grant_type": {"authorization_code"}})
	if err != nil {
		return "", err
	}
	var out struct {
		RefreshToken string `json:"refresh_token"`
	}
	if json.Unmarshal(body, &out) != nil || out.RefreshToken == "" {
		return "", errors.New("sign in with apple: no refresh token")
	}
	return out.RefreshToken, nil
}

// Revoke ends a refresh token, and with it the app's Sign in with Apple link.
func (a *SignInWithApple) Revoke(ctx context.Context, client, refresh string) error {
	_, err := a.post(ctx, "/auth/revoke", client, url.Values{"token": {refresh}, "token_type_hint": {"refresh_token"}})
	return err
}
