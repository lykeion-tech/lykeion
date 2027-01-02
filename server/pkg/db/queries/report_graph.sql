-- name: InsertReportBuild :one
INSERT INTO report_build (workspace_id, card_id, agent_run_id, status, checks_status)
VALUES (@workspace_id, @card_id, sqlc.narg(agent_run_id), @status, @checks_status)
RETURNING *;

-- name: GetReportBuild :one
SELECT * FROM report_build WHERE workspace_id = @workspace_id AND card_id = @card_id;

-- name: DeleteReportBuild :exec
DELETE FROM report_build WHERE workspace_id = @workspace_id AND card_id = @card_id;

-- The study's report runs that are still open.
-- name: OpenReportRuns :many
SELECT id FROM agent_run
WHERE workspace_id = @workspace_id AND card_id = @card_id::uuid AND kind = 'report' AND status IN ('queued', 'dispatched', 'running')
ORDER BY created_at, id;

-- A build that settles (done, failed or skipped) is stamped finished.
-- name: SetReportBuildStatus :execrows
UPDATE report_build SET status = @status,
  finished_at = CASE WHEN @status::text IN ('done', 'failed', 'skipped') THEN now() ELSE finished_at END
WHERE workspace_id = @workspace_id AND card_id = @card_id;

-- name: SetReportChecksStatus :execrows
UPDATE report_build SET checks_status = @checks_status
WHERE workspace_id = @workspace_id AND card_id = @card_id;

-- Unfinished builds of every workspace, through a definer function like
-- board_candidates.
-- name: ReportBuildsToResume :many
SELECT workspace_id::uuid AS workspace_id, card_id::uuid AS card_id, judging::boolean AS judging
FROM report_builds_to_resume();

-- name: DeleteReportConcepts :exec
DELETE FROM report_concept WHERE workspace_id = @workspace_id AND card_id = @card_id;

-- name: DeleteReportFacts :exec
DELETE FROM report_fact WHERE workspace_id = @workspace_id AND card_id = @card_id;

-- name: DeleteReportLinks :exec
DELETE FROM report_link WHERE workspace_id = @workspace_id AND card_id = @card_id;

-- name: DeleteReportChecks :exec
DELETE FROM report_check WHERE workspace_id = @workspace_id AND card_id = @card_id;

-- name: InsertReportConcept :exec
INSERT INTO report_concept (workspace_id, card_id, key, label, type)
VALUES (@workspace_id, @card_id, @key, @label, @type);

-- name: InsertReportFact :exec
INSERT INTO report_fact (workspace_id, card_id, subject, relation, object, quote, source_node, p)
VALUES (@workspace_id, @card_id, @subject, @relation, @object, @quote, @source_node, @p);

-- name: InsertReportLink :exec
INSERT INTO report_link (workspace_id, card_id, start_byte, end_byte, node_id, p)
VALUES (@workspace_id, @card_id, @start_byte, @end_byte, @node_id, @p);

-- name: InsertReportCheck :exec
INSERT INTO report_check (workspace_id, card_id, node_id, check_id, question, choice, p, status, evidence, basis)
VALUES (@workspace_id, @card_id, @node_id, @check_id, @question, @choice, @p, @status, @evidence, @basis);

-- name: ListReportConcepts :many
SELECT * FROM report_concept WHERE workspace_id = @workspace_id AND card_id = @card_id ORDER BY key;

-- name: ListReportFacts :many
SELECT * FROM report_fact WHERE workspace_id = @workspace_id AND card_id = @card_id ORDER BY subject, relation, object, id;

-- name: ListReportLinks :many
SELECT * FROM report_link WHERE workspace_id = @workspace_id AND card_id = @card_id ORDER BY start_byte;

-- name: ListReportChecks :many
SELECT * FROM report_check WHERE workspace_id = @workspace_id AND card_id = @card_id ORDER BY node_id, check_id;

-- A report run is like a role run, in the final run's column, queued for the
-- card owner on the runtime that ran the study's final run.
-- name: InsertReportAgentRun :one
INSERT INTO agent_run (workspace_id, kind, card_id, responsible_user_id, agent_id, board_column, round, role, harness,
  pinned_runtime_id, prompt, skill, continuity_scope, requested_model, own_machine)
SELECT c.workspace_id, 'report', c.id, c.owner_id, sqlc.narg(agent_id), @board_column, @round, 'reporter', @harness,
  @pinned_runtime_id, @prompt, @skill, 'report:' || c.id::text, @requested_model, @own_machine
FROM card c WHERE c.workspace_id = @workspace_id AND c.id = @card_id
RETURNING *;

-- A reply run answers the card owner's follow-up messages, queued for the
-- owner on the runtime the study's newest leading run used.
-- name: InsertReplyAgentRun :one
INSERT INTO agent_run (workspace_id, kind, card_id, responsible_user_id, agent_id, board_column, round, role, harness,
  pinned_runtime_id, prompt, skill, continuity_scope, requested_model, own_machine)
SELECT c.workspace_id, 'reply', c.id, c.owner_id, sqlc.narg(agent_id), @board_column, @round, 'replier', @harness,
  @pinned_runtime_id, @prompt, @skill, 'reply:' || c.id::text, @requested_model, @own_machine
FROM card c WHERE c.workspace_id = @workspace_id AND c.id = @card_id
RETURNING *;

-- The study's queued reply run, if any.
-- name: QueuedReplyRun :one
SELECT * FROM agent_run
WHERE workspace_id = @workspace_id AND card_id = @card_id::uuid AND kind = 'reply' AND status = 'queued'
ORDER BY created_at, id LIMIT 1;

-- Whether an agent of the study is mid-turn and takes a comment itself: a
-- running role run on a CLI that reads comments while it works (Claude, an
-- ACP provider, or Codex on a daemon that says it steers Codex), or, for a comment aimed at
-- one run, that run. A dispatched run takes only comments posted after it
-- starts, so it is not mid-turn yet.
-- name: StudyAgentMidTurn :one
SELECT EXISTS (SELECT 1 FROM agent_run t
  WHERE t.workspace_id = @workspace_id AND t.card_id = @card_id::uuid AND t.kind = 'role' AND t.status = 'running'
    AND (t.harness <> 'codex' OR EXISTS (
      SELECT 1 FROM runtime r WHERE r.workspace_id = t.workspace_id AND r.id = t.runtime_id AND r.codex_steering))
    AND (sqlc.narg(target)::uuid IS NULL OR t.id = sqlc.narg(target)::uuid));

-- name: CommentHasReply :one
SELECT EXISTS (SELECT 1 FROM comment_reply WHERE workspace_id = @workspace_id AND comment_id = @comment_id);

-- The owner messages of the last day whose reply was never queued; see
-- unanswered_owner_comments(); reply_run_id is the zero id for a message aimed
-- at no run.
-- name: UnansweredOwnerComments :many
SELECT workspace_id::uuid AS workspace_id, card_id::uuid AS card_id, comment_id::uuid AS comment_id,
  author_id::uuid AS author_id, COALESCE(reply_run_id, '00000000-0000-0000-0000-000000000000')::uuid AS reply_run_id
FROM unanswered_owner_comments();

-- Moves the messages of a reply run that can never run to the one that
-- replaces it.
-- name: RelinkCommentReplies :exec
UPDATE comment_reply SET agent_run_id = @to_run
WHERE workspace_id = @workspace_id AND agent_run_id = @from_run;

-- name: LinkCommentReply :exec
INSERT INTO comment_reply (workspace_id, comment_id, agent_run_id)
VALUES (@workspace_id, @comment_id, @agent_run_id)
ON CONFLICT DO NOTHING;

-- The messages a reply run answers, oldest first, without cancelled ones.
-- name: ReplyRunComments :many
SELECT c.* FROM comment_reply cr JOIN comment c ON c.workspace_id = cr.workspace_id AND c.id = cr.comment_id
WHERE cr.workspace_id = @workspace_id AND cr.agent_run_id = @agent_run_id
  AND NOT EXISTS (SELECT 1 FROM comment_cancellation x WHERE x.workspace_id = c.workspace_id AND x.comment_id = c.id)
ORDER BY c.created_at, c.id;

-- name: SetQueuedRunPrompt :execrows
UPDATE agent_run SET prompt = @prompt
WHERE workspace_id = @workspace_id AND id = @id AND status = 'queued';

-- A study's role runs that ran on a runtime, any status, newest first: the
-- newest whose role leads is the one a reply run is pinned to.
-- name: StudyLeadCandidates :many
SELECT * FROM agent_run
WHERE workspace_id = @workspace_id AND card_id = @card_id::uuid AND kind = 'role' AND runtime_id IS NOT NULL
ORDER BY created_at DESC, id DESC;

-- A study's messages answered by a reply run, with the run's state and its
-- latest attempt's hand-in.
-- name: CommentReplies :many
SELECT cr.comment_id, cr.agent_run_id, t.status,
  COALESCE(CASE WHEN t.kind = 'reply' THEN (
    -- A queued reply runs only on its pinned machine, for a member owner; one
    -- under a work model also needs that machine to list it.
    SELECT CASE WHEN t.status <> 'queued' THEN NULL
      WHEN r.id IS NULL THEN 'Waiting for the study''s machine: it was removed.'
      WHEN NOT EXISTS (SELECT 1 FROM member m WHERE m.workspace_id = t.workspace_id AND m.user_id = t.responsible_user_id)
        THEN 'Waiting for ' || COALESCE(r.custom_name, NULLIF(r.device_name, ''), 'the study''s machine') || ': the study owner is no longer a member of this workspace.'
      WHEN r.owner_id <> t.responsible_user_id AND NOT lends_key(r.harness)
        THEN 'Waiting for a machine: ' || COALESCE(r.custom_name, NULLIF(r.device_name, ''), 'the study''s machine') || ' runs ' || cli_name(r.harness) || ' only on its owner''s studies.'
      WHEN r.status <> 'online' THEN 'Waiting for ' || COALESCE(r.custom_name, NULLIF(r.device_name, ''), 'the study''s machine') || ': it is offline.'
      WHEN t.own_machine THEN agent_run_waiting(t.workspace_id, t.id) END
    FROM (SELECT 1) one LEFT JOIN runtime r ON r.workspace_id = t.workspace_id AND r.id = t.pinned_runtime_id)
    ELSE agent_run_waiting(t.workspace_id, t.id) END, '')::text AS waiting,
  h.body->'hand_in' AS hand_in
FROM comment_reply cr
JOIN agent_run t ON t.workspace_id = cr.workspace_id AND t.id = cr.agent_run_id
LEFT JOIN LATERAL (
  SELECT r.body FROM record r
  WHERE r.workspace_id = t.workspace_id AND r.card_id = t.card_id AND r.agent_run_id = t.id
    AND r.kind = 'hand_in' AND r.superseded_at IS NULL AND r.body->>'attempt' = t.attempt::text
  ORDER BY r.created_at DESC LIMIT 1
) h ON true
WHERE cr.workspace_id = @workspace_id AND t.card_id = @card_id::uuid
ORDER BY cr.created_at, cr.comment_id;

-- A study's completed role runs that ran on a runtime, newest first: the
-- newest whose role leads is the study's final run.
-- name: StudyCompletedRoleRuns :many
SELECT * FROM agent_run
WHERE workspace_id = @workspace_id AND card_id = @card_id::uuid AND kind = 'role' AND status = 'completed' AND runtime_id IS NOT NULL
ORDER BY created_at DESC, id DESC;
