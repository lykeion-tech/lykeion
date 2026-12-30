//go:build unix

package agent

import (
	"io"
	"slices"
	"strings"
	"testing"
)

const testRouterKey = "sk-or-v1-fixture0123456789"

// Only OpenCode's own process gets the saved key, over one in the daemon's
// environment, and the key is blanked from what the run keeps.
func TestOpenRouterKeyReachesOnlyOpenCode(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("OPENROUTER_API_KEY", "")
	run := func(t *testing.T, harness, scenario string, guest bool) (string, []Message, Result) {
		o, out := acpOptions(t)
		o.OpenRouterKey, o.Guest = testRouterKey, guest
		if guest {
			o.ConfigHome = t.TempDir()
		}
		var kept []Message
		o.OnMessage = func(m Message) error { kept = append(kept, m); return nil }
		_, res := runACPFixture(t, harness, scenario, o)
		rs := acpRecords(t, out)
		if slices.ContainsFunc(acpArgv(rs), func(a string) bool { return strings.Contains(a, testRouterKey) }) {
			t.Error("key in argv")
		}
		return rs[0].OpenRouter, kept, res
	}
	for _, scenario := range []string{"print-key", "print-key-fail"} {
		got, kept, res := run(t, "opencode", scenario, false)
		if got != testRouterKey {
			t.Fatalf("%s: OpenCode got key %q", scenario, got)
		}
		text := res.Output
		if res.Err != nil {
			text += res.Err.Error()
		}
		for _, m := range kept {
			text += m.Tool + m.Server + string(m.Content)
		}
		if !slices.ContainsFunc(kept, func(m Message) bool { return m.Type == "tool_use" && m.Tool == "curl -H "+openRouterKeyBlank }) {
			t.Errorf("%s: no blanked tool title in %+v", scenario, kept)
		}
		if strings.Contains(text, testRouterKey) || !strings.Contains(text, "key="+openRouterKeyBlank) {
			t.Errorf("%s kept %s", scenario, text)
		}
		if scenario == "print-key-fail" && (res.Err == nil || !strings.Contains(res.Err.Error(), "401 for "+openRouterKeyBlank)) {
			t.Errorf("error %v", res.Err)
		}
	}
	if got, _, _ := run(t, "opencode", "print-key", true); got != "" {
		t.Errorf("a guest's run got key %q", got)
	}
	if got, _, _ := run(t, "kimi", "print-key", false); got != "" {
		t.Errorf("another CLI got key %q", got)
	}
	// The door's commands and connectors run in this environment.
	for _, e := range ChildEnv(ExecOptions{OpenRouterKey: testRouterKey}) {
		if strings.Contains(e, testRouterKey) {
			t.Errorf("door commands get %s", e)
		}
	}
}

func TestOpenRouterKeyIsBlankedFromModelNames(t *testing.T) {
	done := make(chan Result, 1)
	done <- Result{Model: "m/" + testRouterKey, Usage: []Usage{{Model: "u/" + testRouterKey}}}
	res := <-blankKeyInResult(testRouterKey, &Session{Done: done}).Done
	if res.Model != "m/"+openRouterKeyBlank || res.Usage[0].Model != "u/"+openRouterKeyBlank {
		t.Fatalf("%+v", res)
	}
}

func TestHoldsOpenRouterKey(t *testing.T) {
	pad := func(n int) string { return strings.Repeat("x", n) }
	for name, tc := range map[string]struct {
		text, key string
		want      bool
	}{
		"plain":            {"a " + testRouterKey + " b", testRouterKey, true},
		"at the end":       {pad(200<<10) + testRouterKey, testRouterKey, true},
		"across two reads": {pad(64<<10+len(testRouterKey)-5) + testRouterKey + pad(9), testRouterKey, true},
		"cut short":        {pad(70<<10) + testRouterKey[:len(testRouterKey)-1], testRouterKey, false},
		"empty file":       {"", testRouterKey, false},
		"no key":           {"anything", "", false},
	} {
		f := strings.NewReader(tc.text)
		held, err := HoldsOpenRouterKey(f, tc.key)
		rest, _ := io.ReadAll(f)
		if err != nil || held != tc.want || string(rest) != tc.text {
			t.Errorf("%s: %v %v, %d of %d bytes left to send", name, held, err, len(rest), len(tc.text))
		}
	}
}
