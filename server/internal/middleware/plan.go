package middleware

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"lykeion/server/internal/plan"
	"lykeion/server/internal/store"
	db "lykeion/server/pkg/db/generated"
)

// readOnlyRoutes are the writes that still work in a read-only workspace: they
// make it fit its plan, stop work, take access away, or touch only the person's
// own account. POST /api/coresearch/bootstrap refuses a first conversation itself.
var readOnlyRoutes = routes(
	"DELETE /api/workspaces/{id}", "DELETE /api/workspaces/{id}/members/{user}", "POST /api/workspaces/{id}/leave",
	"DELETE /api/workspaces/{id}/invitations/{inv}", "DELETE /api/workspaces/{id}/research-profile",
	"POST /api/workspaces/{id}/plan/*", "PUT /api/workspaces/{id}/plan/*",

	"PATCH /api/me", "DELETE /api/me", "PUT /api/me/*", "POST /api/me/*", "DELETE /api/me/*", "POST /api/cli-token", "POST /api/tokens", "DELETE /api/tokens/{id}",
	"POST /api/feedback", "POST /daemon/storage", "POST /api/workspaces", "POST /api/invitations/{token}/accept",
	"POST /api/decisions/{id}/read", "PUT /api/mobile/devices", "DELETE /api/mobile/devices/{token}",
	"POST /api/coresearch/projects/{project}/docs/{file}/cursor", "POST /api/coresearch/bootstrap",

	"POST /api/agent-runs/{id}/cancel", "POST /api/cards/{id}/stop", "POST /api/autoresearch/{id}/pause",
	"POST /api/coresearch/projects/{project}/chats/{chat}/turns/{run}/cancel", "POST /api/lab/chats/{id}/questions/{question}/cancel",

	"DELETE /api/slack", "DELETE /api/slack/binding", "DELETE /api/github/connections/{installation}",
	"PUT /api/runtimes/{id}/sharing", "DELETE /api/runtimes/{id}", "DELETE /api/coresearch/projects/{project}/members/{user}",
	"DELETE /api/shares",
)

// phoneRoutes are the phone requests that belong to the person, not to the
// workspace the phone has open, and the plan routes a lab on Researcher needs
// to buy its first plan.
var phoneRoutes = routes("GET /api/me", "PATCH /api/me", "DELETE /api/me", "GET /api/me/*", "PUT /api/me/*",
	"GET /api/workspaces", "POST /api/workspaces", "DELETE /api/mobile/devices/{token}",
	"GET /api/workspaces/{id}/plan", "POST /api/workspaces/{id}/plan/apple/prepare", "POST /api/workspaces/{id}/plan/apple")

func routes(list ...string) func(*http.Request) bool {
	r := chi.NewRouter()
	for _, route := range list {
		method, path, _ := strings.Cut(route, " ")
		r.Method(method, path, http.NotFoundHandler())
	}
	return func(req *http.Request) bool {
		return r.Match(chi.NewRouteContext(), req.Method, req.URL.EscapedPath())
	}
}

// PlanGate refuses writes to a read-only workspace and phone requests to a
// workspace whose plan has no phone app. It says nothing to people outside the
// workspace: the handlers answer those.
func PlanGate(st *store.Store, plans func() *plan.Service) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p, id := plans(), IdentityFrom(r.Context())
			phone := id.Mobile && !phoneRoutes(r)
			write := r.Method != http.MethodGet && r.Method != http.MethodHead && !readOnlyRoutes(r)
			raw := FromHeader(r)
			if rest, ok := strings.CutPrefix(r.URL.Path, "/api/workspaces/"); ok {
				raw, _, _ = strings.Cut(rest, "/")
			}
			ws, err := uuid.Parse(raw)
			if p == nil || !p.On || err != nil || !phone && !write || strings.HasPrefix(r.URL.Path, "/api/daemon/") {
				next.ServeHTTP(w, r)
				return
			}
			var state plan.State
			member := false
			err = st.InWorkspace(r.Context(), ws, id.UserID, func(tx *store.Tx) error {
				_, err := tx.Q.GetMember(r.Context(), db.GetMemberParams{WorkspaceID: ws, UserID: id.UserID})
				if errors.Is(err, pgx.ErrNoRows) {
					return nil
				}
				if err != nil {
					return err
				}
				member = true
				state, err = p.State(r.Context(), tx)
				return err
			})
			switch {
			case err != nil:
				slog.Error("plan check failed", "err", err)
				deny(w, 500, "internal error")
			case member && phone && !state.Phone():
				denyPlan(w, "plan_phone", "The phone app needs a Group or Lab plan.")
			case member && write && state.ReadOnly(p.Clock()):
				denyPlan(w, "plan_read_only", plan.ErrReadOnly.Error())
			default:
				next.ServeHTTP(w, r)
			}
		})
	}
}

func denyPlan(w http.ResponseWriter, code, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusPaymentRequired)
	json.NewEncoder(w).Encode(map[string]string{"error": msg, "code": code})
}
