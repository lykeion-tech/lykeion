package board

import (
	"slices"

	db "lykeion/server/pkg/db/generated"
)

// Item is an Inbox entry the caller delivers to the card's owner.
type Item struct {
	Kind, Text string
}

// Stop ends the study for reason; an ended study is never reopened.
func Stop(s *State, reason string) {
	s.Column, s.State, s.Ending, s.EndReason, s.Flag, s.BlockKind = Done, "stopped", "stopped", reason, "", ""
}

// Park holds the study where it stopped until someone redoes its column.
func Park(s *State) {
	s.State, s.BlockKind = "blocked", "parked"
}

// Reopenable says whether the owner can reopen the study: it finished, was
// not stopped or released, and is not a workflow run.
func Reopenable(c db.Card) bool {
	return c.State == Done && c.Ending == "" && c.Workflow == nil
}

// Redoable says whether the owner can redo the study's column: it is blocked
// by a score or a park, not by an agent's question awaiting a Decision.
func Redoable(c db.Card) bool {
	return c.State == "blocked" && c.Ending == "" && slices.Contains([]string{"", "low_score", "parked"}, c.BlockKind)
}
