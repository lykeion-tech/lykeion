-- One live share per source: sharing again keeps the row and its token and
-- replaces the snapshot. id is the caller's so it can seal the token under it;
-- on a conflict the existing id and sealed token are returned.
-- name: UpsertCardShare :one
INSERT INTO chat_share (id, workspace_id, owner_id, card_id, token_hash, token_sealed, snapshot, taken_at)
VALUES (@id, app_workspace(), app_user(), @card_id, @token_hash, @token_sealed, @snapshot, @taken_at)
ON CONFLICT (workspace_id, card_id) WHERE card_id IS NOT NULL
DO UPDATE SET snapshot = EXCLUDED.snapshot, taken_at = EXCLUDED.taken_at
RETURNING *;

-- name: UpsertConversationShare :one
INSERT INTO chat_share (id, workspace_id, owner_id, conversation_id, token_hash, token_sealed, snapshot, taken_at)
VALUES (@id, app_workspace(), app_user(), @conversation_id, @token_hash, @token_sealed, @snapshot, @taken_at)
ON CONFLICT (workspace_id, conversation_id) WHERE conversation_id IS NOT NULL
DO UPDATE SET snapshot = EXCLUDED.snapshot, taken_at = EXCLUDED.taken_at
RETURNING *;

-- name: GetCardShare :one
SELECT * FROM chat_share WHERE workspace_id = app_workspace() AND card_id = @card_id;

-- name: GetConversationShare :one
SELECT * FROM chat_share WHERE workspace_id = app_workspace() AND conversation_id = @conversation_id;

-- name: DeleteCardShare :execrows
DELETE FROM chat_share WHERE workspace_id = app_workspace() AND card_id = @card_id;

-- name: DeleteConversationShare :execrows
DELETE FROM chat_share WHERE workspace_id = app_workspace() AND conversation_id = @conversation_id;

-- The reader's transaction sets this so chat_share's token branch shows them
-- the one row whose token they hold.
-- name: SetShareTokenHash :exec
SELECT set_config('app.share_token_hash', @hash::text, true);

-- name: SharedSnapshot :one
SELECT snapshot FROM chat_share WHERE token_hash = @hash;

-- A run's messages for a snapshot. Tool results are read only so that tool
-- calls pair as they do in the app; their content is never copied.
-- name: ShareRunMessages :many
SELECT attempt, seq, type, tool, COALESCE(raw_content, content::json)::json AS content
FROM agent_run_message
WHERE workspace_id = @workspace_id AND agent_run_id = @agent_run_id AND attempt = @attempt
  AND type IN ('text', 'tool_use', 'tool_result', 'status')
ORDER BY seq;

-- The caller's own conversation, with its project's mode.
-- name: ShareConversation :one
SELECT c.id, c.chat_id, c.title, p.mode
FROM coresearch_conversation c JOIN coresearch_project p ON p.workspace_id = c.workspace_id AND p.id = c.project_id
WHERE c.workspace_id = app_workspace() AND c.owner_id = app_user() AND c.id = @id;

-- A chat's turns and replies in order, with a reply's trailing study-draft
-- fence removed as ListCoresearchConversations removes it.
-- name: ShareConversationMessages :many
SELECT kind,
  (CASE WHEN kind = 'reply'
    THEN btrim(regexp_replace(body, E'(^|\n)```study-draft\n[[:space:]]*[{].*[}]\n```[[:space:]]*$', ''), E' \t\r\n')
    ELSE body END)::text AS body
FROM coresearch_message
WHERE workspace_id = app_workspace() AND chat_id = @chat_id AND kind IN ('turn', 'reply')
ORDER BY created_at, id;
