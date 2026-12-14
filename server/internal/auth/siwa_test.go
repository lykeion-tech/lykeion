package auth

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/golang-jwt/jwt/v5"
)

func TestSignInWithApple(t *testing.T) {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	var revoked string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		secret, err := jwt.Parse(r.PostForm.Get("client_secret"), func(*jwt.Token) (any, error) { return &key.PublicKey, nil },
			jwt.WithValidMethods([]string{"ES256"}), jwt.WithIssuer("TEAM123456"), jwt.WithAudience("https://appleid.apple.com"),
			jwt.WithSubject("tech.lykeion.mobile"), jwt.WithExpirationRequired())
		if err != nil || secret.Header["kid"] != "KEY1234567" || r.PostForm.Get("client_id") != "tech.lykeion.mobile" {
			w.WriteHeader(400)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "invalid_client"})
			return
		}
		switch r.URL.Path {
		case "/auth/token":
			if r.PostForm.Get("code") != "good" || r.PostForm.Get("grant_type") != "authorization_code" {
				w.WriteHeader(400)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"refresh_token": "r-1", "access_token": "a-1"})
		case "/auth/revoke":
			revoked = r.PostForm.Get("token") + "/" + r.PostForm.Get("token_type_hint")
		}
	}))
	defer srv.Close()
	a := &SignInWithApple{Key: key, KeyID: "KEY1234567", TeamID: "TEAM123456", Base: srv.URL}
	refresh, err := a.Exchange(t.Context(), "tech.lykeion.mobile", "good")
	if err != nil || refresh != "r-1" {
		t.Fatalf("%q %v", refresh, err)
	}
	if _, err := a.Exchange(t.Context(), "tech.lykeion.mobile", "used"); err == nil {
		t.Error("a used code gave a token")
	}
	if err := a.Revoke(t.Context(), "tech.lykeion.mobile", refresh); err != nil || revoked != "r-1/refresh_token" {
		t.Errorf("%q %v", revoked, err)
	}
	if err := a.Revoke(t.Context(), "someone.else", refresh); err == nil {
		t.Error("another client revoked")
	}
}
