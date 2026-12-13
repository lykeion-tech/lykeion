DROP FUNCTION apple_plans_due(timestamptz);
DROP FUNCTION apple_plan_workspace(text);
COMMENT ON TABLE workspace_plan IS NULL;
DROP INDEX workspace_plan_apple;
ALTER TABLE workspace_plan DROP COLUMN apple_subscription;
