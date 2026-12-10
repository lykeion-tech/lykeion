package handler

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"

	"lykeion/server/internal/billing"
	"lykeion/server/internal/middleware"
	"lykeion/server/internal/plan"
	"lykeion/server/internal/store"
	db "lykeion/server/pkg/db/generated"
)

// planView is a workspace's plan as its members see it. The last four fields
// are for owners only.
type planView struct {
	On         bool       `json:"on"`
	Plan       string     `json:"plan"`
	Seats      int        `json:"seats"`
	Members    int        `json:"members"`
	Pending    int        `json:"pending"`
	ReadOnlyAt *time.Time `json:"read_only_at"`
	ReadOnly   bool       `json:"read_only"`
	Jev        planJev    `json:"jev"`

	Status    string     `json:"status,omitempty"`
	Period    string     `json:"period,omitempty"`
	PeriodEnd *time.Time `json:"period_end,omitempty"`
	CancelAt  *time.Time `json:"cancel_at,omitempty"`
}

type planJev struct {
	Available bool `json:"available"`
}

// ownerTx is memberTx for owners only.
func (h *H) ownerTx(r *http.Request, ws uuid.UUID, fn func(*store.Tx) error) error {
	return h.memberTx(r, ws, true, func(tx *store.Tx) error {
		m, err := tx.Q.GetMember(r.Context(), db.GetMemberParams{WorkspaceID: ws, UserID: user(r)})
		if err != nil {
			return err
		}
		if m.Role != "owner" {
			return middleware.ErrForbidden
		}
		return fn(tx)
	})
}

func planFail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, middleware.ErrForbidden):
		writeErr(w, 403, "owners only")
	case errors.Is(err, billing.ErrUnknownPlan):
		writeErr(w, 400, err.Error())
	case errors.Is(err, billing.ErrSubscribed), errors.Is(err, billing.ErrEnterprise), errors.Is(err, billing.ErrChanged),
		errors.Is(err, billing.ErrEnded), errors.Is(err, billing.ErrNoCustomer):
		writeErr(w, 409, err.Error())
	case errors.Is(err, billing.ErrUnavailable):
		writeErr(w, 503, err.Error())
	default:
		fail(w, r, err)
	}
}

func (h *H) getPlan(w http.ResponseWriter, r *http.Request) {
	ws, ok := logoWorkspace(w, r)
	if !ok {
		return
	}
	var st plan.State
	role := ""
	if err := h.memberTx(r, ws, false, func(tx *store.Tx) error {
		m, err := tx.Q.GetMember(r.Context(), db.GetMemberParams{WorkspaceID: ws, UserID: user(r)})
		if err != nil {
			return err
		}
		role = m.Role
		st, err = h.Plan.State(r.Context(), tx)
		return err
	}); err != nil {
		planFail(w, r, err)
		return
	}
	if !st.On {
		writeJSON(w, 200, map[string]bool{"on": false})
		return
	}
	out := planView{On: true, Plan: st.Plan, Seats: st.Seats, Members: st.Members, Pending: st.Pending,
		ReadOnlyAt: st.ReadOnlyAt(), ReadOnly: st.ReadOnly(h.Plan.Clock())}
	if role == "owner" {
		out.Status, out.Period, out.PeriodEnd, out.CancelAt = st.Status, st.Period, st.PeriodEnd, st.CancelAt
	}
	writeJSON(w, 200, out)
}

// planOwner lets a workspace's owner go on to Stripe, at most perHour times.
func (h *H) planOwner(w http.ResponseWriter, r *http.Request, action string, perHour int) (uuid.UUID, bool) {
	if h.Billing == nil {
		writeErr(w, 404, "not found")
		return uuid.Nil, false
	}
	ws, ok := logoWorkspace(w, r)
	if !ok {
		return ws, false
	}
	if err := h.ownerTx(r, ws, func(*store.Tx) error { return nil }); err != nil {
		planFail(w, r, err)
		return ws, false
	}
	return ws, !h.limited(w, r, map[string]int{"plan:" + action + ":" + ws.String(): perHour})
}

func (h *H) planCheckout(w http.ResponseWriter, r *http.Request) {
	ws, ok := h.planOwner(w, r, "checkout", 20)
	if !ok {
		return
	}
	var in struct {
		Plan       string    `json:"plan"`
		Period     string    `json:"period"`
		RequestKey uuid.UUID `json:"request_key"`
	}
	if err := readJSON(r, &in); err != nil || in.RequestKey == uuid.Nil {
		writeErr(w, 400, "plan, period and request_key are required")
		return
	}
	url, err := h.Billing.Checkout(r.Context(), ws, in.RequestKey, in.Plan, in.Period)
	if err != nil {
		planFail(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]string{"url": url})
}

func (h *H) planPortal(w http.ResponseWriter, r *http.Request) {
	ws, ok := h.planOwner(w, r, "portal", 60)
	if !ok {
		return
	}
	url, err := h.Billing.Portal(r.Context(), ws)
	if err != nil {
		planFail(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]string{"url": url})
}

// planRefresh asks Stripe where the plan stands, for an owner coming back
// from paying before the notification arrived.
func (h *H) planRefresh(w http.ResponseWriter, r *http.Request) {
	ws, ok := h.planOwner(w, r, "refresh", 120)
	if !ok {
		return
	}
	if err := h.Billing.Sync(r.Context(), ws); err != nil {
		planFail(w, r, err)
		return
	}
	h.getPlan(w, r)
}

func (h *H) stripeWebhook(w http.ResponseWriter, r *http.Request) {
	if h.Billing == nil {
		writeErr(w, 404, "not found")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxWebhookBody))
	if err != nil {
		writeErr(w, 400, "unreadable body")
		return
	}
	switch err := h.Billing.Event(r.Context(), body, r.Header.Get("Stripe-Signature")); {
	case errors.Is(err, billing.ErrSignature):
		writeErr(w, 400, err.Error())
	case err != nil:
		slog.Error("Stripe notification failed", "err", err)
		writeErr(w, 500, "try again later") // Stripe sends it again
	default:
		w.WriteHeader(200)
	}
}
