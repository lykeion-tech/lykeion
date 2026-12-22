package service

import (
	"reflect"
	"testing"

	"github.com/google/uuid"
	"lykeion/server/internal/pack"
	db "lykeion/server/pkg/db/generated"
)

func TestWithManagedPluginsInheritsOnlyManagedURLPlugins(t *testing.T) {
	slug := "google-calendar"
	empty := ""
	declaredID, managed, aliased, named, custom, command, blank := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	declared := []pack.Connector{
		{Name: "docs-alias", Workspace: aliased.String()},
		{Name: "google-drive", Workspace: declaredID.String()},
		{Catalogue: "uniprot"},
	}
	rows := []db.ListWorkspaceMCPServersRow{
		{ID: managed, Name: "google-calendar", Transport: "url", PluginSlug: &slug},
		{ID: aliased, Name: "google-docs", Transport: "url", PluginSlug: &slug},
		{ID: named, Name: "google-drive", Transport: "url", PluginSlug: &slug},
		{ID: uuid.New(), Name: "uniprot", Transport: "url", PluginSlug: &slug},
		{ID: custom, Name: "custom-srv", Transport: "url"},
		{ID: command, Name: "cmd", Transport: "command", PluginSlug: &slug},
		{ID: blank, Name: "blank", Transport: "url", PluginSlug: &empty},
	}
	got := withManagedPlugins(declared, rows)
	if len(got) != 4 {
		t.Fatalf("refs %+v, want the 3 declared plus google-calendar", got)
	}
	for i := range declared {
		if !reflect.DeepEqual(got[i], declared[i]) {
			t.Fatalf("declared ref %d changed: %+v", i, got[i])
		}
	}
	if !reflect.DeepEqual(got[3], pack.Connector{Name: "google-calendar", Workspace: managed.String()}) {
		t.Fatalf("inherited %+v", got[3])
	}
	if len(declared) != 3 {
		t.Fatal("declared slice mutated")
	}
	if n := len(withManagedPlugins(nil, rows[:1])); n != 1 {
		t.Fatalf("empty Team member inherited %d", n)
	}
}
