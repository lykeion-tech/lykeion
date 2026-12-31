-- Replies stay as comments of their passage; only which comment each answered is lost.
DROP INDEX coresearch_comment_parent;
ALTER TABLE coresearch_comment
  DROP CONSTRAINT coresearch_comment_parent_not_self,
  DROP CONSTRAINT coresearch_comment_parent_fkey,
  DROP COLUMN parent_id;
