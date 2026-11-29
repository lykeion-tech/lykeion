-- JSONB cannot store a JSON string containing U+0000. Keep the original
-- message here when content needs a PostgreSQL-safe projection for previews.
ALTER TABLE agent_run_message ADD COLUMN raw_content json;
