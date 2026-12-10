-- One purchase someone started. It is saved before Stripe is asked, so a lost
-- answer is asked for again with the same key (the id) and the same parameters.
CREATE TABLE plan_checkout (
  id uuid PRIMARY KEY,
  workspace_id uuid NOT NULL REFERENCES workspace ON DELETE CASCADE,
  request_key uuid NOT NULL, -- the browser's key for one click
  plan text NOT NULL CHECK (plan IN ('group', 'lab')),
  period text NOT NULL CHECK (period IN ('month', 'year')),
  params jsonb NOT NULL, -- what Stripe was asked
  session text NOT NULL DEFAULT '', -- Stripe's checkout session
  url text NOT NULL DEFAULT '',
  status text NOT NULL DEFAULT 'creating' CHECK (status IN ('creating', 'open', 'complete', 'expired', 'failed')),
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (workspace_id, request_key)
);
CREATE UNIQUE INDEX plan_checkout_session ON plan_checkout (session) WHERE session <> '';
ALTER TABLE plan_checkout ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant ON plan_checkout USING (workspace_id = app_workspace()) WITH CHECK (workspace_id = app_workspace());
GRANT SELECT, INSERT, UPDATE, DELETE ON plan_checkout TO lykeion_app;

-- Stripe's notifications already applied, saved with the change they made.
CREATE TABLE stripe_event (
  id text PRIMARY KEY,
  workspace_id uuid NOT NULL REFERENCES workspace ON DELETE CASCADE,
  type text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX stripe_event_workspace ON stripe_event (workspace_id);
ALTER TABLE stripe_event ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant ON stripe_event USING (workspace_id = app_workspace()) WITH CHECK (workspace_id = app_workspace());
GRANT SELECT, INSERT, UPDATE, DELETE ON stripe_event TO lykeion_app;
