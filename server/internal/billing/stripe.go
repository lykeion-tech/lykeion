package billing

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/stripe/stripe-go/v87"

	db "lykeion/server/pkg/db/generated"
)

func (s *Service) init() {
	s.once.Do(func() {
		config := &stripe.BackendConfig{HTTPClient: &http.Client{Timeout: 10 * time.Second}, MaxNetworkRetries: stripe.Int64(1),
			EnableTelemetry: stripe.Bool(false), LeveledLogger: &stripe.LeveledLogger{Level: stripe.LevelNull}}
		if s.BaseURL != "" {
			config.URL = stripe.String(s.BaseURL)
		}
		s.stripe = stripe.NewClient(s.Key, stripe.WithBackends(stripe.NewBackendsWithConfig(config)))
		s.slots = make(chan struct{}, 2)
	})
}

// failed logs what Stripe refused, without the request, and returns
// ErrUnavailable.
func (s *Service) failed(ws uuid.UUID, doing string, err error) error {
	var e *stripe.Error
	if errors.As(err, &e) {
		slog.Error("Stripe refused", "doing", doing, "workspace", ws, "status", e.HTTPStatusCode, "code", e.Code, "param", e.Param, "request", e.RequestID)
	} else {
		slog.Error("Stripe did not answer", "doing", doing, "workspace", ws, "err", err)
	}
	return ErrUnavailable
}

func (s *Service) createSession(ctx context.Context, c db.PlanCheckout, p purchase) (*stripe.CheckoutSession, error) {
	ws, id := c.WorkspaceID.String(), c.ID.String()
	params := &stripe.CheckoutSessionCreateParams{
		Mode:              stripe.String(string(stripe.CheckoutSessionModeSubscription)),
		ManagedPayments:   &stripe.CheckoutSessionCreateManagedPaymentsParams{Enabled: stripe.Bool(true)},
		LineItems:         []*stripe.CheckoutSessionCreateLineItemParams{{Price: &p.Price, Quantity: stripe.Int64(1)}},
		ClientReferenceID: &id,
		Metadata:          map[string]string{"workspace_id": ws},
		SubscriptionData:  &stripe.CheckoutSessionCreateSubscriptionDataParams{Metadata: map[string]string{"workspace_id": ws, "checkout_id": id}},
		SuccessURL:        &p.SuccessURL,
		CancelURL:         &p.CancelURL,
	}
	if p.Customer != "" {
		params.Customer = &p.Customer
	}
	params.SetIdempotencyKey("lykeion-checkout-" + id)
	return s.stripe.V1CheckoutSessions.Create(ctx, params)
}

func (s *Service) session(ctx context.Context, id string) (*stripe.CheckoutSession, error) {
	return s.stripe.V1CheckoutSessions.Retrieve(ctx, id, nil)
}

func (s *Service) expireSession(ctx context.Context, id string) (*stripe.CheckoutSession, error) {
	return s.stripe.V1CheckoutSessions.Expire(ctx, id, nil)
}

func (s *Service) subscription(ctx context.Context, id string) (*stripe.Subscription, error) {
	return s.stripe.V1Subscriptions.Retrieve(ctx, id, nil)
}

func (s *Service) cancelSubscription(ctx context.Context, id string) (*stripe.Subscription, error) {
	return s.stripe.V1Subscriptions.Cancel(ctx, id, nil)
}

func (s *Service) portal(ctx context.Context, customer, back string, flow *stripe.BillingPortalSessionCreateFlowDataParams) (string, error) {
	params := &stripe.BillingPortalSessionCreateParams{Customer: &customer, ReturnURL: &back, FlowData: flow}
	p, err := s.stripe.V1BillingPortalSessions.Create(ctx, params)
	if err != nil {
		return "", err
	}
	return p.URL, nil
}
