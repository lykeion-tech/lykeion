package skill

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func TestURLImportSchemeCase(t *testing.T) {
	for _, tc := range []struct{ scheme, canonical, rest string }{
		{"HTTPS://", "https://", "github.com/lab/repo/tree/main/Skills/Method"},
		{"HtTpS://", "https://", "clawhub.ai/Method"},
		{"HTTP://", "http://", "skills.sh/lab/repo/method"},
		{"hTTp://", "http://", "github.com/lab/repo"},
	} {
		got, err := parsePublishedSource(tc.scheme + tc.rest)
		if err != nil {
			t.Errorf("%s%s: %v", tc.scheme, tc.rest, err)
			continue
		}
		want, err := parsePublishedSource(tc.canonical + tc.rest)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s%s: got %+v, want %+v", tc.scheme, tc.rest, got, want)
		}
	}
	b, source, err := fetchURLBundle(context.Background(), githubFixture(t, false, false), "HTTPS://github.com/lab/repo/tree/main/skills/method")
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Files["SKILL.md"]) == 0 || source.Location != "https://github.com/lab/repo/tree/main/skills/method" {
		t.Errorf("imported %d files from %+v", len(b.Files), source)
	}
	if _, err := parsePublishedSource("HTTPS://unsupported.example/lab/repo"); err == nil {
		t.Error("unsupported host was accepted")
	}
}

func TestURLImportMissingNestedFile(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "")
	for _, raw := range []string{"https://clawhub.ai/method", "https://github.com/lab/repo"} {
		t.Run(raw, func(t *testing.T) {
			client := &http.Client{Transport: importTransport(func(r *http.Request) (*http.Response, error) {
				switch {
				case r.URL.Path == "/api/v1/skills/method":
					return importResponse(200, `{"skill":{"tags":{"latest":"1.0"}}}`), nil
				case r.URL.Path == "/api/v1/skills/method/versions/1.0":
					return importResponse(200, `{"version":{"files":[{"path":"SKILL.md"},{"path":"assets/data.bin"}]}}`), nil
				case r.URL.Path == "/repos/lab/repo":
					return importResponse(200, `{"default_branch":"main"}`), nil
				case strings.Contains(r.URL.Path, "/git/trees/"):
					return importResponse(200, `{"tree":[{"path":"SKILL.md","type":"blob","mode":"100644","size":8},{"path":"assets/data.bin","type":"blob","mode":"100644","size":8}]}`), nil
				case r.URL.Query().Get("path") == "SKILL.md" || strings.HasSuffix(r.URL.Path, "/SKILL.md"):
					return importResponse(200, `Research`), nil
				default:
					return importResponse(404, "missing"), nil
				}
			})}
			_, _, err := fetchURLBundle(context.Background(), client, raw)
			var fetch *FetchError
			if !errors.As(err, &fetch) || fetch.Status != http.StatusNotFound {
				t.Fatalf("got %v, want 404", err)
			}
			const want = "file \"assets/data.bin\" not found at source"
			if err.Error() != want {
				t.Errorf("got %q, want %q", err.Error(), want)
			}
		})
	}
}
