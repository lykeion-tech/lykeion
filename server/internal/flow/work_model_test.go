package flow

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"

	"lykeion/server/internal/board"
	"lykeion/server/internal/pack"
	"lykeion/server/internal/service"
	"lykeion/server/internal/storage"
	"lykeion/server/internal/store"
	"lykeion/server/internal/team"
	"lykeion/server/pkg/agent"
	db "lykeion/server/pkg/db/generated"
)

const openModel = "openrouter/deepseek/deepseek-v4.1-flash"

func (l *lab) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := l.env.Owner.Exec(t.Context(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

// setWork gives the study a work model, or none when empty.
func (l *lab) setWork(t *testing.T, card uuid.UUID, model string) {
	t.Helper()
	l.exec(t, `UPDATE card SET work_model = $2 WHERE id = $1`, card, model)
}

func wantRun(t *testing.T, r db.AgentRun, harness, model string, own bool) {
	t.Helper()
	if r.Harness != harness || r.RequestedModel != model || r.OwnMachine != own {
		t.Errorf("%s runs on %q %q, own machine %v; want %q %q %v", r.Role, r.Harness, r.RequestedModel, r.OwnMachine, harness, model, own)
	}
}

// builtInRuns is a Grounding study of the built-in Team, bound to a Codex
// machine, under a work model: the runs of its leader, a member and the auditor.
func (l *lab) builtInRuns(t *testing.T, work string) (m pack.Manifest, leader, member, auditor db.AgentRun) {
	t.Helper()
	ctx := t.Context()
	l.in(t, func(tx *store.Tx) error {
		return pack.InstallShipped(ctx, tx, storage.Local{Dir: t.TempDir()}, pack.Shipped())
	})
	if err := l.st.InWorkspace(ctx, l.ws, uuid.Nil, func(tx *store.Tx) error { return team.InstallLaboratory(ctx, tx) }); err != nil {
		t.Fatal(err)
	}
	if _, err := l.e.AgentRuns.Register(ctx, l.owner, l.ws, "codex-box", "box", []string{"codex"}, nil, agent.Platform{OS: "linux"}); err != nil {
		t.Fatal(err)
	}
	l.in(t, func(tx *store.Tx) (err error) {
		l.pack, err = tx.Q.BuiltInStageTeam(ctx, db.BuiltInStageTeamParams{WorkspaceID: l.ws, Stage: board.Grounding})
		return err
	})
	if err := json.Unmarshal(l.pack.Manifest, &m); err != nil {
		t.Fatal(err)
	}
	c := l.study(t, board.Grounding, true, nil)
	l.setWork(t, c.ID, work)
	c = l.card(t, c.ID)
	l.in(t, func(tx *store.Tx) error {
		if err := l.e.Start(ctx, tx, c); err != nil {
			return err
		}
		for role, name := range map[string]string{m.Members[0].Name: m.Members[0].Name, "auditor": m.Auditor.Name} {
			a, err := teamAgent(ctx, tx, l.pack.ID, l.owner, name)
			if err != nil {
				return err
			}
			if _, err := l.e.enqueue(ctx, tx, c, role, &m, a, ""); err != nil {
				return err
			}
		}
		return nil
	})
	return m, l.latestRun(t, c.ID, "leader"), l.latestRun(t, c.ID, m.Members[0].Name), l.latestRun(t, c.ID, "auditor")
}

func TestWorkModelRunsTheLeaderAndMembersNotTheAuditor(t *testing.T) {
	m, leader, member, auditor := newLab(t).builtInRuns(t, openModel)
	wantRun(t, leader, "opencode", openModel, true)
	wantRun(t, member, "opencode", openModel, true)
	wantRun(t, auditor, "codex", m.Auditor.Agent.Models["codex"], false)
}

func TestNoWorkModelQueuesAsBefore(t *testing.T) {
	m, leader, member, auditor := newLab(t).builtInRuns(t, "")
	if m.Leader.Agent.Models["codex"] == "" {
		t.Fatal("the shipped leader names no Codex model")
	}
	wantRun(t, leader, "codex", m.Leader.Agent.Models["codex"], false)
	wantRun(t, member, "codex", m.Members[0].Agent.Models["codex"], false)
	wantRun(t, auditor, "codex", m.Auditor.Agent.Models["codex"], false)
}

func TestWorkModelRunsASingleAgent(t *testing.T) {
	l := newLab(t)
	a := l.agent(t, "Solo", "claude", "sonnet", "Work alone.")
	c := l.study(t, "hypotheses", false, &a)
	l.setWork(t, c.ID, openModel)
	l.e.Kick(l.ws, c.ID)
	wantRun(t, l.latestRun(t, c.ID, "agent"), "opencode", openModel, true)
}

func TestWorkModelObjector(t *testing.T) {
	for name, tc := range map[string]struct {
		online         []string
		marked         bool
		work           string
		harness, model string
		own            bool
	}{
		"claude online":                 {[]string{"claude", "codex", "opencode"}, true, openModel, "claude", "", false},
		"codex online":                  {[]string{"codex", "opencode"}, true, openModel, "codex", "", false},
		"opencode only":                 {[]string{"opencode"}, true, openModel, "opencode", openModel, true},
		"opencode only, model cleared":  {[]string{"opencode"}, true, "", "opencode", "", false},
		"opencode only, unmarked lead":  {[]string{"opencode"}, false, openModel, "opencode", "", false},
		"opencode only, no work model":  {[]string{"opencode"}, false, "", "opencode", "", false},
		"nothing online, a marked lead": {nil, true, openModel, "claude", "", false},
	} {
		t.Run(name, func(t *testing.T) {
			l := newLab(t)
			l.online(t, "d1", tc.online...)
			c := l.validationLead(t, "opencode")
			// The lead may have run on another model than the study has now.
			l.exec(t, `UPDATE agent_run SET own_machine = $2, requested_model = CASE WHEN $2 THEN 'openrouter/earlier' ELSE '' END WHERE card_id = $1`, c.ID, tc.marked)
			l.setWork(t, c.ID, tc.work)
			run, same := l.objector(t, l.card(t, c.ID), "brief")
			wantRun(t, run, tc.harness, tc.model, tc.own)
			if same != (tc.harness == "opencode") {
				t.Errorf("same family as the OpenCode lead: %v on %s", same, run.Harness)
			}
		})
	}
}

// ranOnOpenCode puts the study's lead on an OpenCode runtime.
func (l *lab) ranOnOpenCode(t *testing.T, lead db.AgentRun, marked bool) uuid.UUID {
	t.Helper()
	rt := l.register(t, "open-box", "opencode")["opencode"]
	l.exec(t, `UPDATE agent_run SET harness = 'opencode', runtime_id = $2, own_machine = $3, requested_model = 'openrouter/earlier' WHERE id = $1`, lead.ID, rt, marked)
	return rt
}

func TestReportAndReplyFollowTheLead(t *testing.T) {
	for name, tc := range map[string]struct {
		marked bool
		work   string
		model  string
		own    bool
	}{
		"marked lead":                {true, openModel, openModel, true},
		"marked lead, model cleared": {true, "", "", false},
		"unmarked lead":              {false, openModel, "", false},
	} {
		t.Run(name, func(t *testing.T) {
			l := newLab(t)
			c, lead := l.finishedStudy(t)
			rt := l.ranOnOpenCode(t, lead, tc.marked)
			l.setWork(t, c.ID, tc.work)
			c = l.card(t, c.ID)
			l.in(t, func(tx *store.Tx) error { // finish again
				if err := l.e.ResetReport(t.Context(), tx, c.ID); err != nil {
					return err
				}
				return l.e.queueReport(t.Context(), tx, c)
			})
			l.say(t, c, l.owner, "Did it replicate?")
			for _, role := range []string{"reporter", "replier"} {
				run := l.latestRun(t, c.ID, role)
				wantRun(t, run, "opencode", tc.model, tc.own)
				if run.PinnedRuntimeID == nil || *run.PinnedRuntimeID != rt {
					t.Errorf("%s is pinned to %v, want the lead's runtime", role, run.PinnedRuntimeID)
				}
			}
		})
	}
}

func TestWorkModelReplySaysWhatItWaitsFor(t *testing.T) {
	for name, tc := range map[string]struct {
		marked  bool
		waiting string
	}{
		"marked":   {true, "Waiting for OpenCode with deepseek/deepseek-v4.1-flash on one of your computers."},
		"unmarked": {false, ""},
	} {
		t.Run(name, func(t *testing.T) {
			l := newLab(t)
			c, lead := l.ledStudy(t)
			rt := l.ranOnOpenCode(t, lead, tc.marked)
			l.setWork(t, c.ID, openModel)
			l.say(t, c, l.owner, "Why?")
			want := func(when, text string) {
				t.Helper()
				l.in(t, func(tx *store.Tx) error {
					rows, err := tx.Q.CommentReplies(t.Context(), db.CommentRepliesParams{WorkspaceID: l.ws, CardID: c.ID})
					if err == nil && (len(rows) != 1 || rows[0].Waiting != text) {
						t.Errorf("%s: %+v, want %q", when, rows, text)
					}
					return err
				})
			}
			want("online, not listing the model", tc.waiting)
			l.exec(t, `UPDATE runtime SET work_models = true, models = jsonb_build_array(jsonb_build_object('value', $2::text)) WHERE id = $1`, rt, openModel)
			want("listing it", "")
			l.exec(t, `UPDATE runtime SET status = 'offline' WHERE id = $1`, rt)
			want("offline", "Waiting for open-box: it is offline.")
			l.exec(t, `DELETE FROM runtime WHERE id = $1`, rt)
			want("removed", "Waiting for the study's machine: it was removed.")
		})
	}
}

// changeWork sets or clears the study's work model as its owner does.
func (l *lab) changeWork(t *testing.T, card uuid.UUID, model string) {
	t.Helper()
	l.in(t, func(tx *store.Tx) error {
		if n, err := tx.Q.SetCardWorkModel(t.Context(), db.SetCardWorkModelParams{WorkspaceID: l.ws, ID: card, WorkModel: model}); err != nil || n != 1 {
			t.Fatalf("%d cards: %v", n, err)
		}
		c, err := lockCard(t.Context(), tx, card)
		if err != nil {
			return err
		}
		return l.e.ApplyWorkModel(t.Context(), tx, c)
	})
}

func TestChangingTheWorkModelMovesQueuedRuns(t *testing.T) {
	const other = "openrouter/qwen/qwen4-coder"
	l := newLab(t)
	m, leader, member, auditor := l.builtInRuns(t, "")
	card := *leader.CardID
	l.exec(t, `UPDATE agent_run SET status = 'running' WHERE id = $1`, member.ID)
	l.in(t, func(tx *store.Tx) error {
		_, err := l.e.AgentRuns.EnqueueRerun(t.Context(), tx, l.owner, card, 1, false, false, false)
		return err
	})
	wantRun(t, l.latestRun(t, card, "rerun"), "", "", false)
	for _, model := range []string{openModel, other} {
		l.changeWork(t, card, model)
		wantRun(t, l.latestRun(t, card, "leader"), "opencode", model, true)
		wantRun(t, l.latestRun(t, card, "rerun"), "", "", true)
		wantRun(t, l.latestRun(t, card, member.Role), "codex", m.Members[0].Agent.Models["codex"], false)
		wantRun(t, l.latestRun(t, card, "auditor"), "codex", m.Auditor.Agent.Models["codex"], false)
	}
	l.changeWork(t, card, "")
	wantRun(t, l.latestRun(t, card, "rerun"), "", "", false)
	if n := l.count(t, `SELECT count(*) FROM agent_run WHERE card_id = $1`, card); n != 4 {
		t.Errorf("%d runs, want the same 4", n)
	}
	if n := l.count(t, `SELECT count(*) FROM event WHERE type = 'agent_run.queued' AND payload->>'agent_run_id' IN ($1, $2)`, member.ID.String(), auditor.ID.String()); n != 2 {
		t.Errorf("%d queued events for the member and the auditor, want only their first", n)
	}
}

func TestClearingTheWorkModelRestoresTheAgents(t *testing.T) {
	l := newLab(t)
	m, leader, member, auditor := l.builtInRuns(t, openModel)
	card := *leader.CardID
	l.exec(t, `UPDATE agent_run SET status = 'running' WHERE id = $1`, member.ID)
	rt := l.register(t, "open-box", "opencode")["opencode"]
	l.in(t, func(tx *store.Tx) error {
		if _, err := l.e.AgentRuns.Enqueue(t.Context(), tx, l.owner, service.NewAgentRun{Card: card, Column: board.Validation, Round: 1,
			Role: "objector", Harness: "opencode", Model: openModel, OwnMachine: true, Prompt: "p"}); err != nil {
			return err
		}
		if _, err := tx.Q.InsertReportAgentRun(t.Context(), db.InsertReportAgentRunParams{WorkspaceID: l.ws, CardID: card, AgentID: auditor.AgentID, BoardColumn: board.Validation, Round: 1,
			Harness: "opencode", PinnedRuntimeID: &rt, RequestedModel: openModel, OwnMachine: true}); err != nil {
			return err
		}
		_, err := tx.Q.InsertReplyAgentRun(t.Context(), db.InsertReplyAgentRunParams{WorkspaceID: l.ws, CardID: card, AgentID: auditor.AgentID, BoardColumn: board.Validation, Round: 1,
			Harness: "opencode", PinnedRuntimeID: &rt, RequestedModel: openModel, OwnMachine: true})
		return err
	})
	followers := []string{"objector", "reporter", "replier"}
	l.changeWork(t, card, "openrouter/qwen/qwen4-coder")
	for _, role := range followers {
		wantRun(t, l.latestRun(t, card, role), "opencode", "openrouter/qwen/qwen4-coder", true)
	}

	l.exec(t, `UPDATE agent SET runtime_id = NULL WHERE workspace_id = $1`, l.ws)
	l.exec(t, `UPDATE runtime SET status = 'offline' WHERE harness = 'codex'`)
	l.changeWork(t, card, "")
	for _, role := range followers {
		wantRun(t, l.latestRun(t, card, role), "opencode", "", false)
	}
	wantRun(t, l.latestRun(t, card, member.Role), "opencode", openModel, true) // running
	wantRun(t, l.latestRun(t, card, "auditor"), "codex", m.Auditor.Agent.Models["codex"], false)
	// The report and the reply run on their pinned machine, so their agent, unbound too, raises nothing.
	if all, one := l.count(t, `SELECT count(*) FROM inbox_item WHERE kind = 'waiting_for_machine' AND resolved_at IS NULL`),
		l.count(t, `SELECT count(*) FROM inbox_item WHERE kind = 'waiting_for_machine' AND resolved_at IS NULL AND cause = $1`, "unbound:"+leader.AgentID.String()); all != 1 || one != 1 {
		t.Errorf("%d machine notices, %d about the leader; want one", all, one)
	}
	var waiting *string
	if err := l.env.Owner.QueryRow(t.Context(), `SELECT agent_run_waiting(workspace_id, id) FROM agent_run WHERE id = $1`, leader.ID).Scan(&waiting); err != nil {
		t.Fatal(err)
	}
	if waiting == nil || !strings.Contains(*waiting, "is not bound to one yet") {
		t.Errorf("the leader waits for %v", waiting)
	}

	var box uuid.UUID
	if err := l.env.Owner.QueryRow(t.Context(), `SELECT id FROM runtime WHERE harness = 'codex'`).Scan(&box); err != nil {
		t.Fatal(err)
	}
	l.exec(t, `UPDATE agent SET runtime_id = $2 WHERE id = $1`, leader.AgentID, box)
	l.changeWork(t, card, openModel)
	l.changeWork(t, card, "")
	wantRun(t, l.latestRun(t, card, "leader"), "codex", m.Leader.Agent.Models["codex"], false)
}

// Without a work model, applying it again leaves a queued run as it was
// queued, even once its agent changed.
func TestNoWorkModelToClearLeavesQueuedRunsAlone(t *testing.T) {
	l := newLab(t)
	c := l.study(t, "hypotheses", true, nil)
	l.e.Kick(l.ws, c.ID)
	l.exec(t, `UPDATE agent SET harness = 'codex', model = 'later'`)
	l.changeWork(t, c.ID, "")
	wantRun(t, l.latestRun(t, c.ID, "leader"), "claude", "", false)
}

func TestClearingTheWorkModelAfterTheStageMovedOn(t *testing.T) {
	l := newLab(t)
	m, leader, _, _ := l.builtInRuns(t, openModel)
	l.exec(t, `UPDATE card SET board_column = 'done', state = 'done' WHERE id = $1`, leader.CardID)
	l.changeWork(t, *leader.CardID, "")
	wantRun(t, l.latestRun(t, *leader.CardID, "leader"), "codex", m.Leader.Agent.Models["codex"], false)
}

// A reply cleared of its model takes the study's next one, as long as the lead
// it follows ran on a work model: OpenCode's default would be another model.
func TestAReplyTakesTheWorkModelChosenAfterClearing(t *testing.T) {
	for name, marked := range map[string]bool{"marked lead": true, "unmarked lead": false} {
		t.Run(name, func(t *testing.T) {
			l := newLab(t)
			c, lead := l.ledStudy(t)
			l.ranOnOpenCode(t, lead, marked)
			l.setWork(t, c.ID, openModel)
			l.say(t, c, l.owner, "Why?")
			l.changeWork(t, c.ID, "")
			wantRun(t, l.latestRun(t, c.ID, "replier"), "opencode", "", false)
			l.changeWork(t, c.ID, openModel)
			model := ""
			if marked {
				model = openModel
			}
			wantRun(t, l.latestRun(t, c.ID, "replier"), "opencode", model, marked)
		})
	}
}

func TestAResumedAuditorKeepsItsOwnCLIUnderAWorkModel(t *testing.T) {
	l := newLab(t)
	m, _, _, auditor := l.builtInRuns(t, openModel)
	l.exec(t, `UPDATE agent_run SET status = 'cancelled', cancel_reason = 'runtime_access_revoked' WHERE id = $1`, auditor.ID)
	c := l.card(t, *auditor.CardID)
	l.in(t, func(tx *store.Tx) error { return l.e.Resume(t.Context(), tx, c) })
	resumed := l.latestRun(t, *auditor.CardID, "auditor")
	if resumed.ID == auditor.ID {
		t.Fatal("the auditor wasn't resumed")
	}
	wantRun(t, resumed, "codex", m.Auditor.Agent.Models["codex"], false)
}

// A pinned run follows the lead that ran on its machine, not a later one
// elsewhere, whose model that machine may not have.
func TestAPinnedReplyFollowsTheLeadOfItsMachine(t *testing.T) {
	l := newLab(t)
	c, lead := l.ledStudy(t)
	l.ranOnOpenCode(t, lead, false)
	l.say(t, c, l.owner, "Why?")
	other := l.register(t, "other-box", "opencode")["opencode"]
	l.in(t, func(tx *store.Tx) error {
		_, err := l.e.AgentRuns.Enqueue(t.Context(), tx, l.owner, service.NewAgentRun{Card: c.ID, Column: c.BoardColumn, Round: c.Round + 1,
			Role: "leader", Harness: "opencode", Model: openModel, OwnMachine: true, Prompt: "p"})
		return err
	})
	later := l.latestRun(t, c.ID, "leader")
	l.exec(t, `UPDATE agent_run SET status = 'completed', runtime_id = $2 WHERE id = $1`, later.ID, other)
	l.changeWork(t, c.ID, openModel)
	wantRun(t, l.latestRun(t, c.ID, "replier"), "opencode", "", false)
}

func TestAQueuedMemberMovesWithTheWorkModel(t *testing.T) {
	l := newLab(t)
	m, leader, member, _ := l.builtInRuns(t, "")
	l.changeWork(t, *leader.CardID, openModel)
	wantRun(t, l.latestRun(t, *leader.CardID, member.Role), "opencode", openModel, true)
	l.changeWork(t, *leader.CardID, "")
	wantRun(t, l.latestRun(t, *leader.CardID, member.Role), "codex", m.Members[0].Agent.Models["codex"], false)
}
