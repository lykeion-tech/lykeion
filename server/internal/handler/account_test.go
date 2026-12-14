package handler

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/golang-jwt/jwt/v5"

	"lykeion/server/internal/auth"
	"lykeion/server/internal/middleware"
)

// cookieStatus asks for /api/me with the web session cookie, as the browser does.
func (s *server) cookieStatus(t *testing.T, jwt string) int {
	t.Helper()
	req, _ := http.NewRequest("GET", s.URL+"/api/me", nil)
	req.AddCookie(&http.Cookie{Name: middleware.SessionCookie, Value: jwt})
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func TestDeleteAccountAlone(t *testing.T) {
	s := newServer(t)
	jwt := s.signIn(t, "solo@lab.test")
	me := s.userID(t, jwt)
	ws := s.workspace(t, jwt, "solo").ID
	s.idleCard(t, jwt, ws, "Does sleep help?")
	var pat struct{ Token string }
	if code := s.call(t, "POST", "/api/tokens", jwt, "", map[string]string{"name": "laptop"}, &pat); code != 201 {
		t.Fatal(code)
	}
	phone := s.phone(t, "solo@lab.test")
	s.mustUpdate(t, `INSERT INTO runtime (workspace_id, owner_id, daemon_id, harness, device_name) VALUES ($1, $2, 'd1', 'claude', 'mac')`, ws, me)

	if code := s.call(t, "POST", "/auth/send-code", "", "", map[string]string{"email": "solo@lab.test"}, nil); code != 204 {
		t.Fatal(code)
	}
	if code := s.call(t, "DELETE", "/api/me", phone, "", nil, nil); code != 204 {
		t.Fatalf("delete from the phone: %d", code)
	}
	if n := s.count(t, "SELECT count(*) FROM workspace WHERE id = $1", ws); n != 0 {
		t.Error("the lab is still there")
	}
	for name, tok := range map[string]string{"web": jwt, "token": pat.Token, "phone": phone} {
		if code := s.call(t, "GET", "/api/me", tok, "", nil, nil); code != 401 {
			t.Errorf("%s still works: %d", name, code)
		}
	}
	if code := s.cookieStatus(t, jwt); code != 401 {
		t.Errorf("cookie still works: %d", code)
	}
	if n := s.count(t, `SELECT count(*) FROM "user" WHERE id = $1 AND name = 'Deleted user' AND email = 'deleted-' || id || '@deleted.invalid'
		AND google_sub IS NULL AND apple_sub IS NULL AND deleted_at IS NOT NULL`, me); n != 1 {
		t.Error("not anonymised")
	}
	for _, q := range []string{"SELECT count(*) FROM runtime WHERE owner_id = $1", "SELECT count(*) FROM personal_access_token WHERE user_id = $1",
		"SELECT count(*) FROM mobile_session WHERE user_id = $1"} {
		if n := s.count(t, q, me); n != 0 {
			t.Errorf("%s: %d", q, n)
		}
	}
	if n := s.count(t, "SELECT count(*) FROM verification_code"); n != 0 {
		t.Errorf("codes left: %d", n)
	}

	again := s.signIn(t, "solo@lab.test")
	if s.userID(t, again) == me {
		t.Error("signed back in to the deleted account")
	}
	var labs []map[string]any
	if code := s.call(t, "GET", "/api/workspaces", again, "", nil, &labs); code != 200 || len(labs) != 0 {
		t.Errorf("fresh account: %d %+v", code, labs)
	}
	if code := s.call(t, "DELETE", "/api/me", "", "", nil, nil); code != 401 {
		t.Errorf("signed out: %d", code)
	}
}

func TestDeleteAccountKeepsSharedWork(t *testing.T) {
	s := newServer(t)
	s.H.Engine = nil
	a := s.signIn(t, "a@lab.test")
	ws := s.workspace(t, a, "shared").ID
	b := s.member(t, a, ws, "b@lab.test", "member") // joined first: the heir
	c := s.member(t, a, ws, "c@lab.test", "admin")
	aID, bID, cID := s.userID(t, a), s.userID(t, b), s.userID(t, c)
	study := s.idleCard(t, a, ws, "Does fasting help?")
	if code := s.call(t, "POST", "/api/cards/"+study.ID+"/comments", a, ws, map[string]string{"body": "Look at mice."}, nil); code != 201 {
		t.Fatalf("comment: %d", code)
	}
	var p csProject
	if code := s.call(t, "POST", csProjects, a, ws, map[string]string{"name": "Paper"}, &p); code != 201 {
		t.Fatalf("project: %d", code)
	}
	if code := csAdd(t, s, a, c, ws, p.ID, "member"); code != 201 {
		t.Fatalf("project member: %d", code)
	}
	s.mustUpdate(t, `INSERT INTO runtime (workspace_id, owner_id, daemon_id, harness, device_name) VALUES ($1, $2, 'd1', 'claude', 'mac')`, ws, aID)

	if code := s.call(t, "DELETE", "/api/me", a, "", nil, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	var members []struct {
		UserID string `json:"user_id"`
		Role   string
	}
	if code := s.call(t, "GET", "/api/workspaces/"+ws+"/members", b, "", nil, &members); code != 200 || len(members) != 2 {
		t.Fatalf("members: %d %+v", code, members)
	}
	for _, m := range members {
		if want := map[string]string{bID: "owner", cID: "admin"}[m.UserID]; m.Role != want {
			t.Errorf("%s is %s, want %s", m.UserID, m.Role, want)
		}
	}
	if n := s.count(t, `SELECT count(*) FROM card c JOIN comment k ON k.card_id = c.id JOIN "user" u ON u.id = k.author_id
		WHERE c.id = $1 AND c.owner_id = u.id AND u.name = 'Deleted user'`, study.ID); n != 1 {
		t.Error("the study and its comment are not credited to Deleted user")
	}
	if n := s.count(t, `SELECT count(*) FROM coresearch_member WHERE project_id = $1 AND user_id = $2 AND role = 'owner'`, p.ID, bID); n != 1 {
		t.Error("the project was not handed to the lab's new owner")
	}
	if n := s.count(t, `SELECT count(*) FROM coresearch_project WHERE id = $1 AND archived_at IS NULL`, p.ID); n != 1 {
		t.Error("the project was archived")
	}
	if n := s.count(t, "SELECT count(*) FROM runtime WHERE owner_id = $1", aID); n != 0 {
		t.Error("the machine still works")
	}
	var comments []map[string]any
	if code := s.call(t, "GET", "/api/cards/"+study.ID+"/comments", b, ws, nil, &comments); code != 200 || len(comments) != 1 {
		t.Errorf("comments: %d %+v", code, comments)
	}
}

func TestDeleteAccountLeavesAnotherOwnersLab(t *testing.T) {
	s := newServer(t)
	owner := s.signIn(t, "owner@lab.test")
	ws := s.workspace(t, owner, "theirs").ID
	m := s.member(t, owner, ws, "m@lab.test", "member")
	mID := s.userID(t, m)
	study := s.idleCard(t, m, ws, "Why?")
	if code := s.call(t, "DELETE", "/api/me", m, "", nil, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	if n := s.count(t, "SELECT count(*) FROM member WHERE workspace_id = $1", ws); n != 1 {
		t.Errorf("members: %d", n)
	}
	if n := s.count(t, "SELECT count(*) FROM member WHERE workspace_id = $1 AND role = 'owner' AND user_id <> $2", ws, mID); n != 1 {
		t.Error("the owner changed")
	}
	if n := s.count(t, "SELECT count(*) FROM card WHERE id = $1 AND owner_id = $2", study.ID, mID); n != 1 {
		t.Error("the study went")
	}
}

func TestDeleteAccountWithAnAppleLab(t *testing.T) {
	s := newServer(t)
	tok, ws := s.planLab(t)
	plain := s.workspace(t, tok, "plain-lab").ID
	_, apple := s.sellsApple(t)
	if code := s.call(t, "POST", "/api/workspaces/"+ws+"/plan/apple", tok, "", map[string]string{"transaction_id": apple.Subscribe(labMonthly, ws)}, nil); code != 200 {
		t.Fatal(code)
	}
	var out refusal
	if code := s.call(t, "DELETE", "/api/me", tok, "", nil, &out); code != 409 || out.Code != "plan_apple" || out.Error == "" {
		t.Fatalf("renewing: %d %+v", code, out)
	}
	for _, id := range []string{ws, plain} {
		if code := s.call(t, "GET", "/api/workspaces/"+id, tok, "", nil, nil); code != 200 {
			t.Errorf("changed although refused: %d", code)
		}
	}
	if code := s.call(t, "DELETE", "/api/me?apple=keep", tok, "", nil, nil); code != 204 {
		t.Fatalf("keep: %d", code)
	}
	if n := s.count(t, "SELECT count(*) FROM workspace"); n != 0 {
		t.Errorf("labs left: %d", n)
	}
}

func TestDeleteAccountFromAReadOnlyLab(t *testing.T) {
	s := newServer(t)
	tok, ws := s.readOnlyLab(t)
	if code := s.call(t, "DELETE", "/api/me", tok, ws, nil, nil); code != 204 {
		t.Fatalf("read-only: %d", code)
	}
}

// Deleting an account revokes the Sign in with Apple token its sign-in kept.
func TestDeleteAccountRevokesAppleSignIn(t *testing.T) {
	s := newServer(t)
	keys := newProviderKeys(t)
	s.H.AppleIDTokens = &auth.IDTokens{JWKSURL: keys.url, Issuers: auth.AppleIssuers, Audiences: []string{"tech.lykeion.mobile"}}
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	var mu sync.Mutex
	var calls []string
	apple := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		mu.Lock()
		calls = append(calls, r.URL.Path+" "+r.PostForm.Get("client_id")+" "+r.PostForm.Get("code")+r.PostForm.Get("token"))
		mu.Unlock()
		if r.URL.Path == "/auth/token" {
			_ = json.NewEncoder(w).Encode(map[string]string{"refresh_token": "refresh-" + r.PostForm.Get("code")})
		}
	}))
	t.Cleanup(apple.Close)
	s.H.SignInWithApple = &auth.SignInWithApple{Key: key, KeyID: "KEY1234567", TeamID: "TEAM123456", Base: apple.URL}

	const nonce = "a-random-nonce-of-enough-length"
	sum := sha256.Sum256([]byte(nonce))
	var out struct{ Token string }
	claims := jwt.MapClaims{"iss": "https://appleid.apple.com", "aud": "tech.lykeion.mobile", "sub": "apple-7", "nonce": hex.EncodeToString(sum[:]), "email": "ada@lab.test"}
	if code := s.call(t, "POST", "/auth/mobile/apple", "", "", map[string]string{"identity_token": keys.token(t, claims), "nonce": nonce, "authorization_code": "c1"}, &out); code != 200 {
		t.Fatal("sign in:", code)
	}
	var stored []byte
	if err := s.Env.Owner.QueryRow(t.Context(), `SELECT ciphertext FROM user_apple_token`).Scan(&stored); err != nil || strings.Contains(string(stored), "refresh-c1") {
		t.Fatalf("token not kept sealed: %v", err)
	}
	if code := s.call(t, "DELETE", "/api/me", out.Token, "", nil, nil); code != 204 {
		t.Fatal("delete:", code)
	}
	mu.Lock()
	defer mu.Unlock()
	want := []string{"/auth/token tech.lykeion.mobile c1", "/auth/revoke tech.lykeion.mobile refresh-c1"}
	if strings.Join(calls, "|") != strings.Join(want, "|") {
		t.Errorf("Apple was asked %q", calls)
	}
	var n int
	_ = s.Env.Owner.QueryRow(t.Context(), `SELECT count(*) FROM user_apple_token`).Scan(&n)
	if n != 0 {
		t.Error("token row left")
	}
}
