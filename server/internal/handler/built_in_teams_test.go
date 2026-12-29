package handler

import (
	"slices"
	"testing"

	"github.com/google/uuid"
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
