package handler

import (
	"context"
	"slices"
	"strings"

	"github.com/google/uuid"

	"lykeion/server/internal/store"
	db "lykeion/server/pkg/db/generated"
)

// checkWorkMachine refuses a study machine that isn't the person's own: a run
// on the study's work model is claimed only by its owner's computers.
func checkWorkMachine(ctx context.Context, tx *store.Tx, user uuid.UUID, machine *string) error {
	if machine == nil {
		return nil
	}
	rows, err := tx.Q.ListRuntimes(ctx, tx.WS)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(rows, func(r db.ListRuntimesRow) bool { return r.DaemonID == *machine && r.OwnerID == user }) {
		return cardInputError("A work model runs on your own computers. Choose one of yours.")
	}
	return nil
}

// checkWorkModel refuses a work model the person's own OpenCode doesn't list.
// tx must be that person's: the query reads app_user(). Empty is always valid.
func checkWorkModel(ctx context.Context, tx *store.Tx, user uuid.UUID, model string, machine *string) error {
	if model == "" {
		return nil
	}
	if !strings.HasPrefix(model, "openrouter/") || !agentModelPattern.MatchString(model) {
		return cardInputError("Choose an OpenRouter model for the work.")
	}
	if err := checkWorkMachine(ctx, tx, user, machine); err != nil {
		return err
	}
	listed, err := tx.Q.AristotleRuntimeModelAvailable(ctx, db.AristotleRuntimeModelAvailableParams{Harness: "opencode", Model: model})
	if err != nil {
		return err
	}
	if !listed {
		return cardInputError("OpenCode on your computers doesn't list this model. Choose another.")
	}
	return nil
}
