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
