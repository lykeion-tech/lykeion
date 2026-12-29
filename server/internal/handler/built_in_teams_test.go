package handler

import (
	"slices"
	"testing"

	"github.com/google/uuid"

	"lykeion/server/internal/pack"
	"lykeion/server/internal/store"
)

type listedTeam struct {
	ID        string
	Stage     string
	TurnedOff bool `json:"turned_off"`
}

type listedAgent struct {
	ID        string
	Stage     string
	TurnedOff bool `json:"turned_off"`
}

func (s *server) switchTeams(t *testing.T, tok, wsID string, turnedOff map[string]bool) int {
	t.Helper()
	return s.call(t, "PATCH", "/api/workspaces/"+wsID+"/built-in-teams", tok, "", map[string]any{"turned_off": turnedOff}, nil)
}

// switchTeam turns the workspace's built-in Team for a stage off or on.
func (s *server) switchTeam(t *testing.T, tok, wsID, stage string, off bool) {
	t.Helper()
	if c := s.switchTeams(t, tok, wsID, map[string]bool{s.builtInID(t, wsID, stage): off}); c != 204 {
		t.Fatalf("switch the %s Team: %d", stage, c)
	}
}

func (s *server) listed(t *testing.T, tok, wsID, query string) ([]listedTeam, []listedAgent) {
	t.Helper()
	var teams []listedTeam
	var agents []listedAgent
	if c := s.call(t, "GET", "/api/teams"+query, tok, wsID, nil, &teams); c != 200 {
		t.Fatalf("teams: %d", c)
	}
	if c := s.call(t, "GET", "/api/agents"+query, tok, wsID, nil, &agents); c != 200 {
		t.Fatalf("agents: %d", c)
	}
	return teams, agents
}

func (s *server) teamAgentIDs(t *testing.T, wsID, pack string) []string {
	t.Helper()
	var ids []string
	if err := s.Env.Owner.QueryRow(t.Context(), `SELECT array_agg(agent_id::text) FROM team_agent WHERE workspace_id = $1 AND pack_id = $2`, wsID, pack).Scan(&ids); err != nil {
		t.Fatal(err)
	}
	if len(ids) == 0 {
		t.Fatal("the Team has no agents")
	}
	return ids
}

func TestATurnedOffTeamAndItsAgentsLeaveTheLists(t *testing.T) {
	s := newServer(t)
	s.builtIns(t)
	a := s.signIn(t, "a@lab.org")
	w := s.workspace(t, a, "lab")
	pack := s.builtInID(t, w.ID, "grounding")
	mine := s.teamAgentIDs(t, w.ID, pack)
	_, before := s.listed(t, a, w.ID, "")

	s.switchTeam(t, a, w.ID, "grounding", true)

	teams, agents := s.listed(t, a, w.ID, "")
	if len(teams) != 3 || slices.ContainsFunc(teams, func(x listedTeam) bool { return x.Stage == "grounding" || x.TurnedOff }) {
		t.Fatalf("teams: %+v", teams)
	}
	if len(agents) != len(before)-len(mine) || slices.ContainsFunc(agents, func(x listedAgent) bool { return slices.Contains(mine, x.ID) || x.TurnedOff }) {
		t.Fatalf("agents: %+v", agents)
	}

	teams, agents = s.listed(t, a, w.ID, "?include=turned_off")
	if len(teams) != 4 || len(agents) != len(before) {
		t.Fatalf("all: %d teams, %d agents", len(teams), len(agents))
	}
	for _, x := range teams {
		if x.TurnedOff != (x.ID == pack) {
			t.Fatalf("team %+v", x)
		}
	}
	for _, x := range agents {
		if x.TurnedOff != slices.Contains(mine, x.ID) {
			t.Fatalf("agent %+v", x)
		}
	}

	for _, path := range []string{"/api/teams/" + pack, "/api/agents/" + mine[0]} {
		if c := s.call(t, "GET", path, a, w.ID, nil, nil); c != 200 {
			t.Fatalf("%s: %d", path, c)
		}
	}
}

func TestTurningATeamBackOnRestoresTheSameAgents(t *testing.T) {
	s := newServer(t)
	s.builtIns(t)
	a := s.signIn(t, "a@lab.org")
	w := s.workspace(t, a, "lab")
	teams, agents := s.listed(t, a, w.ID, "")
	s.switchTeam(t, a, w.ID, "grounding", true)
	s.switchTeam(t, a, w.ID, "grounding", false)
	if gotTeams, gotAgents := s.listed(t, a, w.ID, ""); !slices.Equal(gotTeams, teams) || !slices.Equal(gotAgents, agents) {
		t.Fatalf("after off and on: %+v %+v", gotTeams, gotAgents)
	}
}

func TestSwitchingTeamsIsAllOrNothing(t *testing.T) {
	s := newServer(t)
	s.builtIns(t)
	a := s.signIn(t, "a@lab.org")
	w := s.workspace(t, a, "lab")
	other := s.workspace(t, a, "other")
	var own struct{ ID string }
	form := formFor(s.newAgent(t, a, w.ID, "lead", "claude"), s.newAgent(t, a, w.ID, "check", "claude"), s.newAgent(t, a, w.ID, "scout", "claude"))
	if c := s.call(t, "POST", "/api/teams", a, w.ID, form, &own); c != 201 {
		t.Fatalf("own Team: %d", c)
	}
	grounding := s.builtInID(t, w.ID, "grounding")

	for name, id := range map[string]string{
		"an unknown Team":             uuid.NewString(),
		"a Team the workspace made":   own.ID,
		"another workspace's Team":    s.builtInID(t, other.ID, "grounding"),
		"an id that is not a Team id": "grounding",
	} {
		want := 404
		if id == "grounding" {
			want = 400
		}
		if c := s.switchTeams(t, a, w.ID, map[string]bool{grounding: true, id: true}); c != want {
			t.Errorf("%s: %d, want %d", name, c, want)
		}
	}
	if n := s.count(t, `SELECT count(*) FROM field_pack WHERE turned_off`); n != 0 {
		t.Fatalf("%d Teams were turned off by a refused request", n)
	}
	for _, body := range []any{map[string]any{"turned_off": map[string]bool{}}, map[string]any{}} {
		if c := s.call(t, "PATCH", "/api/workspaces/"+w.ID+"/built-in-teams", a, "", body, nil); c != 400 {
			t.Errorf("%v: %d", body, c)
		}
	}
}

func TestOnlyAdminsSwitchTeams(t *testing.T) {
	s := newServer(t)
	s.builtIns(t)
	a := s.signIn(t, "a@lab.org")
	w := s.workspace(t, a, "lab")
	off := map[string]bool{s.builtInID(t, w.ID, "grounding"): true}
	for who, c := range map[string]struct {
		tok  string
		want int
	}{
		"member":   {s.member(t, a, w.ID, "m@lab.org", "member"), 403},
		"admin":    {s.member(t, a, w.ID, "admin@lab.org", "admin"), 204},
		"outsider": {s.signIn(t, "out@lab.org"), 404},
	} {
		if got := s.switchTeams(t, c.tok, w.ID, off); got != c.want {
			t.Errorf("%s: %d, want %d", who, got, c.want)
		}
	}
}

func TestSwitchingOneTeamLeavesTheOthers(t *testing.T) {
	s := newServer(t)
	s.builtIns(t)
	a := s.signIn(t, "a@lab.org")
	w := s.workspace(t, a, "lab")
	s.switchTeam(t, a, w.ID, "grounding", true)
	s.switchTeam(t, a, w.ID, "hypotheses", true)
	var off []string
	if err := s.Env.Owner.QueryRow(t.Context(), `SELECT array_agg(stage ORDER BY stage) FROM field_pack WHERE workspace_id = $1 AND turned_off`, w.ID).Scan(&off); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(off, []string{"grounding", "hypotheses"}) {
		t.Fatalf("turned off: %v", off)
	}
}

func TestSwitchingTeamsIsAnnounced(t *testing.T) {
	s := newServer(t)
	s.builtIns(t)
	a := s.signIn(t, "a@lab.org")
	w := s.workspace(t, a, "lab")
	s.switchTeam(t, a, w.ID, "grounding", true)
	if n := s.count(t, `SELECT count(*) FROM event WHERE workspace_id = $1 AND type = 'team.switched'`, w.ID); n != 1 {
		t.Fatalf("%d events", n)
	}
}

func TestAStudyIsNotGivenATurnedOffTeam(t *testing.T) {
	s := newServer(t)
	s.builtIns(t)
	a := s.signIn(t, "a@lab.org")
	w := s.workspace(t, a, "lab")
	s.switchTeam(t, a, w.ID, "validation", true)
	var e struct{ Error string }
	if code := s.call(t, "POST", "/api/cards", a, w.ID, map[string]any{"question": "q"}, &e); code != 422 || e.Error != "Choose an agent or Team for Validation." {
		t.Fatalf("%d %q", code, e.Error)
	}
	if n := s.count(t, "SELECT count(*) FROM card"); n != 0 {
		t.Fatalf("%d studies", n)
	}
	if code := s.call(t, "POST", "/api/cards", a, w.ID, map[string]any{"question": "q", "scope": map[string]string{"from": "grounding", "to": "experimentation"}}, nil); code != 201 {
		t.Fatalf("without that stage: %d", code)
	}
}

func TestAProofIsNotGivenATurnedOffTeam(t *testing.T) {
	s := newServer(t)
	s.H.Shipped = pack.Shipped()
	a := s.signIn(t, "a@lab.org")
	w := s.workspace(t, a, "lab")
	s.prover(t, a, w.ID, "mac", "darwin", leanPair("v4.36.0"))
	s.switchTeam(t, a, w.ID, "proof", true)
	in := map[string]any{"asked": "There are infinitely many primes", "asked_in": "words"}
	if code, _, e := s.newProof(t, a, w.ID, in); code != 422 || e != "Choose an agent or Team for this proof." {
		t.Fatalf("%d %q", code, e)
	}
	in["assignee"] = map[string]any{"type": "agent", "id": s.stagedAgent(t, a, w.ID, "proof")}
	if code, _, e := s.newProof(t, a, w.ID, in); code != 201 {
		t.Fatalf("with its own agent: %d %q", code, e)
	}
}

func TestATurnedOffTeamStillWorksWhereItIsNamed(t *testing.T) {
	s := newServer(t)
	s.builtIns(t)
	a := s.signIn(t, "a@lab.org")
	w := s.workspace(t, a, "lab")
	pack := s.builtInID(t, w.ID, "grounding")
	engine := s.H.Engine
	s.H.Engine = nil
	study := func(question string) map[string]any {
		return map[string]any{"question": question, "scope": map[string]string{"from": "grounding", "to": "grounding"}, "assignee": teamAssignee(map[string]string{"grounding": pack})}
	}
	var started, named studyJSON
	if code := s.call(t, "POST", "/api/cards", a, w.ID, study("started before"), &started); code != 201 {
		t.Fatalf("before: %d", code)
	}
	proposal := "/api/study-proposals/" + uuid.NewString()
	saved := map[string]any{"title": "", "description": "saved before", "stage": "grounding", "priority": "none", "revision": 0, "assignee": map[string]any{"type": "team", "pack_id": pack}}
	if code := s.call(t, "PUT", proposal, a, w.ID, saved, nil); code != 200 {
		t.Fatalf("save the proposal: %d", code)
	}

	s.switchTeam(t, a, w.ID, "grounding", true)

	if code := s.call(t, "POST", "/api/cards", a, w.ID, study("named after"), &named); code != 201 || named.Teams["grounding"].PackID != pack {
		t.Fatalf("named: %d %+v", code, named)
	}
	start := map[string]any{"revision": 1, "operation_id": uuid.NewString()}
	if code := s.call(t, "POST", proposal+"/start", a, w.ID, start, nil); code != 200 {
		t.Fatalf("start the proposal: %d", code)
	}
	engine.Inline = true
	if err := engine.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := s.queuedRuns(t, started.ID); n != 1 {
		t.Fatalf("the study started before has %d queued runs", n)
	}
}

func TestAristotleDoesNotSuggestATurnedOffTeam(t *testing.T) {
	s := newServer(t)
	a, w := s.labWorkspace(t)
	_, leader := s.labAgent(t, w.ID, "grounding", "leader")
	suggested := func(name string) (got *store.ProposalAssignee) {
		t.Helper()
		if err := s.H.Store.InWorkspace(t.Context(), uuid.MustParse(w.ID), uuid.MustParse(s.userID(t, a)), func(tx *store.Tx) (err error) {
			got, err = tx.SuggestedAssignee(t.Context(), uuid.MustParse(s.userID(t, a)), "grounding", name)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return got
	}
	for _, name := range []string{"Grounding Team", leader} {
		if suggested(name) == nil {
			t.Fatalf("%s is not suggested while the Team is on", name)
		}
	}
	s.switchTeam(t, a, w.ID, "grounding", true)
	for _, name := range []string{"Grounding Team", leader} {
		if got := suggested(name); got != nil {
			t.Fatalf("%s is suggested: %+v", name, got)
		}
	}
}
