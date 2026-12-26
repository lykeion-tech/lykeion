-- name: UpsertDeviceToken :exec
INSERT INTO device_token (workspace_id, user_id, token, platform)
VALUES (@workspace_id, @user_id, @token, @platform)
ON CONFLICT (workspace_id, token) DO UPDATE SET user_id = EXCLUDED.user_id, platform = EXCLUDED.platform, updated_at = now();

-- name: DeleteDeviceToken :execrows
DELETE FROM device_token WHERE workspace_id = @workspace_id AND user_id = @user_id AND token = @token;

-- name: DropDeviceToken :exec
DELETE FROM device_token WHERE workspace_id = @workspace_id AND token = @token;

-- name: DeviceTokensFor :many
SELECT token, platform, user_id FROM device_token
WHERE workspace_id = @workspace_id AND user_id = ANY(@user_ids::uuid[])
ORDER BY user_id, token;

-- name: ClaimInboxPushes :many
-- Claims the recent unpushed items of one study, or one item, so each push
-- goes out once. Private notes never leave the server as pushes.
UPDATE inbox_item SET pushed_at = now()
WHERE workspace_id = @workspace_id AND pushed_at IS NULL AND kind <> 'manual_decision'
  AND resolved_at IS NULL AND created_at > now() - interval '10 minutes'
  AND (id = sqlc.narg(item_id)::uuid OR card_id = sqlc.narg(card_id)::uuid)
RETURNING *;

-- name: PushStudy :one
SELECT c.number, c.title, c.board_column, c.kind, COALESCE(p.result, '')::text AS result,
  (SELECT count(*) FROM record r WHERE r.workspace_id = c.workspace_id AND r.card_id = c.id AND r.kind = 'paper' AND r.superseded_at IS NULL)::int AS sources
FROM card c LEFT JOIN proof p ON p.workspace_id = c.workspace_id AND p.card_id = c.id
WHERE c.workspace_id = @workspace_id AND c.id = @id;
