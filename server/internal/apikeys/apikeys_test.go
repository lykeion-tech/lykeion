package apikeys

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"lykeion/server/internal/configpath"
)

const anthropicKey = "sk-ant-api03-made-up-key-0000wxyz"

func testHome(t *testing.T) string {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", "")
	path, err := configpath.Keys()
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func TestKeysAreKeptPrivate(t *testing.T) {
	path := testHome(t)
	if keys, err := Load(); err != nil || len(keys) != 0 {
		t.Fatalf("before any key: %v %v", keys, err)
	}
	if err := Set("anthropic", anthropicKey); err != nil {
		t.Fatal(err)
	}
	if err := Set("openai", "sk-proj-made-up"); err != nil {
		t.Fatal(err)
	}
	if keys, err := Load(); err != nil || keys["anthropic"] != anthropicKey || keys["openai"] != "sk-proj-made-up" {
		t.Fatalf("%v %v", keys, err)
	}
	if fi, err := os.Lstat(path); err != nil || fi.Mode() != 0o600 {
		t.Fatalf("%v %v", fi, err)
	}
	if err := Remove("anthropic"); err != nil {
		t.Fatal(err)
	}
	if keys, err := Load(); err != nil || len(keys) != 1 || keys["openai"] == "" {
		t.Fatalf("after removing one: %v %v", keys, err)
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(path), "*")); len(left) != 1 {
		t.Fatalf("left behind: %v", left)
	}

	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(); err == nil {
		t.Fatal("read a file others can read")
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, path+".real"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path+".real", path); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(); err == nil {
		t.Fatal("followed a link")
	}
}

func TestKeysAreHiddenFromRuns(t *testing.T) {
	path := testHome(t)
	t.Setenv("LYK_CONFIG", filepath.Join(t.TempDir(), "elsewhere", "config.json"))
	if again, err := configpath.Keys(); err != nil || again != path {
		t.Fatalf("LYK_CONFIG moved the keys to %s, %v", again, err)
	}
	hidden, err := configpath.Private()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(hidden, path) {
		t.Fatalf("%s is not among %v", path, hidden)
	}
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	if hidden, err = configpath.Private(); err != nil || !slices.Contains(hidden, filepath.Join(xdg, "lyk", "keys.json")) {
		t.Fatalf("under XDG_CONFIG_HOME: %v %v", hidden, err)
	}
}

func TestCheckKey(t *testing.T) {
	for _, tc := range []struct {
		vendor, header, want string
		status               int
		err                  string
	}{
		{"anthropic", "X-Api-Key", anthropicKey, 200, ""},
		{"openai", "Authorization", "Bearer " + anthropicKey, 200, ""},
		{"openai", "Authorization", "Bearer " + anthropicKey, 403, ""}, // a restricted key may not list models
		{"anthropic", "X-Api-Key", anthropicKey, 401, "Anthropic refused this key."},
		{"openai", "Authorization", "Bearer " + anthropicKey, 500, "OpenAI answered 500; try again."},
		{"anthropic", "X-Api-Key", anthropicKey, 302, "Anthropic answered 302; try again."},
		{"openrouter", "Authorization", "Bearer " + anthropicKey, 200, ""},
		{"openrouter", "Authorization", "Bearer " + anthropicKey, 401, "OpenRouter refused this key."},
		{"deepseek", "Authorization", "Bearer " + anthropicKey, 200, ""},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method+" "+r.URL.Path != "GET /ask" || r.Header.Get(tc.header) != tc.want {
				t.Errorf("%s: got %s %s %v", tc.vendor, r.Method, r.URL, r.Header)
			}
			if tc.status == 302 {
				w.Header().Set("Location", "/elsewhere")
			}
			w.WriteHeader(tc.status)
		}))
		err := check(t.Context(), srv.URL+"/ask", tc.vendor, anthropicKey)
		if got := errText(err); got != tc.err {
			t.Errorf("%s %d: %q, want %q", tc.vendor, tc.status, got, tc.err)
		}
		srv.Close()
		if err := check(t.Context(), srv.URL+"/ask", tc.vendor, anthropicKey); err == nil || strings.Contains(err.Error(), anthropicKey) {
			t.Errorf("%s out of reach: %v", tc.vendor, err)
		}
	}
}

// What is refused before the provider is asked.
func TestKeyShape(t *testing.T) {
	for _, tc := range []struct{ vendor, key, err string }{
		{"anthropic", anthropicKey, ""},
		{"openai", "sk-proj-made-up-key-00000", ""},
		{"anthropic", "sk-ant-oat01-a-subscription-token", "That is a Claude subscription token, not an API key."},
		{"openai", "sk-ant-oat01-a-subscription-token", "That is a Claude subscription token, not an API key."},
		{"anthropic", "sk-proj-made-up-key-00000", "That doesn't look like an Anthropic API key."},
		{"openai", anthropicKey, "That doesn't look like an OpenAI API key."},
		{"openai", "sk-or-v1-made-up-key-00000", "That doesn't look like an OpenAI API key."},
		{"openai", "", "That doesn't look like an OpenAI API key."},
		{"openai", "sk-two words-and-more-00", "That doesn't look like an OpenAI API key."},
		{"xai", "xai-made-up-key-0000000", `unknown provider "xai"; use anthropic, openai, openrouter or deepseek`},
		{"openrouter", "sk-or-v1-made-up-key-00000", ""},
		{"openrouter", "sk-proj-made-up-key-00000", "That doesn't look like an OpenRouter API key."},
		{"deepseek", "sk-00000000000000000000made", ""},
		{"deepseek", "sk-or-v1-made-up-key-00000", "That doesn't look like a DeepSeek API key."},
		{"deepseek", anthropicKey, "That doesn't look like a DeepSeek API key."},
	} {
		if got := errText(Shape(tc.vendor, tc.key)); got != tc.err {
			t.Errorf("%s %q: %q, want %q", tc.vendor, tc.key, got, tc.err)
		}
	}
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// Each key goes only to its own provider, at an address that refuses a wrong
// one: OpenRouter lists its models to anyone.
func TestKeysAreCheckedAtTheirProvider(t *testing.T) {
	want := map[string]string{
		"anthropic":  "https://api.anthropic.com/v1/models",
		"openai":     "https://api.openai.com/v1/models",
		"openrouter": "https://openrouter.ai/api/v1/key",
		"deepseek":   "https://api.deepseek.com/v1/models",
	}
	if len(Vendors) != len(want) || len(providers) != len(want) {
		t.Fatalf("%v, %v", Vendors, providers)
	}
	for _, vendor := range Vendors {
		if got := providers[vendor].ask; got != want[vendor] {
			t.Errorf("%s: %s", vendor, got)
		}
	}
}
