-- What each workspace pays for. No row means the Researcher plan. Only the
-- server writes these: from Stripe, or from the Enterprise command.
CREATE TABLE workspace_plan (
  workspace_id uuid PRIMARY KEY REFERENCES workspace ON DELETE CASCADE,
  plan text NOT NULL DEFAULT 'researcher' CHECK (plan IN ('researcher', 'group', 'lab', 'enterprise')),
  seats int NOT NULL DEFAULT 1 CHECK (seats > 0),
  stripe_customer text NOT NULL DEFAULT '',
  stripe_subscription text NOT NULL DEFAULT '',
  status text NOT NULL DEFAULT '', -- the subscription's status, as Stripe names it
  period text NOT NULL DEFAULT '' CHECK (period IN ('', 'month', 'year')),
  period_end timestamptz,
  cancel_at timestamptz,
  over_since timestamptz, -- since when more people than seats
  over_notice smallint NOT NULL DEFAULT 0, -- emails sent about it: 0, 1 or 2
  jev_on_at timestamptz,
  jev_on_by uuid REFERENCES "user" ON DELETE SET NULL
);
CREATE UNIQUE INDEX workspace_plan_customer ON workspace_plan (stripe_customer) WHERE stripe_customer <> '';
ALTER TABLE workspace_plan ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant ON workspace_plan USING (workspace_id = app_workspace()) WITH CHECK (workspace_id = app_workspace());
GRANT SELECT, INSERT, UPDATE, DELETE ON workspace_plan TO lykeion_app;

-- Requests to TypeSafe on the server's key, per calendar month in UTC.
CREATE TABLE workspace_jev_usage (
  workspace_id uuid NOT NULL REFERENCES workspace ON DELETE CASCADE,
  month date NOT NULL,
  requests int NOT NULL DEFAULT 0,
  PRIMARY KEY (workspace_id, month)
);
ALTER TABLE workspace_jev_usage ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant ON workspace_jev_usage USING (workspace_id = app_workspace()) WITH CHECK (workspace_id = app_workspace());
GRANT SELECT, INSERT, UPDATE, DELETE ON workspace_jev_usage TO lykeion_app;

-- Workspaces the hourly check looks at: more people than seats, or marked so.
CREATE FUNCTION plan_sweep() RETURNS SETOF uuid
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public AS $$
  SELECT w.id FROM workspace w LEFT JOIN workspace_plan p ON p.workspace_id = w.id
  WHERE p.over_since IS NOT NULL
     OR (SELECT count(*) FROM member m WHERE m.workspace_id = w.id) > COALESCE(p.seats, 1)
$$;
REVOKE ALL ON FUNCTION plan_sweep() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION plan_sweep() TO lykeion_app;
