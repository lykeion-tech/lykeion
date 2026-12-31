package service

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"lykeion/server/internal/store"
	"lykeion/server/pkg/agent"
	db "lykeion/server/pkg/db/generated"
)

type offlineHistoryRow struct {
	id                uuid.UUID
	status            string
	text              string
	resolved, read    *time.Time
	created           time.Time
	archived, snoozed *time.Time
}

func offlineHistory(t *testing.T, f *fixture, runtime uuid.UUID) []offlineHistoryRow {
	t.Helper()
	rows, err := f.Env.Owner.Query(context.Background(),
		`SELECT id, status, text, resolved_at, read_at, created_at, archived_at, snoozed_until
		 FROM inbox_item WHERE workspace_id = $1 AND runtime_id = $2 AND kind = 'machine_offline'
		 ORDER BY created_at, id`, f.WS, runtime)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []offlineHistoryRow
	for rows.Next() {
		var r offlineHistoryRow
		if err := rows.Scan(&r.id, &r.status, &r.text, &r.resolved, &r.read, &r.created, &r.archived, &r.snoozed); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestFlappingMachineReopensItsRecentOfflineNotice(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	f.enqueue(t, 1, "claude")
	ref := f.runtime(t, f.Owner, "d1", "claude")
	offline := func() {
		t.Helper()
		staleRuntime(t, f, ref.RuntimeID)
		if err := f.T.Sweep(ctx); err != nil {
			t.Fatal(err)
		}
	}
	online := func() {
		t.Helper()
		if _, err := f.T.Register(ctx, f.Owner, f.WS, "d1", "laptop", []string{"claude"}, nil, agent.Platform{OS: "linux"}); err != nil {
			t.Fatal(err)
		}
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := f.Env.Owner.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	events := func(typ string) int {
		t.Helper()
		var n int
		if err := f.Env.Owner.QueryRow(ctx, "SELECT count(*) FROM event WHERE workspace_id = $1 AND type = $2", f.WS, typ).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	decisions := func(history bool) []db.ListDecisionsRow {
		t.Helper()
		var out []db.ListDecisionsRow
		err := f.T.Store.InWorkspace(ctx, f.WS, f.Owner, func(tx *store.Tx) error {
			var err error
			out, err = tx.Q.ListDecisions(ctx, db.ListDecisionsParams{WorkspaceID: f.WS, Viewer: f.Owner, IsAdmin: true, History: history})
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	contains := func(rows []db.ListDecisionsRow, id uuid.UUID) bool {
		for _, r := range rows {
			if r.InboxItem.ID == id {
				return true
			}
		}
		return false
	}

	offline()
	first := offlineHistory(t, f, ref.RuntimeID)
	if len(first) != 1 || first[0].status != "open" {
		t.Fatalf("first offline: %+v", first)
	}
	id := first[0].id
	exec("UPDATE inbox_item SET read_at = now(), created_at = now() - interval '2 hours' WHERE id = $1", id)
	online()
	if h := offlineHistory(t, f, ref.RuntimeID); len(h) != 1 || h[0].status != "dismissed" || h[0].resolved == nil {
		t.Fatalf("first recovery: %+v", h)
	}

	// Back offline 59 minutes after recovering: the same notice opens again.
	exec("UPDATE inbox_item SET resolved_at = now() - interval '59 minutes', snoozed_until = now() + interval '1 hour' WHERE id = $1", id)
	f.enqueue(t, 1, "claude")
	offline()
	h := offlineHistory(t, f, ref.RuntimeID)
	if len(h) != 1 {
		t.Fatalf("flapping within the window left %d notices, want 1", len(h))
	}
	if h[0].id != id || h[0].status != "open" || h[0].resolved != nil || h[0].snoozed != nil {
		t.Fatalf("notice was not reopened: %+v", h[0])
	}
	if time.Since(h[0].created) > time.Minute {
		t.Fatalf("reopened notice kept its old time: %v", h[0].created)
	}
	if h[0].text != "laptop is offline and 2 queued runs wait for it. They continue once it is back online." {
		t.Fatalf("reopened text: %q", h[0].text)
	}
	if h[0].read == nil {
		t.Fatal("reopening marked a read notice unread again")
	}
	if !contains(decisions(false), id) || contains(decisions(true), id) {
		t.Fatal("reopened notice is not listed among open decisions only")
	}
	if c, u := events("inbox.created"), events("inbox.updated"); c != 1 || u != 1 {
		t.Fatalf("events after reopening: created %d, updated %d", c, u)
	}

	// Repeated sweeps while it stays offline add neither rows nor events.
	if err := f.T.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	if h := offlineHistory(t, f, ref.RuntimeID); len(h) != 1 {
		t.Fatalf("second sweep: %+v", h)
	}
	if c, u := events("inbox.created"), events("inbox.updated"); c != 1 || u != 1 {
		t.Fatalf("events after second sweep: created %d, updated %d", c, u)
	}

	online()
	if contains(decisions(false), id) || !contains(decisions(true), id) {
		t.Fatal("recovering again did not move the reopened notice to history")
	}

	// Back offline after more than an hour online: a new notice.
	exec("UPDATE inbox_item SET resolved_at = now() - interval '61 minutes' WHERE id = $1", id)
	offline()
	h = offlineHistory(t, f, ref.RuntimeID)
	if len(h) != 2 {
		t.Fatalf("offline outside the window left %d notices, want 2", len(h))
	}
	if h[0].id != id || h[0].status != "dismissed" || h[0].resolved == nil {
		t.Fatalf("old notice changed: %+v", h[0])
	}
	second := h[1].id
	if h[1].status != "open" || h[1].resolved != nil {
		t.Fatalf("new notice: %+v", h[1])
	}
	if c := events("inbox.created"); c != 2 {
		t.Fatalf("created events: %d, want 2", c)
	}

	// An archived notice stays archived; the next outage is visible as a new one.
	online()
	exec("UPDATE inbox_item SET archived_at = now() WHERE id = $1", second)
	offline()
	h = offlineHistory(t, f, ref.RuntimeID)
	if len(h) != 3 || h[1].id != second || h[1].archived == nil || h[1].status != "dismissed" || h[2].status != "open" {
		t.Fatalf("after archiving: %+v", h)
	}
}

func TestConcurrentOfflineNoticesStaySingle(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	f.enqueue(t, 1, "claude")
	ref := f.runtime(t, f.Owner, "d1", "claude")
	staleRuntime(t, f, ref.RuntimeID)
	if err := f.T.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	cycle := func(want int) {
		t.Helper()
		errs := make(chan error, 6)
		for n := 0; n < 6; n++ {
			go func() {
				errs <- f.T.Store.InWorkspace(ctx, f.WS, f.Owner, func(tx *store.Tx) error {
					if _, err := tx.Q.LockWorkspaceExecution(ctx, f.WS); err != nil {
						return err
					}
					return tellOfflineOwners(ctx, tx)
				})
			}()
		}
		for n := 0; n < 6; n++ {
			if err := <-errs; err != nil {
				t.Fatal(err)
			}
		}
		h := offlineHistory(t, f, ref.RuntimeID)
		if len(h) != want || h[len(h)-1].status != "open" {
			t.Fatalf("concurrent notices: %+v, want %d", h, want)
		}
	}
	cycle(1)
	resolve := func() {
		t.Helper()
		err := f.T.Store.InWorkspace(ctx, f.WS, f.Owner, func(tx *store.Tx) error {
			return tx.Q.ResolveMachineOffline(ctx, db.ResolveMachineOfflineParams{WorkspaceID: f.WS, RuntimeID: &ref.RuntimeID})
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	resolve()
	cycle(1)

	// Another runtime has its own notice.
	other := f.runtime(t, f.Owner, "d2", "claude")
	staleRuntime(t, f, other.RuntimeID)
	if err := f.T.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	for _, id := range []uuid.UUID{ref.RuntimeID, other.RuntimeID} {
		if h := offlineHistory(t, f, id); len(h) != 1 || h[0].status != "open" {
			t.Fatalf("runtime %s: %+v", id, h)
		}
	}
}
