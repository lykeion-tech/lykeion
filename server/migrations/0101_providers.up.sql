-- Every provider of the agent registry (server/pkg/agent/providers.go) can be
-- stored wherever Claude Code and Codex can. cursor stays storable so old rows
-- can still explain why they no longer run. card.study_cli and auditor_cli
-- stay Claude Code or Codex.
ALTER TABLE runtime DROP CONSTRAINT runtime_harness_check,
  ADD CONSTRAINT runtime_harness_check CHECK (harness IN ('claude', 'codex', 'opencode', 'kimi', 'grok', 'kiro', 'devin', 'qoder', 'hermes', 'copilot', 'antigravity', 'qwen', 'cursor'));
ALTER TABLE agent DROP CONSTRAINT agent_harness_check,
  ADD CONSTRAINT agent_harness_check CHECK (harness IN ('claude', 'codex', 'opencode', 'kimi', 'grok', 'kiro', 'devin', 'qoder', 'hermes', 'copilot', 'antigravity', 'qwen', 'cursor'));
ALTER TABLE agent_run DROP CONSTRAINT agent_run_harness_check,
  ADD CONSTRAINT agent_run_harness_check CHECK (harness IN ('claude', 'codex', 'opencode', 'kimi', 'grok', 'kiro', 'devin', 'qoder', 'hermes', 'copilot', 'antigravity', 'qwen', 'cursor', ''));
ALTER TABLE coresearch_chat DROP CONSTRAINT coresearch_chat_cli_check,
  ADD CONSTRAINT coresearch_chat_cli_check CHECK (cli IN ('claude', 'codex', 'opencode', 'kimi', 'grok', 'kiro', 'devin', 'qoder', 'hermes', 'copilot', 'antigravity', 'qwen'));
ALTER TABLE coresearch_conversation DROP CONSTRAINT coresearch_conversation_snapshot_harness_check,
  ADD CONSTRAINT coresearch_conversation_snapshot_harness_check CHECK (snapshot_harness IN ('claude', 'codex', 'opencode', 'kimi', 'grok', 'kiro', 'devin', 'qoder', 'hermes', 'copilot', 'antigravity', 'qwen'));

-- "Waiting for <CLI>" names each provider.
CREATE OR REPLACE FUNCTION agent_run_waiting(ws uuid, run uuid)
RETURNS text LANGUAGE sql STABLE AS $$
  WITH t AS (
    SELECT * FROM agent_run WHERE workspace_id = ws AND id = run AND status = 'queued'
  ), last AS (
    SELECT r.* FROM t
    JOIN agent_run_receipt rc ON rc.workspace_id = t.workspace_id AND rc.agent_run_id = t.id AND rc.attempt = t.attempt
    JOIN runtime r ON r.workspace_id = rc.workspace_id AND r.id = rc.runtime_id
  ), candidates AS (
    SELECT r.* FROM t
    JOIN card c ON c.workspace_id = t.workspace_id AND c.id = t.card_id
    JOIN runtime r ON r.workspace_id = t.workspace_id AND r.harness = t.harness
    LEFT JOIN agent_run_laboratory(t.workspace_id, t.id) la ON true
    WHERE NOT EXISTS (SELECT 1 FROM last)
      AND t.kind = 'role' AND t.responsible_user_id = c.owner_id AND c.flag = '' AND c.ending = ''
      AND (t.responsible_user_id = r.owner_id OR r.os = 'linux')
      AND ((la.id IS NOT NULL AND r.id = la.runtime_id AND (r.owner_id = la.owner_id OR (r.os = 'linux' AND (r.visibility = 'workspace'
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
    (SELECT 'Waiting for ' || CASE t.harness WHEN 'claude' THEN 'Claude Code' WHEN 'codex' THEN 'Codex' WHEN 'opencode' THEN 'OpenCode' WHEN 'kimi' THEN 'Kimi Code' WHEN 'grok' THEN 'Grok Build' WHEN 'kiro' THEN 'Kiro' WHEN 'devin' THEN 'Devin' WHEN 'qoder' THEN 'Qoder' WHEN 'hermes' THEN 'Hermes' WHEN 'copilot' THEN 'GitHub Copilot' WHEN 'antigravity' THEN 'Antigravity' WHEN 'qwen' THEN 'Qwen Code' ELSE t.harness END || ': connect this CLI on the selected machine.'
     FROM t JOIN card c ON c.workspace_id = t.workspace_id AND c.id = t.card_id
     WHERE c.study_cli IS NOT NULL AND c.auditor_cli IS NOT NULL AND NOT EXISTS (SELECT 1 FROM machines)
       AND NOT EXISTS (SELECT 1 FROM agent_run_laboratory(t.workspace_id, t.id)))
  )
$$;
