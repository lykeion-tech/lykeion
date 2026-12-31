package handler

import (
	"strings"
	"testing"

	"lykeion/server/internal/connectors"
	"lykeion/server/internal/pack"
	"lykeion/server/internal/testutil"
	"lykeion/server/migrations"
)

func TestCustomizeTeamMemberConnectors(t *testing.T) {
	s := newServer(t)
	a := s.signIn(t, "customize@lab.org")
	w := s.workspace(t, a, "lab")
	var team struct{ ID string }
	s.installPackFixture(t, a, w.ID, testutil.Pack(t, testutil.PackOpts{Name: "editable-customize", Connectors: map[string][]map[string]any{"pi": {{"name": "private-service", "url": "https://example.org/private", "env": map[string]string{"MODE": "scientific"}}}}}), &team)
	refs := []pack.Connector{{Name: "private-service"}, {Name: "ensembl", Catalogue: "ensembl"}}
	if code := s.call(t, "POST", "/api/teams/"+team.ID+"/add", a, w.ID, nil, nil); code != 200 {
		t.Fatalf("add team: %d", code)
	}
	var agentID string
	if err := s.Env.Owner.QueryRow(t.Context(), `SELECT agent_id::text FROM team_agent WHERE pack_id=$1 AND member='pi'`, team.ID).Scan(&agentID); err != nil {
		t.Fatal(err)
	}
	var view struct {
		TeamMember bool `json:"team_member"`
		Teams      []struct {
			ID         string           `json:"id"`
			Member     string           `json:"member"`
			Connectors []pack.Connector `json:"connectors"`
		} `json:"teams"`
	}
	if code := s.call(t, "GET", "/api/agents/"+agentID+"/customize", a, w.ID, nil, &view); code != 200 || !view.TeamMember || len(view.Teams) != 1 || view.Teams[0].ID != team.ID || view.Teams[0].Member != "pi" {
		t.Fatalf("agent team lookup: %d %+v", code, view)
	}
	if len(view.Teams[0].Connectors) != 1 || view.Teams[0].Connectors[0].URL != "" {
		t.Fatalf("private connector details exposed: %+v", view.Teams[0].Connectors)
	}
	if code := s.call(t, "PUT", "/api/agents/"+agentID+"/customize", a, w.ID, map[string]any{"skills": []string{}, "connectors": []pack.Connector{}}, nil); code != 409 {
		t.Fatalf("team member cannot save standalone: %d", code)
	}
	if code := s.call(t, "POST", "/api/teams/"+team.ID+"/connectors", a, w.ID, map[string]any{"member": "pi", "connectors": refs}, nil); code != 200 {
		t.Fatalf("save connectors: %d", code)
	}
	var got struct{ Manifest pack.Manifest }
	if code := s.call(t, "GET", "/api/teams/"+team.ID, a, w.ID, nil, &got); code != 200 || len(got.Manifest.Leader.Connectors) != 2 || (got.Manifest.Leader.Connectors[0].URL != "https://example.org/private" || got.Manifest.Leader.Connectors[0].Env["MODE"] != "scientific") || got.Manifest.Leader.Connectors[1].Catalogue != "ensembl" {
		t.Fatalf("stored connectors: %d %#v", code, got.Manifest.Leader.Connectors)
	}
	if code := s.call(t, "POST", "/api/teams/"+team.ID+"/connectors", a, w.ID, map[string]any{"member": "pi", "connectors": []pack.Connector{{Name: "unsafe", Command: []string{"tool"}}}}, nil); code != 400 {
		t.Fatalf("new local command accepted: %d", code)
	}
}

func TestCustomizeStandaloneAgent(t *testing.T) {
	s := newServer(t)
	a := s.signIn(t, "standalone-customize@lab.org")
	w := s.workspace(t, a, "lab")
	id := s.newAgent(t, a, w.ID, "Analyst", "claude")
	colleague := s.member(t, a, w.ID, "customize-colleague@lab.org", "member")
	body := map[string]any{"skills": []string{"aeon"}, "connectors": []pack.Connector{{Name: "ensembl", Catalogue: "ensembl"}}}
	if code := s.call(t, "PUT", "/api/agents/"+id+"/customize", a, w.ID, map[string]any{"skills": []string{"aeon", "aeon"}, "connectors": []pack.Connector{}}, nil); code != 400 {
		t.Fatalf("duplicate skill accepted: %d", code)
	}
	if code := s.call(t, "PUT", "/api/agents/"+id+"/customize", colleague, w.ID, body, nil); code != 403 {
		t.Fatalf("non-owner changed agent capabilities: %d", code)
	}
	var response struct {
		Error string `json:"error"`
	}
	if code := s.call(t, "PUT", "/api/agents/"+id+"/customize", a, w.ID, body, &response); code != 200 {
		t.Fatalf("save customization: %d %s", code, response.Error)
	}
	var got struct {
		Skills     []string         `json:"skills"`
		Connectors []pack.Connector `json:"connectors"`
	}
	if code := s.call(t, "GET", "/api/agents/"+id+"/customize", a, w.ID, nil, &got); code != 200 || len(got.Skills) != 1 || got.Skills[0] != "aeon" || len(got.Connectors) != 1 || got.Connectors[0].Catalogue != "ensembl" {
		t.Fatalf("saved customization: %d %+v", code, got)
	}
	if _, err := s.Env.Owner.Exec(t.Context(), `INSERT INTO agent_run(workspace_id,responsible_user_id,requester_id,kind,board_column,round,role,harness,prompt,agent_id) VALUES($1,$2,$2,'autoresearch','',0,'autoresearch','claude','run',$3)`, w.ID, s.userID(t, a), id); err != nil {
		t.Fatal(err)
	}
	if code := s.call(t, "PUT", "/api/agents/"+id+"/customize", a, w.ID, body, nil); code != 409 {
		t.Fatalf("live run allowed capabilities to change: %d", code)
	}
}

type agentChoices struct {
	Skills     []string         `json:"skills"`
	Connectors []pack.Connector `json:"connectors"`
}

func TestCreateAgentWithCapabilities(t *testing.T) {
	s := newServer(t)
	a := s.signIn(t, "create-customize@lab.org")
	w := s.workspace(t, a, "lab")
	var agent struct{ ID, Error string }
	if code := s.call(t, "POST", "/api/agents", a, w.ID, map[string]any{"name": "Scout", "harness": "claude", "skills": []string{"aeon"}, "connectors": []pack.Connector{{Name: "ensembl", Catalogue: "ensembl"}}}, &agent); code != 201 {
		t.Fatalf("create: %d %s", code, agent.Error)
	}
	var got agentChoices
	if code := s.call(t, "GET", "/api/agents/"+agent.ID+"/customize", a, w.ID, nil, &got); code != 200 || len(got.Skills) != 1 || got.Skills[0] != "aeon" || len(got.Connectors) != 1 || got.Connectors[0].Catalogue != "ensembl" {
		t.Fatalf("choices: %d %+v", code, got)
	}
}

func TestCreateAgentWithoutCapabilitiesKeepsAllConnectors(t *testing.T) {
	s := newServer(t)
	a := s.signIn(t, "create-plain@lab.org")
	w := s.workspace(t, a, "lab")
	var agent struct{ ID string }
	if code := s.call(t, "POST", "/api/agents", a, w.ID, map[string]any{"name": "Scout", "harness": "claude"}, &agent); code != 201 {
		t.Fatalf("create: %d", code)
	}
	var stored int
	if err := s.Env.Owner.QueryRow(t.Context(), `SELECT count(*) FROM agent_capabilities WHERE agent_id=$1`, agent.ID).Scan(&stored); err != nil || stored != 0 {
		t.Fatalf("stored choices: %d %v", stored, err)
	}
	var got agentChoices
	if code := s.call(t, "GET", "/api/agents/"+agent.ID+"/customize", a, w.ID, nil, &got); code != 200 || len(got.Skills) != 0 || len(got.Connectors) != len(connectors.Catalogue) {
		t.Fatalf("choices: %d, %d skills, %d connectors", code, len(got.Skills), len(got.Connectors))
	}
}

// A refused skill or connector leaves no agent behind.
func TestCreateAgentRefusesCapabilitiesWhole(t *testing.T) {
	s := newServer(t)
	a := s.signIn(t, "create-refused@lab.org")
	w := s.workspace(t, a, "lab")
	other := s.workspace(t, a, "other")
	var foreign string
	if err := s.Env.Owner.QueryRow(t.Context(), `INSERT INTO workspace_mcp_server(workspace_id,name,transport,config_ciphertext,created_by) VALUES($1,'elsewhere','url',$2,$3) RETURNING id::text`, other.ID, make([]byte, 32), s.userID(t, a)).Scan(&foreign); err != nil {
		t.Fatal(err)
	}
	none := []pack.Connector{}
	for name, choices := range map[string]map[string]any{
		"skills alone":        {"skills": []string{}},
		"connectors alone":    {"connectors": none},
		"unknown skill":       {"skills": []string{"not-a-skill"}, "connectors": none},
		"repeated skill":      {"skills": []string{"aeon", "aeon"}, "connectors": none},
		"connector address":   {"skills": []string{}, "connectors": []pack.Connector{{Name: "x", Catalogue: "ensembl", URL: "https://example.org"}}},
		"connector command":   {"skills": []string{}, "connectors": []pack.Connector{{Name: "x", Catalogue: "ensembl", Command: []string{"tool"}}}},
		"connector variables": {"skills": []string{}, "connectors": []pack.Connector{{Name: "x", Catalogue: "ensembl", Env: map[string]string{"KEY": "v"}}}},
		"another lab's":       {"skills": []string{}, "connectors": []pack.Connector{{Name: "elsewhere", Workspace: foreign}}},
	} {
		body := map[string]any{"name": "Refused", "harness": "claude"}
		for k, v := range choices {
			body[k] = v
		}
		if code := s.call(t, "POST", "/api/agents", a, w.ID, body, nil); code != 400 {
			t.Errorf("%s: %d", name, code)
		}
	}
	var refused struct{ Error string }
	clash := []pack.Connector{{Name: "pubmed", Catalogue: "pubmed"}, {Name: "PubMed", Workspace: foreign}}
	if s.call(t, "POST", "/api/agents", a, w.ID, map[string]any{"name": "Refused", "harness": "claude", "skills": []string{}, "connectors": clash}, &refused); !strings.Contains(refused.Error, `"PubMed"`) {
		t.Errorf("a repeated name is not named: %q", refused.Error)
	}
	var left int
	if err := s.Env.Owner.QueryRow(t.Context(), `SELECT count(*) FROM agent WHERE workspace_id=$1 AND name='Refused'`, w.ID).Scan(&left); err != nil || left != 0 {
		t.Fatalf("agents left behind: %d %v", left, err)
	}
}

// OpenRouter starts the ids of its "latest" models with ~.
func TestAnAgentKeepsALatestModel(t *testing.T) {
	s := newServer(t)
	a := s.signIn(t, "latest-model@lab.org")
	w := s.workspace(t, a, "lab")
	for model, want := range map[string]int{"openrouter/~deepseek/deepseek-flash-latest": 201, "~deepseek": 400, "-flag": 400, "bad model": 400} {
		var got struct{ Model string }
		if code := s.call(t, "POST", "/api/agents", a, w.ID, map[string]any{"name": "Scout", "harness": "opencode", "model": model}, &got); code != want || (want == 201 && got.Model != model) {
			t.Errorf("model %q: %d, saved %q", model, code, got.Model)
		}
	}
	// Going back a version keeps such an agent.
	for _, name := range []string{"0118_agent_latest_model.down.sql", "0118_agent_latest_model.up.sql"} {
		b, err := migrations.FS.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.Env.Owner.Exec(t.Context(), string(b)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
}
