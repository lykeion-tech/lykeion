-- Plugins: workspace_mcp_server rows can belong to a catalog app, and OAuth sign-ins wait in plugin_oauth_state.
ALTER TABLE workspace_mcp_server
  ADD COLUMN plugin_slug text CHECK (plugin_slug ~ '^[a-z0-9][a-z0-9-]{0,40}$'),
  ADD COLUMN auth_kind text NOT NULL DEFAULT 'manual'
    CHECK (auth_kind IN ('manual', 'oauth', 'key', 'local')),
  ADD COLUMN connection_status text NOT NULL DEFAULT 'connected'
    CHECK (connection_status IN ('connected', 'needs_reconnect'));
CREATE UNIQUE INDEX workspace_mcp_server_plugin
  ON workspace_mcp_server (workspace_id, plugin_slug) WHERE plugin_slug IS NOT NULL;

CREATE TABLE plugin_oauth_state (
  workspace_id uuid NOT NULL REFERENCES workspace ON DELETE CASCADE,
  id uuid NOT NULL DEFAULT gen_random_uuid(),
  user_id uuid NOT NULL REFERENCES "user" ON DELETE CASCADE,
  plugin_slug text NOT NULL,
  pending_ciphertext bytea NOT NULL CHECK (octet_length(pending_ciphertext) >= 29), -- sealed: verifier, tenant, endpoints, client, scope
  expires_at timestamptz NOT NULL,
  consumed_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (workspace_id, id)
);
ALTER TABLE plugin_oauth_state ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant ON plugin_oauth_state USING (workspace_id = app_workspace()) WITH CHECK (workspace_id = app_workspace());
GRANT SELECT, INSERT, UPDATE, DELETE ON plugin_oauth_state TO lykeion_app;
