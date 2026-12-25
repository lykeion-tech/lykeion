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

-- What a queued run of a proof waits for when every machine online that could
-- take it has a daemon that doesn't work proofs; NULL otherwise.
CREATE FUNCTION proof_run_waiting(ws uuid, run uuid)
RETURNS text LANGUAGE sql STABLE AS $$
  SELECT 'Update Lykeion on this machine' FROM agent_run t
  JOIN card c ON c.workspace_id = t.workspace_id AND c.id = t.card_id AND c.kind = 'proof'
  LEFT JOIN agent_run_laboratory(t.workspace_id, t.id) la ON true
  JOIN runtime r ON r.workspace_id = t.workspace_id AND r.status = 'online' AND r.unhealthy_reason IS NULL
    AND CASE
      WHEN t.kind = 'reply' THEN r.id = t.pinned_runtime_id
      -- a rerun runs no agent CLI, so any of the machine's runtimes may take it
      WHEN la.id IS NOT NULL THEN r.id = la.runtime_id OR t.kind = 'rerun'
        AND r.daemon_id = (SELECT b.daemon_id FROM runtime b WHERE b.workspace_id = t.workspace_id AND b.id = la.runtime_id)
      ELSE (t.kind = 'rerun' OR r.harness = t.harness)
        AND CASE WHEN c.machine IS NULL THEN r.owner_id = c.owner_id ELSE r.daemon_id = c.machine END
    END
  WHERE t.workspace_id = ws AND t.id = run AND t.status = 'queued'
  HAVING count(*) > 0 AND NOT bool_or(r.proofs)
$$;
REVOKE ALL ON FUNCTION proof_run_waiting(uuid, uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION proof_run_waiting(uuid, uuid) TO lykeion_app;

ALTER TABLE agent DROP CONSTRAINT agent_stage_check,
  ADD CONSTRAINT agent_stage_check CHECK (stage IN ('', 'grounding', 'hypotheses', 'experimentation', 'validation', 'proof'));
ALTER TABLE field_pack DROP CONSTRAINT field_pack_stage_check,
  ADD CONSTRAINT field_pack_stage_check CHECK (stage IN ('', 'grounding', 'hypotheses', 'experimentation', 'validation', 'proof'));
