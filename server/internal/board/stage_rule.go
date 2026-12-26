package board

import (
	"errors"
	"strings"
)

// CheckWorker refuses a "Team" or "agent" that can't take a card of kind: the
// proof stage works only proofs, every other stage only studies. An agent with
// no stage takes neither; a Team with none is built for a set of study stages.
func CheckWorker(kind, worker, stage string) error {
	switch {
	case worker == "agent" && stage == "":
		return errors.New("this agent has no stage")
	case kind != "proof" && stage == Proof:
		return errors.New("this " + worker + " works only on proofs")
	case kind == "proof" && stage != Proof:
		return errors.New("this " + worker + " doesn't work on proofs")
	}
	return nil
}

// CheckAgentStage refuses an agent that takes no study, or a study's scope
// beyond its stage.
func CheckAgentStage(stage, from, to string) error {
	if err := CheckWorker("study", "agent", stage); err != nil {
		return err
	}
	if from != stage || to != stage {
		return errors.New("this agent works only on " + strings.ToUpper(stage[:1]) + stage[1:])
	}
	return nil
}
