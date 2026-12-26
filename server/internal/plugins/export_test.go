package plugins

import (
	"slices"
	"strings"
	"testing"
)

func TestExportAllCountsAndSlugs(t *testing.T) {
	e, err := ExportAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(e.Teams) == 0 || len(e.Skills) == 0 || len(e.Connectors) == 0 {
		t.Fatalf("empty export: %d teams, %d skills, %d connectors", len(e.Teams), len(e.Skills), len(e.Connectors))
	}
	teams := []string{}
	for _, tm := range e.Teams {
		teams = append(teams, tm.Slug)
		if tm.Criteria == nil {
			t.Fatalf("%s: criteria must export as [] and not null", tm.Slug)
		}
		if len(tm.Members) < 2 || tm.Members[0].Name != "leader" || (tm.Members[1].Name == "auditor") != (tm.Stage != "proof") {
			t.Fatalf("%s: members must start with leader, then the auditor of a Team that has one: %+v", tm.Slug, tm.Members)
		}
	}
	if !slices.Equal(teams, []string{"experimentation-team", "grounding-team", "hypotheses-team", "proof-team", "validation-team"}) {
		t.Fatalf("team slugs: %v", teams)
	}
	for _, s := range []string{"citation-management", "database-lookup", "exploratory-data-analysis"} {
		if !slices.ContainsFunc(e.Skills, func(k Skill) bool { return k.Slug == s }) {
			t.Fatalf("missing skill %s", s)
		}
	}
	for _, c := range e.Connectors {
		if c.Access == "" || c.Host == "" {
			t.Fatalf("connector %s lacks access or host", c.Slug)
		}
	}
	if !strings.Contains(e.Notice, "K-Dense") {
		t.Fatal("NOTICE must carry the K-Dense credit")
	}
}

func TestTeamSlug(t *testing.T) {
	if got := TeamSlug("Grounding Team"); got != "grounding-team" {
		t.Fatal(got)
	}
}
