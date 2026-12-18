package daemon

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"lykeion/server/internal/storageinfo"
)

func writeSized(t *testing.T, path string, n int) {
	t.Helper()
	storageMust(t, os.MkdirAll(filepath.Dir(path), 0o700))
	storageMust(t, os.WriteFile(path, make([]byte, n), 0o600))
}

func itemsByKey(s storageinfo.Snapshot) map[string]storageinfo.Item {
	out := map[string]storageinfo.Item{}
	for _, it := range s.Items {
		out[it.Key] = it
	}
	return out
}

func TestMeasureStorageItems(t *testing.T) {
	home, env, state := t.TempDir(), t.TempDir(), t.TempDir()
	scope := "scope-" + strings.Repeat("a", 64)
	attempt := uuid.NewString() + "-1"
	writeSized(t, filepath.Join(home, scope, "a"), 3)
	writeSized(t, filepath.Join(home, attempt, "nested", "b"), 5)
	writeSized(t, filepath.Join(home, ".caches", "c"), 7)
	writeSized(t, filepath.Join(home, "coresearch-builds", "d"), 2)
	writeSized(t, filepath.Join(home, "coresearch", "e"), 1)
	writeSized(t, filepath.Join(env, "python", "f"), 11)
	writeSized(t, filepath.Join(env, "other", "g"), 4)
	writeSized(t, filepath.Join(state, "s"), 6)
	s := measureStorage(context.Background(), Config{Home: home, EnvDir: env, StateDir: state})
	storageMust(t, s.Validate())
	got := itemsByKey(s)
	for key, want := range map[string]struct {
		kind  storageinfo.ItemKind
		bytes int64
		path  string
	}{
		"workspaces/" + scope:          {storageinfo.KindStudy, 3, filepath.Join(home, scope)},
		"workspaces/" + attempt:        {storageinfo.KindAttempt, 5, filepath.Join(home, attempt)},
		"workspaces/.caches":           {storageinfo.KindCache, 7, filepath.Join(home, ".caches")},
		"workspaces/coresearch-builds": {storageinfo.KindBuilds, 2, filepath.Join(home, "coresearch-builds")},
		"workspaces/coresearch":        {storageinfo.KindChats, 1, filepath.Join(home, "coresearch")},
		"environments/python":          {storageinfo.KindEnvironment, 11, filepath.Join(env, "python")},
		"environments/other":           {storageinfo.KindEnvironment, 4, filepath.Join(env, "other")},
		"state":                        {storageinfo.KindState, 6, state},
	} {
		it, ok := got[key]
		if !ok {
			t.Errorf("missing item %s in %+v", key, s.Items)
			continue
		}
		if it.Kind != want.kind || it.Bytes != want.bytes || !it.Complete || it.Path != want.path || it.FilesystemID == "" {
			t.Errorf("%s = %+v, want kind %s bytes %d path %s", key, it, want.kind, want.bytes, want.path)
		}
	}
	if len(s.Items) != 8 {
		t.Errorf("items = %d, want 8", len(s.Items))
	}
	if s.Categories[0].Bytes != 18 || s.Categories[1].Bytes != 15 || s.Categories[2].Bytes != 6 {
		t.Errorf("category totals changed: %+v", s.Categories)
	}
}

func TestMeasureStorageTotals(t *testing.T) {
	s := measureStorage(context.Background(), Config{Home: t.TempDir(), EnvDir: t.TempDir(), StateDir: t.TempDir()})
	if len(s.Filesystems) == 0 {
		t.Fatal("no filesystems")
	}
	for _, f := range s.Filesystems {
		if f.TotalBytes == nil || *f.TotalBytes < f.AvailableBytes {
			t.Errorf("filesystem %s total %v available %d", f.ID, f.TotalBytes, f.AvailableBytes)
		}
	}
}

func TestDescribeItemsResolvesReferences(t *testing.T) {
	ws, run, run2 := uuid.New(), uuid.New(), uuid.New()
	key := strings.Repeat("b", 64)
	state := t.TempDir()
	writeSized(t, filepath.Join(sessionsDir(state, ws), key+".json"), 0)
	storageMust(t, os.WriteFile(filepath.Join(sessionsDir(state, ws), key+".json"), []byte(fmt.Sprintf(`{"version":1,"agent_run_id":%q}`, run)), 0o600))
	attempt := run2.String() + "-1"
	d := &daemon{cfg: Config{StateDir: state}, refs: []runtimeRef{{WorkspaceID: ws, RuntimeID: uuid.New()}}, active: map[string]bool{attempt: true}}
	s := storageinfo.Snapshot{Items: []storageinfo.Item{
		{Key: "workspaces/scope-" + key, Kind: storageinfo.KindStudy, Bytes: 1},
		{Key: "workspaces/" + attempt, Kind: storageinfo.KindAttempt, Bytes: 2},
		{Key: "workspaces/.caches", Kind: storageinfo.KindCache, Bytes: 3},
	}}
	d.describeItems(&s)
	got := itemsByKey(s)
	if it := got["workspaces/scope-"+key]; it.WorkspaceID == nil || *it.WorkspaceID != ws || it.AgentRunID == nil || *it.AgentRunID != run || it.InUse {
		t.Errorf("scope item %+v", it)
	}
	if it := got["workspaces/"+attempt]; it.WorkspaceID != nil || it.AgentRunID == nil || *it.AgentRunID != run2 || !it.InUse {
		t.Errorf("attempt item %+v", it)
	}
	if s.Items[0].Key != "workspaces/.caches" {
		t.Errorf("not sorted by size: %+v", s.Items)
	}
}

func TestDescribeItemsCaps(t *testing.T) {
	s := storageinfo.Snapshot{}
	var dropped int64
	for i := 0; i < 250; i++ {
		s.Items = append(s.Items, storageinfo.Item{Key: fmt.Sprint("workspaces/k", i), Kind: storageinfo.KindOther, Path: "/k", Bytes: int64(1000 - i), Complete: true})
		if i >= storageinfo.MaxItems-1 {
			dropped += int64(1000 - i)
		}
	}
	(&daemon{}).describeItems(&s)
	if len(s.Items) != storageinfo.MaxItems {
		t.Fatalf("items = %d", len(s.Items))
	}
	last := s.Items[storageinfo.MaxItems-1]
	if last.Kind != storageinfo.KindOther || last.Key != "other" || last.Bytes != dropped {
		t.Fatalf("rest = %+v, want %d bytes", last, dropped)
	}
}
