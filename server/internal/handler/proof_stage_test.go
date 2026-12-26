package handler

import (
	"testing"

	"github.com/google/uuid"

	"lykeion/server/internal/board"
	"lykeion/server/internal/pack"
	"lykeion/server/internal/store"
)

// The proof stage works proofs and nothing else, through every way a study
// gets its worker.
func TestProofStageNeverTakesAStudy(t *testing.T) {
	s := newServer(t)
	s.H.Shipped = pack.Shipped()
	tok := s.signIn(t, "owner@proofs.test")
	w := s.workspace(t, tok, "lyk")
	teamOf := map[string]string{}
	for _, row := range s.storeList(t, tok, w.ID, "") {
		teamOf[row.Name] = row.ID
	}
	proofTeam := teamOf["Proof Team"]
	if proofTeam == "" {
		t.Fatalf("no Proof Team in %v", teamOf)
	}
	prover := s.stagedAgent(t, tok, w.ID, board.Proof)

	type body = map[string]any
	stage := func(at string) body { return body{"from": at, "to": at} }
	team := func(at string) body { return body{"type": "team", "teams": body{at: proofTeam}} }
	agent := body{"type": "agent", "id": prover}
	proposal := func(at string, who body) body {
		return body{"revision": 0, "description": "Compare instruments", "stage": at, "assignee": who}
	}
	for name, c := range map[string]struct {
		method, path string
		in           body
		want         string // for a request naming a study stage
	}{
		"a Team on a study stage":          {"POST", "/api/cards", body{"question": "a", "assignee": team("grounding")}, "invalid team: this Team works only on proofs"},
		"a Team on the proof stage":        {"POST", "/api/cards", body{"question": "b", "assignee": team("proof")}, ""},
		"an agent on a study stage":        {"POST", "/api/cards", body{"question": "c", "assignee": agent, "scope": stage("grounding")}, "this agent works only on proofs"},
		"an agent on the proof stage":      {"POST", "/api/cards", body{"question": "d", "assignee": agent, "scope": stage("proof")}, ""},
		"an agent with no scope":           {"POST", "/api/cards", body{"question": "e", "assignee": agent}, "this agent works only on proofs"},
		"an Autoresearch's Team":           {"POST", "/api/autoresearch", body{"title": "f", "execution_mode": "create_card", "assignee": team("grounding")}, "invalid team: this Team works only on proofs"},
		"an Autoresearch's agent":          {"POST", "/api/autoresearch", body{"title": "g", "execution_mode": "create_card", "assignee": agent, "scope": stage("grounding")}, "this agent works only on proofs"},
		"an Autoresearch's run-only agent": {"POST", "/api/autoresearch", body{"title": "h", "execution_mode": "run_only", "assignee": agent, "scope": stage("grounding")}, "this agent works only on proofs"},
		"a proposal's Team":                {"PUT", "/api/study-proposals/" + uuid.NewString(), proposal("grounding", body{"type": "team", "pack_id": proofTeam}), "invalid team: this Team works only on proofs"},
		"a proposal's agent":               {"PUT", "/api/study-proposals/" + uuid.NewString(), proposal("grounding", body{"type": "agent", "agent_id": prover}), "this agent works only on proofs"},
		"a proposal on the proof stage":    {"PUT", "/api/study-proposals/" + uuid.NewString(), proposal("proof", body{"type": "team", "pack_id": proofTeam}), ""},
		"a drafted study's agent":          {"POST", "/api/study-drafts", body{"prompt": "i", "agent_id": prover}, "this agent works only on proofs"},
	} {
		var out body
		if code := s.call(t, c.method, c.path, tok, w.ID, c.in, &out); code != 400 || c.want != "" && out["error"] != c.want {
			t.Errorf("%s: %d %v", name, code, out)
		}
	}
	if n := s.count(t, `SELECT (SELECT count(*) FROM card) + (SELECT count(*) FROM autoresearch) + (SELECT count(*) FROM study_proposal)`); n != 0 {
		t.Fatalf("%d rows written", n)
	}

	// A running study's later stage.
	var study card
	if code := s.call(t, "POST", "/api/cards", tok, w.ID, body{"question": "j"}, &study); code != 201 {
		t.Fatalf("create: %d", code)
	}
	var out body
	if code := s.call(t, "PATCH", "/api/cards/"+study.ID+"/teams", tok, w.ID, body{"validation": proofTeam}, &out); code != 400 {
		t.Errorf("swap: %d %v", code, out)
	}

	if err := s.H.Store.InWorkspace(t.Context(), uuid.MustParse(w.ID), uuid.MustParse(s.userID(t, tok)), func(tx *store.Tx) error {
		return DraftingAgentUsable(t.Context(), tx, uuid.MustParse(w.ID), uuid.MustParse(prover))
	}); err == nil {
		t.Error("a proof agent drafts studies")
	}
}

func TestAgentsMayTakeTheProofStage(t *testing.T) {
	s := newServer(t)
	tok := s.signIn(t, "owner@proofs.test")
	w := s.workspace(t, tok, "lyk")
	var a struct{ ID, Stage string }
	if code := s.call(t, "POST", "/api/agents", tok, w.ID, map[string]any{"name": "P", "harness": "claude", "stage": "proof"}, &a); code != 201 || a.Stage != "proof" {
		t.Fatalf("create: %d %+v", code, a)
	}
	if code := s.call(t, "PATCH", "/api/agents/"+a.ID, tok, w.ID, map[string]any{"stage": "grounding"}, &a); code != 200 || a.Stage != "grounding" {
		t.Fatalf("to grounding: %d %+v", code, a)
	}
	if code := s.call(t, "PATCH", "/api/agents/"+a.ID, tok, w.ID, map[string]any{"stage": "proof"}, &a); code != 200 || a.Stage != "proof" {
		t.Fatalf("to proof: %d %+v", code, a)
	}
}

// A person may build a Proof Team: its form carries no auditor.
func TestAFormMakesAProofTeamWithoutAnAuditor(t *testing.T) {
	s := newServer(t)
	tok := s.signIn(t, "owner@proofs.test")
	w := s.workspace(t, tok, "lyk")
	lead, mem := s.newAgent(t, tok, w.ID, "lead", "claude"), s.newAgent(t, tok, w.ID, "mem", "claude")
	form := formFor(lead, "", mem)
	delete(form, "auditor")
	if code := s.call(t, "POST", "/api/teams", tok, w.ID, form, nil); code != 400 {
		t.Fatalf("a grounding Team without an auditor: %d", code)
	}
	form["stage"] = "proof"
	var made struct {
		ID     string
		Agents []struct{ Name string }
	}
	if code := s.call(t, "POST", "/api/teams", tok, w.ID, form, &made); code != 201 || len(made.Agents) != 2 {
		t.Fatalf("a proof Team: %d %+v", code, made)
	}
	// An installed older client reads manifest.auditor.agent.
	var detail struct {
		Manifest struct {
			Auditor *struct {
				Name  string
				Agent *struct{}
			}
		}
	}
	if code := s.call(t, "GET", "/api/teams/"+made.ID, tok, w.ID, nil, &detail); code != 200 || detail.Manifest.Auditor == nil || detail.Manifest.Auditor.Name != "" || detail.Manifest.Auditor.Agent == nil {
		t.Fatalf("detail: %d %+v", code, detail)
	}
}
