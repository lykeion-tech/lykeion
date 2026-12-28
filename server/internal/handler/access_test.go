package handler

import (
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"lykeion/server/internal/auth"
	"lykeion/server/internal/service"
)

// Routes anyone can reach without signing in. Each proves the caller some
// other way, or gives away nothing. A new route belongs here only after that
// has been decided.
var openToEveryone = []string{
	"POST /api/webhooks/github", "POST /api/webhooks/stripe", "POST /api/webhooks/apple", "POST /api/webhooks/autoresearch/{token}",
	"GET /api/github/setup", "GET /health", "GET /readyz", "POST /api/contact-sales",
	"POST /auth/mobile/logout", "POST /auth/mobile/send-code", "POST /auth/mobile/verify-code",
	"POST /auth/mobile/google", "POST /auth/mobile/google/id-token", "POST /auth/mobile/apple",
	"GET /auth/app-return", "GET /.well-known/apple-app-site-association", "GET /.well-known/assetlinks.json",
	"POST /auth/send-code", "POST /auth/verify-code", "POST /auth/logout", "GET /auth/google", "GET /auth/google/callback",
}

var routeParam = regexp.MustCompile(`\{[^}]+\}`)

// eachRoute calls fn with every registered route and a path that fits it.
func (s *server) eachRoute(t *testing.T, fn func(method, name, path string)) {
	t.Helper()
	err := chi.Walk(NewRouter(s.H).(chi.Routes), func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		if route != "/" {
			route = strings.TrimSuffix(route, "/")
		}
		path := strings.NewReplacer(`{file:lean\.zip|summary\.md}`, "lean.zip").Replace(route)
		fn(method, method+" "+route, routeParam.ReplaceAllString(path, uuid.NewString()))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func forAgentRuns(name string) bool {
	_, path, _ := strings.Cut(name, " ")
	return strings.HasPrefix(path, "/api/role/") || strings.HasPrefix(path, "/api/run/") || strings.HasPrefix(path, "/mcp/")
}

func forDaemons(name string) bool {
	_, path, _ := strings.Cut(name, " ")
	return strings.HasPrefix(path, "/api/daemon/") || path == "/daemon/storage"
}

// TestEveryRouteAsksWhoIsCalling sends each route every kind of caller it must
// turn away: nobody, a made-up session or token, and a real credential meant
// for something else.
func TestEveryRouteAsksWhoIsCalling(t *testing.T) {
	s := newServer(t)
	a := s.signIn(t, "a@lab.org")
	w := s.workspace(t, a, "lab")
	run := s.autoresearchAgentRun(t, a, w.ID)
	personal := s.personalToken(t, a)
	seen := map[string]bool{}
	s.eachRoute(t, func(method, name, path string) {
		seen[name] = true
		if slices.Contains(openToEveryone, name) {
			return
		}
		callers := map[string]string{"nobody": "", "a made-up session": "nonsense", "a made-up personal token": "lyk_nonsense", "a made-up run token": "ltk_nonsense"}
		switch {
		case forAgentRuns(name):
			callers["a signed-in person"], callers["a personal token"] = a, personal
		case forDaemons(name):
			callers["a signed-in person"], callers["an agent run"] = a, run
		default:
			callers["an agent run"] = run
		}
		want := http.StatusUnauthorized
		if name == "GET /api/daemon/runs/{run}/services/{id}" {
			want = http.StatusNotFound // it doesn't admit that there is hidden code to ask for
		}
		for who, token := range callers {
			if code := s.call(t, method, path, token, w.ID, nil, nil); code != want {
				t.Errorf("%s as %s: %d, want %d", name, who, code, want)
			}
		}
	})
	for _, name := range openToEveryone {
		if !seen[name] {
			t.Errorf("%s is no longer a route", name)
		}
	}
	// The real credentials work where they belong, so the refusals above are
	// about the route and not a broken token.
	if code := s.call(t, "GET", "/api/me", a, "", nil, nil); code != 200 {
		t.Errorf("own account: %d", code)
	}
	if code := s.call(t, "GET", "/api/daemon/workspaces", personal, "", nil, nil); code != 200 {
		t.Errorf("own daemon: %d", code)
	}
	if code := s.call(t, "POST", "/api/role/report", run, "", nil, nil); code == 401 || code == 403 {
		t.Errorf("own run: %d", code)
	}
}

// What a run token of each scope may call. A run holds only the scopes its
// work needs, so an agent answering a question cannot, say, write a study's
// records.
var routesByScope = map[string][]string{
	service.ScopeRole: {
		"POST /api/role/records", "GET /api/role/records", "POST /api/role/members", "GET /api/role/members/{ticket}",
		"GET /api/role/calls", "GET /api/role/runs", "POST /api/role/blobs", "GET /api/role/blobs/{sha}",
		"GET /api/role/outputs/by-name", "GET /api/role/outputs", "GET /api/role/outputs/{key}", "GET /api/role/attachments/{id}",
		"POST /api/role/outputs", "POST /api/role/tools",
	},
	service.ScopeRerun: {"GET /api/role/outputs/{key}", "GET /api/role/attachments/{id}", "POST /api/role/outputs"},
	service.ScopeCall: {
		"POST /api/role/calls", "POST /api/role/runs", "POST /api/role/proof-checks", "PUT /api/role/python",
		"POST /api/role/mcp-servers/{id}/tools", "POST /api/role/mcp-servers/{id}/call",
	},
	service.ScopeCoresearchConnector: {
		"POST /api/role/calls", "POST /api/role/mcp-servers/{id}/tools", "POST /api/role/mcp-servers/{id}/call",
	},
	service.ScopeReport: {"POST /api/role/tools", "POST /api/role/report"},
	service.ScopeCoresearch: {
		"GET /api/run/coresearch/research-directory", "POST /api/run/coresearch/cells", "GET /api/run/coresearch/cells/{id}",
		"POST /api/run/coresearch/paper/build", "GET /api/run/coresearch/paper/build/{id}", "POST /api/run/coresearch/paper/edit",
		"GET /api/run/coresearch/paper/*", "POST /api/run/coresearch/runs", "GET /api/run/coresearch/runs/{key}",
		"POST /api/run/coresearch/environment", "GET /api/run/coresearch/environment/{id}",
		"GET /api/run/coresearch/files", "GET /api/run/coresearch/files/content", "POST /api/run/coresearch/files",
	},
	service.ScopeAristotle:  {},
	service.ScopeCardCreate: {},
	service.ScopeHandIn:     {},
}

func TestARunTokenReachesOnlyItsScope(t *testing.T) {
	s := newServer(t)
	a := s.signIn(t, "a@lab.org")
	w := s.workspace(t, a, "lab")
	run := s.autoresearchAgentRun(t, a, w.ID)
	const refused = "this agent run's token may not do that"
	for scope, allowed := range routesByScope {
		if n := s.count(t, `WITH u AS (UPDATE agent_run_token SET scopes = ARRAY[$1] WHERE token_hash = $2 RETURNING 1) SELECT count(*) FROM u`, scope, auth.Hash(run)); n != 1 {
			t.Fatalf("%d tokens", n)
		}
		found := 0
		s.eachRoute(t, func(method, name, path string) {
			if !forAgentRuns(name) {
				return
			}
			code, out := s.tryJSON(t, method, path, run, "")
			if slices.Contains(allowed, name) {
				found++
				if code == 401 || (code == 403 && out.Error == refused) {
					t.Errorf("%s with %s: %d, want in", name, scope, code)
				}
			} else if code != 403 || out.Error != refused {
				t.Errorf("%s with only %s: %d %q, want refused", name, scope, code, out.Error)
			}
		})
		if found != len(allowed) {
			t.Errorf("%s: %d of %d routes still exist", scope, found, len(allowed))
		}
	}
}

// Who besides the owner may change how a workspace is run.
var forAdmins = []string{
	"PATCH /api/workspaces/{id}", "PATCH /api/workspaces/{id}/members/{user}", "DELETE /api/workspaces/{id}/members/{user}",
	"GET /api/workspaces/{id}/invitations", "POST /api/workspaces/{id}/invitations", "DELETE /api/workspaces/{id}/invitations/{inv}",
	"DELETE /api/researches/{id}",
}

var forOwners = []string{
	"PATCH /api/workspaces/{id}/settings", "PATCH /api/workspaces/{id}/addons/{column}", "PUT /api/connectors/{name}",
	"POST /api/github/connect", "POST /api/github/connect/existing", "POST /api/github/connections/{installation}/retry",
	"PATCH /api/github", "DELETE /api/github/connections/{installation}",
	"PUT /api/slack", "PATCH /api/slack", "DELETE /api/slack",
}

func TestMembersCannotRunTheWorkspace(t *testing.T) {
	s := newServer(t)
	owner := s.signIn(t, "owner@lab.org")
	w := s.workspace(t, owner, "lab")
	admin, member := s.member(t, owner, w.ID, "admin@lab.org", "admin"), s.member(t, owner, w.ID, "member@lab.org", "member")
	found := 0
	s.eachRoute(t, func(method, name, path string) {
		admins, owners := slices.Contains(forAdmins, name), slices.Contains(forOwners, name)
		if !admins && !owners {
			return
		}
		found++
		if strings.HasPrefix(name[strings.Index(name, " ")+1:], "/api/workspaces/{id}") {
			parts := strings.Split(path, "/")
			parts[3] = w.ID
			path = strings.Join(parts, "/")
		}
		if code := s.call(t, method, path, member, w.ID, nil, nil); code != 403 {
			t.Errorf("%s as a member: %d, want 403", name, code)
		}
		code := s.call(t, method, path, admin, w.ID, nil, nil)
		if admins && code == 403 {
			t.Errorf("%s as an admin: refused", name)
		}
		if owners && code != 403 {
			t.Errorf("%s as an admin: %d, want 403", name, code)
		}
		if code := s.call(t, method, path, owner, w.ID, nil, nil); code == 403 {
			t.Errorf("%s as the owner: refused", name)
		}
	})
	if want := len(forAdmins) + len(forOwners); found != want {
		t.Errorf("%d of %d routes still exist", found, want)
	}
}

// TestAColleagueCannotDriveYourMachine gives a member of the same workspace
// the exact ids of a run on someone else's machine.
func TestAColleagueCannotDriveYourMachine(t *testing.T) {
	s := newServer(t)
	a := s.signIn(t, "a@lab.org")
	w := s.workspace(t, a, "lab")
	mine, theirs := s.personalToken(t, a), s.personalToken(t, s.member(t, a, w.ID, "b@lab.org", "admin"))
	c := s.idleCard(t, a, w.ID, "q")
	var rts []struct{ ID string }
	if code := s.call(t, "POST", "/api/daemon/register", mine, "", map[string]any{"workspace_id": w.ID, "daemon_id": "d1", "harnesses": []string{"claude"}}, &rts); code != 200 || len(rts) != 1 {
		t.Fatalf("register: %d %+v", code, rts)
	}
	s.queue(t, w.ID, c.ID, s.userID(t, a), "claude")
	ref := map[string]any{"workspace_id": w.ID, "runtime_id": rts[0].ID}
	machine := map[string]any{"runtimes": []any{ref}, "slots": 1}
	if code := s.call(t, "POST", "/api/daemon/agent-runs/claim", theirs, "", machine, nil); code != 404 {
		t.Fatalf("claimed work on someone else's machine: %d", code)
	}
	var claimed []struct {
		AgentRun struct {
			ID      string
			Attempt int32
		} `json:"agent_run"`
	}
	if code := s.call(t, "POST", "/api/daemon/agent-runs/claim", mine, "", machine, &claimed); code != 200 || len(claimed) != 1 {
		t.Fatalf("claim: %d %+v", code, claimed)
	}
	run := "/api/daemon/agent-runs/" + claimed[0].AgentRun.ID
	call := map[string]any{"workspace_id": w.ID, "runtime_id": rts[0].ID, "attempt": claimed[0].AgentRun.Attempt,
		"messages": []any{map[string]any{"seq": 1, "type": "text", "content": "not from this machine"}}, "comment_ids": []string{uuid.NewString()}}
	refuse := func(when string, steps ...string) {
		t.Helper()
		for _, step := range steps {
			if code := s.call(t, "POST", run+step, theirs, "", call, nil); code != 404 {
				t.Errorf("%s %s: %d, want 404", when, step, code)
			}
		}
		query := "?workspace_id=" + w.ID + "&runtime_id=" + rts[0].ID + "&attempt=1"
		for _, step := range []string{"/status", "/comments"} {
			if code := s.call(t, "GET", run+step+query, theirs, "", nil, nil); code != 404 {
				t.Errorf("%s %s: %d, want 404", when, step, code)
			}
		}
	}
	refuse("claimed", "/prepare-lease", "/start", "/cancel-ack")
	if code := s.call(t, "POST", run+"/start", mine, "", call, nil); code != 204 {
		t.Fatalf("start: %d", code)
	}
	refuse("running", "/messages", "/comments/launch", "/comments/ack", "/comments/release", "/cancel-ack", "/complete", "/fail")
	runtime := "/api/daemon/runtimes/" + rts[0].ID
	daemon := map[string]string{"daemon_id": "d1"}
	for path, body := range map[string]any{
		run + "/hand-in":                 map[string]any{"workspace_id": w.ID, "runtime_id": rts[0].ID, "attempt": claimed[0].AgentRun.Attempt, "hand_in": map[string]string{"summary": "made up"}},
		"/api/daemon/heartbeat":          map[string]any{"runtimes": []any{ref}},
		runtime + "/health":              map[string]any{"workspace_id": w.ID, "ok": false, "reason": "sign_in"},
		runtime + "/local-skills":        daemon,
		runtime + "/local-skills/import": daemon,
	} {
		if code := s.call(t, "POST", path, theirs, w.ID, body, nil); code != 404 && code != 403 {
			t.Errorf("%s: %d, want 404 or 403", path, code)
		}
	}
	if n := s.count(t, `SELECT count(*) FROM agent_run_message WHERE agent_run_id = $1`, claimed[0].AgentRun.ID); n != 0 {
		t.Errorf("%d messages written into someone else's run", n)
	}
	// Its own machine still finishes the run.
	if code := s.call(t, "POST", run+"/messages", mine, "", call, nil); code != 204 {
		t.Errorf("own messages: %d", code)
	}
	if code := s.call(t, "POST", run+"/complete", mine, "", call, nil); code != 200 {
		t.Errorf("own complete: %d", code)
	}
}
