package board

import (
	"slices"
	"testing"
)

func TestTheProofStageIsNoStudyStage(t *testing.T) {
	if slices.Contains(Stages, Proof) || StageIndex(Proof) >= 0 {
		t.Fatalf("%q is a study stage: %v", Proof, Stages)
	}
	if want := []string{Grounding, Hypotheses, Experimentation, Validation, Proof}; !slices.Equal(TeamStages, want) {
		t.Fatalf("Team stages %v, want %v", TeamStages, want)
	}
}

func TestWhoTakesAStudyAndWhoTakesAProof(t *testing.T) {
	for _, c := range []struct{ kind, worker, stage, want string }{
		{"study", "agent", Grounding, ""},
		{"study", "Team", Grounding, ""},
		{"study", "Team", "", ""}, // a Team built for a set of stages
		{"study", "agent", "", "this agent has no stage"},
		{"study", "agent", Proof, "this agent works only on proofs"},
		{"study", "Team", Proof, "this Team works only on proofs"},
		{"proof", "agent", Proof, ""},
		{"proof", "Team", Proof, ""},
		{"proof", "agent", "", "this agent has no stage"},
		{"proof", "agent", Validation, "this agent doesn't work on proofs"},
		{"proof", "Team", Validation, "this Team doesn't work on proofs"},
		{"proof", "Team", "", "this Team doesn't work on proofs"},
	} {
		got := ""
		if err := CheckWorker(c.kind, c.worker, c.stage); err != nil {
			got = err.Error()
		}
		if got != c.want {
			t.Errorf("%s, %s of stage %q: %q, want %q", c.kind, c.worker, c.stage, got, c.want)
		}
	}
	if err := CheckAgentStage(Proof, Proof, Proof); err == nil {
		t.Error("a proof agent takes a study over the proof stage")
	}
}
