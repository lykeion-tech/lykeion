-- Cowrite comments can be answered. A reply is a comment of the same file
-- whose parent_id names the comment it answers. Deleting a comment keeps its
-- replies: they stay as comments of the same passage, with parent_id cleared.
-- The column list keeps workspace_id, part of the composite key, as it is.
ALTER TABLE coresearch_comment ADD COLUMN parent_id uuid,
  ADD CONSTRAINT coresearch_comment_parent_fkey FOREIGN KEY (workspace_id, parent_id)
    REFERENCES coresearch_comment (workspace_id, id) ON DELETE SET NULL (parent_id),
  ADD CONSTRAINT coresearch_comment_parent_not_self CHECK (parent_id IS DISTINCT FROM id);
CREATE INDEX coresearch_comment_parent ON coresearch_comment (workspace_id, parent_id) WHERE parent_id IS NOT NULL;
