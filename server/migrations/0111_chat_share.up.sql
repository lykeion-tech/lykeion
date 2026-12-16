-- A frozen, read-only text snapshot of a study's or a personal conversation's
-- chat that its owner shares by link. The owner manages it in their workspace;
-- any signed-in person holding the link reads the one row whose token_hash the
-- server set in app.share_token_hash. That token branch is the only read that
-- crosses workspaces, and it reaches no other table.
CREATE FUNCTION app_share_token_hash() RETURNS text LANGUAGE sql STABLE
  AS $$ SELECT NULLIF(current_setting('app.share_token_hash', true), '') $$;

CREATE TABLE chat_share (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  workspace_id uuid NOT NULL REFERENCES workspace ON DELETE CASCADE,
  owner_id uuid NOT NULL,
  card_id uuid,
  conversation_id uuid,
  token_hash text NOT NULL UNIQUE,
  -- The plain token sealed under LYK_SECRET_KEY, so Copy link gives a stable link.
  token_sealed bytea NOT NULL,
  snapshot jsonb NOT NULL,
  taken_at timestamptz NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  CHECK (num_nonnulls(card_id, conversation_id) = 1),
  -- A share dies with its source and when its sharer leaves the workspace.
  FOREIGN KEY (workspace_id, owner_id) REFERENCES member(workspace_id, user_id) ON DELETE CASCADE,
  FOREIGN KEY (workspace_id, card_id) REFERENCES card(workspace_id, id) ON DELETE CASCADE,
  FOREIGN KEY (workspace_id, conversation_id) REFERENCES coresearch_conversation(workspace_id, id) ON DELETE CASCADE
);
CREATE UNIQUE INDEX chat_share_card ON chat_share(workspace_id, card_id) WHERE card_id IS NOT NULL;
CREATE UNIQUE INDEX chat_share_conversation ON chat_share(workspace_id, conversation_id) WHERE conversation_id IS NOT NULL;

ALTER TABLE chat_share ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant ON chat_share
  USING (workspace_id = app_workspace() AND owner_id = app_user())
  WITH CHECK (workspace_id = app_workspace() AND owner_id = app_user());
-- Read only: in the tenant policy the token branch would let a reader delete
-- the share, since DELETE checks only USING.
CREATE POLICY share_reader ON chat_share FOR SELECT USING (token_hash = app_share_token_hash());
GRANT SELECT, INSERT, UPDATE, DELETE ON chat_share TO lykeion_app;
