-- A read-only workspace keeps its due decisions and queued runs until it fits
-- its plan. These sweeps read only their oldest rows, so waiting ones must not
-- fill the list. The 14 days are plan.Grace.
CREATE FUNCTION plan_read_only(ws uuid, at timestamptz) RETURNS boolean
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public AS $$
  SELECT EXISTS (SELECT 1 FROM workspace_plan WHERE workspace_id = ws AND over_since <= at - interval '14 days')
$$;
REVOKE ALL ON FUNCTION plan_read_only(uuid, timestamptz) FROM PUBLIC;

CREATE OR REPLACE FUNCTION due_decisions(at timestamptz) RETURNS TABLE (workspace_id uuid,id uuid,card_id uuid)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=public AS $$
 SELECT workspace_id,id,card_id FROM inbox_item WHERE kind<>'manual_decision'
 AND status='open' AND expires_at IS NOT NULL AND expires_at<=at AND card_id IS NOT NULL
 AND NOT plan_read_only(workspace_id,at)
 ORDER BY expires_at,id LIMIT 100
$$;

CREATE OR REPLACE FUNCTION due_reminders(at timestamptz) RETURNS TABLE (workspace_id uuid,id uuid)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=public AS $$
 SELECT workspace_id,id FROM inbox_item WHERE kind<>'manual_decision'
 AND status='open' AND expires_at IS NOT NULL AND reminded_at IS NULL AND expires_at<=at+interval '24 hours'
 AND NOT plan_read_only(workspace_id,at)
 ORDER BY expires_at,id LIMIT 100
$$;

CREATE OR REPLACE FUNCTION due_manual_reminders(at timestamptz) RETURNS TABLE(workspace_id uuid,id uuid,user_id uuid)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=public AS $$
 SELECT i.workspace_id,i.id,i.user_id FROM inbox_item i JOIN "user" u ON u.id=i.user_id
 JOIN member m ON m.workspace_id=i.workspace_id AND m.user_id=i.user_id
 JOIN pg_timezone_names z ON z.name=u.timezone
 WHERE i.kind='manual_decision' AND i.status='open' AND i.resolved_at IS NULL
 AND i.reminded_at IS NULL AND i.deadline IS NOT NULL AND i.archived_at IS NULL
 AND (i.snoozed_until IS NULL OR i.snoozed_until<=at)
 AND at >= ((i.deadline-1)::timestamp AT TIME ZONE u.timezone)
 AND (i.card_id IS NULL OR EXISTS(SELECT 1 FROM card c WHERE c.id=i.card_id AND c.workspace_id=i.workspace_id))
 AND NOT plan_read_only(i.workspace_id,at)
 ORDER BY i.deadline,i.id LIMIT 100
$$;

CREATE OR REPLACE FUNCTION autoresearch_stale_runs(at timestamptz) RETURNS TABLE (workspace_id uuid, run_id uuid)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public AS $$
  SELECT workspace_id, id FROM autoresearch_run
  WHERE status = 'queued' AND card_id IS NULL AND agent_run_id IS NULL AND created_at < at - interval '1 minute'
    AND NOT plan_read_only(workspace_id, at)
  ORDER BY created_at LIMIT 500
$$;
