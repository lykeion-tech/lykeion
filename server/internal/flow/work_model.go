package flow

import (
	"context"
	"slices"

	"lykeion/server/internal/store"
	db "lykeion/server/pkg/db/generated"
)

// followLead is the model of a run that takes its CLI from the study's lead,
// and whether only the study owner's machines may take it: the study's present
// work model when the lead ran under one, or else the CLI's default.
func followLead(c db.Card, lead db.AgentRun) (model string, own bool) {
	if lead.OwnMachine && c.WorkModel != "" {
		return c.WorkModel, true
	}
	return "", false
}

// ApplyWorkModel moves the study's queued runs to c's work model, or back to
// their agents' own CLI and model once it has none. The auditor never moves.
// The caller holds the card lock.
func (e *Engine) ApplyWorkModel(ctx context.Context, tx *store.Tx, c db.Card) error {
	runs, err := tx.Q.QueuedStudyRuns(ctx, db.QueuedStudyRunsParams{WorkspaceID: tx.WS, CardID: c.ID})
	if err != nil {
		return err
	}
	for _, r := range runs {
		if r.Role == "auditor" || c.WorkModel == "" && !r.OwnMachine {
			continue
		}
		harness, model, own := r.Harness, r.RequestedModel, r.OwnMachine
		switch {
		case r.Kind == "rerun":
			own = c.WorkModel != "" // it runs no model
		case r.Role == "objector" || r.Kind != "role":
			lead := r
			if !r.OwnMachine && r.Harness == "opencode" {
				// Clearing an earlier work model took the run's mark: its lead, for
				// a pinned run the one that ran on that machine, still has it.
				ran, err := tx.Q.StudyLeadCandidates(ctx, db.StudyLeadCandidatesParams{WorkspaceID: tx.WS, CardID: c.ID})
				if err != nil {
					return err
				}
				if i := slices.IndexFunc(ran, func(x db.AgentRun) bool {
					return leads(x.Role) && (r.PinnedRuntimeID == nil || *x.RuntimeID == *r.PinnedRuntimeID)
				}); i >= 0 {
					lead = ran[i]
				}
			}
			model, own = followLead(c, lead)
		default:
			at := c
			at.BoardColumn = r.BoardColumn // the study may have moved on
			m, a, err := e.runAgent(ctx, tx, at, r.Role)
			if err != nil {
				return err
			}
			if harness, model, own, err = e.runCLI(ctx, tx, at, r.Role, m, a); err != nil {
				return err
			}
		}
		if harness == r.Harness && model == r.RequestedModel && own == r.OwnMachine {
			continue
		}
		if _, err := e.AgentRuns.Retarget(ctx, tx, r.ID, harness, model, own); err != nil {
			return err
		}
	}
	return nil
}
