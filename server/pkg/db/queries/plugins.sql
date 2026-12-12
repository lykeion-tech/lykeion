-- name: ListPluginServers :many
SELECT s.id, s.plugin_slug, s.auth_kind, s.connection_status, s.revision, s.created_by, COALESCE(NULLIF(u.name, ''), u.email) AS connected_by_name, s.updated_at,
       s.config_ciphertext
FROM workspace_mcp_server s JOIN "user" u ON u.id = s.created_by
WHERE s.workspace_id = @workspace_id AND s.plugin_slug IS NOT NULL
ORDER BY s.plugin_slug;

-- name: LockPluginServer :one
SELECT * FROM workspace_mcp_server WHERE workspace_id = @workspace_id AND plugin_slug = @plugin_slug FOR UPDATE;

-- name: InsertPluginServer :one
INSERT INTO workspace_mcp_server (workspace_id, id, name, transport, config_ciphertext, created_by, plugin_slug, auth_kind)
VALUES (@workspace_id, @id, @name, @transport, @config_ciphertext, @created_by, @plugin_slug, @auth_kind)
RETURNING id, plugin_slug, auth_kind, connection_status, revision, created_by, updated_at;

-- name: UpdatePluginServer :one
UPDATE workspace_mcp_server
SET transport = @transport, config_ciphertext = @config_ciphertext, auth_kind = @auth_kind, connection_status = 'connected',
    created_by = @created_by, revision = revision + 1, updated_at = now()
WHERE workspace_id = @workspace_id AND id = @id AND revision = @expected_revision AND plugin_slug IS NOT NULL
RETURNING id, plugin_slug, auth_kind, connection_status, revision, created_by, updated_at;

-- name: GetWorkspaceMCPServerSealed :one
SELECT config_ciphertext, revision, connection_status, plugin_slug FROM workspace_mcp_server WHERE workspace_id = @workspace_id AND id = @id;

-- A token refresh changes the stored bundle only: no revision bump, and updated_at keeps the time of the last connect.
-- name: SaveRefreshedPluginConfig :execrows
UPDATE workspace_mcp_server SET config_ciphertext = @config_ciphertext
WHERE workspace_id = @workspace_id AND id = @id AND revision = @expected_revision AND plugin_slug IS NOT NULL;

-- name: MarkPluginNeedsReconnect :one
UPDATE workspace_mcp_server SET connection_status = 'needs_reconnect'
WHERE workspace_id = @workspace_id AND id = @id AND plugin_slug IS NOT NULL AND connection_status <> 'needs_reconnect'
RETURNING plugin_slug;

-- name: DeleteExpiredPluginOAuthStates :exec
DELETE FROM plugin_oauth_state WHERE workspace_id = @workspace_id AND expires_at < now();

-- name: InsertPluginOAuthState :one
INSERT INTO plugin_oauth_state (workspace_id, id, user_id, plugin_slug, pending_ciphertext, expires_at)
VALUES (@workspace_id, @id, @user_id, @plugin_slug, @pending_ciphertext, now() + interval '10 minutes')
RETURNING id, expires_at;

-- Consuming is one statement, so a replayed callback finds nothing.
-- name: ConsumePluginOAuthState :one
UPDATE plugin_oauth_state SET consumed_at = now()
WHERE workspace_id = @workspace_id AND id = @id AND user_id = @user_id AND expires_at > now() AND consumed_at IS NULL
RETURNING plugin_slug, pending_ciphertext;
