package pack

import (
	"slices"
	"strings"
	"testing"

	"lykeion/server/internal/board"
)

func TestShippedTeamsParseOnePerStage(t *testing.T) {
	var stages []string
	for _, name := range ShippedNames(Shipped()) {
		_, p, err := ReadShipped(Shipped(), name)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		stages = append(stages, p.Manifest.Stage)
	}
	slices.Sort(stages)
	want := slices.Sorted(slices.Values(board.TeamStages))
	if !slices.Equal(stages, want) {
		t.Fatalf("shipped stages = %v, want %v", stages, want)
	}
}

func TestProofTeamShips(t *testing.T) {
	_, p, err := ReadShipped(Shipped(), "Proof Team")
	if err != nil {
		t.Fatal(err)
	}
	m := p.Manifest
	var names []string
	byName := map[string]string{}
	for _, mem := range m.All() {
		names = append(names, mem.Name)
		byName[mem.Name] = strings.Join(strings.Fields(mem.Agent.Instructions), " ")
		if mem.Role == "" || mem.Agent.Models["claude"] == "" || mem.Agent.Models["codex"] == "" {
			t.Errorf("%s: role %q, models %v", mem.Name, mem.Role, mem.Agent.Models)
		}
	}
	if want := []string{"leader", "librarian", "formaliser", "prover"}; !slices.Equal(names, want) {
		t.Fatalf("members %v, want %v", names, want)
	}
	if m.Stage != board.Proof || m.Domain != "" {
		t.Fatalf("stage %q, domain %q", m.Stage, m.Domain)
	}
	if _, ok := m.MemberFor("auditor"); ok {
		t.Error("the Proof Team has an auditor")
	}
	for name, facts := range map[string][]string{
		"leader":     {"check_statement", "check_proof", "ask_member", "Recheck", "misleading statement is worse than none"},
		"librarian":  {"Mathlib source", "search_literature", "close theorem"},
		"formaliser": {"`Statement : Prop`", "doc comment", "Examples.lean", "check_statement", "`Type*`", "before the first declaration", "`import Mathlib`"},
		"prover":     {"theorem Lykeion.result : Statement", "theorem Lykeion.result : ¬ Statement", "trace_state", "doc comment", "check_proof", "Use Mathlib"},
	} {
		for _, f := range facts {
			if !strings.Contains(byName[name], f) {
				t.Errorf("%s is not told %q", name, f)
			}
		}
	}
}
