-- Phones that receive a workspace's push notifications, one row per workspace
-- and Expo push token. The server reads them to deliver alerts for the
-- workspace; each person registers and removes only their own.
CREATE TABLE device_token (
  workspace_id uuid NOT NULL REFERENCES workspace ON DELETE CASCADE,
  user_id uuid NOT NULL REFERENCES "user" ON DELETE CASCADE,
  token text NOT NULL CHECK (char_length(token) BETWEEN 1 AND 255),
  platform text NOT NULL CHECK (platform IN ('ios', 'android')),
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (workspace_id, token),
  FOREIGN KEY (workspace_id, user_id) REFERENCES member (workspace_id, user_id) ON DELETE CASCADE
);
CREATE INDEX device_token_user ON device_token (workspace_id, user_id);
ALTER TABLE device_token ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant ON device_token USING (workspace_id = app_workspace()) WITH CHECK (workspace_id = app_workspace());
GRANT SELECT, INSERT, UPDATE, DELETE ON device_token TO lykeion_app;

-- When an Inbox item's push went out; the dispatcher claims each item once.
ALTER TABLE inbox_item ADD COLUMN pushed_at timestamptz;
