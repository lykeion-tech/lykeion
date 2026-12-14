-- name: PlanState :one
SELECT COALESCE(p.plan, 'researcher')::text AS plan, COALESCE(p.seats, 1)::int AS seats,
  COALESCE(p.status, '')::text AS status, COALESCE(p.period, '')::text AS period,
  p.period_end, p.cancel_at, p.over_since, p.jev_on_at, COALESCE(NULLIF(u.name, ''), u.email, '')::text AS jev_on_by,
  COALESCE(p.stripe_customer, '')::text AS customer, COALESCE(p.stripe_subscription, '')::text AS subscription, COALESCE(p.apple_subscription, '')::text AS apple,
  (SELECT count(*) FROM member m WHERE m.workspace_id = w.id)::int AS members,
  (SELECT count(DISTINCT i.email) FROM workspace_invitation i
    WHERE i.workspace_id = w.id AND i.accepted_at IS NULL AND i.expires_at > now()
      AND NOT EXISTS (SELECT 1 FROM member m JOIN "user" mu ON mu.id = m.user_id
        WHERE m.workspace_id = w.id AND mu.email = i.email))::int AS pending
FROM workspace w LEFT JOIN workspace_plan p ON p.workspace_id = w.id LEFT JOIN "user" u ON u.id = p.jev_on_by
WHERE w.id = @workspace_id;

-- name: SetPlanOverSince :exec
INSERT INTO workspace_plan (workspace_id, over_since) VALUES (@workspace_id, @over_since)
ON CONFLICT (workspace_id) DO UPDATE SET over_since = excluded.over_since, over_notice = 0;

-- name: HasPendingInvitation :one
SELECT EXISTS (SELECT 1 FROM workspace_invitation
  WHERE workspace_id = @workspace_id AND email = @email AND accepted_at IS NULL AND expires_at > now());

-- name: PlanSweep :many
SELECT plan_sweep()::uuid AS workspace_id;

-- name: ApplePlanWorkspace :one
SELECT apple_plan_workspace(@original::text)::uuid AS workspace_id;

-- name: ApplePlansDue :many
SELECT apple_plans_due(@at::timestamptz)::uuid AS workspace_id;

-- Claims the right to send one email, so two servers send it once.
-- name: ClaimPlanNotice :execrows
UPDATE workspace_plan SET over_notice = @notice WHERE workspace_id = @workspace_id AND over_notice < @notice;

-- An empty customer keeps the one saved before.
-- name: SavePlan :exec
INSERT INTO workspace_plan (workspace_id, plan, seats, stripe_customer, stripe_subscription, apple_subscription, status, period, period_end, cancel_at)
VALUES (@workspace_id, @plan, @seats, @stripe_customer, @stripe_subscription, @apple_subscription, @status, @period, sqlc.narg(period_end), sqlc.narg(cancel_at))
ON CONFLICT (workspace_id) DO UPDATE SET plan = excluded.plan, seats = excluded.seats,
  stripe_customer = COALESCE(NULLIF(excluded.stripe_customer, ''), workspace_plan.stripe_customer),
  stripe_subscription = excluded.stripe_subscription, apple_subscription = excluded.apple_subscription,
  status = excluded.status, period = excluded.period, period_end = excluded.period_end, cancel_at = excluded.cancel_at;

-- name: InsertPlanCheckout :one
INSERT INTO plan_checkout (id, workspace_id, request_key, plan, period, params)
VALUES (@id, @workspace_id, @request_key, @plan, @period, @params) RETURNING *;

-- name: PlanCheckoutByRequest :one
SELECT * FROM plan_checkout WHERE workspace_id = @workspace_id AND request_key = @request_key;

-- name: PlanCheckout :one
SELECT * FROM plan_checkout WHERE workspace_id = @workspace_id AND id = @id;

-- name: OpenPlanCheckouts :many
SELECT * FROM plan_checkout WHERE workspace_id = @workspace_id AND status IN ('creating', 'open') ORDER BY created_at;

-- Saves Stripe's answer. A session already attached is never replaced, and a
-- finished purchase stays finished.
-- name: SetPlanCheckout :execrows
UPDATE plan_checkout SET status = CASE WHEN status = 'complete' THEN status ELSE @status END, session = @session,
  url = CASE WHEN @url::text = '' THEN url ELSE @url::text END
WHERE workspace_id = @workspace_id AND id = @id AND session IN ('', @session);

-- name: MarkStripeEvent :execrows
INSERT INTO stripe_event (id, workspace_id, type) VALUES (@id, @workspace_id, @type) ON CONFLICT (id) DO NOTHING;

-- name: SetPlanJev :exec
UPDATE workspace_plan SET jev_on_at = sqlc.narg(jev_on_at), jev_on_by = sqlc.narg(jev_on_by) WHERE workspace_id = @workspace_id;

-- name: JevUsed :one
SELECT COALESCE((SELECT requests FROM workspace_jev_usage WHERE workspace_id = @workspace_id AND month = @month::date), 0)::int;

-- Counts one request to TypeSafe. No row means it must not be sent: the plan
-- has no included Jev, it is off, or the month's allowance is used up.
-- name: CountJevRequest :execrows
INSERT INTO workspace_jev_usage (workspace_id, month, requests)
SELECT p.workspace_id, @month::date, 1 FROM workspace_plan p
WHERE p.workspace_id = @workspace_id AND p.plan IN ('lab', 'enterprise') AND p.jev_on_at IS NOT NULL
ON CONFLICT (workspace_id, month) DO UPDATE SET requests = workspace_jev_usage.requests + 1
  WHERE workspace_jev_usage.requests < @monthly::int;

-- name: RefundJevRequest :exec
UPDATE workspace_jev_usage SET requests = requests - 1 WHERE workspace_id = @workspace_id AND month = @month::date AND requests > 0;
