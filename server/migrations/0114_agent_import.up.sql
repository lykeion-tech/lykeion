-- A computer that can list its owner's agents says so each time it asks for work.
ALTER TABLE runtime ADD COLUMN agent_import boolean NOT NULL DEFAULT false;

ALTER TABLE runtime_skill_request DROP CONSTRAINT runtime_skill_request_operation_check,
  DROP CONSTRAINT runtime_skill_request_check,
  ADD CONSTRAINT runtime_skill_request_operation_check CHECK (operation IN ('list', 'import', 'agents', 'agent')),
  ADD CONSTRAINT runtime_skill_request_check CHECK (
    (operation IN ('list', 'agents') AND cardinality(keys) = 0)
    OR (operation = 'import' AND cardinality(keys) BETWEEN 1 AND 10)
    OR (operation = 'agent' AND cardinality(keys) = 1));

-- An answer about agents holds their instructions: maintenance deletes it once
-- the person can no longer read it.
CREATE INDEX runtime_skill_request_agents_sweep ON runtime_skill_request (workspace_id, completed_at)
WHERE operation IN ('agents', 'agent') AND completed_at IS NOT NULL;

CREATE OR REPLACE FUNCTION public.runtime_skill_timeout_candidates(after_workspace uuid) RETURNS TABLE(workspace_id uuid, eligible boolean)
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog AS $$
BEGIN
  IF public.app_user() IS DISTINCT FROM '00000000-0000-0000-0000-000000000000'::uuid
     OR public.app_workspace() IS DISTINCT FROM '00000000-0000-0000-0000-000000000000'::uuid THEN
    RAISE EXCEPTION 'maintenance identity required' USING ERRCODE = '42501';
  END IF;
  IF after_workspace IS NULL THEN
    RAISE EXCEPTION 'invalid maintenance cursor' USING ERRCODE = '22023';
  END IF;
  RETURN QUERY
    SELECT w.id, EXISTS (
      SELECT 1 FROM public.runtime_skill_request q
      WHERE q.workspace_id = w.id AND q.status IN ('pending', 'running')
        AND q.expires_at <= pg_catalog.statement_timestamp()
    ) OR EXISTS (
      SELECT 1 FROM public.runtime_skill_request q
      WHERE q.workspace_id = w.id AND q.operation IN ('agents', 'agent')
        AND q.completed_at <= pg_catalog.statement_timestamp() - interval '5 minutes'
    )
    FROM (SELECT id FROM public.workspace WHERE id > after_workspace ORDER BY id LIMIT 64) w
    ORDER BY w.id;
END $$;
