-- This forgets which labs Apple bills, and they go back to Researcher. Save
-- them first: SELECT workspace_id, apple_subscription FROM workspace_plan
-- WHERE apple_subscription <> '';
-- workspace_plan had no comment before 0108.
DROP FUNCTION apple_plans_due(timestamptz);
DROP FUNCTION apple_plan_workspace(text);
COMMENT ON TABLE workspace_plan IS NULL;
DROP INDEX workspace_plan_apple;
ALTER TABLE workspace_plan DROP COLUMN apple_subscription;
