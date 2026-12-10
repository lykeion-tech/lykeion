package autoresearch

import (
	"testing"
	"time"

	"lykeion/server/internal/plan"
	"lykeion/server/internal/testutil"
)

func TestMissedScheduleIsNotReplayed(t *testing.T) {
	f := setup(t)
	f.s.Plan = &plan.Service{Store: f.s.Store, On: true, Now: func() time.Time { return f.now }}
	ap := f.autoresearch(t, "create_card", "Digest", "", "")
	f.schedule(t, ap, "0 * * * *", at("2026-10-13T06:00:00Z"), f.owner)
	f.now = at("2026-10-13T06:00:00Z")
	testutil.Overfull(t, f.env, f.ws, f.now.Add(-plan.Grace))
	for range 3 {
		tick(t, f.s, t.Context())
		f.now = f.now.Add(time.Hour)
	}
	testutil.Fit(t, f.env, f.ws)
	f.now = at("2026-10-13T08:02:00Z")
	tick(t, f.s, t.Context())
	if rs := f.runs(t, ap); len(rs) != 0 {
		t.Fatalf("replayed: %+v", rs)
	}
	f.now = at("2026-10-13T09:00:00Z")
	tick(t, f.s, t.Context())
	tick(t, f.s, t.Context())
	if rs := f.runs(t, ap); len(rs) != 1 || !rs[0].PlannedAt.Equal(f.now) {
		t.Fatalf("next slot: %+v", rs)
	}
}

func TestQueuedRunWaitsWhileReadOnly(t *testing.T) {
	f := setup(t)
	f.s.Plan = &plan.Service{Store: f.s.Store, On: true, Now: func() time.Time { return f.now }}
	ap := f.autoresearch(t, "create_card", "Digest", "", "")
	testutil.Overfull(t, f.env, f.ws, f.now.Add(-plan.Grace))
	r := f.fire(t, ap, Admission{})
	if r.Status != "queued" || r.CardID != nil {
		t.Fatalf("while read-only: %+v", r)
	}
	f.now = f.now.Add(2 * time.Minute)
	stale, err := f.s.Store.Global().AutoresearchStaleRuns(t.Context(), f.now)
	if err != nil || len(stale) != 0 {
		t.Fatalf("takes a place in the repair list: %v %v", stale, err)
	}
	testutil.Fit(t, f.env, f.ws)
	tick(t, f.s, t.Context())
	if r = f.run(t, r.ID); r.Status != "running" || r.CardID == nil {
		t.Fatalf("once it fits: %+v", r)
	}
}
