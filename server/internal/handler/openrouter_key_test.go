package handler

import (
	"strings"
	"testing"
	"time"
)

func TestOpenRouterKeyReachesOnlyItsOwnersDaemon(t *testing.T) {
	s := newServer(t)
	jwt, other := s.signIn(t, "key@lab.org"), s.signIn(t, "other@lab.org")
	tok, otherTok := s.personalToken(t, jwt), s.personalToken(t, other)
	// Both share a workspace: membership gives no one a colleague's key.
	w := s.workspace(t, jwt, "lab")
	const secret = "sk-or-v1-0123456789abcdef"
	const path, daemonPath = "/api/me/openrouter-key", "/api/daemon/openrouter-key"
	type saved struct{ Key, Version string }
	read := func(token string) (int, saved) {
		var v saved
		code := s.call(t, "GET", daemonPath, token, w.ID, nil, &v)
		return code, v
	}
	set := func(token string) any {
		var me map[string]any
		s.call(t, "GET", "/api/me", token, "", nil, &me)
		for k, v := range me {
			if text, ok := v.(string); ok && strings.Contains(text, secret) {
				t.Fatalf("/api/me gives the key in %s", k)
			}
		}
		return me["openrouter_key_set"]
	}
	if set(jwt) != false {
		t.Fatal("set before it was saved")
	}
	if code, v := read(tok); code != 200 || v != (saved{}) {
		t.Fatalf("no key: %d %+v", code, v)
	}
	for _, bad := range []string{"", "  ", "short", "sk-or-v1 0123456789abcdef", "sk-or-v1-0123456789\nLD_PRELOAD=x", `sk-or-v1-"0123456789`, strings.Repeat("k", 513)} {
		if c := s.call(t, "PUT", path, jwt, "", map[string]string{"key": bad}, nil); c != 400 {
			t.Errorf("%q: %d", bad, c)
		}
	}
	if c := s.call(t, "PUT", path, jwt, "", map[string]string{"key": " " + secret + "\n"}, nil); c != 204 {
		t.Fatalf("save: %d", c)
	}
	if set(jwt) != true || set(other) != false {
		t.Fatal("wrong person's key shown as saved")
	}
	code, first := read(tok)
	if code != 200 || first.Key != secret || first.Version == "" {
		t.Fatalf("owner's daemon: %d %+v", code, first)
	}
	if code, v := read(otherTok); code != 200 || v != (saved{}) {
		t.Fatalf("another person's daemon: %d %+v", code, v)
	}
	// A page's session is not a daemon.
	if code, v := read(jwt); code != 401 || v.Key != "" {
		t.Fatalf("page: %d %+v", code, v)
	}

	// Heartbeats name the key, so a daemon sees it change, and never give it.
	var rts []struct{ ID string }
	s.call(t, "POST", "/api/daemon/register", tok, "", map[string]any{"workspace_id": w.ID, "daemon_id": "d1", "device_name": "laptop", "harnesses": []string{"opencode"}}, &rts)
	beat := func() string {
		var out map[string]any
		if c := s.call(t, "POST", "/api/daemon/heartbeat", tok, "", map[string]any{"runtimes": []any{map[string]any{"workspace_id": w.ID, "runtime_id": rts[0].ID}}}, &out); c != 200 {
			t.Fatalf("heartbeat: %d", c)
		}
		return out["openrouter_key"].(string)
	}
	if beat() != first.Version {
		t.Fatal("heartbeat names another key")
	}
	time.Sleep(time.Millisecond)
	s.call(t, "PUT", path, jwt, "", map[string]string{"key": secret + "2"}, nil)
	if v := beat(); v == first.Version || v == "" {
		t.Fatalf("replaced key still %q", v)
	}

	// Sealed, and bound to its owner: moved to another account it won't open.
	var sealed []byte
	if err := s.Env.Owner.QueryRow(t.Context(), `SELECT ciphertext FROM user_openrouter_key`).Scan(&sealed); err != nil || strings.Contains(string(sealed), secret) {
		t.Fatalf("stored in the clear: %v", err)
	}
	if _, err := s.Env.Owner.Exec(t.Context(), `INSERT INTO user_openrouter_key (user_id, ciphertext) SELECT id, $1 FROM "user" WHERE email = 'other@lab.org'`, sealed); err != nil {
		t.Fatal(err)
	}
	if code, v := read(otherTok); code != 409 || v.Key != "" {
		t.Fatalf("a copied key: %d %+v", code, v)
	}

	if c := s.call(t, "DELETE", path, jwt, "", nil, nil); c != 204 {
		t.Fatalf("delete: %d", c)
	}
	if code, v := read(tok); code != 200 || v != (saved{}) || set(jwt) != false || beat() != "" {
		t.Fatalf("after removal: %d %+v", code, v)
	}
	s.H.Connectors.Secret = nil
	if c := s.call(t, "PUT", path, jwt, "", map[string]string{"key": secret}, nil); c != 503 {
		t.Fatalf("no LYK_SECRET_KEY: %d", c)
	}
}
