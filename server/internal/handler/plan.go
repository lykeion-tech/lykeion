package handler

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"lykeion/server/internal/billing"
	"lykeion/server/internal/middleware"
	"lykeion/server/internal/plan"
	"lykeion/server/internal/store"
	db "lykeion/server/pkg/db/generated"
)

// planView is a workspace's plan as its members see it. The last five fields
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
	Seller    string     `json:"seller,omitempty"`
}

// planJev is included Jev. Who turned it on and how much is used are for
// owners only.
type planJev struct {
	Available bool   `json:"available"`
	On        bool   `json:"on"`
	By        string `json:"by,omitempty"`
	Used      *int   `json:"used,omitempty"`
	Limit     int    `json:"limit,omitempty"`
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
	case errors.Is(err, billing.ErrUnknownPlan), errors.Is(err, errJevAnswer):
		writeErr(w, 400, err.Error())
	case errors.Is(err, billing.ErrSubscribed), errors.Is(err, billing.ErrEnterprise), errors.Is(err, billing.ErrChanged),
		errors.Is(err, billing.ErrEnded), errors.Is(err, billing.ErrNoCustomer), errors.Is(err, plan.ErrNoIncludedJev):
		writeErr(w, 409, err.Error())
	case errors.Is(err, billing.ErrAppleOther):
		writePlanCode(w, 409, "apple_other_lab", err)
	case errors.Is(err, billing.ErrAppleRenews):
		writePlanCode(w, 409, "plan_apple", err)
	case errors.Is(err, billing.ErrAppleRefused):
		writePlanCode(w, 409, "apple_refused", err)
	case errors.Is(err, billing.ErrAppleUnknown):
		writePlanCode(w, 404, "apple_unknown", err)
	case errors.Is(err, billing.ErrUnavailable), errors.Is(err, billing.ErrAppleUnavailable):
		writeErr(w, 503, err.Error())
	default:
		fail(w, r, err)
	}
}

func writePlanCode(w http.ResponseWriter, status int, code string, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error(), "code": code})
}

func (h *H) getPlan(w http.ResponseWriter, r *http.Request) {
	ws, ok := logoWorkspace(w, r)
	if !ok {
		return
	}
	var st plan.State
	role, used := "", 0
	if err := h.memberTx(r, ws, false, func(tx *store.Tx) error {
		m, err := tx.Q.GetMember(r.Context(), db.GetMemberParams{WorkspaceID: ws, UserID: user(r)})
		if err != nil {
			return err
		}
		role = m.Role
		if st, err = h.Plan.State(r.Context(), tx); err != nil || !st.On {
			return err
		}
		used, err = h.Plan.JevUsed(r.Context(), tx)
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
	out.Jev.Available = h.Plan.OffersJev(st)
	out.Jev.On = out.Jev.Available && st.JevOnAt != nil
	if role == "owner" {
		out.Status, out.Period, out.PeriodEnd, out.CancelAt, out.Seller = st.Status, st.Period, st.PeriodEnd, st.CancelAt, st.Seller()
		if out.Jev.On {
			out.Jev.By, out.Jev.Used, out.Jev.Limit = st.JevOnBy, &used, h.Plan.JevLimit
		}
	}
	writeJSON(w, 200, out)
}

// planOwner lets a workspace's owner go on to Stripe, at most perHour times.
func (h *H) planOwner(w http.ResponseWriter, r *http.Request, action string, perHour int) (uuid.UUID, bool) {
	if h.Billing == nil || strings.HasPrefix(action, "apple") && h.Billing.Apple == nil {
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
	// Older desktop apps send no body: they get the billing page's home.
	var in struct {
		Flow string `json:"flow"`
	}
	if err := readJSON(r, &in); err != nil && !errors.Is(err, io.EOF) ||
		in.Flow != "" && in.Flow != "plan" && in.Flow != "payment" && in.Flow != "cancel" {
		writeErr(w, 400, "flow must be plan, payment or cancel")
		return
	}
	url, err := h.Billing.Portal(r.Context(), ws, in.Flow)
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

var errJevAnswer = errors.New("on is required")

// planSetJev turns included Jev on or off. Turning it on sends the studies of
// everyone without a key to TypeSafe, so only an owner decides it.
func (h *H) planSetJev(w http.ResponseWriter, r *http.Request) {
	ws, ok := logoWorkspace(w, r)
	if !ok {
		return
	}
	var in struct {
		On *bool `json:"on"`
	}
	unread := readJSON(r, &in)
	if err := h.ownerTx(r, ws, func(tx *store.Tx) error {
		if unread != nil || in.On == nil {
			return errJevAnswer
		}
		if h.Plan == nil {
			return plan.ErrNoIncludedJev
		}
		return h.Plan.SetJev(r.Context(), tx, user(r), *in.On)
	}); err != nil {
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

// planApplePrepare runs before Apple's payment sheet. The account token Apple
// signs into the purchase is the workspace's id, so a purchase names its lab.
func (h *H) planApplePrepare(w http.ResponseWriter, r *http.Request) {
	ws, ok := h.planOwner(w, r, "apple-prepare", 20)
	if !ok {
		return
	}
	if err := h.Billing.PrepareApple(r.Context(), ws); err != nil {
		planFail(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]string{"account_token": ws.String()})
}

// planAppleSubmit applies the purchase an owner's phone made. Only what Apple
// answers about the transaction counts, never what the phone says.
func (h *H) planAppleSubmit(w http.ResponseWriter, r *http.Request) {
	ws, ok := h.planOwner(w, r, "apple", 120)
	if !ok {
		return
	}
	var in struct {
		TransactionID string `json:"transaction_id"`
	}
	if err := readJSON(r, &in); err != nil || in.TransactionID == "" {
		writeErr(w, 400, "transaction_id is required")
		return
	}
	if err := h.Billing.SubmitApple(r.Context(), ws, in.TransactionID); err != nil {
		planFail(w, r, err)
		return
	}
	h.getPlan(w, r)
}

func (h *H) appleWebhook(w http.ResponseWriter, r *http.Request) {
	if h.Billing == nil || h.Billing.Apple == nil {
		writeErr(w, 404, "not found")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxWebhookBody))
	if err != nil {
		writeErr(w, 400, "unreadable body")
		return
	}
	allow := func() bool {
		ok, err := h.Limit.Allow(r.Context(), "apple-unknown", 60, time.Minute)
		return err == nil && ok
	}
	if err := h.Billing.AppleEvent(r.Context(), body, allow); err != nil {
		slog.Error("Apple notification failed", "err", err)
		writeErr(w, 503, "try again later") // Apple sends it again
		return
	}
	w.WriteHeader(200)
}
