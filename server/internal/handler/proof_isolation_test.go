package handler

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"lykeion/server/internal/analytics"
	"lykeion/server/internal/board"
	"lykeion/server/internal/github"
	"lykeion/server/internal/pack"
	"lykeion/server/internal/store"
	db "lykeion/server/pkg/db/generated"
)

// seedProof files a proof as the server will: a card of kind proof and its row.
func (s *server) seedProof(t *testing.T, tok, wsID, title string) card {
	t.Helper()
	ws, owner := uuid.MustParse(wsID), uuid.MustParse(s.userID(t, tok))
	var c db.Card
	err := s.H.Store.InWorkspace(t.Context(), ws, owner, func(tx *store.Tx) error {
		n, err := tx.Q.NextCardNumber(t.Context(), ws)
		if err != nil {
			return err
		}
		if c, err = tx.Q.CreateCard(t.Context(), db.CreateCardParams{WorkspaceID: ws, Number: n, Title: title, Question: title, OwnerID: owner,
			BoardColumn: board.Grounding, Round: 1, Kind: "proof"}); err != nil {
			return err
		}
		_, err = tx.Q.CreateProof(t.Context(), db.CreateProofParams{WorkspaceID: ws, CardID: c.ID, AskedIn: "words",
			LeanVersion: "leanprover/lean4:v4.37.1", MathlibRevision: "v4.37.1", MathlibCommit: "58f6e1abecd1dd1ec62c854c5c1d0aa266502bcf"})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if c.Kind != "proof" {
		t.Fatalf("kind %q", c.Kind)
	}
	return card{ID: c.ID.String(), Number: int(c.Number), Title: c.Title}
}

func TestProofsStayOutOfStudyLists(t *testing.T) {
	s := newServer(t)
	s.H.Shipped = pack.Shipped()
	s.H.Engine = nil // the runs below are the only ones
	s.H.GitHub = &github.Service{Store: s.H.Store, Config: github.Config{WebhookSecret: "sign"}}
	tok := s.signIn(t, "owner@proofs.test")
	w := s.workspace(t, tok, "lyk")
	other := s.workspace(t, tok, "other")

	// The same title is no duplicate, and both share the numbers.
	const title = "There are infinitely many primes"
	proof := s.seedProof(t, tok, w.ID, title)
	var study card
	if code := s.call(t, "POST", "/api/cards", tok, w.ID, map[string]any{"title": title, "question": title}, &study); code != 201 {
		t.Fatalf("create the study: %d", code)
	}
	if proof.Number != 1 || study.Number != 2 {
		t.Fatalf("numbers: proof %d, study %d", proof.Number, study.Number)
	}

	// Give both the same life, the proof's always newer, so a leak would show.
	var project struct{ ID string }
	if code := s.call(t, "POST", "/api/researches", tok, w.ID, map[string]any{"name": "Primes"}, &project); code != 201 {
		t.Fatalf("project: %d", code)
	}
	studyAgent, studyAgentName := s.labAgent(t, w.ID, "validation", "auditor")
	proofAgent, _ := s.labAgent(t, w.ID, "validation", "leader")
	doneAgent, _ := s.labAgent(t, w.ID, "grounding", "leader")
	for i, x := range []struct{ card, agent string }{{study.ID, studyAgent}, {proof.ID, proofAgent}} {
		at := time.Now().Add(time.Duration(i-10) * time.Minute)
		s.mustUpdate(t, `UPDATE card SET research_id = $2, start_date = '2026-12-01' WHERE id = $1`, x.card, project.ID)
		s.mustUpdate(t, `WITH run AS (INSERT INTO agent_run (workspace_id, card_id, responsible_user_id, board_column, round, role, harness, prompt, status, agent_id, attempt, created_at, dispatched_at, started_at, first_started_at)
			VALUES ($1, $2, $3, 'grounding', 1, 'leader', 'claude', 'p', 'running', $4, 1, $5, $5, $5, $5) RETURNING id)
			INSERT INTO agent_run_usage (workspace_id, agent_run_id, attempt, model, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, cost_usd)
			SELECT $1, id, 1, 'm', 10, 0, 0, 0, 0 FROM run`, w.ID, x.card, s.userID(t, tok), x.agent, at)
		s.mustUpdate(t, `INSERT INTO event (workspace_id, card_id, type, actor_type, payload) SELECT workspace_id, card_id, 'agent_run.started', 'system', jsonb_build_object('agent_run_id', id, 'attempt', 1)
			FROM agent_run WHERE card_id = $1`, x.card)
		s.mustUpdate(t, `INSERT INTO inbox_item (workspace_id, card_id, user_id, kind, text, options, question_set, raised_by, decision_kind, expires_at, created_at)
			VALUES ($1, $2, $3, 'agent_decision', 'Scope', '[]', '{"questions":[{"id":"q","prompt":"P","help_text":null,"required":true,"mode":"text","options":[],"allow_other":false}]}', 'agent', 'scope', now() + interval '1 day', $4)`,
			w.ID, x.card, s.userID(t, tok), at.Add(20*time.Second))
	}
	// An agent whose only finished run was a proof's.
	s.mustUpdate(t, `INSERT INTO agent_run (workspace_id, card_id, responsible_user_id, board_column, round, role, harness, prompt, status, agent_id, started_at, completed_at)
		VALUES ($1, $2, $3, 'grounding', 1, 'worker', 'claude', 'p', 'completed', $4, now(), now())`, w.ID, proof.ID, s.userID(t, tok), doneAgent)

	only := func(where string, ids ...string) {
		t.Helper()
		if len(ids) != 1 || ids[0] != study.ID {
			t.Errorf("%s: %v, want only the study %s (the proof is %s)", where, ids, study.ID, proof.ID)
		}
	}
	idsOf := func(cards []card) (ids []string) {
		for _, c := range cards {
			ids = append(ids, c.ID)
		}
		return ids
	}
	get := func(path string, out any) {
		t.Helper()
		if code := s.call(t, "GET", path, tok, w.ID, nil, out); code != 200 {
			t.Fatalf("%s: %d", path, code)
		}
	}
	var cards, mobile []card
	get("/api/cards", &cards)
	only("cards", idsOf(cards)...)
	get("/api/mobile/studies", &mobile)
	only("mobile studies", idsOf(mobile)...)
	var research struct{ Studies []card }
	get("/api/researches/"+project.ID, &research)
	only("project", idsOf(research.Studies)...)

	for _, scope := range []string{"all", project.ID} {
		var got analytics.Response
		get("/api/analytics?range=1d&scope="+scope, &got)
		if got.Summary.Studies != 1 || got.Unassigned.Attempts != 1 || got.Unassigned.InputTokens != 10 || len(got.Agents) != 1 {
			t.Errorf("analytics %s: %d studies, unassigned %+v, %d agents", scope, got.Summary.Studies, got.Unassigned, len(got.Agents))
		}
	}

	chart := s.chart(t, tok, w.ID)
	if _, a, ok := chart.find(studyAgent); !ok || a.Status != "needs_you" || len(a.Studies) != 1 || a.Studies[0].ID != study.ID {
		t.Errorf("the study's agent: %+v", a)
	}
	for _, id := range []string{proofAgent, doneAgent} {
		if _, a, ok := chart.find(id); !ok || a.Status != "idle" || len(a.Studies) != 0 || a.Since != nil {
			t.Errorf("a proof's agent: %+v", a)
		}
	}
	if chart.Ticker == nil || chart.Ticker.Text != studyAgentName+" is waiting for your answer on “"+title+"”" {
		t.Errorf("ticker: %+v", chart.Ticker)
	}
	if len(chart.People) != 1 || chart.People[0].OpenDecisions != 1 {
		t.Errorf("people: %+v", chart.People)
	}
	// Decisions itself keeps both.
	var open struct{ Open int }
	get("/api/decisions/count", &open)
	if open.Open != 2 {
		t.Errorf("open decisions: %d, want 2", open.Open)
	}

	var runs struct{ Items []store.StudyRunRow }
	get("/api/study-runs", &runs)
	var runCards []string
	for _, r := range runs.Items {
		runCards = append(runCards, r.CardID.String())
	}
	only("run history", runCards...)

	g := githubWebhooks{s}
	g.connect(t, w.ID)
	g.post(t, "pull_request", uuid.NewString(), map[string]any{"action": "opened", "installation": map[string]int{"id": 42},
		"repository": map[string]any{"name": "Repo", "owner": map[string]string{"login": "Org"}},
		"pull_request": map[string]any{"number": 1, "title": "LYK-1 and LYK-2", "state": "open", "html_url": "https://github.com/org/repo/pull/1",
			"head": map[string]string{"ref": "branch", "sha": "abc"}, "created_at": "2026-11-01T00:00:00Z", "updated_at": "2026-11-02T00:00:00Z"}}, true, 200)
	g.count(t, 1, `SELECT count(*) FROM github_pr_link WHERE workspace_id = $1`, w.ID)
	g.count(t, 1, `SELECT count(*) FROM github_pr_link WHERE card_id = $1`, study.ID)

	s.mustUpdate(t, `UPDATE card SET origin = 'autoresearch:x' WHERE id = $1`, proof.ID)
	wsID, proofID := uuid.MustParse(w.ID), uuid.MustParse(proof.ID)
	if err := s.H.Store.InWorkspace(t.Context(), wsID, uuid.Nil, func(tx *store.Tx) error {
		if _, err := tx.Q.ActiveOriginDuplicate(t.Context(), db.ActiveOriginDuplicateParams{WorkspaceID: wsID, Origin: "autoresearch:x", Title: title}); !errors.Is(err, pgx.ErrNoRows) {
			t.Errorf("origin duplicate: %v", err)
		}
		if _, err := tx.Q.LastOriginCard(t.Context(), db.LastOriginCardParams{WorkspaceID: wsID, Origin: "autoresearch:x"}); !errors.Is(err, pgx.ErrNoRows) {
			t.Errorf("last origin card: %v", err)
		}
		starts, err := tx.StudyStartDates(t.Context())
		if _, leaked := starts[proofID]; leaked || len(starts) != 1 {
			t.Errorf("start dates: %v", starts)
		}
		if err != nil {
			return err
		}
		_, err = tx.Q.GetProof(t.Context(), db.GetProofParams{WorkspaceID: wsID, CardID: proofID})
		return err
	}); err != nil {
		t.Fatal(err)
	}

	// A study can't be stopped as a duplicate of a proof.
	if code := s.call(t, "POST", "/api/cards/"+study.ID+"/stop", tok, w.ID, map[string]any{"duplicate_of": proof.Number}, nil); code != 400 {
		t.Errorf("duplicate of a proof: %d", code)
	}

	// Row-level security, not the query's own workspace filter, hides the proof.
	if err := s.H.Store.InWorkspace(t.Context(), uuid.MustParse(other.ID), uuid.Nil, func(tx *store.Tx) error {
		if p, err := tx.Q.GetProof(t.Context(), db.GetProofParams{WorkspaceID: wsID, CardID: proofID}); !errors.Is(err, pgx.ErrNoRows) {
			t.Errorf("another workspace read %+v (%v)", p, err)
		}
		if c, err := tx.Q.GetCard(t.Context(), db.GetCardParams{WorkspaceID: wsID, ID: proofID}); !errors.Is(err, pgx.ErrNoRows) {
			t.Errorf("another workspace read card %+v (%v)", c, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
