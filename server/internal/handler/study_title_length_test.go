package handler

import (
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestStudyTitleLength(t *testing.T) {
	s := newServer(t)
	a := s.signIn(t, "researcher@lab.org")
	ws := s.workspace(t, a, "lab").ID
	agent := s.stagedAgent(t, a, ws, "grounding")
	s.H.Engine = nil

	long := strings.Repeat("😀", 200)
	tooLong := long + "😀"
	proposal := func(title string) map[string]any {
		return map[string]any{"revision": 0, "title": title, "description": "Question " + uuid.NewString(),
			"stage": "grounding", "assignee": map[string]any{"type": "agent", "agent_id": agent}}
	}
	count := func(table string) int {
		t.Helper()
		var n int
		if err := s.Env.Owner.QueryRow(t.Context(), "SELECT count(*) FROM "+table+" WHERE workspace_id=$1", ws).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	rejected := func(t *testing.T, method, path string, in map[string]any) {
		t.Helper()
		var out map[string]any
		code := s.call(t, method, path, a, ws, in, &out)
		if code != 400 || out["error"] != "Write a title of 1 to 200 characters." {
			t.Errorf("%s %s: got %d, error %v; want 400 and title validation error", method, path, code, out["error"])
		}
	}

	t.Run("proposal", func(t *testing.T) {
		for _, title := range []string{tooLong, strings.Repeat("a", 50000)} {
			rejected(t, "PUT", "/api/study-proposals/"+uuid.NewString(), proposal(title))
		}
		if n := count("study_proposal"); n != 0 {
			t.Errorf("rejected proposals stored: %d", n)
		}
		path := "/api/study-proposals/" + uuid.NewString()
		var out map[string]any
		if code := s.call(t, "PUT", path, a, ws, proposal(long), &out); code != 200 || out["title"] != long {
			t.Fatalf("200-character proposal: %d", code)
		}
		edit := proposal(tooLong)
		edit["revision"] = 1
		rejected(t, "PUT", path, edit)
		var stored string
		var revision int
		if err := s.Env.Owner.QueryRow(t.Context(), "SELECT title, revision FROM study_proposal WHERE id=$1", strings.TrimPrefix(path, "/api/study-proposals/")).Scan(&stored, &revision); err != nil {
			t.Fatal(err)
		}
		if stored != long || revision != 1 {
			t.Errorf("rejected edit changed proposal: revision %d", revision)
		}
		padded := "  " + long + "  "
		if code := s.call(t, "PUT", "/api/study-proposals/"+uuid.NewString(), a, ws, proposal(padded), nil); code != 200 {
			t.Errorf("200 characters with surrounding whitespace: %d", code)
		}
	})

	t.Run("start proposal", func(t *testing.T) {
		in := proposal(tooLong)
		in["operation_id"] = uuid.NewString()
		rejected(t, "POST", "/api/study-proposals/"+uuid.NewString()+"/start", in)
		if n := count("card"); n != 0 {
			t.Errorf("rejected start created %d cards", n)
		}

		in = proposal(long)
		in["operation_id"] = uuid.NewString()
		var out map[string]any
		if code := s.call(t, "POST", "/api/study-proposals/"+uuid.NewString()+"/start", a, ws, in, &out); code != 200 {
			t.Fatalf("start 200-character proposal: %d %v", code, out)
		}
		var stored string
		if err := s.Env.Owner.QueryRow(t.Context(), "SELECT title FROM card WHERE id=$1", fmt.Sprint(out["card_id"])).Scan(&stored); err != nil || stored != long {
			t.Fatalf("started card title mismatch: %v", err)
		}
	})

	t.Run("direct card", func(t *testing.T) {
		direct := func(title, question string) map[string]any {
			return map[string]any{"title": title, "question": question,
				"assignee": map[string]any{"type": "agent", "id": agent},
				"scope":    map[string]string{"from": "grounding", "to": "grounding"}}
		}
		before := count("card")
		rejected(t, "POST", "/api/cards", direct(strings.Repeat("a", 201), "Too long title"))
		if n := count("card"); n != before {
			t.Errorf("rejected card was stored")
		}
		for i, tc := range []struct{ title, question, want string }{
			{strings.Repeat("é", 200), "Boundary title", strings.Repeat("é", 200)},
			{"", strings.Repeat("q", 300), strings.Repeat("q", 79) + "…"},
			{"   ", "Blank title", "Blank title"},
		} {
			var out map[string]any
			if code := s.call(t, "POST", "/api/cards", a, ws, direct(tc.title, tc.question), &out); code != 201 || out["title"] != tc.want {
				t.Errorf("case %d: got %d, error %v", i, code, out["error"])
			}
		}
	})
}
