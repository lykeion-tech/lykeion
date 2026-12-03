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
