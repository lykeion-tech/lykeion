package handler

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"lykeion/server/internal/plan"
	"lykeion/server/internal/testutil"
)

type jevView struct {
	On  bool
	Jev map[string]any
}

func TestJevRoles(t *testing.T) {
	l := newTeamLab(t, 0)
	s, ws := l.s, l.ws
	run := l.claim(t).token
	admin := s.member(t, l.jwt, ws, "admin@lab.test", "admin")
	member := s.member(t, l.jwt, ws, "member@lab.test", "member")
	stranger := s.signIn(t, "stranger@else.test")
	phone := s.phone(t, "pi@lab.org")
	s.plans(t, ws, plan.Group, 5)
	s.H.Plan.JevKey, s.H.Plan.JevLimit = "ours", 5000
	page := "/api/workspaces/" + ws + "/plan"
	on, off := map[string]bool{"on": true}, map[string]bool{"on": false}

	if code := s.call(t, "PUT", page+"/jev", l.jwt, "", on, nil); code != 409 {
		t.Errorf("on Group: %d", code)
	}
	s.plans(t, ws, plan.Lab, 10)
	for _, who := range []struct {
		name, tok string
		want      int
	}{{"admin", admin, 403}, {"member", member, 403}, {"stranger", stranger, 404}, {"run", run, 401}, {"nobody", "", 401}, {"phone", phone, 403}} {
		if code := s.call(t, "PUT", page+"/jev", who.tok, "", on, nil); code != who.want {
			t.Errorf("%s: %d, want %d", who.name, code, who.want)
		}
	}
	if st := s.planState(t, ws); st.JevOnAt != nil {
		t.Fatal("turned on by somebody else")
	}
	if code := s.call(t, "PUT", page+"/jev", l.jwt, "", map[string]any{}, nil); code != 400 {
		t.Errorf("no answer: %d", code)
	}

	var out jevView
	if code := s.call(t, "PUT", page+"/jev", l.jwt, "", on, &out); code != 200 || out.Jev["available"] != true || out.Jev["on"] != true ||
		out.Jev["used"] != 0.0 || out.Jev["limit"] != 5000.0 || out.Jev["by"] != "pi@lab.org" {
		t.Fatalf("owner: %d %+v", code, out)
	}
	for _, tok := range []string{admin, member} {
		out = jevView{}
		if code := s.call(t, "GET", page, tok, "", nil, &out); code != 200 || out.Jev["available"] != true || out.Jev["on"] != true || len(out.Jev) != 2 {
			t.Errorf("%d %+v", code, out)
		}
	}
	if n := s.count(t, `SELECT count(*) FROM event WHERE type = 'plan.updated' AND workspace_id = $1`, ws); n != 1 {
		t.Errorf("%d plan.updated events", n)
	}
	out = jevView{}
	if code := s.call(t, "PUT", page+"/jev", l.jwt, "", off, &out); code != 200 || out.Jev["on"] != false {
		t.Errorf("off: %d %+v", code, out)
	}

	s.H.Plan.JevKey = ""
	out = jevView{}
	if s.call(t, "GET", page, l.jwt, "", nil, &out); out.Jev["available"] != false {
		t.Errorf("no server key: %+v", out)
	}
	if code := s.call(t, "PUT", page+"/jev", l.jwt, "", on, nil); code != 409 {
		t.Errorf("no server key: %d", code)
	}
}

// keeper keeps every answer the server gives.
type keeper struct {
	next http.RoundTripper
	all  bytes.Buffer
}

func (k *keeper) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := k.next.RoundTrip(r)
	if err != nil {
		return nil, err
	}
	b, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	k.all.Write(b)
	resp.Body = io.NopCloser(bytes.NewReader(b))
	return resp, err
}

func TestOurKeyStaysOnTheServer(t *testing.T) {
	const ours = "ts-our-own-key"
	l := newTeamLabWith(t, testutil.PackOpts{Name: "hyp", Stage: "hypotheses", Members: 1, Catalogue: map[string][]string{"pi": {"uniprot"}}})
	s := l.s
	stub, asked := noulJev(t, 0.9)
	s.plans(t, l.ws, plan.Lab, 10)
	s.H.Plan.JevKey, s.H.Plan.JevURL, s.H.Plan.JevLimit = ours, stub.BaseURL, 5000
	var logs bytes.Buffer
	was := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	defer slog.SetDefault(was)
	k := &keeper{next: http.DefaultTransport}
	http.DefaultClient.Transport = k
	defer func() { http.DefaultClient.Transport = nil }()

	if code := s.call(t, "PUT", "/api/workspaces/"+l.ws+"/plan/jev", l.jwt, "", map[string]bool{"on": true}, nil); code != 200 {
		t.Fatal(code)
	}
	s.call(t, "GET", "/api/workspaces/"+l.ws+"/plan", l.jwt, "", nil, nil)
	s.call(t, "GET", "/api/me", l.jwt, "", nil, nil)
	run := l.claim(t)
	tools := func() int {
		return s.call(t, "POST", "/api/role/tools", run.token, "", map[string]any{"need": "map insulin's identifiers"}, nil)
	}
	if code := tools(); code != 200 || len(asked()) == 0 {
		t.Fatalf("tools on our key: %d, %d questions", code, len(asked()))
	}
	s.H.Plan.JevURL = "http://127.0.0.1:1"
	if code := tools(); code != 503 {
		t.Errorf("TypeSafe down: %d", code)
	}
	for where, text := range map[string]string{"an answer": k.all.String(), "the logs": logs.String()} {
		if text == "" || strings.Contains(text, ours) {
			t.Errorf("our key is in %s, or nothing was kept", where)
		}
	}
}
