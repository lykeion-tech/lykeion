package handler

import (
	"fmt"
	"slices"
	"testing"

	"github.com/google/uuid"

	"lykeion/server/internal/pack"
	"lykeion/server/internal/store"
	"lykeion/server/internal/team"
	"lykeion/server/pkg/agent"
	db "lykeion/server/pkg/db/generated"
)

// A newer daemon may report a CLI this server doesn't know: it registers the
// known ones and is refused only when none is known.
func TestDaemonRegisterDropsUnknownHarness(t *testing.T) {
	s := newServer(t)
	a := s.signIn(t, "a@lab.org")
	w := s.workspace(t, a, "lab")
	tok := s.personalToken(t, a)
	var rts []struct{ ID, Harness string }
	if code := s.call(t, "POST", "/api/daemon/register", tok, "", map[string]any{"workspace_id": w.ID, "daemon_id": "d1",
		"harnesses": []string{"claude", "future-cli"}}, &rts); code != 200 || len(rts) != 1 || rts[0].Harness != "claude" {
		t.Fatalf("register: %d %+v", code, rts)
	}
	var rejected struct{ Error string }
	if code := s.call(t, "POST", "/api/daemon/register", tok, "", map[string]any{"workspace_id": w.ID, "daemon_id": "d2",
		"harnesses": []string{"future-cli"}}, &rejected); code != 400 || rejected.Error != `unknown harness "future-cli"` {
		t.Fatalf("only unknown harnesses: %d %+v", code, rejected)
	}
	rts = nil
	if code := s.call(t, "POST", "/api/daemon/register", tok, "", map[string]any{"workspace_id": w.ID, "daemon_id": "d3",
		"harnesses": []string{"kimi", "antigravity"}}, &rts); code != 200 || len(rts) != 2 {
		t.Fatalf("ACP providers: %d %+v", code, rts)
	}
	// Many unknown names from a newer daemon don't refuse the known ones.
	many := []string{"claude"}
	for i := range 20 {
		many = append(many, fmt.Sprintf("future-%d", i))
	}
	rts = nil
	if code := s.call(t, "POST", "/api/daemon/register", tok, "", map[string]any{"workspace_id": w.ID, "daemon_id": "d4",
		"harnesses": many}, &rts); code != 200 || len(rts) != 1 {
		t.Fatalf("many names: %d %+v", code, rts)
	}
	if code := s.call(t, "POST", "/api/daemon/register", tok, "", map[string]any{"workspace_id": w.ID, "daemon_id": "d5",
		"harnesses": make([]string, 65)}, nil); code != 400 {
		t.Fatalf("over the bound: %d", code)
	}
}

func TestHandlersAcceptRegistryHarness(t *testing.T) {
	t.Run("lab question", func(t *testing.T) {
		s, a, _, _, ws, _ := csFixture(t)
		csRegister(t, s, a, ws, "kimi-lab", "kimi")
		path := labChats + "/" + newLabChat(t, s, a, ws) + "/questions"
		if code := s.call(t, "POST", path, a, ws, map[string]string{"text": "why", "harness": "nope"}, nil); code != 400 {
			t.Fatalf("nope: %d", code)
		}
		var out struct{ Message struct{ ID string } }
		if code := s.call(t, "POST", path, a, ws, map[string]string{"text": "why", "harness": "kimi"}, &out); code != 202 || out.Message.ID == "" {
			t.Fatalf("kimi: %d %+v", code, out)
		}
	})
	t.Run("lab manual draft", func(t *testing.T) {
		s, a, _, _, ws, _ := csFixture(t)
		csRegister(t, s, a, ws, "kimi-draft", "kimi")
		var draft struct{ Chat struct{ ID string } }
		if code := s.call(t, "POST", labChats, a, ws, map[string]string{"purpose": "manual_decision_draft"}, &draft); code != 201 {
			t.Fatal(code)
		}
		turn := func(harness string) int {
			return s.call(t, "POST", labChats+"/"+draft.Chat.ID+"/questions", a, ws, map[string]any{"user_request": "Draft",
				"current_draft": map[string]any{"title": "", "context": "", "deadline": nil, "card_id": nil}, "harness": harness, "request_id": uuid.NewString()}, nil)
		}
		if code := turn("nope"); code != 400 {
			t.Fatalf("nope: %d", code)
		}
		if code := turn("kimi"); code != 202 {
			t.Fatalf("kimi: %d", code)
		}
	})
	t.Run("aristotle turn", func(t *testing.T) {
		s, a, _, _, ws, _ := csFixture(t)
		csRegister(t, s, a, ws, "kimi-aristotle", "kimi")
		turn := func(harness string) int {
			return s.call(t, "POST", "/api/coresearch/conversations", a, ws, map[string]string{"body": "Plan", "request_id": uuid.NewString(), "harness": harness}, nil)
		}
		if code := turn("nope"); code != 422 {
			t.Fatalf("nope: %d", code)
		}
		if code := turn("kimi"); code != 201 {
			t.Fatalf("kimi: %d", code)
		}
	})
	t.Run("coresearch chat", func(t *testing.T) {
		s, a, _, _, ws, p := csFixture(t)
		path := csProjects + "/" + p.ID + "/chats"
		if code := s.call(t, "POST", path, a, ws, map[string]string{"cli": "nope"}, nil); code != 400 {
			t.Fatalf("nope: %d", code)
		}
		var c db.CoresearchChat
		if code := s.call(t, "POST", path, a, ws, map[string]string{"cli": "kimi"}, &c); code != 201 || c.Cli != "kimi" {
			t.Fatalf("kimi: %d %+v", code, c)
		}
	})
	t.Run("agent", func(t *testing.T) {
		s := newServer(t)
		a := s.signIn(t, "agent@lab.org")
		w := s.workspace(t, a, "agents")
		if code := s.call(t, "POST", "/api/agents", a, w.ID, map[string]string{"stage": "experimentation", "name": "nope", "harness": "nope"}, nil); code != 400 {
			t.Fatalf("nope: %d", code)
		}
		if code := s.call(t, "POST", "/api/agents", a, w.ID, map[string]string{"stage": "experimentation", "name": "kimi", "harness": "kimi"}, nil); code != 201 {
			t.Fatalf("kimi: %d", code)
		}
	})
	t.Run("settings", func(t *testing.T) {
		s := newServer(t)
		a := s.signIn(t, "settings@lab.org")
		w := s.workspace(t, a, "settings")
		set := func(h string) int {
			return s.call(t, "PATCH", "/api/workspaces/"+w.ID+"/settings", a, "", map[string]any{"settings": map[string]any{"harness": map[string]any{"default": h}}}, nil)
		}
		if code := set("nope"); code != 400 {
			t.Fatalf("nope: %d", code)
		}
		if code := set("kimi"); code != 204 {
			t.Fatalf("kimi: %d", code)
		}
	})
	t.Run("study CLI stays Claude or Codex", func(t *testing.T) {
		s := newServer(t)
		a := s.signIn(t, "study@lab.org")
		w := s.workspace(t, a, "study")
		if code := s.call(t, "POST", "/api/cards", a, w.ID, map[string]any{"question": "q", "study_cli": "kimi", "auditor_cli": "claude"}, nil); code != 400 {
			t.Fatalf("kimi study CLI: %d", code)
		}
	})
	t.Run("team CLIs", func(t *testing.T) {
		s := newServer(t)
		a := s.signIn(t, "team@lab.org")
		w := s.workspace(t, a, "team")
		id := s.addedTeam(t, a, w.ID, "Kimi Team", "grounding")
		if _, err := s.Env.Owner.Exec(t.Context(), `UPDATE agent SET harness='kimi' WHERE workspace_id=$1`, w.ID); err != nil {
			t.Fatal(err)
		}
		var teams []struct {
			ID        string
			AgentCLIs []string `json:"agent_clis"`
		}
		if code := s.call(t, "GET", "/api/teams", a, w.ID, nil, &teams); code != 200 {
			t.Fatal(code)
		}
		i := slices.IndexFunc(teams, func(x struct {
			ID        string
			AgentCLIs []string `json:"agent_clis"`
		}) bool {
			return x.ID == id
		})
		if i < 0 || !slices.Equal(teams[i].AgentCLIs, []string{"kimi"}) {
			t.Fatalf("team CLIs: %+v", teams)
		}
	})
	t.Run("mobile availability", func(t *testing.T) {
		s, a, _, _, ws, _ := csFixture(t)
		for _, h := range []string{"kimi", "claude", "devin", "codex"} {
			csRegister(t, s, a, ws, h+"-mobile", h)
		}
		// Installed apps default to the first entry: Codex stays first.
		var out struct{ Harnesses []string }
		if code := s.call(t, "GET", "/api/mobile/availability", a, ws, nil, &out); code != 200 || !slices.Equal(out.Harnesses, []string{"codex", "claude", "kimi", "devin"}) {
			t.Fatalf("availability: %d %+v", code, out)
		}
	})
	t.Run("machine notice", func(t *testing.T) {
		f, guest, _ := machineStudy(t)
		var rts []struct{ ID string }
		if code := f.s.call(t, "POST", "/api/daemon/register", f.token, "", map[string]any{"workspace_id": f.ws, "daemon_id": "skills-daemon", "device_name": "laptop",
			"platform": map[string]string{"os": "linux"}, "harnesses": []string{"claude", "kimi", "devin"}}, &rts); code != 200 || len(rts) != 3 {
			t.Fatalf("register: %d %+v", code, rts)
		}
		if code := f.s.call(t, "PUT", "/api/runtimes/"+f.rt+"/sharing", f.jwt, f.ws, map[string]any{"visibility": "workspace"}, nil); code != 200 {
			t.Fatal(code)
		}
		for _, rt := range rts {
			if _, err := f.s.Env.Owner.Exec(t.Context(), `UPDATE runtime SET visibility='workspace' WHERE id=$1`, rt.ID); err != nil {
				t.Fatal(err)
			}
		}
		var c card
		if code := f.s.call(t, "POST", "/api/cards", guest, f.ws, map[string]any{"question": "q", "machine": "skills-daemon"}, &c); code != 201 {
			t.Fatal(code)
		}
		// Kimi Code's sign-in can't be lent, so a guest's study can't use it;
		// Devin's can.
		for _, tc := range []struct{ harness, notice string }{
			{"kimi", "This study's machine has no Kimi Code shared with you; choose another."},
			{"devin", ""},
		} {
			if _, err := f.s.Env.Owner.Exec(t.Context(), "UPDATE agent SET harness=$1 WHERE workspace_id=$2", tc.harness, f.ws); err != nil {
				t.Fatal(err)
			}
			var out map[string]any
			if code := f.s.call(t, "GET", "/api/cards/"+c.ID, guest, f.ws, nil, &out); code != 200 || out["machine_notice"] != tc.notice {
				t.Fatalf("%s: %d %v", tc.harness, code, out["machine_notice"])
			}
		}
	})
}

// A provider whose sign-in can't be lent as files isn't bound to any machine
// that would run colleagues' studies as guest runs: a colleague's machine, or
// the agent owner's own Linux machine. The owner's macOS machine is fine.
func TestSharedMachineRefusesKeychainProvider(t *testing.T) {
	if p, _ := agent.ProviderByKey("kimi"); len(p.SignIn) != 0 || agent.GuestCapable("kimi") {
		t.Fatal("the fixture needs a provider with no lendable sign-in")
	}
	s, a, b, _, ws, _ := csFixture(t)
	ctx := t.Context()
	owner, member, wsID := uuid.MustParse(s.userID(t, a)), uuid.MustParse(s.userID(t, b)), uuid.MustParse(ws)
	if err := s.H.Store.InWorkspace(ctx, wsID, owner, func(tx *store.Tx) error {
		return pack.InstallShipped(ctx, tx, s.H.Blobs, pack.Shipped())
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.H.Store.InWorkspace(ctx, wsID, uuid.Nil, func(tx *store.Tx) error { return team.InstallLaboratory(ctx, tx) }); err != nil {
		t.Fatal(err)
	}
	var leader, packID string
	if err := s.Env.Owner.QueryRow(ctx, `SELECT t.agent_id::text, p.id::text FROM team_agent t JOIN field_pack p ON p.id = t.pack_id
		WHERE t.workspace_id = $1 AND t.user_id IS NULL AND t.member = 'leader' AND p.source = 'shipped' AND p.stage = 'grounding'`, ws).Scan(&leader, &packID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Env.Owner.Exec(ctx, `UPDATE field_pack SET manifest = jsonb_set(manifest, '{leader,agent,models}', '{"kimi": "k2", "devin": "g"}') WHERE id = $1`, packID); err != nil {
		t.Fatal(err)
	}
	machine := func(user uuid.UUID, daemon, harness string, os ...string) string {
		t.Helper()
		platform := agent.Platform{OS: "linux"}
		if len(os) > 0 {
			platform.OS = os[0]
		}
		rs, err := s.H.AgentRuns.Register(ctx, user, wsID, daemon, daemon, []string{harness}, nil, platform)
		if err != nil || len(rs) != 1 {
			t.Fatalf("register %s: %v", daemon, err)
		}
		if _, err := s.Env.Owner.Exec(ctx, `UPDATE runtime SET visibility = 'workspace' WHERE id = $1`, rs[0].ID); err != nil {
			t.Fatal(err)
		}
		return rs[0].ID.String()
	}
	bind := func(runtime string, want int, text string) {
		t.Helper()
		var out map[string]any
		if got := s.call(t, "PUT", "/api/agents/"+leader+"/runtime", a, ws, map[string]string{"runtime_id": runtime}, &out); got != want || (text != "" && out["error"] != text) {
			t.Fatalf("bind %s: %d %v, want %d %q", runtime, got, out, want, text)
		}
	}
	bind(machine(member, "member-kimi", "kimi"), 422, "Kimi Code can't run on shared machines")
	bind(machine(member, "member-devin", "devin"), 200, "")
	// A laboratory agent runs colleagues' studies, and its owner's Linux
	// machine claims them as guest runs.
	bind(machine(owner, "owner-kimi", "kimi"), 422, "Kimi Code can't run on shared machines")
	// On macOS colleagues' runs wait for the owner's own studies only.
	bind(machine(owner, "owner-mac-kimi", "kimi", "darwin"), 200, "")
}

// A workspace owner's Linux registration never auto-binds a laboratory agent
// to a provider that can't run colleagues' studies, and doesn't fail on it.
func TestRegisterSkipsNonGuestCapableAutoBind(t *testing.T) {
	s, a, _, _, ws, _ := csFixture(t)
	ctx := t.Context()
	owner, wsID := uuid.MustParse(s.userID(t, a)), uuid.MustParse(ws)
	if err := s.H.Store.InWorkspace(ctx, wsID, owner, func(tx *store.Tx) error {
		return pack.InstallShipped(ctx, tx, s.H.Blobs, pack.Shipped())
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.H.Store.InWorkspace(ctx, wsID, uuid.Nil, func(tx *store.Tx) error { return team.InstallLaboratory(ctx, tx) }); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Env.Owner.Exec(ctx, `UPDATE field_pack SET manifest = jsonb_set(manifest, '{leader,agent,models}', '{"kimi": "k2", "claude": "sonnet"}') WHERE workspace_id = $1`, ws); err != nil {
		t.Fatal(err)
	}
	bound := func() int {
		var n int
		if err := s.Env.Owner.QueryRow(ctx, `SELECT count(*) FROM agent a JOIN runtime r ON r.id = a.runtime_id WHERE a.workspace_id = $1 AND r.harness = 'kimi'`, ws).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	csRegister(t, s, a, ws, "owner-linux", "kimi")
	if n := bound(); n != 0 {
		t.Fatalf("%d laboratory agents bound to Kimi Code on Linux", n)
	}
}
