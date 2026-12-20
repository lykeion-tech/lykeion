package handler

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"lykeion/server/internal/share"
	"lykeion/server/internal/store"
	"lykeion/server/migrations"
)

func TestStudyRunHistoryGroupsParticipantRuns(t *testing.T) {
	l, lead := groundingLab(t)
	var feed struct {
		Items []struct {
			ID, Worker string
			Round      int
		}
	}
	if c := l.s.call(t, "GET", "/api/study-runs", l.jwt, l.ws, nil, &feed); c != http.StatusOK || len(feed.Items) != 1 {
		t.Fatalf("feed %d %+v", c, feed)
	}
	id := feed.Items[0].ID
	var detail struct {
		ID, Worker   string
		Participants []struct{ ID, Name string }
	}
	if c := l.s.call(t, "GET", "/api/study-runs/"+strings.ReplaceAll(id, "~", "/"), l.jwt, l.ws, nil, &detail); c != 200 || len(detail.Participants) != 1 || detail.Participants[0].ID != lead.id || detail.Worker == "" {
		t.Fatalf("detail %d %+v", c, detail)
	}
}

func TestStudyRunRoundKeepsRecordedWorkAndDistinctOutputs(t *testing.T) {
	l, lead := groundingLab(t)
	ctx := t.Context()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := l.s.Env.Owner.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	get := func(round int) studyRunDetail {
		t.Helper()
		var detail studyRunDetail
		if c := l.s.call(t, "GET", fmt.Sprintf("/api/study-runs/%s/grounding/%d", l.card.ID, round), l.jwt, l.ws, nil, &detail); c != 200 {
			t.Fatal(c)
		}
		return detail
	}
	before := get(1)
	if before.TeamName == nil || before.Worker == "" || before.Worker != before.Participants[0].Name || before.Status != "running" || before.Progress == "" || before.Outcome != "" {
		t.Fatalf("running: %+v", before)
	}
	exec("UPDATE agent SET name='New agent name' WHERE id=$1", before.Participants[0].AgentID)
	exec("UPDATE field_pack SET name='New team name' WHERE id=$1", l.team)
	if c, out := l.step(t, lead.token, map[string]any{"member": "member-1", "content": "Compute results."}); c != 201 {
		t.Fatal(c, out)
	}
	member := l.claim(t)
	for _, file := range []struct {
		token string
		size  int64
	}{{lead.token, 32}, {member.token, (64 << 10) + 1}} {
		if c, out := l.postOutput(t, file.token, "result.csv", file.size, nil); c != 201 {
			t.Fatal(c, out)
		}
	}
	exec("UPDATE agent_run SET status='completed',completed_at=now() WHERE id IN ($1,$2)", lead.id, member.id)
	l.record(t, lead, 0, "hand_in", "first", map[string]any{"attempt": 1, "hand_in": map[string]any{"answer": "First result", "outputs": []string{"result.csv", "o2", "missing.txt"}}}, &lead.id)
	insertRun := func(round int, role, status string) string {
		t.Helper()
		var id string
		err := l.s.Env.Owner.QueryRow(ctx, `INSERT INTO agent_run(workspace_id,card_id,responsible_user_id,board_column,round,role,harness,prompt,status,attempt,completed_at,agent_id)
 SELECT workspace_id,card_id,responsible_user_id,board_column,$2,$3,harness,prompt,$4,1,CASE WHEN $4 IN ('completed','failed') THEN now() END,agent_id FROM agent_run WHERE id=$1 RETURNING id`, lead.id, round, role, status).Scan(&id)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	// An isolated helper is neither a feed row nor a detail.
	insertRun(3, "auditor", "queued")
	other := insertRun(2, "agent", "failed")
	exec("UPDATE agent_run SET failure_reason='timeout' WHERE id=$1", other)
	second := insertRun(1, "leader", "completed")
	l.record(t, teamRun{id: second}, 0, "hand_in", "second", map[string]any{"attempt": 1, "hand_in": map[string]any{"answer": "Follow-up result"}}, &second)
	d := get(1)
	if d.Status != "reviewing" || d.Progress == "" || d.Outcome != "" || d.CompletedAt != nil {
		t.Fatalf("unsettled review %+v", d)
	}
	exec("UPDATE card SET state='done' WHERE id=$1", l.card.ID)
	d = get(1)
	if d.Status != "completed" || d.Outcome != "Follow-up result" || d.Progress != "" || d.Worker != "New agent name" || d.TeamName == nil || *d.TeamName != "New team name" {
		t.Fatalf("settled: %+v", d)
	}
	old := slices.IndexFunc(d.Participants, func(p store.StudyParticipant) bool { return p.ID.String() == lead.id })
	if old < 0 || d.Participants[old].Name != before.Worker || *d.Participants[old].TeamName != *before.TeamName {
		t.Fatalf("lost original identity: %+v", d.Participants)
	}
	if len(d.Outputs) != 4 {
		t.Fatalf("ambiguous and missing declarations: %+v", d.Outputs)
	}
	seen := map[uuid.UUID]bool{}
	otherWS := l.s.workspace(t, l.jwt, "second").ID
	for _, o := range d.Outputs {
		if !o.Available {
			if o.ID != nil || (o.Name != "result.csv" && o.Name != "missing.txt") {
				t.Fatalf("bad declaration %+v", o)
			}
			continue
		}
		if o.ID == nil || seen[*o.ID] {
			t.Fatalf("missing stable identity %+v", o)
		}
		seen[*o.ID] = true
		if o.Key == "o2" && o.RunID.String() != member.id {
			t.Fatalf("lost member output attribution: %+v", o)
		}
		path := fmt.Sprintf("/api/study-runs/%s/grounding/1/outputs/%s", l.card.ID, o.ID)
		var preview struct {
			Supported, Truncated bool
			Text                 string
		}
		wantSize := 32
		if o.Key == "o2" {
			wantSize = 64 << 10
		}
		if c := l.s.call(t, "GET", path, l.jwt, l.ws, nil, &preview); c != 200 || !preview.Supported || preview.Truncated != (o.Key == "o2") || len(preview.Text) != wantSize {
			t.Fatalf("preview status %d, size %d, truncated %v", c, len(preview.Text), preview.Truncated)
		}
		if c := l.s.call(t, "GET", path, l.jwt, otherWS, nil, nil); c != 404 {
			t.Fatal("cross-workspace preview", c)
		}
		if c := l.s.call(t, "GET", strings.Replace(path, "/1/", "/2/", 1), l.jwt, l.ws, nil, nil); c != 404 {
			t.Fatal("round leak", c)
		}
	}
	if len(seen) != 2 {
		t.Fatal("distinct files", seen)
	}
	if d := get(2); d.Status != "failed" || d.Outcome != "timeout" {
		t.Fatalf("timeout: %+v", d)
	}
	exec("UPDATE agent_run SET completed_at=now() WHERE id=$1", lead.id)
	if d := get(1); d.Outcome != "First result" {
		t.Fatalf("latest settled hand-in: %+v", d)
	}
	exec("UPDATE record SET superseded_at=now() WHERE agent_run_id=$1 AND kind='hand_in'", lead.id)
	if d := get(1); d.Outcome != "Follow-up result" {
		t.Fatalf("superseded outcome: %+v", d)
	}
	exec("UPDATE record SET body=jsonb_set(body,'{hand_in}',jsonb_build_object('status','ask','decision',jsonb_build_object('title','Which cohort should we use?'))) WHERE agent_run_id=$1 AND kind='hand_in'", second)
	exec("UPDATE card SET state='blocked' WHERE id=$1", l.card.ID)
	if d := get(1); d.Status != "blocked" || d.Progress != "Which cohort should we use?" || d.Outcome != "" {
		t.Fatalf("pending decision: %+v", d)
	}
	audit := insertRun(1, "auditor", "queued")
	if d := get(1); d.Status != "queued" || d.Outcome != "" || d.Progress == "" {
		t.Fatalf("pending audit: %+v", d)
	}
	exec("UPDATE agent_run SET status='completed',completed_at=now() WHERE id=$1", audit)
	exec("UPDATE card SET state='stopped', board_column='done',ending='stopped',end_reason='Owner stopped the study' WHERE id=$1", l.card.ID)
	if d := get(1); d.Status != "cancelled" || d.Outcome != "Owner stopped the study" {
		t.Fatalf("stopped: %+v", d)
	}
	if c := l.s.call(t, "GET", "/api/study-runs/"+l.card.ID+"/grounding/3", l.jwt, l.ws, nil, nil); c != 404 {
		t.Fatal("helper-only group", c)
	}
}

func TestStudyRunPaginationAndWorkspaceIsolation(t *testing.T) {
	l, lead := groundingLab(t)
	ctx := t.Context()
	var project struct{ ID string }
	if c := l.s.call(t, "POST", "/api/researches", l.jwt, l.ws, map[string]string{"name": "Project"}, &project); c != 201 {
		t.Fatal(c)
	}
	if _, err := l.s.Env.Owner.Exec(ctx, "UPDATE card SET research_id=$2 WHERE id=$1", l.card.ID, project.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := l.s.Env.Owner.Exec(ctx, `INSERT INTO agent_run(workspace_id,card_id,responsible_user_id,board_column,round,role,harness,prompt,created_at)
 SELECT workspace_id,card_id,responsible_user_id,board_column,2,role,harness,prompt,created_at FROM agent_run WHERE id=$1`, lead.id); err != nil {
		t.Fatal(err)
	}
	type page struct {
		Items []store.StudyRunRow
		Next  *string `json:"next_cursor"`
	}
	var first, second, empty page
	base := "/api/study-runs?limit=1&project_id=" + project.ID
	if c := l.s.call(t, "GET", base, l.jwt, l.ws, nil, &first); c != 200 || len(first.Items) != 1 || first.Next == nil || first.Items[0].Round != 2 {
		t.Fatal(c, first)
	}
	if c := l.s.call(t, "GET", base+"&cursor="+*first.Next, l.jwt, l.ws, nil, &second); c != 200 || len(second.Items) != 1 || second.Next != nil || second.Items[0].Round != 1 {
		t.Fatal(c, second)
	}
	if c := l.s.call(t, "GET", "/api/study-runs?cursor="+*first.Next, l.jwt, l.ws, nil, nil); c != 400 {
		t.Fatal("wrong filter", c)
	}
	other := l.s.workspace(t, l.jwt, "other").ID
	var studies []mobileStudy
	if c := l.s.call(t, "GET", "/api/mobile/studies", l.jwt, l.ws, nil, &studies); c != 200 || len(studies) != 1 || studies[0].Latest == nil || studies[0].Latest.ID != first.Items[0].ID {
		t.Fatal("latest run across rounds", c, studies)
	}
	if c := l.s.call(t, "GET", "/api/mobile/studies", l.jwt, other, nil, &studies); c != 200 || len(studies) != 0 {
		t.Fatal("studies crossed workspaces", c, studies)
	}
	if c := l.s.call(t, "GET", base, l.jwt, other, nil, &empty); c != 200 || len(empty.Items) != 0 {
		t.Fatal("workspace leak", c, empty)
	}
	if c := l.s.call(t, "GET", "/api/study-runs/"+l.card.ID+"/grounding/1", l.jwt, other, nil, nil); c != 404 {
		t.Fatal("detail leak", c)
	}
	if c := l.s.call(t, "GET", "/api/study-runs?project_id="+uuid.NewString(), l.jwt, l.ws, nil, &empty); c != 200 || len(empty.Items) != 0 {
		t.Fatal("project leak", c, empty)
	}
}

func TestStudyRunPreMigrationAttribution(t *testing.T) {
	l, lead := groundingLab(t)
	for _, suffix := range []string{"down", "up"} {
		sql, err := migrations.FS.ReadFile("0086_study_run_history." + suffix + ".sql")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := l.s.Env.Owner.Exec(t.Context(), string(sql)); err != nil {
			t.Fatal(err)
		}
	}
	var d studyRunDetail
	if code := l.s.call(t, "GET", "/api/study-runs/"+l.card.ID+"/grounding/1", l.jwt, l.ws, nil, &d); code != 200 || len(d.Participants) != 1 {
		t.Fatal(code, d)
	}
	p := d.Participants[0]
	if p.ID.String() != lead.id || p.AgentID == nil || p.Name != "" || p.Role != "leader" || d.Worker != "" || d.TeamName != nil {
		t.Fatalf("legacy attribution: %+v", d)
	}
}

func TestStudyRunMessagesCurrentAttemptOnly(t *testing.T) {
	l, lead := groundingLab(t)
	ctx := t.Context()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := l.s.Env.Owner.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	msg := func(run string, attempt, seq int, text string) {
		exec(`INSERT INTO agent_run_message(workspace_id,agent_run_id,attempt,seq,type,content) VALUES ($1,$2,$3,$4,'text',$5)`,
			l.ws, run, attempt, seq, fmt.Sprintf("%q", text))
	}
	msg(lead.id, 1, 1, "old")
	msg(lead.id, 2, 1, "new one")
	msg(lead.id, 2, 2, "new two")
	// A run of another round of the same card is not part of this group.
	var other string
	if err := l.s.Env.Owner.QueryRow(ctx, `INSERT INTO agent_run(workspace_id,card_id,responsible_user_id,board_column,round,role,harness,prompt,agent_id)
 SELECT workspace_id,card_id,responsible_user_id,board_column,round+1,role,harness,prompt,agent_id FROM agent_run WHERE id=$1 RETURNING id`, lead.id).Scan(&other); err != nil {
		t.Fatal(err)
	}
	msg(other, 1, 1, "elsewhere")
	exec("UPDATE agent_run SET attempt=2 WHERE id=$1", lead.id)
	var got []store.StudyRunMessage
	if err := l.s.H.Store.InWorkspace(ctx, uuid.MustParse(l.ws), uuid.Nil, func(tx *store.Tx) error {
		var err error
		got, err = tx.StudyRunMessages(ctx, store.RunGroup{CardID: uuid.MustParse(l.card.ID), Stage: "grounding", Round: 1})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	var texts []string
	for _, m := range got {
		var s string
		json.Unmarshal(m.Content, &s)
		texts = append(texts, s)
		if m.Harness == "" || m.RunID.String() != lead.id {
			t.Fatalf("row %+v", m)
		}
	}
	if !slices.Equal(texts, []string{"new one", "new two"}) {
		t.Fatalf("got %q", texts)
	}
}

func stepsLab(t *testing.T) (*teamLab, teamRun, func(run string, attempt, seq int, typ, tool, content string, at time.Time)) {
	l, lead := groundingLab(t)
	msg := func(run string, attempt, seq int, typ, tool, content string, at time.Time) {
		t.Helper()
		if _, err := l.s.Env.Owner.Exec(t.Context(), `INSERT INTO agent_run_message(workspace_id,agent_run_id,attempt,seq,type,tool,content,created_at) VALUES ($1,$2,$3,$4,$5,$6,$7::jsonb,$8)`,
			l.ws, run, attempt, seq, typ, tool, content, at); err != nil {
			t.Fatal(err)
		}
	}
	return l, lead, msg
}

// stepTitles reads like a real grounding run, so the fixture doubles as demo data.
var stepTitles = []string{
	"Read the study brief",
	"Listed the lab's prior studies",
	"Searched PubMed for sleep reviews",
	"Opened the Nature Reviews paper",
	"Searched memory reactivation trials",
	"Read the Rasch and Born review",
	"Noted spindle density findings",
	"Searched slow-wave sleep studies",
	"Opened the meta-analysis on naps",
	"Extracted effect sizes",
	"Checked sample sizes across the cohorts",
	"Compared adult and adolescent cohorts",
	"Searched REM sleep and emotion",
	"Read the 2021 replication study",
	"Flagged two studies with small samples",
	"Checked citations against Crossref",
	"Verified DOIs for the shortlist",
	"Searched sleep deprivation counterevidence",
	"Read the consolidation critique",
	"Summarised evidence for and against",
	"Ranked sources by quality",
	"Drafted the grounding summary",
	"Wrote sources to grounding.md",
	"Checked summary against sources",
	"Saved the grounding notes",
}

func TestMobileStudyRunStepsNewestTwenty(t *testing.T) {
	l, lead, msg := stepsLab(t)
	start := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	for i := 1; i <= 25; i++ {
		title := stepTitles[i-1]
		// A titles record holds at most 20, so each step names itself.
		msg(lead.id, 1, 100+i, "status", "", fmt.Sprintf(`{"type":"tool_step_titles","version":1,"titles":[{"seq":%d,"tool_use_id":"t%d","title":%q}]}`, i, i, title), start.Add(time.Hour))
		msg(lead.id, 1, i, "tool_use", "Bash", fmt.Sprintf(`{"type":"tool_use","id":"t%d","name":"Bash","input":{"command":"ls"}}`, i), start.Add(time.Duration(i)*time.Minute))
	}
	// One agent text between steps 12 and 13, so the newest 20 hold a text entry.
	msg(lead.id, 1, 200, "text", "", `"The cohorts look balanced; checking calibration next."`, start.Add(12*time.Minute+30*time.Second))
	var out struct {
		Steps []share.Step `json:"steps"`
	}
	if c := l.s.call(t, "GET", "/api/mobile/study-runs/"+l.card.ID+"/grounding/1/steps", l.jwt, l.ws, nil, &out); c != 200 {
		t.Fatal(c)
	}
	if len(out.Steps) != 20 || out.Steps[0].Text != stepTitles[6] || out.Steps[19].Text != stepTitles[24] || out.Steps[6].Type != "text" {
		t.Fatalf("steps %+v", out.Steps)
	}
	guardStepsFixture(t, out.Steps)
	for i, s := range out.Steps {
		if (s.Type != "step" && i != 6) || (i > 0 && !s.At.After(out.Steps[i-1].At)) {
			t.Fatalf("step %d %+v", i, s)
		}
	}
}

// guardStepsFixture keeps testdata/studies/study-run-steps.json equal to the live
// response; only the instants of `at` are compared, not the DB session's offset.
func guardStepsFixture(t *testing.T, got []share.Step) {
	raw, err := os.ReadFile("testdata/studies/study-run-steps.json")
	if err != nil {
		t.Fatal(err)
	}
	var want struct {
		Steps []share.Step `json:"steps"`
	}
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	if len(want.Steps) != len(got) {
		t.Fatalf("fixture has %d steps, response %d", len(want.Steps), len(got))
	}
	for i := range got {
		if want.Steps[i].Type != got[i].Type || want.Steps[i].Text != got[i].Text || !want.Steps[i].At.Equal(got[i].At) {
			t.Fatalf("fixture step %d %+v differs from response %+v", i, want.Steps[i], got[i])
		}
	}
}

func TestMobileStudyRunStepsMergesRuns(t *testing.T) {
	l, lead, msg := stepsLab(t)
	var member string
	if err := l.s.Env.Owner.QueryRow(t.Context(), `INSERT INTO agent_run(workspace_id,card_id,responsible_user_id,board_column,round,role,harness,prompt,agent_id,attempt)
 SELECT workspace_id,card_id,responsible_user_id,board_column,round,'member',harness,prompt,agent_id,1 FROM agent_run WHERE id=$1 RETURNING id`, lead.id).Scan(&member); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	msg(lead.id, 1, 1, "text", "", `"Lead first"`, at)
	msg(member, 1, 1, "text", "", `"Member second"`, at.Add(time.Minute))
	msg(lead.id, 1, 2, "text", "", `"Lead third"`, at.Add(2*time.Minute))
	var out struct {
		Steps []share.Step `json:"steps"`
	}
	if c := l.s.call(t, "GET", "/api/mobile/study-runs/"+l.card.ID+"/grounding/1/steps", l.jwt, l.ws, nil, &out); c != 200 || len(out.Steps) != 3 {
		t.Fatal(c, out)
	}
	for i, want := range []string{"Lead first", "Member second", "Lead third"} {
		if out.Steps[i].Text != want || out.Steps[i].Type != "text" {
			t.Fatalf("steps %+v", out.Steps)
		}
	}
}

func TestMobileStudyRunStepsHidesRawContent(t *testing.T) {
	l, lead, msg := stepsLab(t)
	at := time.Now().UTC()
	msg(lead.id, 1, 1, "tool_use", "Bash", `{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"cat SECRET-INPUT"}}`, at)
	msg(lead.id, 1, 2, "tool_result", "", `{"tool_use_id":"t1","content":"SECRET-OUTPUT"}`, at.Add(time.Second))
	req, _ := http.NewRequest("GET", l.s.URL+"/api/mobile/study-runs/"+l.card.ID+"/grounding/1/steps", nil)
	req.Header.Set("Authorization", "Bearer "+l.jwt)
	req.Header.Set("X-Workspace-ID", l.ws)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != 200 || strings.Contains(string(body), "SECRET") || !strings.Contains(string(body), `"step"`) {
		t.Fatal(res.StatusCode, string(body))
	}
}

func TestMobileStudyRunStepsNotFound(t *testing.T) {
	l, _, _ := stepsLab(t)
	other := l.s.workspace(t, l.jwt, "other").ID
	for _, c := range []struct{ card, ws string }{{uuid.NewString(), l.ws}, {l.card.ID, other}} {
		var e struct{ Error string }
		if code := l.s.call(t, "GET", "/api/mobile/study-runs/"+c.card+"/grounding/1/steps", l.jwt, c.ws, nil, &e); code != 404 || e.Error != "study run not found" {
			t.Fatal(c, code, e)
		}
	}
}
