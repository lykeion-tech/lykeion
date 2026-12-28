package aristotle

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"lykeion/server/internal/daemon/sandbox"
)

// site is GitHub as Aristotle sees it: its API, and a repository to fetch
// from and push to.
type site struct {
	*Agent
	repo   string // bare
	bin    string
	log    *bytes.Buffer
	issues string
	pulls  string
	posts  []string // "path body" of every write, in order
}

// newSite sets up an agent whose claude is the given shell script.
func newSite(t *testing.T, claude string) *site {
	t.Helper()
	if err := sandbox.Check(t.Context()); err != nil {
		t.Skip("no sandbox here: ", err)
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	bin := filepath.Join(home, "bin")
	if err := os.MkdirAll(bin, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))

	s := &site{repo: filepath.Join(home, "site.git"), bin: bin, log: &bytes.Buffer{}, issues: "[]", pulls: "[]"}
	s.claude(t, claude)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/repos/"+Repo)
		if r.Method == "POST" {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			text, _ := json.Marshal(body)
			s.posts = append(s.posts, path+" "+string(text))
			w.Write([]byte(`{"number":99}`))
			return
		}
		switch {
		case path == "/issues" && r.URL.Query().Get("labels") == BugLabel:
			w.Write([]byte(s.issues))
		case path == "/issues":
			w.Write([]byte(`[]`))
		case path == "/pulls":
			w.Write([]byte(s.pulls))
		case strings.HasSuffix(path, "/comments"):
			w.Write([]byte(`[{"body":"It also happens on Linux.","user":{"login":"reporter"}}]`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	author := []string{"GIT_AUTHOR_NAME=m", "GIT_AUTHOR_EMAIL=m@example.com", "GIT_COMMITTER_NAME=m", "GIT_COMMITTER_EMAIL=m@example.com", "GIT_CONFIG_GLOBAL=/dev/null"}
	gitT(t, home, author, "init", "-q", "--bare", "-b", "main", s.repo)
	work := filepath.Join(home, "work")
	gitT(t, home, author, "init", "-q", "-b", "main", work)
	gitT(t, work, author, "commit", "-q", "--allow-empty", "-m", "base")
	gitT(t, work, author, "push", "-q", s.repo, "main")

	dir := filepath.Join(home, ".lyk", "aristotle")
	state := filepath.Join(dir, "state")
	if err := os.MkdirAll(state, 0700); err != nil {
		t.Fatal(err)
	}
	s.Agent = &Agent{Dir: dir, GitHub: &GitHub{Base: srv.URL, Token: "tok", Client: srv.Client()}, Git: Git{Home: state, Token: "tok"},
		Me: Account{Login: "aristotle-agent", ID: 42}, Log: s.log, Timeout: time.Minute}
	// The mirror's own settings send github.com to the repository above.
	mirror := filepath.Join(state, "mirror.git")
	gitT(t, home, author, "init", "-q", "--bare", mirror)
	gitT(t, mirror, author, "config", "url."+s.repo+".insteadOf", remote)
	return s
}

// claude replaces the agent's CLI.
func (s *site) claude(t *testing.T, script string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(s.bin, "claude"), []byte("#!/bin/sh\nIFS= read -r prompt\n"+script), 0700); err != nil {
		t.Fatal(err)
	}
}

// handIn is a claude that says out after running work in the checkout.
func handIn(work, out string) string {
	return "cd repo || exit 3\n" + work + `
echo '{"type":"result","subtype":"success","is_error":false,"session_id":"s","result":"","structured_output":` + out + `,"modelUsage":{"m":{"inputTokens":1,"outputTokens":1,"cacheReadInputTokens":0,"cacheCreationInputTokens":0,"costUSD":0}}}'
`
}

func (s *site) pass(t *testing.T) map[int]string {
	t.Helper()
	if err := s.Pass(t.Context()); err != nil {
		t.Fatalf("%v\n%s", err, s.log)
	}
	done, err := s.handled()
	if err != nil {
		t.Fatal(err)
	}
	if left, _ := filepath.Glob(filepath.Join(s.runsDir(), "issue-*")); len(left) != 0 {
		t.Errorf("run folders left behind: %v", left)
	}
	return done
}

func (s *site) branches(t *testing.T) string {
	return gitT(t, s.repo, nil, "for-each-ref", "--format=%(refname:short) %(subject) %(authoremail)", "refs/heads")
}

func TestAFixBecomesAPullRequest(t *testing.T) {
	s := newSite(t, `case "$prompt" in *"Issue #7: Crash on start"*"also happens on Linux"*) ;; *) exit 4;; esac
`+handIn(`echo fixed > fix.txt && git add fix.txt && git commit -q -m "fix: start without a config" || exit 5`,
		`{"status":"fixed","title":"fix: start without a config","summary":"It read a missing file."}`))
	s.issues = `[{"number":7,"title":"Crash on start","body":"It crashes."}]`
	if done := s.pass(t); done[7] != "fixed: #99" {
		t.Fatalf("%v\n%s", done, s.log)
	}
	want := "aristotle/issue-7 fix: start without a config <42+aristotle-agent@users.noreply.github.com>\nmain base <m@example.com>"
	if got := s.branches(t); got != want {
		t.Fatalf("branches:\n%s", got)
	}
	if len(s.posts) != 3 || !strings.HasPrefix(s.posts[0], `/issues/7/assignees {"assignees":["aristotle-agent"]}`) ||
		!strings.HasPrefix(s.posts[1], `/issues/7/comments {"body":"I'm looking into this.`) {
		t.Fatalf("posts: %q", s.posts)
	}
	for _, part := range []string{"/pulls ", `"base":"main"`, `"head":"aristotle/issue-7"`, `"title":"fix: start without a config"`, "It read a missing file.", "Fixes #7", "Written by Aristotle"} {
		if !strings.Contains(s.posts[2], part) {
			t.Errorf("pull request lacks %q: %s", part, s.posts[2])
		}
	}
	// An issue is worked once.
	if s.pass(t); len(s.posts) != 3 {
		t.Fatalf("worked again: %q", s.posts[3:])
	}
}

func TestAnUnfixedIssueGetsOnlyAComment(t *testing.T) {
	s := newSite(t, handIn("", `{"status":"needs_info","title":"","summary":"Which version is this?"}`))
	s.issues = `[{"number":7,"title":"Crash","body":"","assignees":[{"login":"aristotle-agent"}]}]`
	if done := s.pass(t); done[7] != "needs_info" {
		t.Fatalf("%v\n%s", done, s.log)
	}
	if got := s.branches(t); got != "main base <m@example.com>" {
		t.Fatalf("branches:\n%s", got)
	}
	if len(s.posts) != 2 || !strings.Contains(s.posts[1], "/issues/7/comments") || !strings.Contains(s.posts[1], "Which version is this?") {
		t.Fatalf("posts: %q", s.posts)
	}
}

// Nothing reaches GitHub when a run ends badly, and the next issue still
// gets its turn.
func TestABadRunPublishesNothing(t *testing.T) {
	const fixed = `{"status":"fixed","title":"fix: it","summary":"Done."}`
	for name, tc := range map[string]struct{ claude, want string }{
		"no commits":               {handIn("", fixed), "bundle the agent's commits"},
		"a commit as someone else": {handIn(`GIT_AUTHOR_EMAIL=boss@example.com git commit -q --allow-empty -m x`, fixed), "commit not authored as Aristotle"},
		"an unreadable hand-in":    {handIn("", `{"status":"merged","title":"x","summary":"y"}`), "invalid hand-in"},
		"a tool past the fence": {`echo '{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t","name":"Task","input":{}}]}}'
sleep 20
`, "tool outside the run fence"},
	} {
		t.Run(name, func(t *testing.T) {
			s := newSite(t, tc.claude)
			s.issues = `[{"number":7,"title":"One","body":""},{"number":8,"title":"Two","body":""}]`
			done := s.pass(t)
			for _, n := range []int{7, 8} {
				if !strings.HasPrefix(done[n], "failed: ") || !strings.Contains(done[n], tc.want) {
					t.Errorf("#%d: %q", n, done[n])
				}
			}
			if got := s.branches(t); got != "main base <m@example.com>" {
				t.Errorf("branches:\n%s", got)
			}
			for _, p := range s.posts {
				if strings.HasPrefix(p, "/pulls") {
					t.Errorf("opened %s", p)
				}
			}
		})
	}
}

func TestAnIssueWithAPullRequestIsLeftAlone(t *testing.T) {
	s := newSite(t, "exit 9\n")
	s.issues, s.pulls = `[{"number":7,"title":"One","body":""}]`, `[{"number":3}]`
	if done := s.pass(t); done[7] != "skipped: a pull request already exists" || len(s.posts) != 0 {
		t.Fatalf("%v %q", done, s.posts)
	}
}

func TestTheAgentCannotReadTheToken(t *testing.T) {
	s := newSite(t, "")
	token := filepath.Join(s.stateDir(), "token")
	if err := os.WriteFile(token, []byte("tok-secret"), 0600); err != nil {
		t.Fatal(err)
	}
	s.claude(t, handIn(`said=refused
cat "`+token+`" >/dev/null 2>&1 && said="read it"
env | grep -q tok-secret && said="found it in the environment"`, `{"status":"cannot_fix","title":"","summary":"'"$said"'"}`))
	s.Git.Token, s.GitHub.Token = "tok-secret", "tok-secret"
	s.issues = `[{"number":7,"title":"One","body":""}]`
	if done := s.pass(t); done[7] != "cannot_fix" || !strings.Contains(s.posts[len(s.posts)-1], "refused") {
		t.Fatalf("%v %q", done, s.posts)
	}
}
