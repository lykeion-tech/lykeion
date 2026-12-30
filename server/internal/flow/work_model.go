package flow

import db "lykeion/server/pkg/db/generated"

// followLead is the model of a run that takes its CLI from the study's lead,
// and whether only the study owner's machines may take it: the study's present
// work model when the lead ran under one, or else the CLI's default.
func followLead(c db.Card, lead db.AgentRun) (model string, own bool) {
	if lead.OwnMachine && c.WorkModel != "" {
		return c.WorkModel, true
	}
	return "", false
}
