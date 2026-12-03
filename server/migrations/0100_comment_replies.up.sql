-- A reply run answers a study owner's follow-up messages; comment_reply links
-- each message to the run that answers it.
ALTER TABLE agent_run
  DROP CONSTRAINT agent_run_kind_check,
  ADD CONSTRAINT agent_run_kind_check CHECK (kind IN ('role', 'autoresearch', 'coresearch', 'rerun', 'aristotle', 'report', 'reply')),
  DROP CONSTRAINT agent_run_kind_shape,
  ADD CONSTRAINT agent_run_kind_shape CHECK (
    (kind = 'role' AND card_id IS NOT NULL AND coresearch_chat_id IS NULL AND lab_chat_id IS NULL)
    OR (kind = 'autoresearch' AND card_id IS NULL AND requester_id IS NOT NULL AND coresearch_chat_id IS NULL AND lab_chat_id IS NULL)
    OR (kind = 'coresearch' AND card_id IS NULL AND requester_id IS NOT NULL AND coresearch_chat_id IS NOT NULL AND lab_chat_id IS NULL)
    OR (kind = 'rerun' AND card_id IS NOT NULL AND lab_chat_id IS NULL)
    OR (kind = 'aristotle' AND card_id IS NULL AND requester_id IS NOT NULL AND coresearch_chat_id IS NULL AND lab_chat_id IS NOT NULL)
    OR (kind IN ('report', 'reply') AND card_id IS NOT NULL AND coresearch_chat_id IS NULL AND lab_chat_id IS NULL));

CREATE TABLE comment_reply (
 workspace_id uuid NOT NULL REFERENCES workspace ON DELETE CASCADE,
 comment_id uuid NOT NULL,
 agent_run_id uuid NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY (workspace_id, comment_id),
 FOREIGN KEY (workspace_id, comment_id) REFERENCES comment (workspace_id, id) ON DELETE CASCADE,
 FOREIGN KEY (agent_run_id, workspace_id) REFERENCES agent_run (id, workspace_id) ON DELETE CASCADE
);
ALTER TABLE comment_reply ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant ON comment_reply USING (workspace_id = app_workspace()) WITH CHECK (workspace_id = app_workspace());
GRANT SELECT, INSERT, UPDATE, DELETE ON comment_reply TO lykeion_app;
CREATE INDEX comment_reply_run ON comment_reply(workspace_id, agent_run_id);

-- Like a report run, a reply run waits only for the runtime it is pinned to.
CREATE OR REPLACE FUNCTION mark_queue_offline() RETURNS void
LANGUAGE sql SECURITY DEFINER SET search_path = public AS $$
  WITH want AS (
    SELECT t.id, CASE WHEN EXISTS (
        SELECT 1 FROM runtime r WHERE r.workspace_id = t.workspace_id AND r.status = 'online'
          AND ((t.kind NOT IN ('rerun', 'report', 'reply') AND r.owner_id = t.responsible_user_id AND r.harness = t.harness)
            OR (t.kind IN ('report', 'reply') AND r.id = t.pinned_runtime_id)
            OR (t.kind = 'rerun' AND ((c.machine IS NULL AND r.owner_id = t.responsible_user_id) OR r.daemon_id = c.machine))))
      THEN NULL ELSE 'runtime_offline' END AS reason
    FROM agent_run t LEFT JOIN card c ON c.id = t.card_id
    WHERE t.status = 'queued' AND (t.queue_reason IS NULL OR t.queue_reason = 'runtime_offline'))
  UPDATE agent_run SET queue_reason = want.reason FROM want
  WHERE agent_run.id = want.id AND agent_run.queue_reason IS DISTINCT FROM want.reason
$$;

DROP TRIGGER study_run_worker_at_enqueue ON agent_run;
CREATE TRIGGER study_run_worker_at_enqueue AFTER INSERT ON agent_run
FOR EACH ROW WHEN (NEW.card_id IS NOT NULL AND NEW.kind IN ('role','rerun','report','reply')) EXECUTE FUNCTION snapshot_study_run_worker();

-- A study's report and reply runs never move it, so they neither hold a
-- working study off the board's candidates nor count as its round's work.
CREATE OR REPLACE FUNCTION board_candidates() RETURNS TABLE (workspace_id uuid, card_id uuid, board_column text)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public AS $$
  SELECT c.workspace_id, c.id, c.board_column FROM card c
  WHERE c.ending = '' AND c.flag = '' AND c.state = 'working'
    AND c.board_column IN ('grounding', 'hypotheses', 'experimentation', 'validation')
    AND (NOT EXISTS (
          SELECT 1 FROM agent_run t WHERE t.workspace_id = c.workspace_id AND t.card_id = c.id
            AND t.board_column = c.board_column AND t.round = c.round AND t.kind NOT IN ('report', 'reply')
            AND t.status IN ('queued', 'dispatched', 'running'))
        OR EXISTS (
          SELECT 1 FROM agent_run t WHERE t.workspace_id = c.workspace_id AND t.card_id = c.id
            AND t.board_column = c.board_column AND t.round = c.round AND t.kind NOT IN ('report', 'reply')
            AND t.status IN ('completed', 'failed', 'cancelled')))
$$;

-- A daemon run with LYK_CODEX_STEERING=1 takes comments into a running
-- Codex turn; other Codex runtimes take them at the next run.
ALTER TABLE runtime ADD COLUMN codex_steering boolean NOT NULL DEFAULT false;

-- When replies began: the tick never answers a message older than this, so
-- an upgrade does not answer the messages written before it.
CREATE TABLE comment_reply_epoch (since timestamptz NOT NULL);
INSERT INTO comment_reply_epoch VALUES (now());

-- The study owners' messages of the last day that nothing answered: no reply
-- run, no agent took it (a delivery receipt) and no run's prompt holds it (a
-- live reservation), on a study an agent has led on a runtime. The engine's
-- wake after a message can be lost, and a comment a turn gave back is left
-- for whoever comes next; the board's tick answers these instead. A message
-- younger than a minute is still the wake's or the running turn's.
CREATE FUNCTION unanswered_owner_comments() RETURNS TABLE (workspace_id uuid, card_id uuid, comment_id uuid, author_id uuid, reply_run_id uuid)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public AS $$
  SELECT m.workspace_id, m.card_id, m.id, m.author_id, m.reply_run_id
  FROM comment m JOIN card c ON c.workspace_id = m.workspace_id AND c.id = m.card_id AND c.owner_id = m.author_id
  WHERE m.created_at > now() - interval '1 day' AND m.created_at < now() - interval '1 minute'
    AND m.created_at >= (SELECT since FROM comment_reply_epoch)
    AND NOT EXISTS (SELECT 1 FROM comment_reply cr WHERE cr.workspace_id = m.workspace_id AND cr.comment_id = m.id)
    AND NOT EXISTS (SELECT 1 FROM comment_cancellation x WHERE x.workspace_id = m.workspace_id AND x.comment_id = m.id)
    AND NOT EXISTS (SELECT 1 FROM record r WHERE r.workspace_id = m.workspace_id AND r.card_id = m.card_id
      AND r.kind = 'comment_delivery' AND COALESCE(r.body->>'historical_unconfirmed', 'false') <> 'true' AND r.body->>'comment_id' = m.id::text)
    AND NOT EXISTS (SELECT 1 FROM comment_reservation cr JOIN agent_run t ON t.workspace_id = cr.workspace_id AND t.id = cr.agent_run_id
      WHERE cr.workspace_id = m.workspace_id AND cr.comment_id = m.id AND (cr.acknowledged_at IS NOT NULL OR t.status IN ('queued', 'dispatched', 'running')))
    AND EXISTS (SELECT 1 FROM agent_run t WHERE t.workspace_id = m.workspace_id AND t.card_id = m.card_id
      AND t.kind = 'role' AND t.role IN ('leader', 'agent') AND t.runtime_id IS NOT NULL)
  ORDER BY m.created_at
$$;
REVOKE ALL ON FUNCTION unanswered_owner_comments() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION unanswered_owner_comments() TO lykeion_app;
CREATE INDEX comment_created ON comment (created_at);
