package testutil

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

// Overfull gives a workspace one person more than the Researcher plan allows,
// since the given time.
func Overfull(t *testing.T, e *Env, ws uuid.UUID, since time.Time) {
	t.Helper()
	user := uuid.New()
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO "user" (id, email) VALUES ($1, $2)`, []any{user, user.String() + "@lab.test"}},
		{`INSERT INTO member (workspace_id, user_id, role) VALUES ($1, $2, 'member')`, []any{ws, user}},
		{`INSERT INTO workspace_plan (workspace_id, over_since) VALUES ($1, $2)`, []any{ws, since}},
	} {
		if _, err := e.Owner.Exec(t.Context(), q.sql, q.args...); err != nil {
			t.Fatal(err)
		}
	}
}

// Fit moves an overfull workspace to a plan that holds its people.
func Fit(t *testing.T, e *Env, ws uuid.UUID) {
	t.Helper()
	if _, err := e.Owner.Exec(t.Context(), `UPDATE workspace_plan SET plan = 'group', seats = 5, over_since = NULL WHERE workspace_id = $1`, ws); err != nil {
		t.Fatal(err)
	}
}
