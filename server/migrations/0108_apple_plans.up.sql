-- A workspace's plan can come from Apple as well as Stripe. apple_subscription
-- is the original transaction id of the owner's Apple subscription.
ALTER TABLE workspace_plan ADD COLUMN apple_subscription text NOT NULL DEFAULT '';
CREATE UNIQUE INDEX workspace_plan_apple ON workspace_plan (apple_subscription) WHERE apple_subscription <> '';
COMMENT ON TABLE workspace_plan IS 'What each workspace pays for. No row means the Researcher plan. Only the server writes these: from Stripe, Apple or the Enterprise command.';

-- The workspace that holds an Apple subscription, whoever asks.
CREATE FUNCTION apple_plan_workspace(original text) RETURNS SETOF uuid
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public AS $$
  SELECT workspace_id FROM workspace_plan WHERE apple_subscription = original AND original <> ''
$$;
REVOKE ALL ON FUNCTION apple_plan_workspace(text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION apple_plan_workspace(text) TO lykeion_app;

-- Workspaces whose Apple plan is past its period end by over an hour, or in
-- billing retry, where a renewal may come without a notification.
CREATE FUNCTION apple_plans_due(at timestamptz) RETURNS SETOF uuid
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public AS $$
  SELECT workspace_id FROM workspace_plan
  WHERE apple_subscription <> '' AND (status = 'unpaid'
    OR status IN ('active', 'trialing', 'past_due') AND period_end < at - interval '1 hour')
$$;
REVOKE ALL ON FUNCTION apple_plans_due(timestamptz) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION apple_plans_due(timestamptz) TO lykeion_app;
