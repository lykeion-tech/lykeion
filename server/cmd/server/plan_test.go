package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/google/uuid"

	"lykeion/server/internal/testutil"
)

func TestEnterpriseCommand(t *testing.T) {
	env := testutil.Setup(t)
	ws := uuid.New()
	if _, err := env.Owner.Exec(t.Context(), `INSERT INTO workspace (id, slug, name) VALUES ($1, 'lab', 'Lab')`, ws); err != nil {
		t.Fatal(err)
	}
	getenv := func(k string) string { return map[string]string{"DATABASE_URL": env.AppURL}[k] }
	cmd := func(args ...string) (string, error) {
		var out bytes.Buffer
		err := runPlan(t.Context(), getenv, args, &out)
		return out.String(), err
	}
	want := func(plan string, seats int) {
		t.Helper()
		var p string
		var n int
		if err := env.Owner.QueryRow(t.Context(), `SELECT plan, seats FROM workspace_plan WHERE workspace_id = $1`, ws).Scan(&p, &n); err != nil || p != plan || n != seats {
			t.Errorf("%s with %d seats, %v; want %s with %d", p, n, err, plan, seats)
		}
	}
	if out, err := cmd("set", ws.String(), "--seats", "25"); err != nil || !strings.Contains(out, "enterprise") || !strings.Contains(out, "25") {
		t.Errorf("set: %q %v", out, err)
	}
	want("enterprise", 25)
	if out, err := cmd("off", ws.String()); err != nil || !strings.Contains(out, "researcher") {
		t.Errorf("off: %q %v", out, err)
	}
	want("researcher", 1)

	for _, args := range [][]string{{}, {"set"}, {"set", "lab", "--seats", "25"}, {"set", ws.String()}, {"set", ws.String(), "--seats", "0"},
		{"set", ws.String(), "--seats", "x"}, {"set", uuid.NewString(), "--seats", "25"}, {"off"}, {"off", ws.String(), "now"}, {"drop", ws.String()}} {
		if _, err := cmd(args...); err == nil {
			t.Errorf("%v accepted", args)
		}
	}
	if _, err := cmd("set", ws.String(), "--seats", "0"); err == nil || !strings.Contains(err.Error(), "usage: server plan") {
		t.Errorf("no usage: %v", err)
	}

	if _, err := env.Owner.Exec(t.Context(), `UPDATE workspace_plan SET plan = 'lab', seats = 10, stripe_subscription = 'sub_1', status = 'past_due' WHERE workspace_id = $1`, ws); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"set", ws.String(), "--seats", "25"}, {"off", ws.String()}} {
		if _, err := cmd(args...); err == nil || !strings.Contains(err.Error(), "subscription") {
			t.Errorf("%v with a live subscription: %v", args, err)
		}
	}
	want("lab", 10)
}
