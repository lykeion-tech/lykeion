//go:build unix

package e2e

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"

	"lykeion/server/internal/board"
	"lykeion/server/internal/records"
	"lykeion/server/internal/storage"
	"lykeion/server/internal/store"
	db "lykeion/server/pkg/db/generated"
)

// The hero demo stages one synthetic study through every column. Nothing here
// runs an agent: each beat writes what a finished stage leaves behind and
// emits the events the server emits, so the real dashboard renders it live.

type demoFixture struct {
	WorkspaceID uuid.UUID `json:"workspace_id"`
	StudyID     uuid.UUID `json:"study_id"`
	OwnerID     uuid.UUID `json:"owner_id"`
	AgentID     uuid.UUID `json:"agent_id"`
	RuntimeID   uuid.UUID `json:"runtime_id"`
	// Studies are the board's demo studies in demoStudies order; the first is StudyID.
	Studies []uuid.UUID `json:"studies"`
}

type demoStage struct {
	Column   string
	Working  string // what the agent says as it starts
	Answer   string // the stage's visible result, as markdown
	FileName string
	File     string
}

const demoQuestion = "Estimate how much cooler pedestrian-level air is on tree-shaded streets than on comparable unshaded ones. DEMO study: synthetic data only, no external sources."

func demoStages() []demoStage {
	return []demoStage{
		{Column: board.Grounding,
			Working:  "Mapping what would settle the question before looking at any data.",
			Answer:   "## Evidence map: street shade and temperature\n\n**Aim.** Compare air temperature at pedestrian height on tree-shaded and unshaded blocks under the same weather.\n\n| Evidence question | What to measure | What it can establish |\n| --- | --- | --- |\n| Does shade change air temperature? | Paired sensors at 1.5 m, same shielding | The shade difference at street level |\n| Is it more than surface heat? | Pavement surface temperature at the same pairs | Air vs. surface cooling |\n| Does it hold across conditions? | Repeat over days and times | Whether the effect is stable |\n\nDEMO study: no external sources were searched, by design.",
			FileName: "evidence-map.md",
			File:     "# Evidence map (DEMO)\n\nPaired shaded/unshaded street sensors at 1.5 m; synthetic study, no external sources.\n"},
		{Column: board.Hypotheses,
			Working:  "Turning the evidence map into a testable prediction and one rival.",
			Answer:   "## Hypotheses\n\n**H1.** At noon, tree-shaded blocks are **2–4 °C cooler** at pedestrian height than matched unshaded blocks.\n\n**Rival.** The difference comes from wind exposure, not shade; it should vanish when wind speed is matched.\n\n**Measure.** Mean paired difference in air temperature (°C), shaded minus unshaded, 11:00–14:00.",
			FileName: "hypotheses.md",
			File:     "# Hypotheses (DEMO)\n\nH1: shaded blocks 2-4 C cooler at noon.\nRival: wind exposure explains the gap.\n"},
		{Column: board.Experimentation,
			Working:  "Running the comparison on 42 synthetic paired readings.",
			Answer:   "## Results\n\n42 paired noon readings (synthetic), wind speed matched within 0.5 m/s.\n\n| Measure | Value |\n| --- | --- |\n| Mean difference (shaded − unshaded) | **−2.8 °C** |\n| 95% interval | −3.3 to −2.3 °C |\n| Pairs with shaded cooler | 39 of 42 |\n\nThe gap holds after matching wind speed, which the rival explanation does not predict.",
			FileName: "paired-readings.csv",
			File:     "pair,shaded_c,unshaded_c,wind_ms\n1,29.1,31.8,1.2\n2,28.7,31.6,1.4\n3,30.2,32.9,0.9\n"},
		{Column: board.Validation,
			Working:  "Checking the estimate against a held-out block before calling it.",
			Answer:   "## Validation\n\nOn a held-out block of 12 pairs the difference is **−2.6 °C** (interval −3.4 to −1.8 °C), inside H1's predicted range.\n\n**Verdict.** H1 is supported for this synthetic dataset; the rival is not.\n\nReport ready for the study's owner.",
			FileName: "validation-summary.md",
			File:     "# Validation (DEMO)\n\nHeld-out block: -2.6 C (-3.4 to -1.8). H1 supported on synthetic data.\n"},
	}
}

// demoStudy is one study on the demo board and the stages it works through
// on camera. Only the hero study starts idle; the others are already working
// in their first stage when the video starts.
type demoStudy struct {
	Title, Question string
	Stages          []demoStage
}

func demoStudies() []demoStudy {
	return []demoStudy{
		{"How does tree shade change street temperatures?", demoQuestion, demoStages()},
		{"Which controls matter in urban air quality comparisons?", "Sketch a DEMO evidence map for roadside versus background particulate comparisons.", []demoStage{
			{Column: board.Grounding, Working: "Listing what a fair roadside comparison has to hold fixed.",
				Answer: "## Evidence map\n\nHold fixed: distance to the kerb, sampling height, hour and wind direction. DEMO study: no external sources."},
			{Column: board.Hypotheses, Working: "Framing the comparison as a prediction."}}},
		{"Does reflective paving cool nearby sidewalks?", "Propose a testable DEMO hypothesis and one competing explanation for a field study.", []demoStage{
			{Column: board.Hypotheses, Working: "Weighing albedo against shading as the cause.",
				Answer: "## Hypotheses\n\n**H1.** Reflective paving lowers sidewalk surface temperature by 4–7 °C at 14:00.\n\n**Rival.** Nearby shade, not the coating, explains the drop."},
			{Column: board.Experimentation, Working: "Running the paired comparison on synthetic readings."}}},
		{"How sensitive is trail erosion to rainfall intensity?", "Run a DEMO dose-response comparison on synthetic rainfall and soil-loss data.", []demoStage{
			{Column: board.Experimentation, Working: "Fitting soil loss against rainfall intensity.",
				Answer: "## Results\n\nSoil loss rises about 1.6× per doubling of intensity on the synthetic plots."},
			{Column: board.Validation, Working: "Checking the slope on plots the fit never saw."}}},
		{"Does a cooling estimate survive a held-out block?", "Re-check a DEMO cooling estimate on data the first analysis never saw.", []demoStage{
			{Column: board.Validation, Working: "Re-running the estimate on the held-out block.",
				Answer: "## Validation\n\nThe held-out block reproduces the estimate within its interval. Verdict: it holds."}}},
	}
}

// demoBeat starts or finishes one stage of one study.
type demoBeat struct {
	Study, Stage int
	Finish       bool
}

// demoBeats are the steps the recorder plays, in order: the board stays busy
// while the hero study (study 0) goes from Grounding to done.
func demoBeats() []demoBeat {
	return []demoBeat{
		{0, 0, false}, {2, 0, true}, {2, 1, false}, {4, 0, true},
		{0, 0, true}, {0, 1, false}, {1, 0, true}, {1, 1, false},
		{3, 0, true}, {3, 1, false}, {0, 1, true}, {0, 2, false},
		{0, 2, true}, {0, 3, false}, {0, 3, true},
	}
}

func seedDemoLab(ctx context.Context, st *store.Store) (demoFixture, error) {
	f := demoFixture{WorkspaceID: uuid.New()}
	u, err := st.Global().UpsertUserByEmail(ctx, labEmail)
	if err != nil {
		return f, err
	}
	f.OwnerID = u.ID
	err = st.InWorkspace(ctx, f.WorkspaceID, u.ID, func(tx *store.Tx) error {
		ws := f.WorkspaceID
		if _, err := tx.Q.CreateWorkspace(ctx, db.CreateWorkspaceParams{ID: ws, Slug: "urban-climate-" + ws.String()[:8], Name: "Urban Climate Lab"}); err != nil {
			return err
		}
		if err := tx.Q.AddMember(ctx, db.AddMemberParams{WorkspaceID: ws, UserID: u.ID, Role: "owner"}); err != nil {
			return err
		}
		agent, err := tx.Q.CreateAgent(ctx, db.CreateAgentParams{WorkspaceID: ws, Name: "Urban Climate Analyst",
			Description: "Runs a study through every stage.", Harness: "claude", Visibility: "workspace", OwnerID: u.ID, ConversationStarters: []byte("[]")})
		if err != nil {
			return err
		}
		f.AgentID = agent.ID
		rt, err := tx.Q.UpsertRuntime(ctx, db.UpsertRuntimeParams{WorkspaceID: ws, OwnerID: u.ID, DaemonID: "demo", Harness: "claude", DeviceName: "Lab Mac", CliVersion: "2.1.69"})
		if err != nil {
			return err
		}
		f.RuntimeID = rt.ID
		card := func(title, question, column string) (db.Card, error) {
			if _, err := tx.Q.LockWorkspaceExecution(ctx, ws); err != nil {
				return db.Card{}, err
			}
			n, err := tx.Q.NextCardNumber(ctx, ws)
			if err != nil {
				return db.Card{}, err
			}
			kind := "agent"
			c, err := tx.Q.CreateCard(ctx, db.CreateCardParams{WorkspaceID: ws, Number: n, OwnerID: u.ID, Title: title, Question: question,
				BoardColumn: column, Round: 1, AssigneeType: &kind, AssigneeID: &agent.ID})
			if err != nil {
				return c, err
			}
			return c, tx.Emit(ctx, "card.created", &c.ID, store.User(u.ID), map[string]any{"number": c.Number, "title": c.Title})
		}
		// Supporting studies first, so the hero study sits on top of Grounding.
		studies := demoStudies()
		ids := make([]uuid.UUID, len(studies))
		for i := len(studies) - 1; i >= 1; i-- {
			d := studies[i]
			c, err := card(d.Title, d.Question, d.Stages[0].Column)
			if err != nil {
				return err
			}
			ids[i] = c.ID
			if err := demoStart(ctx, tx, f, c, d.Stages[0]); err != nil {
				return err
			}
		}
		c, err := card(studies[0].Title, studies[0].Question, board.Grounding)
		ids[0] = c.ID
		f.Studies = ids
		f.StudyID = c.ID
		return err
	})
	return f, err
}

// demoStep plays one beat of demoBeats in its own transaction.
func demoStep(ctx context.Context, st *store.Store, blobs storage.Local, f demoFixture, beat int) error {
	beats := demoBeats()
	if beat < 0 || beat >= len(beats) {
		return fmt.Errorf("no beat %d: the demo has %d", beat, len(beats))
	}
	bt := beats[beat]
	d := demoStudies()[bt.Study]
	s := d.Stages[bt.Stage]
	return st.InWorkspace(ctx, f.WorkspaceID, f.OwnerID, func(tx *store.Tx) error {
		c, err := tx.Q.GetCard(ctx, db.GetCardParams{WorkspaceID: f.WorkspaceID, ID: f.Studies[bt.Study]})
		if err != nil {
			return err
		}
		if !bt.Finish {
			return demoStart(ctx, tx, f, c, s)
		}
		last := bt.Stage == len(d.Stages)-1 && s.Column == board.Validation
		return demoFinish(ctx, tx, blobs, f, c, s, last)
	})
}

func demoStart(ctx context.Context, tx *store.Tx, f demoFixture, c db.Card, s demoStage) error {
	ws := f.WorkspaceID
	b := board.FromCard(c)
	b.Column, b.State, b.Round = s.Column, board.Working, 1
	if err := tx.Q.SaveCardBoard(ctx, b.Params(c.ID, ws)); err != nil {
		return err
	}
	if c.State != board.Working {
		if err := tx.Emit(ctx, "card.started", &c.ID, store.User(f.OwnerID), map[string]any{"column": s.Column}); err != nil {
			return err
		}
	} else if err := tx.Emit(ctx, "card.steered", &c.ID, store.User(f.OwnerID), map[string]any{"column": s.Column, "state": board.Working}); err != nil {
		return err
	}
	if _, err := tx.Q.LockWorkspaceExecution(ctx, ws); err != nil {
		return err
	}
	run, err := tx.Q.EnqueueAgentRun(ctx, db.EnqueueAgentRunParams{WorkspaceID: ws, CardID: &c.ID, ResponsibleUserID: f.OwnerID,
		BoardColumn: s.Column, Round: 1, Role: "agent", Harness: "claude", Prompt: "DEMO", MaxAttempts: 1, AgentID: &f.AgentID})
	if err != nil {
		return err
	}
	if _, err := tx.Q.ClaimAgentRun(ctx, db.ClaimAgentRunParams{WorkspaceID: ws, RuntimeID: &f.RuntimeID}); err != nil {
		return err
	}
	if _, err := tx.Q.StartAgentRun(ctx, db.StartAgentRunParams{WorkspaceID: ws, ID: run.ID, RuntimeID: &f.RuntimeID}); err != nil {
		return err
	}
	if run, err = tx.Q.GetAgentRun(ctx, db.GetAgentRunParams{WorkspaceID: ws, ID: run.ID}); err != nil {
		return err
	}
	if err := demoMessage(ctx, tx, ws, run.ID, 1, s.Working); err != nil {
		return err
	}
	return tx.Emit(ctx, "agent_run.started", &c.ID, store.System, demoRunEvent(run))
}

func demoFinish(ctx context.Context, tx *store.Tx, blobs storage.Local, f demoFixture, c db.Card, s demoStage, last bool) error {
	ws := f.WorkspaceID
	runs, err := tx.Q.CardAgentRuns(ctx, db.CardAgentRunsParams{WorkspaceID: ws, CardID: &c.ID})
	if err != nil {
		return err
	}
	var runID uuid.UUID
	for _, r := range runs {
		if r.BoardColumn == s.Column && r.Status == "running" {
			runID = r.ID
		}
	}
	if runID == uuid.Nil {
		return fmt.Errorf("%s has no running stage run to finish", s.Column)
	}
	// A Claude run's answer reaches its run card as the final-output status.
	final, err := json.Marshal(map[string]string{"text": s.Answer})
	if err != nil {
		return err
	}
	if err := tx.Q.InsertAgentRunMessage(ctx, db.InsertAgentRunMessageParams{WorkspaceID: ws, AgentRunID: runID, Attempt: 1, Seq: 2,
		Type: "status", Tool: "lykeion.final_output", Content: final}); err != nil {
		return err
	}
	if s.FileName == "" {
		return demoSettle(ctx, tx, c, s, runID, last)
	}
	key := ws.String() + "/outputs/" + uuid.NewString()
	if err := blobs.Put(ctx, key, bytes.NewReader([]byte(s.File)), int64(len(s.File))); err != nil {
		return err
	}
	sum := sha256.Sum256([]byte(s.File))
	typ := "text/markdown"
	if len(s.FileName) > 4 && s.FileName[len(s.FileName)-4:] == ".csv" {
		typ = "text/csv"
	}
	body, err := json.Marshal(map[string]any{"name": s.FileName, "size_bytes": len(s.File), "sha256": hex.EncodeToString(sum[:]),
		"content_type": typ, "at": time.Now().UTC().Format(time.RFC3339), "agent_run_id": runID})
	if err != nil {
		return err
	}
	k, err := records.NextOutputKey(ctx, tx, c.ID)
	if err != nil {
		return err
	}
	actor := store.Actor{Type: "role", ID: runID}
	if err := tx.Emit(ctx, "blob.created", &c.ID, actor, map[string]any{"blob_key": key, "sha256": hex.EncodeToString(sum[:]), "size": len(s.File)}); err != nil {
		return err
	}
	rec, err := tx.Q.InsertRecord(ctx, db.InsertRecordParams{WorkspaceID: ws, CardID: c.ID, BoardColumn: s.Column, Round: 1,
		Kind: "output", Role: "agent", Key: k, Body: body, BlobKey: key, AgentRunID: &runID})
	if err != nil {
		return err
	}
	if err := tx.Emit(ctx, "record.created", &c.ID, actor, map[string]any{"record_id": rec.ID, "kind": "output", "key": k, "role": "agent"}); err != nil {
		return err
	}
	return demoSettle(ctx, tx, c, s, runID, last)
}

// demoSettle completes a stage's run and, after its last stage, the study.
func demoSettle(ctx context.Context, tx *store.Tx, c db.Card, s demoStage, runID uuid.UUID, last bool) error {
	ws := c.WorkspaceID
	if err := tx.Q.FinishAgentRun(ctx, db.FinishAgentRunParams{WorkspaceID: ws, ID: runID, Status: "completed", CostUsd: 0.42, SessionID: "demo"}); err != nil {
		return err
	}
	if err := tx.Emit(ctx, "agent_run.completed", &c.ID, store.System, map[string]any{"agent_run_id": runID, "role": "agent", "column": s.Column, "round": 1, "status": "completed"}); err != nil {
		return err
	}
	if !last {
		return nil
	}
	b := board.FromCard(c)
	b.State = "done"
	if err := tx.Q.SaveCardBoard(ctx, b.Params(c.ID, ws)); err != nil {
		return err
	}
	return tx.Emit(ctx, "card.steered", &c.ID, store.System, map[string]any{"column": s.Column, "state": "done"})
}

func demoMessage(ctx context.Context, tx *store.Tx, ws, run uuid.UUID, seq int32, text string) error {
	body, err := json.Marshal(text)
	if err != nil {
		return err
	}
	return tx.Q.InsertAgentRunMessage(ctx, db.InsertAgentRunMessageParams{WorkspaceID: ws, AgentRunID: run, Attempt: 1, Seq: seq, Type: "text", Content: body})
}

func demoRunEvent(r db.AgentRun) map[string]any {
	return map[string]any{"agent_run_id": r.ID, "role": r.Role, "column": r.BoardColumn, "round": r.Round, "status": r.Status, "attempt": r.Attempt}
}
