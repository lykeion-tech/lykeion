package handler

import (
	"encoding/json"
	"strings"

	"github.com/google/uuid"
	"lykeion/server/internal/storageinfo"
	db "lykeion/server/pkg/db/generated"
	"testing"
	"time"
)

func TestStorageOwnerDedupAndTelemetry(t *testing.T) {
	f := runtimeSkillSetup(t)
	var before storageinfo.Response
	if c := f.s.call(t, "GET", "/api/storage", f.jwt, f.ws, nil, &before); c != 200 || len(before.Machines) != 1 || before.Machines[0].Snapshot != nil {
		t.Fatalf("missing snapshot: %d %+v", c, before)
	}
	var rs []db.Runtime
	if c := f.s.call(t, "POST", "/api/daemon/register", f.token, "", map[string]any{"workspace_id": f.ws, "daemon_id": "skills-daemon", "device_name": "laptop", "harnesses": []string{"claude", "codex"}}, &rs); c != 200 {
		t.Fatal(c)
	}
	snap := storageinfo.Snapshot{MeasuredAt: time.Now().UTC(), Categories: []storageinfo.Category{{Key: "workspaces", Path: "/work", Bytes: 4, Complete: true, FilesystemID: "1"}, {Key: "environments", Path: "/env", Complete: true, FilesystemID: "1"}, {Key: "state", Path: "/state", Complete: false, Error: "unavailable"}}, Filesystems: []storageinfo.Filesystem{{ID: "1", AvailableBytes: 100, Paths: []string{"/work", "/env"}}}}
	in := storageinfo.Report{WorkspaceID: uuid.MustParse(f.ws), RuntimeID: uuid.MustParse(f.rt), DaemonID: "skills-daemon", Snapshot: snap}
	// The production proxy forwards only /api/*: that is the path daemons use.
	if c := f.s.call(t, "POST", "/api/daemon/storage", f.token, "", in, nil); c != 204 {
		t.Fatalf("report: %d", c)
	}
	// Daemons from before the move still post the old path to direct servers.
	if c := f.s.call(t, "POST", "/daemon/storage", f.token, "", in, nil); c != 204 {
		t.Fatalf("legacy report: %d", c)
	}
	var got storageinfo.Response
	if c := f.s.call(t, "GET", "/api/storage", f.jwt, f.ws, nil, &got); c != 200 || len(got.Machines) != 1 || got.Machines[0].Snapshot == nil || got.Machines[0].Snapshot.Categories[0].Bytes != 4 {
		t.Fatalf("read: %d %+v", c, got)
	}
	in.DaemonID = "wrong"
	if c := f.s.call(t, "POST", "/daemon/storage", f.token, "", in, nil); c != 404 {
		t.Fatalf("identity mismatch %d", c)
	}
	in.DaemonID = "skills-daemon"
	in.Snapshot.Categories[0].Bytes = -1
	if c := f.s.call(t, "POST", "/daemon/storage", f.token, "", in, nil); c != 400 {
		t.Fatalf("negative bytes %d", c)
	}
	if c := f.s.call(t, "POST", "/daemon/storage", f.jwt, "", in, nil); c != 401 {
		t.Fatalf("JWT telemetry %d", c)
	}
	admin := f.s.member(t, f.jwt, f.ws, "storage-admin@lab.org", "admin")
	var hidden storageinfo.Response
	if c := f.s.call(t, "GET", "/api/storage", admin, f.ws, nil, &hidden); c != 200 || len(hidden.Machines) != 0 {
		t.Fatalf("member saw owner paths %d %+v", c, hidden)
	}
	adminToken := f.s.personalToken(t, admin)
	in.Snapshot = snap
	in.Snapshot.Categories[0].Bytes = 4
	if c := f.s.call(t, "POST", "/daemon/storage", adminToken, "", in, nil); c != 404 {
		t.Fatalf("member reported owner's root %d", c)
	}
	if _, err := f.s.Env.Owner.Exec(t.Context(), `UPDATE runtime SET status='offline' WHERE workspace_id=$1`, f.ws); err != nil {
		t.Fatal(err)
	}
	if c := f.s.call(t, "GET", "/api/storage", f.jwt, f.ws, nil, &got); c != 200 || got.Machines[0].Online || got.Machines[0].Snapshot == nil {
		t.Fatalf("offline lost cache %d %+v", c, got)
	}
	in.WorkspaceID = uuid.MustParse(f.s.workspace(t, f.jwt, "other-owner-workspace").ID)
	if c := f.s.call(t, "POST", "/daemon/storage", f.token, "", in, nil); c != 404 {
		t.Fatalf("cross workspace report %d", c)
	}
	other := f.s.signIn(t, "storage-other@lab.org")
	otherWS := f.s.workspace(t, other, "other")
	if c := f.s.call(t, "GET", "/api/storage", other, f.ws, nil, nil); c == 200 {
		t.Fatal("cross-workspace storage exposed")
	}
	var empty storageinfo.Response
	if c := f.s.call(t, "GET", "/api/storage", other, otherWS.ID, nil, &empty); c != 200 || len(empty.Machines) != 0 {
		t.Fatalf("owner leakage %d %+v", c, empty)
	}
}

// storageRun makes a study titled title in ws with one finished agent run.
func storageRun(t *testing.T, s *server, tok, ws, title string) uuid.UUID {
	t.Helper()
	agent := s.newAgent(t, tok, ws, "storage agent "+title, "claude")
	card := s.startStudy(t, tok, ws, agent, "question for "+title)
	s.mustUpdate(t, `UPDATE card SET title = $2 WHERE id = $1`, card, title)
	var run uuid.UUID
	if err := s.Env.Owner.QueryRow(t.Context(), `INSERT INTO agent_run(workspace_id, card_id, responsible_user_id, board_column, round, role, harness, prompt, status, agent_id) SELECT workspace_id, id, owner_id, 'grounding', 1, 'agent', 'claude', 'test', 'completed', $2 FROM card WHERE id = $1 RETURNING id`, card, agent).Scan(&run); err != nil {
		t.Fatal(err)
	}
	return run
}

func TestStorageItemLabelsAndLowSpace(t *testing.T) {
	f := runtimeSkillSetup(t)
	f.s.H.Engine = nil
	wsA := uuid.MustParse(f.ws)
	runA := storageRun(t, f.s, f.jwt, f.ws, "Sleep study")
	b := f.s.workspace(t, f.jwt, "storage-b")
	wsB := uuid.MustParse(b.ID)
	runB := storageRun(t, f.s, f.jwt, b.ID, "Heat study")
	stranger := f.s.signIn(t, "storage-stranger@lab.org")
	c := f.s.workspace(t, stranger, "storage-c")
	wsC := uuid.MustParse(c.ID)
	runC := storageRun(t, f.s, stranger, c.ID, "Secret stranger study")
	missing := uuid.New()
	total := int64(494_000_000_000)
	snap := storageinfo.Snapshot{MeasuredAt: time.Now().UTC(),
		Categories:  []storageinfo.Category{{Key: "workspaces", Path: "/work", Bytes: 10, Complete: true, FilesystemID: "1"}, {Key: "environments", Path: "/env", Complete: true, FilesystemID: "1"}, {Key: "state", Path: "/state", Complete: true, FilesystemID: "1"}},
		Filesystems: []storageinfo.Filesystem{{ID: "1", AvailableBytes: 10 << 30, TotalBytes: &total, Paths: []string{"/work"}}},
		Items: []storageinfo.Item{
			{Key: "workspaces/scope-a", Kind: storageinfo.KindStudy, Path: "/work/scope-a", Bytes: 4, Complete: true, WorkspaceID: &wsA, AgentRunID: &runA},
			{Key: "workspaces/scope-b", Kind: storageinfo.KindStudy, Path: "/work/scope-b", Bytes: 3, Complete: true, WorkspaceID: &wsB, AgentRunID: &runB},
			{Key: "workspaces/scope-c", Kind: storageinfo.KindStudy, Path: "/work/scope-c", Bytes: 2, Complete: true, WorkspaceID: &wsC, AgentRunID: &runC},
			{Key: "workspaces/scope-gone", Kind: storageinfo.KindStudy, Path: "/work/scope-gone", Bytes: 1, Complete: true, WorkspaceID: &wsA, AgentRunID: &missing},
			{Key: "workspaces/.caches", Kind: storageinfo.KindCache, Path: "/work/.caches", Bytes: 1, Complete: true},
			{Key: "environments/python", Kind: storageinfo.KindEnvironment, Path: "/env/python", Bytes: 1, Complete: true},
		}}
	in := storageinfo.Report{WorkspaceID: wsA, RuntimeID: uuid.MustParse(f.rt), DaemonID: "skills-daemon", Snapshot: snap}
	if code := f.s.call(t, "POST", "/api/daemon/storage", f.token, "", in, nil); code != 204 {
		t.Fatalf("report: %d", code)
	}
	var got storageinfo.Response
	var raw json.RawMessage
	if code := f.s.call(t, "GET", "/api/storage", f.jwt, f.ws, nil, &raw); code != 200 || strings.Contains(string(raw), "Secret stranger study") {
		t.Fatalf("stranger's study title leaked or read failed: %d", code)
	}
	if code := f.s.call(t, "GET", "/api/storage", f.jwt, f.ws, nil, &got); code != 200 || len(got.Machines) != 1 || got.Machines[0].Snapshot == nil {
		t.Fatalf("read: %d %+v", code, got)
	}
	labels := map[string]string{}
	for _, it := range got.Machines[0].Snapshot.Items {
		labels[it.Key] = it.Label
	}
	for key, want := range map[string]string{
		"workspaces/scope-a":    "Sleep study",
		"workspaces/scope-b":    "Heat study",
		"workspaces/scope-c":    "Study in another workspace",
		"workspaces/scope-gone": "Study folder",
		"workspaces/.caches":    "Download cache",
		"environments/python":   "Python environment",
	} {
		if labels[key] != want {
			t.Errorf("label %s = %q, want %q", key, labels[key], want)
		}
	}
	if !got.Machines[0].LowSpace || !got.Machines[0].Snapshot.Filesystems[0].LowSpace {
		t.Errorf("10 GiB free of 494 GB not low: %+v", got.Machines[0])
	}
	in.Snapshot.Filesystems[0].AvailableBytes = 41_000_000_000
	if code := f.s.call(t, "POST", "/api/daemon/storage", f.token, "", in, nil); code != 204 {
		t.Fatalf("report: %d", code)
	}
	if code := f.s.call(t, "GET", "/api/storage", f.jwt, f.ws, nil, &got); code != 200 || got.Machines[0].LowSpace || got.Machines[0].Snapshot.Filesystems[0].LowSpace {
		t.Errorf("41 GB free flagged low: %d %+v", code, got.Machines[0])
	}
	in.Snapshot.Items[0].Label = "forged"
	if code := f.s.call(t, "POST", "/api/daemon/storage", f.token, "", in, nil); code != 400 {
		t.Errorf("label on input: %d", code)
	}
	in.Snapshot.Items[0].Label = ""
	in.Snapshot.Filesystems[0].LowSpace = true
	if code := f.s.call(t, "POST", "/api/daemon/storage", f.token, "", in, nil); code != 400 {
		t.Errorf("low_space on input: %d", code)
	}
}
