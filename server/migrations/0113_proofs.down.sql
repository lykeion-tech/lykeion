-- Deletes every proof, with its runs, records and comments, before the kind
-- goes: without it they would turn into studies.
DELETE FROM card WHERE kind = 'proof';

UPDATE agent_run SET failure_reason = 'runtime_offline' WHERE failure_reason = 'lean_setup';
ALTER TABLE agent_run DROP CONSTRAINT agent_run_failure_reason_check,
  ADD CONSTRAINT agent_run_failure_reason_check CHECK (failure_reason IN ('runtime_offline','timeout','provider_network','provider_quota','context_exhausted','agent_error','runtime_access_denied','coresearch_access_revoked',
    'sign_in','cli_missing','cli_too_old','door','cli_broken','sandbox','fence_breach','hand_in_invalid','lab_context_changed'));

-- Teams and agents of the proof stage stay, without a stage. A laboratory
-- agent needs one, and only a laboratory agent is bound to a machine.
UPDATE field_pack SET stage = '' WHERE stage = 'proof';
UPDATE agent SET stage = '', laboratory = '', runtime_id = NULL WHERE stage = 'proof';
ALTER TABLE field_pack DROP CONSTRAINT field_pack_stage_check,
  ADD CONSTRAINT field_pack_stage_check CHECK (stage IN ('', 'grounding', 'hypotheses', 'experimentation', 'validation'));
ALTER TABLE agent DROP CONSTRAINT agent_stage_check,
  ADD CONSTRAINT agent_stage_check CHECK (stage IN ('', 'grounding', 'hypotheses', 'experimentation', 'validation'));

-- As 0067 and 0100 left them.
CREATE OR REPLACE FUNCTION agent_run_laboratory(ws uuid, run uuid)
RETURNS TABLE (id uuid, owner_id uuid, runtime_id uuid, name text) LANGUAGE sql STABLE AS $$
  SELECT a.id, a.owner_id, a.runtime_id, a.name FROM agent_run t
  JOIN agent a ON a.workspace_id = t.workspace_id AND a.laboratory <> '' AND a.id = CASE WHEN t.kind = 'rerun' THEN
    (SELECT l.agent_id FROM agent_run l WHERE l.workspace_id = t.workspace_id AND l.card_id = t.card_id
       AND l.board_column = t.board_column AND l.round = t.round AND l.kind = 'role' AND l.role IN ('leader', 'agent')
     ORDER BY l.created_at DESC, l.id DESC LIMIT 1)
    ELSE t.agent_id END
  WHERE t.workspace_id = ws AND t.id = run AND t.kind IN ('role', 'rerun')
$$;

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

DROP FUNCTION may_answer(uuid, uuid, boolean);
ALTER TABLE inbox_item DROP COLUMN statement_check, DROP COLUMN statement_sha256;
DROP FUNCTION card_run_waiting(uuid, uuid);
DROP FUNCTION proof_run_waiting(uuid, uuid);
DROP FUNCTION run_machines(uuid, uuid);
ALTER TABLE runtime DROP COLUMN proofs, DROP COLUMN lean_pairs;
DROP TABLE proof;
DROP TRIGGER card_kind_fixed ON card;
DROP FUNCTION card_kind_fixed();
ALTER TABLE card DROP COLUMN kind;
