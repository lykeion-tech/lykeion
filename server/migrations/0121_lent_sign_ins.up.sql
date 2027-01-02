-- Whether the machine has an API key for this CLI, as its daemon last reported.
-- A colleague's run needs one: it never uses the machine owner's own sign-in.
ALTER TABLE runtime ADD COLUMN has_api_key boolean NOT NULL DEFAULT false;

CREATE FUNCTION cli_name(harness text) RETURNS text LANGUAGE sql IMMUTABLE AS $$
  SELECT CASE harness WHEN 'claude' THEN 'Claude Code' WHEN 'codex' THEN 'Codex' WHEN 'opencode' THEN 'OpenCode' WHEN 'kimi' THEN 'Kimi Code' WHEN 'grok' THEN 'Grok Build' WHEN 'kiro' THEN 'Kiro' WHEN 'devin' THEN 'Devin' WHEN 'copilot' THEN 'GitHub Copilot' WHEN 'antigravity' THEN 'Antigravity' WHEN 'qwen' THEN 'Qwen Code' WHEN 'hermes' THEN 'Hermes Agent' ELSE harness END
$$;

-- Why a machine runs a CLI only for its owner. The CLIs that take a key are
-- agent.TakesAPIKey's (TestGuestRefusalMatchesRegistry), on a machine that can
-- be shared.
CREATE FUNCTION guest_refusal(machine text, os text, harness text) RETURNS text LANGUAGE sql IMMUTABLE AS $$
  SELECT machine || CASE WHEN os = 'linux' AND harness IN ('claude', 'codex', 'hermes')
    THEN ' has no API key for ' || cli_name(harness) || ', so it runs it only on its owner''s studies.'
    ELSE ' runs ' || cli_name(harness) || ' only on its owner''s studies.' END
$$;

-- Whether a CLI in trouble, or in none, can still run someone's study. Its
-- owner's missing sign-in or spent limit doesn't stop a colleague's run, which
-- uses the machine's API key. Hermes has one key for both.
CREATE FUNCTION runtime_works(trouble text, harness text, colleague boolean) RETURNS boolean LANGUAGE sql IMMUTABLE AS $$
  SELECT trouble IS NULL OR (colleague AND harness <> 'hermes' AND trouble IN ('sign_in', 'provider_quota'))
$$;

-- As 0120 left it, and says when a shared machine runs the CLI only for its owner.
CREATE OR REPLACE FUNCTION agent_run_waiting(ws uuid, run uuid)
RETURNS text LANGUAGE sql STABLE AS $$
  WITH t AS (
    SELECT * FROM agent_run WHERE workspace_id = ws AND id = run AND status = 'queued'
  ), last AS (
    SELECT r.* FROM t
    JOIN agent_run_receipt rc ON rc.workspace_id = t.workspace_id AND rc.agent_run_id = t.id AND rc.attempt = t.attempt
    JOIN runtime r ON r.workspace_id = rc.workspace_id AND r.id = rc.runtime_id
    WHERE (t.kind = 'rerun' OR r.harness = t.harness)
      AND (t.responsible_user_id = r.owner_id OR (r.os = 'linux' AND (t.kind = 'rerun' OR r.has_api_key)))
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
      AND (t.responsible_user_id = r.owner_id OR (r.os = 'linux' AND r.has_api_key))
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
        AND i.kind = 'waiting_for_machine' AND i.resolved_at IS NULL
        AND NOT runtime_works(i.cause, m.harness, m.owner_id <> (SELECT responsible_user_id FROM t)) ORDER BY i.created_at LIMIT 1) AS wait,
      m.status <> 'online' AS offline
    FROM machines m
    WHERE NOT EXISTS (SELECT 1 FROM machines a WHERE a.status = 'online'
      AND runtime_works(a.unhealthy_reason, a.harness, a.owner_id <> (SELECT responsible_user_id FROM t)))
  )
  SELECT COALESCE(
    (SELECT 'Waiting for ' || name || ': ' || COALESCE(wait, 'it is offline.')
     FROM why WHERE wait IS NOT NULL OR offline ORDER BY wait IS NULL, created_at LIMIT 1),
    (SELECT 'Waiting for a machine: ' || CASE WHEN la.runtime_id IS NULL THEN la.name || ' is not bound to one yet.'
       WHEN b.owner_id <> t.responsible_user_id AND (b.os <> 'linux' OR NOT b.has_api_key) THEN guest_refusal(COALESCE(b.custom_name, b.device_name), b.os, b.harness)
         || ' ' || la.name || ' is bound to it; agents you create run on your own machine.'
       ELSE la.name || ' is bound to a machine the workspace owner may no longer use.' END
       || CASE WHEN b.owner_id <> t.responsible_user_id AND (b.os <> 'linux' OR NOT b.has_api_key) THEN '' ELSE ' The workspace owner chooses its machine in Agents.' END
     FROM t CROSS JOIN agent_run_laboratory(t.workspace_id, t.id) la
     LEFT JOIN runtime b ON b.workspace_id = t.workspace_id AND b.id = la.runtime_id
     WHERE t.kind = 'role' AND NOT EXISTS (SELECT 1 FROM machines)),
    (SELECT 'Waiting for a machine: ' || guest_refusal(COALESCE(r.custom_name, r.device_name), r.os, r.harness) || ' Choose another machine.'
     FROM t JOIN card c ON c.workspace_id = t.workspace_id AND c.id = t.card_id
     JOIN runtime r ON r.workspace_id = t.workspace_id AND r.daemon_id = c.machine AND r.harness = t.harness
       AND r.owner_id <> t.responsible_user_id AND (r.os <> 'linux' OR NOT r.has_api_key)
     WHERE t.kind = 'role' AND NOT t.own_machine AND NOT EXISTS (SELECT 1 FROM machines)
       AND NOT EXISTS (SELECT 1 FROM agent_run_laboratory(t.workspace_id, t.id)) LIMIT 1),
    (SELECT 'Update Lykeion on ' || COALESCE(r.custom_name, r.device_name) || ' to run this model.'
     FROM t JOIN card c ON c.workspace_id = t.workspace_id AND c.id = t.card_id
     JOIN runtime r ON r.workspace_id = t.workspace_id AND r.owner_id = t.responsible_user_id AND r.harness = t.harness
       AND (t.kind <> 'role' OR c.machine IS NULL OR c.machine = r.daemon_id)
       AND r.status = 'online' AND NOT r.work_models AND r.models @> jsonb_build_array(jsonb_build_object('value', t.requested_model))
       AND (t.pinned_runtime_id IS NULL OR r.id = t.pinned_runtime_id)
     WHERE t.own_machine AND t.kind <> 'rerun' AND NOT EXISTS (SELECT 1 FROM machines) ORDER BY r.created_at LIMIT 1),
    (SELECT 'Waiting for OpenCode with ' || regexp_replace(t.requested_model, '^openrouter/', '') || ' on one of your computers.'
     FROM t WHERE t.own_machine AND t.kind <> 'rerun' AND NOT EXISTS (SELECT 1 FROM machines)),
    (SELECT 'Waiting for ' || cli_name(t.harness) || ': connect this CLI on the selected machine.'
     FROM t JOIN card c ON c.workspace_id = t.workspace_id AND c.id = t.card_id
     WHERE c.study_cli IS NOT NULL AND c.auditor_cli IS NOT NULL AND NOT EXISTS (SELECT 1 FROM machines)
       AND NOT EXISTS (SELECT 1 FROM agent_run_laboratory(t.workspace_id, t.id)))
  )
$$;

-- A queued report pinned to a machine that no longer runs its CLI for the
-- study's owner can never be claimed. Without a machine it is ended like one
-- whose machine was removed (report_builds_to_resume). Hermes always works on a
-- key, which its machine's daemon reports after updating.
UPDATE agent_run t SET pinned_runtime_id = NULL FROM runtime r
WHERE t.kind = 'report' AND t.status = 'queued' AND r.workspace_id = t.workspace_id AND r.id = t.pinned_runtime_id
  AND r.owner_id <> t.responsible_user_id AND r.harness <> 'hermes';
