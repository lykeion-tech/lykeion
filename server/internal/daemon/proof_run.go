package daemon

import (
	"context"
	"errors"

	"lykeion/server/internal/records"
	"lykeion/server/internal/service"
	"lykeion/server/pkg/agent"
)

// leanSetupError is that this machine has no Lean to recheck with.
type leanSetupError struct{ error }

func (e leanSetupError) Unwrap() error { return e.error }

// recheckClaimed gives the verdict on a claimed proof, checked in door's
// sandbox. Running out of time and a proof that lean4lean can't read are
// verdicts of their own, never rejections; every other error is this machine's.
func (d *daemon) recheckClaimed(ctx context.Context, c service.ClaimedProofRecheck, door *Door, dir string, sink func(agent.Message) error) (*records.ProofRecheck, error) {
	pair, err := d.setUpProof(ctx, service.ClaimedProof{LeanVersion: c.LeanVersion, MathlibRevision: c.MathlibRevision, MathlibCommit: c.MathlibCommit}, dir, sink)
	if err != nil {
		return nil, leanSetupError{err}
	}
	// The hashes are of the texts checked here, so the server can tell them from others.
	out := &records.ProofRecheck{Verdict: "rejected", Used: []string{}, StatementSHA256: records.StatementSHA256(c.Statement), SolutionSHA256: records.StatementSHA256(c.Solution)}
	v, err := door.recheckProof(ctx, pair, c.Statement, c.Solution, c.Result)
	switch {
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case errors.Is(err, errLeanLiteral):
		out.Verdict = "unreplayable"
	case errors.Is(err, context.DeadlineExceeded):
		out.Verdict = "timeout"
	case err != nil:
		return nil, err
	default:
		out.Reason, out.Messages = v.Reason, v.Messages
		if v.Accepted {
			out.Verdict, out.Used = "accepted", v.Used
		}
	}
	return out, nil
}
