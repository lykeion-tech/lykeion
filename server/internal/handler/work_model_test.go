package handler

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"lykeion/server/internal/flow"
	"lykeion/server/internal/pack"
	"lykeion/server/internal/service"
	"lykeion/server/internal/store"
)

const openModel = "openrouter/vendor/open-model"

// listModel registers an OpenCode daemon for the person and reports openModel on it.
func listModel(t *testing.T, f runtimeSkillFixture, jwt, daemon string, harnesses ...string) string {
	t.Helper()
	token := f.s.personalToken(t, jwt)
	var runtimes []struct{ ID, Harness string }
	if code := f.s.call(t, "POST", "/api/daemon/register", token, "", map[string]any{"workspace_id": f.ws, "daemon_id": daemon, "device_name": daemon, "platform": map[string]string{"os": "linux"}, "harnesses": harnesses}, &runtimes); code != 200 {
		t.Fatal(code)
	}
	for _, rt := range runtimes {
		if rt.Harness != "opencode" {
			continue
		}
		ref := map[string]any{"workspace_id": f.ws, "runtime_id": rt.ID}
		if code := f.s.call(t, "POST", "/api/daemon/heartbeat?work_models=work-model-v1", token, "", map[string]any{"runtimes": []any{ref}, "models": map[string]any{"opencode": []map[string]string{{"value": openModel, "label": "Open"}}}}, nil); code != 200 {
			t.Fatal(code)
		}
		return rt.ID
	}
	t.Fatal("no opencode runtime")
	return ""
}

func TestCreateStudyWithAWorkModel(t *testing.T) {
	f, _, _ := machineStudy(t)
	listModel(t, f, f.jwt, "skills-daemon", "claude", "opencode")
	for question, tc := range map[string]struct {
		in   map[string]any
		want string
	}{
		"with":        {map[string]any{"work_model": openModel}, openModel},
		"own machine": {map[string]any{"work_model": openModel, "machine": "skills-daemon"}, openModel},
		"without":     {map[string]any{}, ""},
	} {
		tc.in["question"] = question
		var body map[string]any
		if code := f.s.call(t, "POST", "/api/cards", f.jwt, f.ws, tc.in, &body); code != 201 || body["work_model"] != tc.want {
			t.Fatalf("%s: %d %+v", question, code, body)
		}
	}
}

func TestCreateStudyRefusesAWorkModel(t *testing.T) {
	f, guest, _ := machineStudy(t)
	shared := listModel(t, f, f.jwt, "skills-daemon", "claude", "opencode")
	for _, rt := range []string{f.rt, shared} {
		if code := f.s.call(t, "PUT", "/api/runtimes/"+rt+"/sharing", f.jwt, f.ws, map[string]any{"visibility": "workspace"}, nil); code != 200 {
			t.Fatal(code)
		}
	}
	const (
		choose   = "Choose an OpenRouter model for the work."
		unlisted = "OpenCode on your computers doesn't list this model. Choose another."
	)
	for _, tc := range []struct {
		name, jwt, want string
		in              map[string]any
	}{
		{"not openrouter", f.jwt, choose, map[string]any{"work_model": "opencode/big-pickle"}},
		{"bad value", f.jwt, choose, map[string]any{"work_model": "openrouter/bad model"}},
		{"too long", f.jwt, choose, map[string]any{"work_model": "openrouter/" + strings.Repeat("a", 200)}},
		{"not listed", f.jwt, unlisted, map[string]any{"work_model": "openrouter/x/not-listed"}},
		{"colleague's", guest, unlisted, map[string]any{"work_model": openModel}},
		{"their machine", guest, "A work model runs on your own computers. Choose one of yours.", map[string]any{"work_model": openModel, "machine": "skills-daemon"}},
		{"study CLI", f.jwt, "Choose a work model or a study CLI, not both.", map[string]any{"work_model": openModel, "study_cli": "claude", "auditor_cli": "codex"}},
	} {
		if tc.name == "their machine" {
			// The guest's own OpenCode lists the model; only the machine is wrong.
			listModel(t, f, guest, "guest-daemon", "opencode")
		}
		tc.in["question"] = tc.name
		var body map[string]any
		if code := f.s.call(t, "POST", "/api/cards", tc.jwt, f.ws, tc.in, &body); code != 400 || body["error"] != tc.want {
			t.Errorf("%s: %d %+v", tc.name, code, body)
		}
	}
	var body map[string]any
	if code := f.s.call(t, "POST", "/api/proofs", f.jwt, f.ws, map[string]any{"asked": "q", "asked_in": "words", "work_model": openModel}, &body); code != 400 {
		t.Errorf("proof: %d %+v", code, body)
	}
	if n := f.s.count(t, "SELECT count(*) FROM card WHERE workspace_id=$1", f.ws); n != 0 {
		t.Fatalf("created %d", n)
	}
}

func TestTheMachineNoticeCountsTheWorkModelsCLI(t *testing.T) {
	f, _, _ := machineStudy(t)
	listModel(t, f, f.jwt, "skills-daemon", "claude", "opencode")
	var runtimes []service.RuntimeRef
	if code := f.s.call(t, "POST", "/api/daemon/register", f.token, "", map[string]any{"workspace_id": f.ws, "daemon_id": "no-opencode", "device_name": "other", "platform": map[string]string{"os": "linux"}, "harnesses": []string{"claude"}}, &runtimes); code != 200 {
		t.Fatal(code)
	}
	if _, err := f.s.Env.Owner.Exec(t.Context(), "UPDATE agent SET harness='codex' WHERE workspace_id=$1", f.ws); err != nil {
		t.Fatal(err)
	}
	for machine, want := range map[string]string{
		"skills-daemon": "",
		"no-opencode":   "This study's machine has no OpenCode shared with you; choose another.",
	} {
		var body map[string]any
		if code := f.s.call(t, "POST", "/api/cards", f.jwt, f.ws, map[string]any{"question": machine, "work_model": openModel, "machine": machine}, &body); code != 201 || body["machine_notice"] != want {
			t.Fatalf("%s: %d %+v", machine, code, body)
		}
	}
}

// workStudy creates a study with in's fields and returns its path.
func (f runtimeSkillFixture) workStudy(t *testing.T, jwt string, in map[string]any) (id, path string) {
	t.Helper()
	in["question"] = "q-" + uuid.NewString()
	var c card
	if code := f.s.call(t, "POST", "/api/cards", jwt, f.ws, in, &c); code != 201 {
		t.Fatalf("create: %d", code)
	}
	return c.ID, "/api/cards/" + c.ID
}

func (f runtimeSkillFixture) wantWorkModel(t *testing.T, id, want string) {
	t.Helper()
	if n := f.s.count(t, "SELECT count(*) FROM card WHERE id = $1 AND work_model = $2", id, want); n != 1 {
		t.Errorf("the study's work model isn't %q", want)
	}
}

func TestOnlyTheOwnerChangesTheWorkModel(t *testing.T) {
	f, guest, _ := machineStudy(t)
	listModel(t, f, f.jwt, "skills-daemon", "claude", "opencode")
	listModel(t, f, guest, "guest-daemon", "opencode")
	stranger := f.s.signIn(t, "stranger@lab.org")
	elsewhere := f.s.workspace(t, stranger, "elsewhere").ID
	study, path := f.workStudy(t, f.jwt, map[string]any{"work_model": openModel})
	proof := f.s.seedProof(t, f.jwt, f.ws, "Primes").ID
	for name, tc := range map[string]struct {
		jwt, ws, path, model string
		code                 int
		want                 string
	}{
		"colleague":         {guest, f.ws, path, openModel, 403, "only the study's owner changes its work model"},
		"colleague clears":  {guest, f.ws, path, "", 403, "only the study's owner changes its work model"},
		"another workspace": {stranger, elsewhere, path, "", 404, ""},
		"not listed":        {f.jwt, f.ws, path, "openrouter/x/not-listed", 400, "OpenCode on your computers doesn't list this model. Choose another."},
		"not openrouter":    {f.jwt, f.ws, path, "opencode/big-pickle", 400, "Choose an OpenRouter model for the work."},
		"proof":             {f.jwt, f.ws, "/api/cards/" + proof, openModel, 400, "A proof takes no work model."},
	} {
		var out map[string]any
		if code := f.s.call(t, "PATCH", tc.path+"/work-model", tc.jwt, tc.ws, map[string]any{"work_model": tc.model}, &out); code != tc.code || tc.want != "" && out["error"] != tc.want {
			t.Errorf("%s: %d %+v", name, code, out)
		}
	}
	f.wantWorkModel(t, study, openModel)
	f.wantWorkModel(t, proof, "")
	if n := f.s.count(t, "SELECT count(*) FROM event WHERE type = 'card.work_model_changed'"); n != 0 {
		t.Errorf("%d events", n)
	}
}

func TestChangeAndClearTheWorkModel(t *testing.T) {
	f, _, _ := machineStudy(t)
	f.s.H.Engine = &flow.Engine{Store: f.s.H.Store, AgentRuns: f.s.H.AgentRuns, Inline: true}
	listModel(t, f, f.jwt, "skills-daemon", "claude", "opencode")
	id, path := f.workStudy(t, f.jwt, map[string]any{})
	for i, tc := range []struct {
		model, harness string
		own            bool
	}{{openModel, "opencode", true}, {"", "claude", false}} {
		var out map[string]any
		if code := f.s.call(t, "PATCH", path+"/work-model", f.jwt, f.ws, map[string]any{"work_model": tc.model}, &out); code != 200 || out["work_model"] != tc.model || out["id"] != id {
			t.Fatalf("%q: %d %+v", tc.model, code, out)
		}
		f.wantWorkModel(t, id, tc.model)
		if n := f.s.count(t, "SELECT count(*) FROM agent_run WHERE card_id = $1 AND status = 'queued' AND role = 'leader' AND harness = $2 AND requested_model = $3 AND own_machine = $4", id, tc.harness, tc.model, tc.own); n != 1 {
			t.Errorf("%q: the queued leader didn't follow", tc.model)
		}
		if n := f.s.count(t, "SELECT count(*) FROM event WHERE card_id = $1 AND type = 'card.work_model_changed'", id); n != i+1 {
			t.Errorf("%q: %d events", tc.model, n)
		}
	}
	if n := f.s.count(t, "SELECT count(*) FROM agent_run WHERE card_id = $1", id); n != 1 {
		t.Errorf("%d runs", n)
	}
}

func TestAWorkModelKeepsAStudyOffColleaguesMachines(t *testing.T) {
	const own = "A work model runs on your own computers. Choose one of yours."
	f, guest, _ := machineStudy(t)
	if code := f.s.call(t, "PUT", "/api/runtimes/"+f.rt+"/sharing", f.jwt, f.ws, map[string]any{"visibility": "workspace"}, nil); code != 200 {
		t.Fatal(code)
	}
	listModel(t, f, guest, "guest-daemon", "opencode")
	id, path := f.workStudy(t, guest, map[string]any{"work_model": openModel})
	patch := func(what string, value any, code int, want string) {
		t.Helper()
		var out map[string]any
		if got := f.s.call(t, "PATCH", path+"/"+what, guest, f.ws, map[string]any{strings.ReplaceAll(what, "-", "_"): value}, &out); got != code || want != "" && out["error"] != want {
			t.Errorf("%s %v: %d %+v", what, value, got, out)
		}
	}
	patch("machine", "skills-daemon", 400, own)
	if n := f.s.count(t, "SELECT count(*) FROM card WHERE id = $1 AND machine IS NULL", id); n != 1 {
		t.Error("the refused machine was saved")
	}
	// A model no computer lists any more doesn't block the machine.
	if _, err := f.s.Env.Owner.Exec(t.Context(), "UPDATE runtime SET models = '[]'"); err != nil {
		t.Fatal(err)
	}
	patch("machine", "guest-daemon", 200, "")
	patch("machine", "mine", 200, "")
	patch("work-model", "", 200, "")
	// A run that started under the cleared model still needs the owner's computers if it is retried.
	if _, err := f.s.Env.Owner.Exec(t.Context(), `INSERT INTO agent_run (workspace_id, card_id, responsible_user_id, board_column, round, role, kind, harness, prompt, own_machine, status)
		SELECT workspace_id, id, owner_id, board_column, round, 'rerun', 'rerun', '', '', true, 'running' FROM card WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	patch("machine", "skills-daemon", 400, own)
	patch("machine", "guest-daemon", 200, "")
	if _, err := f.s.Env.Owner.Exec(t.Context(), "UPDATE agent_run SET status = 'completed' WHERE card_id = $1", id); err != nil {
		t.Fatal(err)
	}
	patch("machine", "skills-daemon", 200, "")
	listModel(t, f, guest, "guest-daemon", "opencode")
	patch("work-model", openModel, 400, own)
	f.wantWorkModel(t, id, "")
}

// No route gives a proof a work model; the guard is for the next one that
// could, as the engine would apply it.
func TestAProofIsNeverCreatedWithAWorkModel(t *testing.T) {
	f, _, _ := machineStudy(t)
	f.s.H.Shipped = pack.Shipped()
	ws := f.s.workspace(t, f.jwt, "proofs").ID
	user := uuid.MustParse(f.s.userID(t, f.jwt))
	err := f.s.H.Store.InWorkspace(t.Context(), uuid.MustParse(ws), user, func(tx *store.Tx) error {
		r := httptest.NewRequest("POST", "/api/proofs", nil).WithContext(t.Context())
		return f.s.H.createCardTx(r, tx, user, preparedCard{newCard: newCard{Question: "q", Title: "q", WorkModel: openModel}, kind: "proof"}, nil, &studyView{})
	})
	if err == nil || err.Error() != "A proof takes no work model." {
		t.Fatalf("%v", err)
	}
}

// A flagged or ended study takes the change, and nothing starts because of it.
func TestAWorkModelChangeStartsNothingOnAStudyThatStopped(t *testing.T) {
	f, _, _ := machineStudy(t)
	f.s.H.Engine = &flow.Engine{Store: f.s.H.Store, AgentRuns: f.s.H.AgentRuns, Inline: true}
	listModel(t, f, f.jwt, "skills-daemon", "claude", "opencode")
	for name, tc := range map[string]struct{ set, status string }{
		"flagged": {"flag = 'needs_you'", "queued"},
		"ended":   {"board_column = 'done', state = 'stopped', ending = 'stopped'", "cancelled"},
	} {
		id, path := f.workStudy(t, f.jwt, map[string]any{})
		if _, err := f.s.Env.Owner.Exec(t.Context(), "UPDATE card SET "+tc.set+" WHERE id = $1", id); err != nil {
			t.Fatal(err)
		}
		// An interrupted run is what a change resumes on a working study.
		if tc.status == "cancelled" {
			if _, err := f.s.Env.Owner.Exec(t.Context(), "UPDATE agent_run SET status = 'cancelled', cancel_reason = 'runtime_access_revoked' WHERE card_id = $1", id); err != nil {
				t.Fatal(err)
			}
		}
		harness := map[string]string{"queued": "opencode", "cancelled": "claude"}[tc.status]
		if code := f.s.call(t, "PATCH", path+"/work-model", f.jwt, f.ws, map[string]any{"work_model": openModel}, nil); code != 200 {
			t.Fatalf("%s: %d", name, code)
		}
		f.wantWorkModel(t, id, openModel)
		if all, same := f.s.count(t, "SELECT count(*) FROM agent_run WHERE card_id = $1", id),
			f.s.count(t, "SELECT count(*) FROM agent_run WHERE card_id = $1 AND status = $2 AND harness = $3", id, tc.status, harness); all != 1 || same != 1 {
			t.Errorf("%s: %d runs, %d %s on %s; want one", name, all, same, tc.status, harness)
		}
	}
}

// OpenRouter starts the ids of its "latest" models with ~.
func TestAWorkModelMayBeALatestOne(t *testing.T) {
	const latest = "openrouter/~vendor/model-latest"
	f, _, _ := machineStudy(t)
	rt := listModel(t, f, f.jwt, "skills-daemon", "claude", "opencode")
	if _, err := f.s.Env.Owner.Exec(t.Context(), `UPDATE runtime SET models = jsonb_build_array(jsonb_build_object('value', $2::text)) WHERE id = $1`, rt, latest); err != nil {
		t.Fatal(err)
	}
	f.workStudy(t, f.jwt, map[string]any{"question": "q", "work_model": latest})
}

func TestADaemonSaysInTheURLThatItRunsWorkModels(t *testing.T) {
	f, _, _ := machineStudy(t)
	token := f.s.personalToken(t, f.jwt)
	for _, tc := range []struct {
		flag string
		want bool
	}{{"?work_models=work-model-v1", true}, {"", false}, {"?work_models=work-model-v0", false}} {
		var runtimes []struct{ ID string }
		if code := f.s.call(t, "POST", "/api/daemon/register"+tc.flag, token, "", map[string]any{"workspace_id": f.ws, "daemon_id": "flagged", "harnesses": []string{"opencode"}}, &runtimes); code != 200 || len(runtimes) != 1 {
			t.Fatalf("%q: %d %v", tc.flag, code, runtimes)
		}
		var got bool
		if err := f.s.Env.Owner.QueryRow(t.Context(), `SELECT work_models FROM runtime WHERE id = $1`, runtimes[0].ID).Scan(&got); err != nil || got != tc.want {
			t.Errorf("registered with %q: %v, %v", tc.flag, got, err)
		}
	}
}
