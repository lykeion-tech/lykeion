package cli

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"lykeion/server/internal/apikeys"
)

// keyCommand runs `lyk daemon key args...` as on goos, with the provider's
// answer played by check.
func keyCommand(t *testing.T, goos, typed string, check func(vendor, key string) error, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	cmd := daemonKeyCmd(&env{in: strings.NewReader(typed), out: &out}, goos, func(_ context.Context, vendor, key string) error { return check(vendor, key) })
	cmd.SetArgs(args)
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SilenceUsage = true
	err := cmd.ExecuteContext(t.Context())
	return out.String(), err
}

func TestKeyAdd(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(t.TempDir(), "xdg"))
	const key = "sk-ant-api03-made-up-key-0000wxyz"
	asked := ""
	accept := func(vendor, key string) error { asked = vendor + " " + key; return nil }

	out, err := keyCommand(t, "linux", "  "+key+" \r\n", accept, "add", "anthropic")
	if err != nil || asked != "anthropic "+key {
		t.Fatalf("%v, asked %q", err, asked)
	}
	if strings.Contains(out, key) || !strings.Contains(out, "Saved. On this machine, colleagues can now use Claude Code, and Hermes Agent if its profile uses Anthropic, when you share them. Your key pays for their runs, so set a spending limit with Anthropic.") {
		t.Fatalf("output %q", out)
	}
	if keys, err := apikeys.Load(); err != nil || keys["anthropic"] != key {
		t.Fatalf("%v %v", keys, err)
	}

	out, err = keyCommand(t, "linux", "sk-or-v1-made-up-key-0000\n", accept, "add", "openrouter")
	if err != nil || !strings.Contains(out, "Saved. On this machine, colleagues can now use Hermes Agent if its profile uses OpenRouter, when you share it. Your key pays") {
		t.Fatalf("%q %v", out, err)
	}

	// The wrong thing is refused before the provider is asked, and the saved
	// key stays.
	asked = ""
	out, err = keyCommand(t, "linux", "sk-ant-oat01-a-subscription-token\n", accept, "add", "anthropic")
	if err == nil || asked != "" || strings.Contains(out+err.Error(), "oat01") {
		t.Fatalf("%q %v, asked %q", out, err, asked)
	}
	refuse := func(string, string) error { return errTest }
	if _, err = keyCommand(t, "linux", "sk-ant-api03-another-made-up-key\n", refuse, "add", "anthropic"); err != errTest {
		t.Fatal(err)
	}
	if keys, err := apikeys.Load(); err != nil || keys["anthropic"] != key {
		t.Fatalf("a refused key replaced the saved one: %v %v", keys, err)
	}
}

func TestKeyListAndRemove(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(t.TempDir(), "xdg"))
	if out, err := keyCommand(t, "linux", "", nil, "list"); err != nil || out != "No API keys saved.\n" {
		t.Fatalf("%q %v", out, err)
	}
	for vendor, key := range map[string]string{"anthropic": "sk-ant-api03-made-up-key-0000wxyz", "openai": "sk-proj-made-up-key-00abcd"} {
		if err := apikeys.Set(vendor, key); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := keyCommand(t, "linux", "", nil, "list"); err != nil || out != "Anthropic   …wxyz\nOpenAI      …abcd\n" {
		t.Fatalf("%q %v", out, err)
	}
	if out, err := keyCommand(t, "linux", "", nil, "remove", "openai"); err != nil || out != "Removed. Colleagues' open runs can no longer use it.\n" {
		t.Fatalf("%q %v", out, err)
	}
	if out, err := keyCommand(t, "linux", "", nil, "list"); err != nil || out != "Anthropic   …wxyz\n" {
		t.Fatalf("%q %v", out, err)
	}
	if _, err := keyCommand(t, "linux", "", nil, "remove", "openai"); err == nil || err.Error() != "no OpenAI API key is saved" {
		t.Fatal(err)
	}
}

func TestKeyNeedsLinux(t *testing.T) {
	if _, err := keyCommand(t, "darwin", "", nil, "add", "anthropic"); err == nil || err.Error() != "Colleagues' studies run only on shared Linux machines." {
		t.Fatal(err)
	}
}

var errTest = errors.New("Anthropic refused this key.")
