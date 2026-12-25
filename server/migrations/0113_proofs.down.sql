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

DROP FUNCTION may_answer(uuid, uuid, boolean);
ALTER TABLE inbox_item DROP COLUMN statement_check, DROP COLUMN statement_sha256;
DROP FUNCTION card_run_waiting(uuid, uuid);
DROP FUNCTION proof_run_waiting(uuid, uuid);
ALTER TABLE runtime DROP COLUMN proofs, DROP COLUMN lean_pairs;
DROP TABLE proof;
DROP TRIGGER card_kind_fixed ON card;
DROP FUNCTION card_kind_fixed();
ALTER TABLE card DROP COLUMN kind;
