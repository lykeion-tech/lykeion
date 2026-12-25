-- name: CreateResearch :one
INSERT INTO research (workspace_id, name, description, created_by, status, priority, lead_type, lead_id, start_date, due_date) VALUES (@workspace_id, @name, @description, @created_by, @status, @priority, sqlc.narg(lead_type), sqlc.narg(lead_id), sqlc.narg(start_date), sqlc.narg(due_date)) RETURNING *;

-- name: ListResearches :many
SELECT * FROM research WHERE workspace_id = @workspace_id ORDER BY created_at, id;

-- name: GetResearch :one
SELECT * FROM research WHERE workspace_id = @workspace_id AND id = @id;

-- name: UpdateResearch :one
UPDATE research SET name = @name, description = @description, status = @status, priority = @priority, lead_type = sqlc.narg(lead_type), lead_id = sqlc.narg(lead_id), start_date = sqlc.narg(start_date), due_date = sqlc.narg(due_date), updated_at = now() WHERE workspace_id = @workspace_id AND id = @id RETURNING *;

-- name: ResearchStudies :many
SELECT * FROM card WHERE workspace_id = @workspace_id AND research_id = @research_id AND kind = 'study' ORDER BY number;

-- name: UpdateCardProperties :one
UPDATE card SET research_id = sqlc.narg(research_id), version = version + 1
WHERE workspace_id = @workspace_id AND id = @id RETURNING *;

-- name: ClearDepartedMemberAssignees :many
UPDATE card SET assignee_type = NULL, assignee_id = NULL, version = version + 1
WHERE workspace_id = @workspace_id AND assignee_type = 'member' AND assignee_id = @user_id RETURNING *;

-- name: ClearDepartedMemberProjectLeads :many
UPDATE research SET lead_type = NULL, lead_id = NULL, updated_at = now()
WHERE workspace_id = @workspace_id AND lead_type = 'member' AND lead_id = @user_id RETURNING *;

-- name: LockResearchForDelete :one
SELECT * FROM research WHERE workspace_id = @workspace_id AND id = @id FOR UPDATE;

-- name: DeleteResearch :execrows
DELETE FROM research WHERE workspace_id = @workspace_id AND id = @id;

-- name: DetachResearchStudies :many
UPDATE card SET research_id = NULL, version = version + 1
WHERE workspace_id = @workspace_id AND research_id = @research_id
RETURNING *;
