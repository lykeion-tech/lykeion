DROP TABLE plugin_oauth_state;
DROP INDEX workspace_mcp_server_plugin;
ALTER TABLE workspace_mcp_server DROP COLUMN connection_status, DROP COLUMN auth_kind, DROP COLUMN plugin_slug;
