package plan

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"lykeion/server/internal/store"
	"lykeion/server/internal/testutil"
	db "lykeion/server/pkg/db/generated"
)

var day0 = time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

type lab struct {
	*Service
	t     *testing.T
	env   *testutil.Env
	clock time.Time
}

func setup(t *testing.T) *lab {
	env := testutil.Setup(t)
	l := &lab{t: t, env: env, clock: day0}
	l.Service = &Service{Store: &store.Store{Pool: env.App}, On: true, PublicURL: "https://lab.test", Now: func() time.Time { return l.clock }}
	return l
}

func (l *lab) exec(sql string, args ...any) {
	l.t.Helper()
	if _, err := l.env.Owner.Exec(l.t.Context(), sql, args...); err != nil {
		l.t.Fatal(err)
	}
}

// workspace makes a workspace with n members; the first is its owner.
func (l *lab) workspace(n int) (ws uuid.UUID, users []uuid.UUID) {
	l.t.Helper()
	ws = uuid.New()
	l.exec(`INSERT INTO workspace (id, slug, name) VALUES ($1, $2, 'Lab')`, ws, "lab-"+ws.String())
	for i := range n {
		u, err := l.Store.Global().UpsertUserByEmail(l.t.Context(), fmt.Sprintf("p%d-%s@lab.test", i, ws))
		if err != nil {
			l.t.Fatal(err)
		}
		role := "member"
		if i == 0 {
			role = "owner"
		}
		l.exec(`INSERT INTO member (workspace_id, user_id, role) VALUES ($1, $2, $3)`, ws, u.ID, role)
		users = append(users, u.ID)
	}
	return ws, users
}

func (l *lab) in(ws uuid.UUID, fn func(*store.Tx) error) {
	l.t.Helper()
	if err := l.Store.InWorkspace(l.t.Context(), ws, uuid.Nil, fn); err != nil {
		l.t.Fatal(err)
	}
}

func (l *lab) state(s *Service, ws uuid.UUID) (out State) {
	l.t.Helper()
	l.in(ws, func(tx *store.Tx) (err error) { out, err = s.State(l.t.Context(), tx); return err })
	return out
}

func (l *lab) sync(ws uuid.UUID) {
	l.t.Helper()
	l.in(ws, func(tx *store.Tx) error { return l.Sync(l.t.Context(), tx) })
}

func TestStateWithoutRowIsResearcher(t *testing.T) {
	l := setup(t)
	ws, _ := l.workspace(1)
	if got, want := l.state(l.Service, ws), (State{On: true, Plan: Researcher, Seats: 1, Members: 1}); got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestOffIsUnlimited(t *testing.T) {
	l := setup(t)
	ws, _ := l.workspace(5)
	l.exec(`INSERT INTO workspace_plan (workspace_id, over_since) VALUES ($1, '2020-01-01')`, ws)
	for name, s := range map[string]*Service{"off": {Store: l.Store}, "nil": nil} {
		st := l.state(s, ws)
		ro, err := s.ReadOnly(t.Context(), ws)
		if err != nil || ro || st.ReadOnly(day0) || !st.Phone() {
			t.Errorf("%s: state %+v, read-only %v, err %v", name, st, ro, err)
		}
	}
}

func TestPendingCountsOnlyLiveInvitations(t *testing.T) {
	l := setup(t)
	ws, users := l.workspace(1)
	for i, q := range []string{"now() + interval '1 day', NULL", "now() - interval '1 day', NULL", "now() + interval '1 day', now()"} {
		l.exec(`INSERT INTO workspace_invitation (workspace_id, email, role, token_hash, invited_by, expires_at, accepted_at)
			VALUES ($1, $2, 'member', $2, $3, `+q+`)`, ws, fmt.Sprintf("i%d@lab.test", i), users[0])
	}
	if st := l.state(l.Service, ws); st.Pending != 1 {
		t.Fatalf("pending %d", st.Pending)
	}
}

func TestReadOnlyAfterGrace(t *testing.T) {
	l := setup(t)
	ws, users := l.workspace(3)
	l.sync(ws)
	for _, c := range []struct {
		days int
		want bool
	}{{0, false}, {13, false}, {15, true}} {
		l.clock = day0.AddDate(0, 0, c.days)
		if got, err := l.Service.ReadOnly(t.Context(), ws); err != nil || got != c.want {
			t.Errorf("day %d: %v %v", c.days, got, err)
		}
	}
	if at := l.state(l.Service, ws).ReadOnlyAt(); at == nil || !at.Equal(day0.Add(Grace)) {
		t.Errorf("read-only at %v", at)
	}
	l.exec(`DELETE FROM member WHERE workspace_id = $1 AND user_id = ANY($2)`, ws, users[1:])
	l.sync(ws)
	if st := l.state(l.Service, ws); st.OverSince != nil || st.ReadOnly(l.clock) {
		t.Errorf("still over: %+v", st)
	}
}

func TestSyncKeepsFirstDate(t *testing.T) {
	l := setup(t)
	ws, _ := l.workspace(2)
	l.sync(ws)
	l.clock = day0.AddDate(0, 0, 1)
	l.sync(ws)
	if st := l.state(l.Service, ws); st.OverSince == nil || !st.OverSince.Equal(day0) {
		t.Fatalf("over since %v", st.OverSince)
	}
}

func TestSyncTellsTheWorkspaceOnce(t *testing.T) {
	l := setup(t)
	var got []string
	l.Store.Publish = func(_ context.Context, evs []db.Event) {
		for _, e := range evs {
			got = append(got, e.Type)
		}
	}
	ws, _ := l.workspace(2)
	l.sync(ws)
	l.sync(ws)
	if len(got) != 1 || got[0] != "plan.updated" {
		t.Fatalf("events %v", got)
	}
}

func TestPlanIsolation(t *testing.T) {
	l := setup(t)
	a, _ := l.workspace(1)
	b, _ := l.workspace(1)
	l.exec(`INSERT INTO workspace_plan (workspace_id, plan, seats) VALUES ($1, 'lab', 10)`, b)
	l.exec(`INSERT INTO workspace_jev_usage (workspace_id, month, requests) VALUES ($1, '2026-12-01', 7)`, b)
	conn, err := l.env.App.Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	if _, err := conn.Exec(t.Context(), `SELECT set_config('app.workspace_id', $1, false)`, a.String()); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`SELECT 1 FROM workspace_plan WHERE workspace_id = $1`, `UPDATE workspace_plan SET seats = 99 WHERE workspace_id = $1`,
		`SELECT 1 FROM workspace_jev_usage WHERE workspace_id = $1`, `UPDATE workspace_jev_usage SET requests = 0 WHERE workspace_id = $1`,
	} {
		tag, err := conn.Exec(t.Context(), q, b)
		if err != nil || tag.RowsAffected() != 0 {
			t.Errorf("%s: %d rows, %v", q, tag.RowsAffected(), err)
		}
	}
	if _, err := conn.Exec(t.Context(), `INSERT INTO workspace_jev_usage (workspace_id, month, requests) VALUES ($1, '2027-01-01', 1)`, b); err == nil {
		t.Error("wrote usage for another workspace")
	}
}

type sentMail struct{ to, subject, body string }

type mailbox struct{ sent []sentMail }

func (m *mailbox) Send(_ context.Context, to, subject, body string) error {
	m.sent = append(m.sent, sentMail{to, subject, body})
	return nil
}

func (l *lab) sweep() {
	l.t.Helper()
	if err := l.Sweep(l.t.Context()); err != nil {
		l.t.Fatal(err)
	}
}

const (
	firstSubject  = "Your Lykeion workspace has more people than its plan allows"
	secondSubject = "Your Lykeion workspace becomes read-only in 3 days"
)

func TestSweepEmailsTwice(t *testing.T) {
	l := setup(t)
	box := &mailbox{}
	l.Mail = box
	ws, users := l.workspace(3)
	l.exec(`UPDATE member SET role = 'owner' WHERE workspace_id = $1 AND user_id = $2`, ws, users[1])
	days := map[string][]int{}
	for h := range 15 * 24 {
		l.clock = day0.Add(time.Duration(h) * time.Hour)
		n := len(box.sent)
		l.sweep()
		for _, m := range box.sent[n:] {
			days[m.to+" "+m.subject] = append(days[m.to+" "+m.subject], h/24)
			for _, want := range []string{"Lab", "3 people", "allows 1", "24 December 2026", "Nothing is deleted", "https://lab.test/app/#/settings?tab=plan"} {
				if !strings.Contains(m.body, want) {
					t.Errorf("%s: no %q in %q", m.subject, want, m.body)
				}
			}
		}
	}
	if len(box.sent) != 4 {
		t.Errorf("%d emails", len(box.sent))
	}
	for i := range 2 {
		to := fmt.Sprintf("p%d-%s@lab.test ", i, ws)
		if d := days[to+firstSubject]; len(d) != 1 || d[0] != 0 {
			t.Errorf("owner %d, first email on days %v", i, d)
		}
		if d := days[to+secondSubject]; len(d) != 1 || d[0] != 11 {
			t.Errorf("owner %d, second email on days %v", i, d)
		}
	}
}

func TestSweepStartsAgain(t *testing.T) {
	l := setup(t)
	box := &mailbox{}
	l.Mail = box
	ws, _ := l.workspace(3)
	l.sweep()
	l.exec(`UPDATE workspace_plan SET plan = 'group', seats = 5 WHERE workspace_id = $1`, ws)
	l.sweep()
	if st := l.state(l.Service, ws); st.OverSince != nil {
		t.Fatalf("still over: %+v", st)
	}
	l.clock = day0.AddDate(0, 1, 0)
	l.exec(`UPDATE workspace_plan SET plan = 'researcher', seats = 1 WHERE workspace_id = $1`, ws)
	l.sweep()
	if len(box.sent) != 2 || box.sent[1].subject != firstSubject {
		t.Fatalf("%+v", box.sent)
	}
}

func TestSweepFindsWorkspaceWithoutPlan(t *testing.T) {
	l := setup(t)
	l.Mail = &mailbox{}
	ws, _ := l.workspace(3)
	fits, _ := l.workspace(1)
	l.On = false
	l.sweep()
	l.On = true
	if st := l.state(l.Service, ws); st.OverSince != nil {
		t.Fatal("counted while plans are off")
	}
	l.sweep()
	if st := l.state(l.Service, ws); st.OverSince == nil || !st.OverSince.Equal(day0) {
		t.Errorf("over since %v", st.OverSince)
	}
	if st := l.state(l.Service, fits); st.OverSince != nil {
		t.Error("started for a workspace that fits")
	}
}
