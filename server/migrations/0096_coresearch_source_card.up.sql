ALTER TABLE coresearch_project
  ADD COLUMN source_card_id uuid,
  ADD FOREIGN KEY (workspace_id, source_card_id) REFERENCES card (workspace_id, id) ON DELETE SET NULL (source_card_id);
CREATE INDEX coresearch_project_source_card ON coresearch_project (workspace_id, source_card_id) WHERE source_card_id IS NOT NULL;
