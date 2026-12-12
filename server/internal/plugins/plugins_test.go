package plugins

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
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
	want := map[string]int{"oauth": 7, "key": 2, "local": 3, "cli-guided": 1, "native": 2}
	if !reflect.DeepEqual(kinds, want) {
		t.Fatalf("kinds %v, want %v", kinds, want)
	}
	managed, _ := Managed()
	if len(managed) != 12 {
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
	for _, bad := range []string{"", "Acme", "a.b", "a/b", "a b", string(make([]byte, 64))} {
		if _, err := b.ServerURL(bad); err != ErrInvalidTenant {
			t.Fatalf("tenant %q accepted", bad)
		}
	}
	n, _ := Lookup("notion")
	if u, _ := n.ServerURL(""); u != "https://mcp.notion.com/mcp" {
		t.Fatal(u)
	}
	if _, err := Lookup("nope"); err != ErrUnknownApp {
		t.Fatal(err)
	}
}

const generated = "../../../packages/plugins/generated/"

func slugsIn(t *testing.T, file string) []string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(generated, file))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, m := range regexp.MustCompile("(?m)^    \"slug\": \"([^\"]+)\"").FindAllStringSubmatch(string(raw), -1) {
		out = append(out, m[1])
	}
	return out
}

// TestPluginsCatalogInSync fails when someone changed a catalog or a manifest without running npm run plugins:sync.
func TestPluginsCatalogInSync(t *testing.T) {
	e, err := ExportAll()
	if err != nil {
		t.Fatal(err)
	}
	var teams, skills, conns []string
	for _, x := range e.Teams {
		teams = append(teams, x.Slug)
	}
	for _, x := range e.Skills {
		skills = append(skills, x.Slug)
	}
	for _, x := range e.Connectors {
		conns = append(conns, x.Slug)
	}
	for file, want := range map[string][]string{"teams.ts": teams, "skills.ts": skills, "connectors.ts": conns} {
		if got := slugsIn(t, file); !slices.Equal(got, want) {
			t.Fatalf("%s is out of date: %d slugs, the server has %d. Run npm run plugins:sync", file, len(got), len(want))
		}
	}
	var catalog struct {
		Order []string `json:"order"`
	}
	readJSON(t, "../../../packages/plugins/catalog.json", &catalog)
	var merged []any
	for _, slug := range catalog.Order {
		var manifest any
		readJSON(t, "../../../packages/plugins/apps/"+slug+".json", &manifest)
		merged = append(merged, manifest)
	}
	var embedded struct {
		Apps []any `json:"apps"`
	}
	if err := json.Unmarshal(appsJSON, &embedded); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(embedded.Apps, merged) {
		t.Fatal("apps.gen.json differs from packages/plugins/apps/*.json. Run npm run plugins:sync")
	}
	if got := slugsIn(t, "apps.ts"); !slices.Equal(got, catalog.Order) {
		t.Fatalf("apps.ts order %v, catalog %v", got, catalog.Order)
	}
}

func readJSON(t *testing.T, path string, into any) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, into); err != nil {
		t.Fatal(err)
	}
}
