DROP INDEX comment_created;
DROP FUNCTION unanswered_owner_comments();
DROP TABLE comment_reply_epoch;
ALTER TABLE runtime DROP COLUMN codex_steering;
CREATE OR REPLACE FUNCTION board_candidates() RETURNS TABLE (workspace_id uuid, card_id uuid, board_column text)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public AS $$
  SELECT c.workspace_id, c.id, c.board_column FROM card c
  WHERE c.ending = '' AND c.flag = '' AND c.state = 'working'
    AND c.board_column IN ('grounding', 'hypotheses', 'experimentation', 'validation')
    AND (NOT EXISTS (
          SELECT 1 FROM agent_run t WHERE t.workspace_id = c.workspace_id AND t.card_id = c.id
            AND t.board_column = c.board_column AND t.round = c.round
            AND t.status IN ('queued', 'dispatched', 'running'))
        OR EXISTS (
          SELECT 1 FROM agent_run t WHERE t.workspace_id = c.workspace_id AND t.card_id = c.id
            AND t.board_column = c.board_column AND t.round = c.round
            AND t.status IN ('completed', 'failed', 'cancelled')))
$$;

DROP TRIGGER study_run_worker_at_enqueue ON agent_run;
CREATE TRIGGER study_run_worker_at_enqueue AFTER INSERT ON agent_run
FOR EACH ROW WHEN (NEW.card_id IS NOT NULL AND NEW.kind IN ('role','rerun','report')) EXECUTE FUNCTION snapshot_study_run_worker();

CREATE OR REPLACE FUNCTION mark_queue_offline() RETURNS void
LANGUAGE sql SECURITY DEFINER SET search_path = public AS $$
  WITH want AS (
    SELECT t.id, CASE WHEN EXISTS (
        SELECT 1 FROM runtime r WHERE r.workspace_id = t.workspace_id AND r.status = 'online'
          AND ((t.kind NOT IN ('rerun', 'report') AND r.owner_id = t.responsible_user_id AND r.harness = t.harness)
            OR (t.kind = 'report' AND r.id = t.pinned_runtime_id)
            OR (t.kind = 'rerun' AND ((c.machine IS NULL AND r.owner_id = t.responsible_user_id) OR r.daemon_id = c.machine))))
      THEN NULL ELSE 'runtime_offline' END AS reason
    FROM agent_run t LEFT JOIN card c ON c.id = t.card_id
    WHERE t.status = 'queued' AND (t.queue_reason IS NULL OR t.queue_reason = 'runtime_offline'))
  UPDATE agent_run SET queue_reason = want.reason FROM want
  WHERE agent_run.id = want.id AND agent_run.queue_reason IS DISTINCT FROM want.reason
$$;

DROP TABLE comment_reply;
DELETE FROM record WHERE role = 'replier';
DELETE FROM agent_run WHERE kind = 'reply';
ALTER TABLE agent_run
  DROP CONSTRAINT agent_run_kind_shape,
  DROP CONSTRAINT agent_run_kind_check,
  ADD CONSTRAINT agent_run_kind_check CHECK (kind IN ('role', 'autoresearch', 'coresearch', 'rerun', 'aristotle', 'report')),
  ADD CONSTRAINT agent_run_kind_shape CHECK (
    (kind = 'role' AND card_id IS NOT NULL AND coresearch_chat_id IS NULL AND lab_chat_id IS NULL)
    OR (kind = 'autoresearch' AND card_id IS NULL AND requester_id IS NOT NULL AND coresearch_chat_id IS NULL AND lab_chat_id IS NULL)
    OR (kind = 'coresearch' AND card_id IS NULL AND requester_id IS NOT NULL AND coresearch_chat_id IS NOT NULL AND lab_chat_id IS NULL)
    OR (kind = 'rerun' AND card_id IS NOT NULL AND lab_chat_id IS NULL)
    OR (kind = 'aristotle' AND card_id IS NULL AND requester_id IS NOT NULL AND coresearch_chat_id IS NULL AND lab_chat_id IS NOT NULL)
    OR (kind = 'report' AND card_id IS NOT NULL AND coresearch_chat_id IS NULL AND lab_chat_id IS NULL));
