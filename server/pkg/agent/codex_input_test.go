package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// A message for a running Codex turn waits for the open shell command to
// finish, then interrupts the CLI (SIGINT first) so the daemon can resume the
// session with it. The turn ended without usage, so its cost is flagged
// unpriced rather than reported as zero.
func TestCodexInterruptsBetweenItems(t *testing.T) {
	dir := t.TempDir()
	log, goAhead := filepath.Join(dir, "log"), filepath.Join(dir, "go")
	bin := script(t, `cat >/dev/null
exec perl -e '
$| = 1;
sub note { open my $f, ">>", "`+log+`" or die; print $f "$_[0]\n"; close $f }
$SIG{INT} = sub { note("int"); exit 130 };
print qq({"type":"thread.started","thread_id":"t1"}\n);
print qq({"type":"item.started","item":{"id":"item_1","type":"command_execution"}}\n);
select(undef, undef, undef, 0.05) until -e "`+goAhead+`";
note("completed");
print qq({"type":"item.completed","item":{"id":"item_1","type":"command_execution"}}\n);
select(undef, undef, undef, 30);
'`)
	input := make(chan string, 1)
	var statuses []map[string]any
	opts := ExecOptions{Sandbox: testSandbox, Dir: t.TempDir(), Model: "gpt-5.6-sol", Input: input}
	opts.OnMessage = func(m Message) error {
		if m.Type == "log" && strings.Contains(string(m.Content), `"item.started"`) {
			input <- "msg"
		}
		if m.Type == "status" {
			var s map[string]any
			json.Unmarshal(m.Content, &s)
			statuses = append(statuses, s)
		}
		return nil
	}
	s, err := Codex{Bin: bin}.Execute(t.Context(), "the prompt", opts)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	if b, _ := os.ReadFile(log); len(b) != 0 {
		t.Fatalf("interrupted while the command ran: %q", b)
	}
	if err := os.WriteFile(goAhead, nil, 0600); err != nil {
		t.Fatal(err)
	}
	_, res := collectWithin(t, s, 10*time.Second)
	if res.Err != nil || res.SessionID != "t1" || !slices.Equal(res.Pending, []string{"msg"}) {
		t.Fatalf("result %+v", res)
	}
	if b, _ := os.ReadFile(log); string(b) != "completed\nint\n" {
		t.Fatalf("the CLI saw %q", b)
	}
	if len(statuses) != 1 || statuses[0]["type"] != "accounting" || statuses[0]["priced"] != false || statuses[0]["model"] != "gpt-5.6-sol" {
		t.Fatalf("statuses %v", statuses)
	}
}

// A Codex that ignores SIGINT is stopped by the kill path, and the turn
// still ends cleanly with its message pending.
func TestCodexInterruptFallsBackToKill(t *testing.T) {
	old := codexInterruptGrace
	codexInterruptGrace = 100 * time.Millisecond
	t.Cleanup(func() { codexInterruptGrace = old })
	bin := script(t, `cat >/dev/null
trap '' INT
echo '{"type":"thread.started","thread_id":"t2"}'
sleep 30`)
	input := make(chan string, 1)
	opts := ExecOptions{Sandbox: testSandbox, Dir: t.TempDir(), Model: "gpt-5.6-sol", Input: input}
	opts.OnMessage = func(m Message) error {
		if strings.Contains(string(m.Content), `"thread.started"`) {
			input <- "later"
		}
		return nil
	}
	s, err := Codex{Bin: bin}.Execute(t.Context(), "p", opts)
	if err != nil {
		t.Fatal(err)
	}
	_, res := collectWithin(t, s, 10*time.Second)
	if res.Err != nil || res.SessionID != "t2" || !slices.Equal(res.Pending, []string{"later"}) {
		t.Fatalf("result %+v", res)
	}
}

// A turn that fails while a message waits for an open item still hands the
// message back, so the caller can return it undelivered.
func TestCodexFailedTurnKeepsPending(t *testing.T) {
	bin := script(t, `cat >/dev/null
echo '{"type":"thread.started","thread_id":"t3"}'
echo '{"type":"item.started","item":{"id":"item_1","type":"command_execution"}}'
sleep 1
echo '{"type":"turn.failed","error":{"message":"stream disconnected"}}'`)
	input := make(chan string, 1)
	opts := ExecOptions{Sandbox: testSandbox, Dir: t.TempDir(), Model: "gpt-5.6-sol", Input: input}
	opts.OnMessage = func(m Message) error {
		if strings.Contains(string(m.Content), `"item.started"`) {
			input <- "kept"
		}
		return nil
	}
	s, err := Codex{Bin: bin}.Execute(t.Context(), "p", opts)
	if err != nil {
		t.Fatal(err)
	}
	_, res := collectWithin(t, s, 10*time.Second)
	if res.Err == nil || !slices.Equal(res.Pending, []string{"kept"}) {
		t.Fatalf("result %+v", res)
	}
}
