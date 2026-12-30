package handler

import (
	"strings"
	"testing"

	"lykeion/server/internal/service"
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
		if code := f.s.call(t, "POST", "/api/daemon/heartbeat", token, "", map[string]any{"runtimes": []any{ref}, "models": map[string]any{"opencode": []map[string]string{{"value": openModel, "label": "Open"}}}}, nil); code != 200 {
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
