package service

import (
	"testing"

	"github.com/google/uuid"

	"lykeion/server/internal/store"
	"lykeion/server/pkg/agent"
	db "lykeion/server/pkg/db/generated"
)

// A daemon that doesn't know proofs takes no run of one, whatever its kind,
// and the run says what its owner has to do.
func TestOldDaemonNeverClaimsAProof(t *testing.T) {
	const update = "Update Lykeion on this machine"
	for _, kind := range []string{"role", "reply", "rerun"} {
		t.Run(kind, func(t *testing.T) {
			f := setup(t)
			ctx := t.Context()
			ref := f.runtime(t, f.Owner, "mine", "claude")
			var run uuid.UUID
			if err := f.T.Store.InWorkspace(ctx, f.WS, f.Owner, func(tx *store.Tx) error {
				c, err := tx.Q.CreateCard(ctx, db.CreateCardParams{BoardColumn: "grounding", WorkspaceID: f.WS, Number: 2, Title: "t", Question: "q", OwnerID: f.Owner, Kind: "proof"})
				if err != nil {
					return err
				}
				switch kind {
				case "role":
					r, e := f.T.Enqueue(ctx, tx, f.Owner, NewAgentRun{Card: c.ID, Column: "grounding", Round: 1, Role: "leader", Harness: "claude", Prompt: "p"})
					run, err = r.ID, e
				case "reply":
					r, e := tx.Q.InsertReplyAgentRun(ctx, db.InsertReplyAgentRunParams{WorkspaceID: f.WS, CardID: c.ID, BoardColumn: "grounding", Round: 1, Harness: "claude", PinnedRuntimeID: &ref.RuntimeID})
					run, err = r.ID, e
				case "rerun":
					r, e := f.T.EnqueueRerun(ctx, tx, f.Owner, c.ID, 1, false, false, false)
					run, err = r.ID, e
				}
				return err
			}); err != nil {
				t.Fatal(err)
			}
			waiting := func() string {
				t.Helper()
				var got *string
				if err := f.Env.Owner.QueryRow(ctx, `SELECT proof_run_waiting(workspace_id, id) FROM agent_run WHERE id = $1`, run).Scan(&got); err != nil {
					t.Fatal(err)
				}
				if got == nil {
					return ""
				}
				return *got
			}
			for _, sent := range []string{"", "proof-v0"} {
				got, err := f.T.Claim(ctx, f.Owner, []RuntimeRef{ref}, 1, ClaimOptions{LeanCheck: agent.LeanCheckProtocol, OutputAttestation: agent.OutputAttestationProtocol, Proofs: sent})
				if err != nil || len(got) != 0 {
					t.Fatalf("sent %q: %+v %v", sent, got, err)
				}
			}
			if _, err := f.T.Heartbeat(ctx, f.Owner, []RuntimeRef{ref}, nil); err != nil {
				t.Fatal(err)
			}
			if got := waiting(); got != update {
				t.Fatalf("waiting %q", got)
			}
			// A second, current machine of the owner can take what isn't pinned to the old one.
			current := f.runtime(t, f.Owner, "new", "claude")
			if _, err := f.T.Heartbeat(ctx, f.Owner, []RuntimeRef{current}, nil, RuntimeTelemetry{Proofs: true}); err != nil {
				t.Fatal(err)
			}
			if want := map[bool]string{true: update}[kind == "reply"]; waiting() != want {
				t.Fatalf("with a current machine: %q, want %q", waiting(), want)
			}
			// Updated, the daemon says so in its heartbeat and takes the run.
			if _, err := f.T.Heartbeat(ctx, f.Owner, []RuntimeRef{ref}, nil, RuntimeTelemetry{Proofs: true}); err != nil {
				t.Fatal(err)
			}
			if got := waiting(); got != "" {
				t.Fatalf("updated, still waiting %q", got)
			}
			var claimed uuid.UUID
			if err := f.T.Store.InWorkspace(ctx, f.WS, f.Owner, func(tx *store.Tx) error {
				r, err := tx.Q.ClaimAgentRun(ctx, db.ClaimAgentRunParams{RuntimeID: &ref.RuntimeID, WorkspaceID: f.WS, Proofs: true})
				claimed = r.ID
				return err
			}); err != nil || claimed != run {
				t.Fatalf("claimed %v, want %v: %v", claimed, run, err)
			}
		})
	}
	// A study's runs never wait for this.
	f := setup(t)
	f.enqueue(t, 1, "claude")
	f.runtime(t, f.Owner, "mine", "claude")
	var got *string
	if err := f.Env.Owner.QueryRow(t.Context(), `SELECT proof_run_waiting(workspace_id, id) FROM agent_run`).Scan(&got); err != nil || got != nil {
		t.Fatalf("a study's run: %v %v", got, err)
	}
}
