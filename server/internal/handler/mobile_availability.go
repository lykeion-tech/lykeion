package handler

import (
	"encoding/json"
	"net/http"
	"slices"
	"time"

	"lykeion/server/internal/middleware"
	"lykeion/server/pkg/agent"
	db "lykeion/server/pkg/db/generated"
)

type mobileModel struct {
	Value       string `json:"value"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

func (h *H) mobileAvailability(w http.ResponseWriter, r *http.Request) {
	tx := middleware.TxFrom(r.Context())
	harnesses := []string{}
	// Installed apps default to the first entry, which has always been Codex.
	order := []string{"codex", "claude"}
	for _, p := range agent.Providers {
		if !slices.Contains(order, p.Key) {
			order = append(order, p.Key)
		}
	}
	for _, name := range order {
		if agent.LabAvailability(name) != nil {
			continue
		}
		ok, err := tx.Q.AristotleRuntimeAvailable(r.Context(), db.AristotleRuntimeAvailableParams{Harness: name, RequireHealthy: true})
		if err != nil {
			fail(w, r, err)
			return
		}
		if ok {
			harnesses = append(harnesses, name)
		}
	}
	// The models the member's own healthy machines offer for each available CLI,
	// the same list the dashboard's Aristotle composer shows.
	models := map[string][]mobileModel{}
	runtimes, err := tx.Q.ListRuntimes(r.Context(), middleware.WorkspaceFrom(r.Context()).ID)
	if err != nil {
		fail(w, r, err)
		return
	}
	me := middleware.IdentityFrom(r.Context()).UserID
	for _, rt := range runtimes {
		if rt.OwnerID != me || rt.Status != "online" || rt.UnhealthyReason != nil || time.Since(rt.LastSeenAt) > time.Minute || !slices.Contains(harnesses, rt.Harness) {
			continue
		}
		var offered []mobileModel
		if json.Unmarshal(rt.Models, &offered) != nil {
			continue
		}
		for _, m := range offered {
			if m.Value != "" && !slices.ContainsFunc(models[rt.Harness], func(x mobileModel) bool { return x.Value == m.Value }) {
				models[rt.Harness] = append(models[rt.Harness], m)
			}
		}
	}
	writeJSON(w, 200, map[string]any{"harnesses": harnesses, "models": models, "capabilities": []string{"study-runs", "study-proposals", "study-suggestions", "study-proposal-properties", "aristotle-coresearch", "aristotle-models", "decisions-inbox", "study-comments", "push-devices", "study-transcript"}})
}
