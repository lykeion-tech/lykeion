-- The columns come back empty: the Workflow names they held are not restored.
ALTER TABLE card ADD COLUMN workflow text, ADD COLUMN workflow_release text;
