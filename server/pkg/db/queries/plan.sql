-- name: PlanState :one
SELECT COALESCE(p.plan, 'researcher')::text AS plan, COALESCE(p.seats, 1)::int AS seats,
  COALESCE(p.status, '')::text AS status, COALESCE(p.period, '')::text AS period,
  p.period_end, p.cancel_at, p.over_since, p.jev_on_at,
  COALESCE(p.stripe_customer, '')::text AS customer, COALESCE(p.stripe_subscription, '')::text AS subscription,
  (SELECT count(*) FROM member m WHERE m.workspace_id = w.id)::int AS members,
  (SELECT count(DISTINCT i.email) FROM workspace_invitation i
    WHERE i.workspace_id = w.id AND i.accepted_at IS NULL AND i.expires_at > now())::int AS pending
FROM workspace w LEFT JOIN workspace_plan p ON p.workspace_id = w.id
WHERE w.id = @workspace_id;

-- name: SetPlanOverSince :exec
INSERT INTO workspace_plan (workspace_id, over_since) VALUES (@workspace_id, @over_since)
ON CONFLICT (workspace_id) DO UPDATE SET over_since = excluded.over_since, over_notice = 0;

-- name: HasPendingInvitation :one
SELECT EXISTS (SELECT 1 FROM workspace_invitation
  WHERE workspace_id = @workspace_id AND email = @email AND accepted_at IS NULL AND expires_at > now());
