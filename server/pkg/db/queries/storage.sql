-- name: StorageStudyLabels :many
SELECT ar.id AS agent_run_id, c.title
FROM agent_run ar
JOIN card c ON c.id = ar.card_id AND c.workspace_id = ar.workspace_id
WHERE ar.workspace_id = @workspace_id AND ar.id = ANY(@agent_run_ids::uuid[]);
