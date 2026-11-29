package flow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"lykeion/server/internal/records"
	"lykeion/server/internal/service"
	"lykeion/server/internal/store"
	db "lykeion/server/pkg/db/generated"
)

// Give the daemon's normal poll and launch a chance to start the member.
const delegationDispatchGrace = 5 * time.Second

// YieldDelegatingLeader lets a queued member proceed when the leader would
// otherwise hold its daemon slot while waiting. The role request holds the
// workspace, card and leader locks. Claim uses the same workspace lock.
func (e *Engine) YieldDelegatingLeader(ctx context.Context, tx *store.Tx, w service.Writer, leader, member db.AgentRun) (bool, error) {
	if member.Status != "queued" || e.now().Before(member.CreatedAt.Add(delegationDispatchGrace)) {
		return false, nil
	}
	c, err := openColumn(ctx, tx, w)
	if errors.Is(err, ErrMovedOn) || errors.Is(err, ErrDeclaredDone) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	recs, err := tx.Q.AgentRunRecords(ctx, db.AgentRunRecordsParams{WorkspaceID: tx.WS, AgentRunID: &leader.ID})
	if err != nil {
		return false, err
	}
	for _, rec := range recs {
		if rec.Kind != "delegation" || rec.SupersededAt != nil || rec.CardID != c.ID || rec.BoardColumn != c.BoardColumn || rec.Round != c.Round {
			continue
		}
		link := records.Body[service.DelegationLink](rec)
		if link.MemberRunID != member.ID || link.LeaderAttempt > leader.Attempt {
			continue
		}
		link.LeaderRunID, link.YieldedAttempt = leader.ID, leader.Attempt
		if err := writeDelegationWait(ctx, tx, c, leader.ID, link); err != nil {
			return false, err
		}
		if err := e.AgentRuns.CancelInTx(ctx, tx, uuid.Nil, leader); err != nil {
			return false, err
		}
		return true, nil
	}
	return false, nil
}

func writeDelegationWait(ctx context.Context, tx *store.Tx, c db.Card, run uuid.UUID, link service.DelegationLink) error {
	body, err := json.Marshal(link)
	if err != nil {
		return err
	}
	_, err = tx.Q.InsertRecord(ctx, db.InsertRecordParams{WorkspaceID: tx.WS, CardID: c.ID, BoardColumn: c.BoardColumn,
		Round: c.Round, Kind: service.DelegationWaitRecord, Role: "server", Body: body, AgentRunID: &run})
	return err
}

// pendingDelegation finds the live wait attached to the latest yielded leader.
func pendingDelegation(ctx context.Context, tx *store.Tx, c db.Card, runs []db.AgentRun) (db.AgentRun, db.Record, service.DelegationLink, error) {
	latest := currentLeadRuns(runs)
	if len(latest) == 0 || latest[0].Role != "leader" || latest[0].Status != "cancelled" {
		return db.AgentRun{}, db.Record{}, service.DelegationLink{}, nil
	}
	leader := latest[0]
	recs, err := tx.Q.CardKindRecords(ctx, db.CardKindRecordsParams{WorkspaceID: tx.WS, CardID: c.ID, Kind: service.DelegationWaitRecord})
	if err != nil {
		return leader, db.Record{}, service.DelegationLink{}, err
	}
	for _, rec := range recs {
		if rec.Role != "server" || rec.BoardColumn != c.BoardColumn || rec.Round != c.Round || rec.AgentRunID == nil || *rec.AgentRunID != leader.ID {
			continue
		}
		link := records.Body[service.DelegationLink](rec)
		if link.LeaderRunID == leader.ID && link.YieldedAttempt == leader.Attempt {
			return leader, rec, link, nil
		}
	}
	return leader, db.Record{}, service.DelegationLink{}, nil
}

// continueDelegation consumes the latest leader's wait after the exact member
// settles. Enqueuing another leader atomically supersedes the old wait.
func (e *Engine) continueDelegation(ctx context.Context, tx *store.Tx, c db.Card, runs []db.AgentRun) (bool, error) {
	leader, wait, link, err := pendingDelegation(ctx, tx, c, runs)
	if err != nil || wait.ID == uuid.Nil {
		return false, err
	}
	for _, member := range runs {
		if member.ID != link.MemberRunID {
			continue
		}
		if inFlight(member.Status) || accessInterrupted(member) {
			return true, nil
		}
		role, manifest, a, err := e.worker(ctx, tx, c)
		if err != nil || role != "leader" {
			return true, err
		}
		var note strings.Builder
		note.WriteString(c.HandoffNote)
		if leader.Assignment != "" && leader.Assignment != asked(c) && leader.Assignment != c.HandoffNote {
			fmt.Fprintf(&note, "\nContinue your prior assignment:\n%s\n", leader.Assignment)
		}
		fmt.Fprintf(&note, "\nResume this round after waiting for a Team member. Call member_result with ticket %s to retrieve its result before delegating again.", member.ID)
		for _, earlier := range runs {
			if earlier.ID != member.ID && IsMember(earlier.Role) && !inFlight(earlier.Status) && !accessInterrupted(earlier) {
				fmt.Fprintf(&note, "\nEarlier member work for this round can be retrieved with member_result on ticket %s.", earlier.ID)
			}
		}
		note.WriteString("\nUse list_outputs and read_output to recover saved work from this round.")
		prompt, comments, err := e.runPrompt(ctx, tx, c, role, note.String())
		if err != nil {
			return true, err
		}
		next, err := e.enqueueWithInput(ctx, tx, c, role, manifest, a, prompt, leader.Assignment)
		if err != nil {
			return true, err
		}
		if _, err := service.DeliverComments(ctx, tx, next, service.DeliveredNextRun, comments); err != nil {
			return true, err
		}
		link.ContinuationAttempt = next.Attempt + 1
		if err := writeDelegationWait(ctx, tx, c, next.ID, link); err != nil {
			return true, err
		}
		return true, transferDelegationEvidence(ctx, tx, c, leader, next, link)
	}
	return false, nil
}

// Preserve the yielded attempt's other exact delegations and the authority it
// inherited. A daemon retry with a different attempt cannot pass either check.
func transferDelegationEvidence(ctx context.Context, tx *store.Tx, c db.Card, leader, next db.AgentRun, waiting service.DelegationLink) error {
	recs, err := tx.Q.AgentRunRecords(ctx, db.AgentRunRecordsParams{WorkspaceID: tx.WS, AgentRunID: &leader.ID})
	if err != nil {
		return err
	}
	seen := map[uuid.UUID]bool{waiting.MemberRunID: true}
	if waiting.OriginalMemberRunID != nil {
		seen[*waiting.OriginalMemberRunID] = true
	}
	for _, rec := range recs {
		if rec.SupersededAt != nil || rec.CardID != c.ID || rec.BoardColumn != c.BoardColumn || rec.Round != c.Round {
			continue
		}
		link := records.Body[service.DelegationLink](rec)
		if link.MemberRunID == uuid.Nil || seen[link.MemberRunID] {
			continue
		}
		switch {
		case rec.Kind == "delegation" && link.LeaderAttempt == leader.Attempt:
			link.LeaderRunID, link.YieldedAttempt = leader.ID, leader.Attempt
		case rec.Kind == service.DelegationWaitRecord && rec.Role == "server" &&
			link.ContinuationAttempt == leader.Attempt && link.LeaderAttempt > 0 && link.LeaderAttempt == link.YieldedAttempt:
		default:
			continue
		}
		link.ContinuationAttempt = next.Attempt + 1
		if err := writeDelegationWait(ctx, tx, c, next.ID, link); err != nil {
			return err
		}
		seen[link.MemberRunID] = true
	}
	return nil
}
