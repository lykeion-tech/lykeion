package service

import (
	"regexp"
	"slices"

	"github.com/google/uuid"
)

// Writer is the role writing a record.
type Writer struct {
	Card, AgentRun uuid.UUID
	Column, Role   string
	Round          int32
}

// ServerKinds are the record kinds only the server writes: no role command
// stores one, except the auditor's own `audit`.
var ServerKinds = []string{"delegation", DelegationWaitRecord, "self_step", "summary", "audit", "score", "outcome", "call", "tools", "run", "output", "rerun_output", "python_version", "review", "server_checks", "hand_in", "declined", "comment_delivery", "rerun", "objection", "validation_status", "route_back", "observation", "proof_check", "proof_approval", "proof_recheck"}

// DelegationWaitRecord links a yielded leader or its continuation to the original delegation.
const DelegationWaitRecord = "delegation_wait"

type DelegationLink struct {
	OriginalMemberRunID *uuid.UUID `json:"original_member_run_id,omitempty"`
	MemberRunID         uuid.UUID  `json:"agent_run_id"`
	LeaderRunID         uuid.UUID  `json:"leader_run_id,omitempty"`
	LeaderAttempt       int32      `json:"leader_attempt"`
	YieldedAttempt      int32      `json:"yielded_attempt,omitempty"`
	ContinuationAttempt int32      `json:"continuation_attempt,omitempty"`
}

// FreeKinds are the agent-written kinds that need no citation; every other
// agent-written kind is a fact kind.
var FreeKinds = []string{"prediction", "explanation", "plan", "limitation"}

var kindName = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)

// MayWrite says whether a run in role may store a record of kind through
// the records route: the auditor writes only its audit, every other role any
// well-formed kind but the server's.
func MayWrite(role, kind string) error {
	switch {
	case !kindName.MatchString(kind):
		return Invalid("a record kind is a lowercase name of at most 32 letters, digits and underscores")
	case role == "auditor":
		if kind != "audit" {
			return Invalid("the auditor writes only audit records")
		}
	case slices.Contains(ServerKinds, kind):
		return Invalid(kind + " records are written by the server")
	}
	return nil
}

// Invalid is a record rejected for its content; the API answers 400.
type Invalid string

func (e Invalid) Error() string { return string(e) }
