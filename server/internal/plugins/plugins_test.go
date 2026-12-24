package plugins

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestAppsLoadInCatalogOrder(t *testing.T) {
	apps, err := Apps()
	if err != nil {
		t.Fatal(err)
	}
	if len(apps) != 15 {
		t.Fatalf("want 15 apps, got %d", len(apps))
	}
	kinds := map[string]int{}
	for _, a := range apps {
		kinds[a.Connection.Kind]++
	}
	want := map[string]int{"oauth": 6, "key": 2, "local": 3, "cli-guided": 2, "native": 2}
	if !reflect.DeepEqual(kinds, want) {
		t.Fatalf("kinds %v, want %v", kinds, want)
	}
	managed, _ := Managed()
	if len(managed) != 11 {
		t.Fatalf("managed apps: %d", len(managed))
	}
}

func TestServerURLAndTenant(t *testing.T) {
	b, err := Lookup("benchling")
	if err != nil {
		t.Fatal(err)
	}
	got, err := b.ServerURL("acme-bio")
	if err != nil || got != "https://acme-bio.mcp.benchling.com/mcp" {
		t.Fatalf("%q %v", got, err)
	}
	for _, bad := range []string{"", "Acme", "a.b", "a/b", "a b", "-acme", "acme-", strings.Repeat("a", 64)} {
		if _, err := b.ServerURL(bad); err != ErrInvalidTenant {
			t.Fatalf("tenant %q accepted", bad)
		}
	}
	for _, ok := range []string{"a", "a--b", "acme-bio", strings.Repeat("a", 63)} {
		if _, err := b.ServerURL(ok); err != nil {
			t.Fatalf("tenant %q rejected: %v", ok, err)
		}
	}
	n, _ := Lookup("notion")
	if u, _ := n.ServerURL(""); u != "https://mcp.notion.com/mcp" {
		t.Fatal(u)
	}
	docs, err := Lookup("google-docs")
	if err != nil {
		t.Fatal(err)
	}
	if u, err := docs.ServerURL(""); err != nil || u != "https://docsmcp.googleapis.com/mcp/v1" || docs.Connection.Client != "google" {
		t.Fatalf("google-docs: url=%q client=%q err=%v", u, docs.Connection.Client, err)
	}
	if _, err := Lookup("gmail"); err != ErrUnknownApp {
		t.Fatalf("gmail should be removed from catalog, got err=%v", err)
	}
	if _, err := Lookup("nope"); err != ErrUnknownApp {
		t.Fatal(err)
	}
}

// TestAppsMatchGeneratedJSON decodes apps.gen.json on its own and checks Apps() returns the same apps in the same order.
// npm run plugins:check keeps that file in sync with packages/plugins.
func TestAppsMatchGeneratedJSON(t *testing.T) {
	var raw struct {
		Apps []struct {
			Slug       string `json:"slug"`
			Name       string `json:"name"`
			Category   string `json:"category"`
			Connection struct {
				Kind string `json:"kind"`
				URL  string `json:"url"`
			} `json:"connection"`
		} `json:"apps"`
	}
	if err := json.Unmarshal(appsJSON, &raw); err != nil {
		t.Fatal(err)
	}
	apps, err := Apps()
	if err != nil {
		t.Fatal(err)
	}
	if len(apps) == 0 || len(apps) != len(raw.Apps) {
		t.Fatalf("Apps() has %d apps, apps.gen.json has %d", len(apps), len(raw.Apps))
	}
	for i, want := range raw.Apps {
		got := apps[i]
		if got.Slug != want.Slug || got.Name != want.Name || got.Category != want.Category ||
			got.Connection.Kind != want.Connection.Kind || got.Connection.URL != want.Connection.URL {
			t.Fatalf("app %d: Apps() has %+v, apps.gen.json has %+v", i, got, want)
		}
	}
}
