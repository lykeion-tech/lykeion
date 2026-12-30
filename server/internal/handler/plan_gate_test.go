package handler

import (
	"encoding/json"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"lykeion/server/internal/plan"
)

var readOnly = refusal{plan.ErrReadOnly.Error(), "plan_read_only"}

// Writes that still work in a read-only workspace. A new route belongs here
// only if it makes the workspace fit, stops work, takes access away, or
// touches nothing but the person's own account.
var allowedWhileReadOnly = []string{
	"DELETE /api/workspaces/{id}", "DELETE /api/workspaces/{id}/members/{user}", "POST /api/workspaces/{id}/leave",
	"DELETE /api/workspaces/{id}/invitations/{inv}", "DELETE /api/workspaces/{id}/research-profile",
	"POST /api/workspaces/{id}/plan/checkout", "POST /api/workspaces/{id}/plan/portal", "POST /api/workspaces/{id}/plan/refresh",
	"POST /api/workspaces/{id}/plan/apple/prepare", "POST /api/workspaces/{id}/plan/apple",
	"PUT /api/workspaces/{id}/plan/jev",
	"PATCH /api/me", "DELETE /api/me", "PUT /api/me/research-profile", "PUT /api/me/research-profile/save", "POST /api/me/research-profile/publish",
	"PUT /api/me/typesafe-key", "DELETE /api/me/typesafe-key", "PUT /api/me/openrouter-key", "DELETE /api/me/openrouter-key", "POST /api/cli-token", "POST /api/tokens", "DELETE /api/tokens/{id}",
	"POST /api/feedback", "POST /daemon/storage", "POST /api/workspaces", "POST /api/invitations/{token}/accept",
	"POST /api/decisions/{id}/read", "PUT /api/mobile/devices", "DELETE /api/mobile/devices/{token}",
	"POST /api/coresearch/projects/{project}/docs/{file}/cursor", "POST /api/coresearch/bootstrap",
	"POST /api/agent-runs/{id}/cancel", "POST /api/cards/{id}/stop", "POST /api/autoresearch/{id}/pause",
	"POST /api/coresearch/projects/{project}/chats/{chat}/turns/{run}/cancel", "POST /api/lab/chats/{id}/questions/{question}/cancel",
	"DELETE /api/slack", "DELETE /api/slack/binding", "DELETE /api/github/connections/{installation}",
	"PUT /api/runtimes/{id}/sharing", "DELETE /api/runtimes/{id}", "DELETE /api/coresearch/projects/{project}/members/{user}",
	"DELETE /api/shares",
}

// readOnlyLab is a workspace past its 14 days: an owner and one more person
// on Researcher.
func (s *server) readOnlyLab(t *testing.T) (tok, ws string) {
	t.Helper()
	tok, ws = s.planLab(t)
	if code := s.call(t, "POST", "/api/coresearch/bootstrap", tok, ws, nil, nil); code != 200 {
		t.Fatal(code)
	}
	s.people(t, ws, 1)
	s.plans(t, ws, "", 0)
	s.over(t, ws, 15)
	return tok, ws
}

// over marks the workspace as having too many people since days ago.
func (s *server) over(t *testing.T, ws string, days int) {
	t.Helper()
	s.mustUpdate(t, `INSERT INTO workspace_plan (workspace_id, over_since) VALUES ($1, $2)
		ON CONFLICT (workspace_id) DO UPDATE SET over_since = excluded.over_since`, ws, time.Now().AddDate(0, 0, -days))
}

func TestEveryWriteIsDecided(t *testing.T) {
	s := newServer(t)
	tok, ws := s.readOnlyLab(t)
	param := regexp.MustCompile(`\{[^}]+\}`)
	seen := map[string]bool{}
	err := chi.Walk(NewRouter(s.H).(chi.Routes), func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		route = strings.TrimSuffix(route, "/")
		if method == "GET" || method == "HEAD" || method == "OPTIONS" || method == "CONNECT" || method == "TRACE" {
			return nil
		}
		for _, p := range []string{"/api/daemon/", "/api/run/", "/api/role/", "/auth/", "/mcp/", "/api/webhooks/", "/api/contact-sales"} {
			if strings.HasPrefix(route, p) {
				return nil
			}
		}
		name := method + " " + route
		seen[name] = true
		if name == "DELETE /api/workspaces/{id}" {
			return nil // tried last, below
		}
		if name == "DELETE /api/me" {
			return nil // TestDeleteAccountFromAReadOnlyLab
		}
		path := strings.Replace(route, "/api/workspaces/{id}", "/api/workspaces/"+ws, 1)
		path = param.ReplaceAllString(path, uuid.NewString())
		code, out := s.tryJSON(t, method, path, tok, ws)
		blocked := code == 402 && out == readOnly
		if blocked == slices.Contains(allowedWhileReadOnly, name) {
			t.Errorf("%s: %d %+v; blocked %v", name, code, out, blocked)
		}
		if blocked && !strings.HasPrefix(route, "/api/workspaces/{id}") {
			if code, _ := s.tryJSON(t, method, path, tok, ""); code < 400 {
				t.Errorf("%s without a workspace: %d", name, code)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range allowedWhileReadOnly {
		if !seen[name] {
			t.Errorf("%s is no longer a route", name)
		}
	}
	if code := s.call(t, "DELETE", "/api/workspaces/"+ws, tok, "", nil, nil); code != 204 {
		t.Errorf("deleting a read-only workspace: %d", code)
	}
}

func TestReadOnlyCoresearchStillOpens(t *testing.T) {
	s := newServer(t)
	tok, ws := s.planLab(t)
	if code := s.call(t, "POST", "/api/coresearch/bootstrap", tok, ws, nil, nil); code != 200 {
		t.Fatal(code)
	}
	other := s.member(t, tok, ws, "new@lab.test", "member")
	s.plans(t, ws, "", 0)
	s.over(t, ws, 15)
	if code := s.call(t, "POST", "/api/coresearch/bootstrap", tok, ws, nil, nil); code != 200 {
		t.Errorf("existing conversation: %d", code)
	}
	var out refusal
	if code := s.call(t, "POST", "/api/coresearch/bootstrap", other, ws, nil, &out); code != 402 || out != readOnly {
		t.Errorf("first conversation: %d %+v", code, out)
	}
}

func TestReadingStaysOpen(t *testing.T) {
	s := newServer(t)
	tok, ws := s.planLab(t)
	c := s.idleCard(t, tok, ws, "Does it read?")
	code, file := s.upload(t, tok, ws, "data.txt", 12)
	if code != 201 {
		t.Fatal(code)
	}
	if code := s.call(t, "POST", "/api/cards/"+c.ID+"/attachments", tok, ws, map[string]any{"attachment_ids": []any{file["id"]}}, nil); code >= 300 {
		t.Fatal(code)
	}
	s.people(t, ws, 1)
	s.plans(t, ws, "", 0)
	s.over(t, ws, 15)
	for _, path := range []string{"/api/cards", "/api/cards/" + c.ID, "/api/cards/" + c.ID + "/records", "/api/cards/" + c.ID + "/comments",
		"/api/study-runs", "/api/coresearch/projects", "/api/workspaces/" + ws, "/api/workspaces/" + ws + "/members"} {
		if code := s.call(t, "GET", path, tok, ws, nil, nil); code != 200 {
			t.Errorf("%s: %d", path, code)
		}
	}
	if resp, body := s.download(t, tok, ws, c.ID, file["id"].(string)); resp.StatusCode != 200 || len(body) != 12 {
		t.Errorf("download: %d, %d bytes", resp.StatusCode, len(body))
	}
}

func TestGateDoesNotRevealWorkspaces(t *testing.T) {
	s := newServer(t)
	_, ws := s.readOnlyLab(t)
	stranger := s.signIn(t, "stranger@else.test")
	if code := s.call(t, "POST", "/api/agents", stranger, ws, map[string]any{}, nil); code != 404 {
		t.Errorf("header: %d", code)
	}
	if code := s.call(t, "POST", "/api/workspaces/"+ws+"/invitations", stranger, "", map[string]any{}, nil); code != 404 {
		t.Errorf("address: %d", code)
	}
}

func TestPhoneNeedsAPlan(t *testing.T) {
	s := newServer(t)
	_, ws := s.planLab(t)
	phone := s.phone(t, "owner@lab.test")
	s.plans(t, ws, "", 0)
	for _, path := range []string{"/api/me", "/api/workspaces"} {
		if code := s.call(t, "GET", path, phone, ws, nil, nil); code != 200 {
			t.Errorf("%s on Researcher: %d", path, code)
		}
	}
	var out refusal
	if code := s.call(t, "GET", "/api/researches", phone, ws, nil, &out); code != 402 || out != (refusal{"The phone app needs a Group or Lab plan.", "plan_phone"}) {
		t.Errorf("studies on Researcher: %d %+v", code, out)
	}
	if code := s.call(t, "DELETE", "/api/mobile/devices/none", phone, ws, nil, nil); code >= 400 {
		t.Errorf("forgetting a phone: %d", code)
	}
	if code := s.call(t, "PATCH", "/api/me", phone, ws, map[string]string{"name": "Ada"}, nil); code != 200 {
		t.Errorf("own name: %d", code)
	}
	s.plans(t, ws, plan.Group, 5)
	for _, path := range []string{"/api/me", "/api/workspaces", "/api/researches"} {
		if code := s.call(t, "GET", path, phone, ws, nil, nil); code != 200 {
			t.Errorf("%s on Group: %d", path, code)
		}
	}
}

func TestDay13IsOpen(t *testing.T) {
	s := newServer(t)
	tok, ws := s.readOnlyLab(t)
	for days, want := range map[int]int{13: 201, 15: 402} {
		s.over(t, ws, days)
		if code := s.call(t, "POST", "/api/researches", tok, ws, map[string]string{"name": "Sleep"}, nil); code != want {
			t.Errorf("day %d: %d, want %d", days, code, want)
		}
	}
}

// phone signs the person in on the phone app.
func (s *server) phone(t *testing.T, email string) string {
	t.Helper()
	if code := s.call(t, "POST", "/auth/mobile/send-code", "", "", map[string]string{"email": email}, nil); code != 204 {
		t.Fatal(code)
	}
	var out struct{ Token string }
	if code := s.call(t, "POST", "/auth/mobile/verify-code", "", "", map[string]string{"email": email, "code": s.Mail.code(email)}, &out); code != 200 {
		t.Fatal(code)
	}
	return out.Token
}

// tryJSON sends an empty JSON object and reads an error answer, if there is one.
func (s *server) tryJSON(t *testing.T, method, path, tok, ws string) (int, refusal) {
	t.Helper()
	req, _ := http.NewRequest(method, s.URL+path, strings.NewReader("{}"))
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/json")
	if ws != "" {
		req.Header.Set("X-Workspace-ID", ws)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(method, path, err)
	}
	defer resp.Body.Close()
	var out refusal
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}
