-- A proof is a card of its own kind and one proof row, so runs, comments,
-- Decisions and events work as they do for a study.
ALTER TABLE card ADD COLUMN kind text NOT NULL DEFAULT 'study' CHECK (kind IN ('study','proof'));

CREATE FUNCTION card_kind_fixed() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  RAISE EXCEPTION 'a card keeps its kind' USING ERRCODE = '23514';
END $$;
CREATE TRIGGER card_kind_fixed BEFORE UPDATE ON card
  FOR EACH ROW WHEN (OLD.kind IS DISTINCT FROM NEW.kind) EXECUTE FUNCTION card_kind_fixed();

CREATE TABLE proof (
  card_id uuid PRIMARY KEY,
  workspace_id uuid NOT NULL REFERENCES workspace ON DELETE CASCADE,
  asked_in text NOT NULL CHECK (asked_in IN ('words','lean')),
  lean_version text NOT NULL,
  mathlib_revision text NOT NULL,
  mathlib_commit text NOT NULL,
  -- the approved text and its proof_check key
  statement text,
  statement_sha256 text,
  statement_check text,
  approved_by uuid REFERENCES "user",
  approved_at timestamptz,
  rounds_left int NOT NULL DEFAULT 3,
  recheck_timeouts int NOT NULL DEFAULT 0,
  result text NOT NULL DEFAULT '' CHECK (result IN ('','proved','disproved','not_settled')),
  source_card_id uuid,
  -- the title Lykeion last gave the card: any other is a person's
  given_title text NOT NULL DEFAULT '',
  CHECK ((statement IS NULL) = (statement_sha256 IS NULL) AND (statement IS NULL) = (approved_at IS NULL)),
  CHECK (result NOT IN ('proved','disproved') OR statement IS NOT NULL),
  FOREIGN KEY (workspace_id, card_id) REFERENCES card (workspace_id, id) ON DELETE CASCADE,
  FOREIGN KEY (workspace_id, source_card_id) REFERENCES card (workspace_id, id) ON DELETE SET NULL (source_card_id)
);
CREATE INDEX proof_source_card ON proof (workspace_id, source_card_id) WHERE source_card_id IS NOT NULL;

ALTER TABLE proof ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant ON proof USING (workspace_id = app_workspace()) WITH CHECK (workspace_id = app_workspace());
GRANT SELECT, INSERT, UPDATE, DELETE ON proof TO lykeion_app;

-- The Lean and Mathlib pairs ready on a machine, and whether its daemon works proofs.
ALTER TABLE runtime ADD COLUMN lean_pairs jsonb NOT NULL DEFAULT '[]', ADD COLUMN proofs boolean NOT NULL DEFAULT false;

-- The machines online, well or not, that ClaimAgentRun lets take a study's or
-- proof's run: shared, chosen and laboratory ones too.
CREATE FUNCTION run_machines(ws uuid, run uuid)
RETURNS SETOF runtime LANGUAGE sql STABLE AS $$
  SELECT r.* FROM agent_run t
  JOIN card c ON c.workspace_id = t.workspace_id AND c.id = t.card_id
  LEFT JOIN agent_run_laboratory(t.workspace_id, t.id) la ON true
  -- whose use of the machine counts
  CROSS JOIN LATERAL (SELECT CASE WHEN t.kind = 'reply' THEN c.owner_id ELSE COALESCE(la.owner_id, c.owner_id) END AS id) who
  JOIN runtime r ON r.workspace_id = t.workspace_id AND r.status = 'online'
    AND (r.owner_id = t.responsible_user_id OR r.os = 'linux')
    AND (r.owner_id = who.id OR (r.os = 'linux' AND (r.visibility = 'workspace'
      OR EXISTS (SELECT 1 FROM runtime_share s WHERE s.workspace_id = r.workspace_id AND s.runtime_id = r.id AND s.user_id = who.id))))
    -- a rerun runs no agent CLI, so any of the machine's runtimes may take it
    AND (t.kind = 'rerun' OR r.harness = t.harness)
    AND CASE
      WHEN t.kind = 'reply' THEN r.id = t.pinned_runtime_id
      WHEN la.id IS NOT NULL THEN r.id = la.runtime_id OR t.kind = 'rerun'
        AND r.daemon_id = (SELECT b.daemon_id FROM runtime b WHERE b.workspace_id = t.workspace_id AND b.id = la.runtime_id)
      WHEN c.machine IS NULL THEN r.owner_id = c.owner_id
      ELSE r.daemon_id = c.machine END
  WHERE t.workspace_id = ws AND t.id = run AND t.status = 'queued'
$$;
REVOKE ALL ON FUNCTION run_machines(uuid, uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION run_machines(uuid, uuid) TO lykeion_app;

-- What a queued run of a proof waits for when every machine that could take it
-- has a daemon that doesn't work proofs; NULL otherwise.
CREATE FUNCTION proof_run_waiting(ws uuid, run uuid)
RETURNS text LANGUAGE sql STABLE AS $$
  SELECT 'Update Lykeion on this machine' FROM agent_run t
  JOIN card c ON c.workspace_id = t.workspace_id AND c.id = t.card_id AND c.kind = 'proof'
  CROSS JOIN LATERAL run_machines(t.workspace_id, t.id) r
  WHERE t.workspace_id = ws AND t.id = run AND r.unhealthy_reason IS NULL
  HAVING count(*) > 0 AND NOT bool_or(r.proofs)
$$;
REVOKE ALL ON FUNCTION proof_run_waiting(uuid, uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION proof_run_waiting(uuid, uuid) TO lykeion_app;

-- Why a queued run of a card waits on a machine; NULL when it doesn't. A rerun
-- runs no CLI, so agent_run_waiting knows none of the machines it could go to.
CREATE FUNCTION card_run_waiting(ws uuid, run uuid)
RETURNS text LANGUAGE sql STABLE AS $$
  SELECT COALESCE(proof_run_waiting(t.workspace_id, t.id),
    CASE WHEN t.kind <> 'rerun' OR NOT (t.requires_output_attestation OR t.requires_lean_check) THEN agent_run_waiting(t.workspace_id, t.id) END,
    CASE WHEN t.kind = 'rerun' THEN (SELECT 'Waiting for ' || m.name || ': ' || COALESCE(m.wait, 'it needs attention.')
      FROM (SELECT COALESCE(r.custom_name, r.device_name) AS name, r.created_at, bool_or(r.unhealthy_reason IS NULL) OVER () AS well,
          (SELECT i.text FROM inbox_item i WHERE i.workspace_id = r.workspace_id AND i.runtime_id = r.id
            AND i.kind = 'waiting_for_machine' AND i.resolved_at IS NULL ORDER BY i.created_at LIMIT 1) AS wait
        FROM run_machines(t.workspace_id, t.id) r) m
      WHERE NOT m.well ORDER BY m.wait IS NULL, m.created_at LIMIT 1) END,
    CASE WHEN t.requires_output_attestation OR t.requires_lean_check THEN
      CASE WHEN t.queue_reason = 'runtime_offline' THEN 'Waiting for a machine: reconnect the daemon.'
        WHEN t.requires_lean_check THEN 'Waiting for a machine that can check Lean files. Update Lykeion on this machine.'
        ELSE 'Waiting for a daemon with output attestation. Upgrade if the daemon does not support frozen comparisons.' END
    END,
    CASE WHEN t.queue_reason = 'runtime_offline' THEN 'Waiting for a machine to come online.' END)
  FROM agent_run t WHERE t.workspace_id = ws AND t.id = run AND t.status = 'queued'
$$;
REVOKE ALL ON FUNCTION card_run_waiting(uuid, uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION card_run_waiting(uuid, uuid) TO lykeion_app;

-- The proof_check a statement's approval shows, by its key and its text's hash.
ALTER TABLE inbox_item ADD COLUMN statement_check text, ADD COLUMN statement_sha256 text;

-- Whether viewer may answer a Decision: the card's owner, a workspace owner or
-- admin, or the person an item without a card was raised for. A statement is
-- approved by the proof's owner alone, and by an owner or admin only once that
-- person has left. Runs as the caller, under RLS.
CREATE FUNCTION may_answer(item uuid, viewer uuid, is_admin boolean)
RETURNS boolean LANGUAGE sql STABLE AS $$
  SELECT i.kind NOT IN ('manual_decision','study_report') AND (jsonb_array_length(i.options) > 0 OR i.question_set IS NOT NULL)
    AND COALESCE(c.owner_id = viewer OR (i.card_id IS NULL AND i.user_id = viewer) OR (is_admin AND (i.cause IS DISTINCT FROM 'statement_approval'
      OR NOT EXISTS (SELECT 1 FROM member m WHERE m.workspace_id = c.workspace_id AND m.user_id = c.owner_id))), false)
  FROM inbox_item i LEFT JOIN card c ON c.id = i.card_id WHERE i.id = item
$$;
REVOKE ALL ON FUNCTION may_answer(uuid, uuid, boolean) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION may_answer(uuid, uuid, boolean) TO lykeion_app;

ALTER TABLE agent DROP CONSTRAINT agent_stage_check,
  ADD CONSTRAINT agent_stage_check CHECK (stage IN ('', 'grounding', 'hypotheses', 'experimentation', 'validation', 'proof'));
ALTER TABLE field_pack DROP CONSTRAINT field_pack_stage_check,
  ADD CONSTRAINT field_pack_stage_check CHECK (stage IN ('', 'grounding', 'hypotheses', 'experimentation', 'validation', 'proof'));

-- A machine that could not set up a proof's Lean.
ALTER TABLE agent_run DROP CONSTRAINT agent_run_failure_reason_check,
  ADD CONSTRAINT agent_run_failure_reason_check CHECK (failure_reason IN ('runtime_offline','timeout','provider_network','provider_quota','context_exhausted','agent_error','runtime_access_denied','coresearch_access_revoked',
    'sign_in','cli_missing','cli_too_old','door','cli_broken','sandbox','fence_breach','hand_in_invalid','lab_context_changed','lean_setup'));

-- No agent leads a proof's Recheck, so it goes to the machine of the laboratory
-- agent that last led its Proof stage.
CREATE OR REPLACE FUNCTION agent_run_laboratory(ws uuid, run uuid)
RETURNS TABLE (id uuid, owner_id uuid, runtime_id uuid, name text) LANGUAGE sql STABLE AS $$
  SELECT a.id, a.owner_id, a.runtime_id, a.name FROM agent_run t
  JOIN agent a ON a.workspace_id = t.workspace_id AND a.laboratory <> '' AND a.id = CASE WHEN t.kind = 'rerun' THEN
    (SELECT l.agent_id FROM agent_run l WHERE l.workspace_id = t.workspace_id AND l.card_id = t.card_id
       AND l.kind = 'role' AND l.role IN ('leader', 'agent')
       AND (l.board_column = t.board_column AND l.round = t.round OR l.board_column = 'experimentation' AND t.board_column = 'validation'
         AND EXISTS (SELECT 1 FROM card c WHERE c.workspace_id = t.workspace_id AND c.id = t.card_id AND c.kind = 'proof'))
     ORDER BY l.created_at DESC, l.id DESC LIMIT 1)
    ELSE t.agent_id END
  WHERE t.workspace_id = ws AND t.id = run AND t.kind IN ('role', 'rerun')
$$;

-- A study's or proof's queued run waits for the machines that may take it, not
-- only its person's own. One that is online but unwell isn't offline: its reason
-- comes from agent_run_waiting or card_run_waiting.
CREATE OR REPLACE FUNCTION mark_queue_offline() RETURNS void
LANGUAGE sql SECURITY DEFINER SET search_path = public AS $$
  WITH want AS (
    SELECT t.id, CASE WHEN CASE WHEN t.kind IN ('role', 'rerun') THEN EXISTS (SELECT 1 FROM run_machines(t.workspace_id, t.id))
        ELSE EXISTS (SELECT 1 FROM runtime r WHERE r.workspace_id = t.workspace_id AND r.status = 'online'
          AND CASE WHEN t.kind IN ('report', 'reply') THEN r.id = t.pinned_runtime_id
            ELSE r.owner_id = t.responsible_user_id AND r.harness = t.harness END) END
      THEN NULL ELSE 'runtime_offline' END AS reason
    FROM agent_run t
    WHERE t.status = 'queued' AND (t.queue_reason IS NULL OR t.queue_reason = 'runtime_offline'))
  UPDATE agent_run SET queue_reason = want.reason FROM want
  WHERE agent_run.id = want.id AND agent_run.queue_reason IS DISTINCT FROM want.reason
$$;
