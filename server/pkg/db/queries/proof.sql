-- name: CreateProof :one
INSERT INTO proof (workspace_id, card_id, asked_in, lean_version, mathlib_revision, mathlib_commit, source_card_id)
VALUES (@workspace_id, @card_id, @asked_in, @lean_version, @mathlib_revision, @mathlib_commit, sqlc.narg(source_card_id))
RETURNING *;

-- name: GetProof :one
SELECT * FROM proof WHERE workspace_id = @workspace_id AND card_id = @card_id;
