package daemon

import (
	"path/filepath"
	"testing"
)

// Sessions kept between runs never cross from owner to guest, guest to guest,
// or CLI to CLI.
func TestSessionStoresApart(t *testing.T) {
	state := t.TempDir()
	d := &daemon{cfg: Config{StateDir: state}}
	seen := map[string]bool{}
	for _, harness := range []string{"hermes", "grok"} {
		for _, guest := range []string{"", "a", "b"} {
			got := d.homeSessions(harness, guest)
			want := filepath.Join(state, harness+"-sessions", "own")
			if guest != "" {
				want = filepath.Join(state, harness+"-sessions", "guests", guest)
			}
			if got != want || seen[got] {
				t.Errorf("%s %q: %q, want %q", harness, guest, got, want)
			}
			seen[got] = true
		}
	}
	if got := d.homeSessions("claude", ""); got != "" {
		t.Errorf("claude: %q", got)
	}
	if got := (&daemon{}).homeSessions("grok", ""); got != "" {
		t.Errorf("no state folder: %q", got)
	}
}
