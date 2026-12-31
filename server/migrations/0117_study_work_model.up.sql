-- The one OpenRouter model a study's owner picked for the agents that do its
-- work; empty leaves each agent its own.
ALTER TABLE card ADD COLUMN work_model text NOT NULL DEFAULT '' CHECK (work_model ~ '^([A-Za-z0-9][A-Za-z0-9._:/@~-]{0,199})?$');
-- Set on a run queued under a work model: only the study owner's own runtimes
-- that list its model may take it. The study's setting can change while runs
-- exist, so placement reads this mark alone.
ALTER TABLE agent_run ADD COLUMN own_machine boolean NOT NULL DEFAULT false;
-- Whether the machine's daemon can run a work model; an older one would discard the run.
ALTER TABLE runtime ADD COLUMN work_models boolean NOT NULL DEFAULT false;

-- A marked run doesn't go to the laboratory agent's machine.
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
  WHERE t.workspace_id = ws AND t.id = run AND t.kind IN ('role', 'rerun') AND NOT t.own_machine
$$;

-- A marked run waits only for machines that may take it. A marked report or
-- reply waits for its pinned one, whichever machine the study names. A run moved
-- to another CLI no longer waits for the machine of its last attempt.
CREATE OR REPLACE FUNCTION agent_run_waiting(ws uuid, run uuid)
RETURNS text LANGUAGE sql STABLE AS $$
  WITH t AS (
    SELECT * FROM agent_run WHERE workspace_id = ws AND id = run AND status = 'queued'
  ), last AS (
    SELECT r.* FROM t
    JOIN agent_run_receipt rc ON rc.workspace_id = t.workspace_id AND rc.agent_run_id = t.id AND rc.attempt = t.attempt
    JOIN runtime r ON r.workspace_id = rc.workspace_id AND r.id = rc.runtime_id
    WHERE (t.kind = 'rerun' OR r.harness = t.harness)
      AND (NOT t.own_machine OR (r.owner_id = t.responsible_user_id AND (t.kind = 'rerun' OR (r.work_models AND r.models @> jsonb_build_array(jsonb_build_object('value', t.requested_model))))))
  ), candidates AS (
    SELECT r.* FROM t
    JOIN card c ON c.workspace_id = t.workspace_id AND c.id = t.card_id
    JOIN runtime r ON r.workspace_id = t.workspace_id AND r.harness = t.harness
    LEFT JOIN agent_run_laboratory(t.workspace_id, t.id) la ON true
    WHERE NOT EXISTS (SELECT 1 FROM last)
      AND (t.kind = 'role' OR (t.own_machine AND t.kind IN ('report', 'reply') AND r.id = t.pinned_runtime_id))
      AND t.responsible_user_id = c.owner_id AND (t.kind = 'reply' OR (c.flag = '' AND c.ending = ''))
      AND (NOT t.own_machine OR (r.owner_id = t.responsible_user_id AND r.work_models AND r.models @> jsonb_build_array(jsonb_build_object('value', t.requested_model))))
      AND (t.responsible_user_id = r.owner_id OR r.os = 'linux')
      AND (t.kind <> 'role' OR (la.id IS NOT NULL AND r.id = la.runtime_id AND (r.owner_id = la.owner_id OR (r.os = 'linux' AND (r.visibility = 'workspace'
          OR EXISTS (SELECT 1 FROM runtime_share s WHERE s.workspace_id = r.workspace_id AND s.runtime_id = r.id AND s.user_id = la.owner_id)))))
        OR (la.id IS NULL AND ((c.machine IS NULL AND c.owner_id = r.owner_id)
        OR (c.machine = r.daemon_id AND (r.owner_id = c.owner_id OR (r.os = 'linux' AND (r.visibility = 'workspace'
          OR EXISTS (SELECT 1 FROM runtime_share s WHERE s.workspace_id = r.workspace_id AND s.runtime_id = r.id AND s.user_id = c.owner_id))))))))
  ), machines AS (
    SELECT * FROM last UNION ALL SELECT * FROM candidates
  ), why AS (
    SELECT m.created_at, COALESCE(m.custom_name, m.device_name) AS name,
      (SELECT i.text FROM inbox_item i WHERE i.workspace_id = m.workspace_id AND i.runtime_id = m.id
        AND i.kind = 'waiting_for_machine' AND i.resolved_at IS NULL ORDER BY i.created_at LIMIT 1) AS wait,
      m.status <> 'online' AS offline
    FROM machines m
    WHERE NOT EXISTS (SELECT 1 FROM machines a WHERE a.status = 'online' AND a.unhealthy_reason IS NULL)
  )
  SELECT COALESCE(
    (SELECT 'Waiting for ' || name || ': ' || COALESCE(wait, 'it is offline.')
     FROM why WHERE wait IS NOT NULL OR offline ORDER BY wait IS NULL, created_at LIMIT 1),
    (SELECT 'Waiting for a machine: ' || CASE WHEN la.runtime_id IS NULL THEN la.name || ' is not bound to one yet.'
       WHEN b.os <> 'linux' AND b.owner_id <> t.responsible_user_id THEN COALESCE(b.custom_name, b.device_name)
         || ' runs only its owner''s studies. Bind ' || la.name || ' to a shared Linux machine to run colleagues'' studies.'
       ELSE la.name || ' is bound to a machine the workspace owner may no longer use.' END || ' The workspace owner chooses its machine in Agents.'
     FROM t CROSS JOIN agent_run_laboratory(t.workspace_id, t.id) la
     LEFT JOIN runtime b ON b.workspace_id = t.workspace_id AND b.id = la.runtime_id
     WHERE t.kind = 'role' AND NOT EXISTS (SELECT 1 FROM machines)),
    (SELECT 'Update Lykeion on ' || COALESCE(r.custom_name, r.device_name) || ' to run this model.'
     FROM t JOIN card c ON c.workspace_id = t.workspace_id AND c.id = t.card_id
     JOIN runtime r ON r.workspace_id = t.workspace_id AND r.owner_id = t.responsible_user_id AND r.harness = t.harness
       AND (t.kind <> 'role' OR c.machine IS NULL OR c.machine = r.daemon_id)
       AND r.status = 'online' AND NOT r.work_models AND r.models @> jsonb_build_array(jsonb_build_object('value', t.requested_model))
       AND (t.pinned_runtime_id IS NULL OR r.id = t.pinned_runtime_id)
     WHERE t.own_machine AND t.kind <> 'rerun' AND NOT EXISTS (SELECT 1 FROM machines) ORDER BY r.created_at LIMIT 1),
    (SELECT 'Waiting for OpenCode with ' || regexp_replace(t.requested_model, '^openrouter/', '') || ' on one of your computers.'
     FROM t WHERE t.own_machine AND t.kind <> 'rerun' AND NOT EXISTS (SELECT 1 FROM machines)),
    (SELECT 'Waiting for ' || CASE t.harness WHEN 'claude' THEN 'Claude Code' WHEN 'codex' THEN 'Codex' WHEN 'opencode' THEN 'OpenCode' WHEN 'kimi' THEN 'Kimi Code' WHEN 'kiro' THEN 'Kiro' WHEN 'devin' THEN 'Devin' WHEN 'copilot' THEN 'GitHub Copilot' WHEN 'antigravity' THEN 'Antigravity' WHEN 'qwen' THEN 'Qwen Code' WHEN 'hermes' THEN 'Hermes Agent' ELSE t.harness END || ': connect this CLI on the selected machine.'
     FROM t JOIN card c ON c.workspace_id = t.workspace_id AND c.id = t.card_id
     WHERE c.study_cli IS NOT NULL AND c.auditor_cli IS NOT NULL AND NOT EXISTS (SELECT 1 FROM machines)
       AND NOT EXISTS (SELECT 1 FROM agent_run_laboratory(t.workspace_id, t.id)))
  )
$$;
