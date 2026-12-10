package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"lykeion/server/internal/plan"
	"lykeion/server/internal/store"
)

var errPlanUsage = errors.New("usage: server plan set <workspace-id> --seats <people>\n       server plan off <workspace-id>")

// runPlan puts a workspace on Enterprise, or back on Researcher, by hand.
func runPlan(ctx context.Context, getenv func(string) string, args []string, out io.Writer) error {
	if len(args) < 2 {
		return errPlanUsage
	}
	ws, err := uuid.Parse(args[1])
	if err != nil {
		return errPlanUsage
	}
	flags := flag.NewFlagSet("plan", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	seats := flags.Int("seats", 0, "")
	if err := flags.Parse(args[2:]); err != nil || flags.NArg() > 0 || (args[0] == "set") != (*seats > 0) || args[0] != "set" && args[0] != "off" {
		return errPlanUsage
	}
	pool, err := pgxpool.New(ctx, getenv("DATABASE_URL"))
	if err != nil {
		return fmt.Errorf("DATABASE_URL: %w", err)
	}
	defer pool.Close()
	s := &plan.Service{Store: &store.Store{Pool: pool}, On: true}
	if err := s.SetEnterprise(ctx, ws, *seats); errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("no workspace %s", ws)
	} else if err != nil {
		return err
	}
	var st plan.State
	if err := s.Store.InWorkspace(ctx, ws, uuid.Nil, func(tx *store.Tx) error {
		st, err = s.State(ctx, tx)
		return err
	}); err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "%s: %s, %d of %d people\n", ws, st.Plan, st.Members, st.Seats)
	return err
}
