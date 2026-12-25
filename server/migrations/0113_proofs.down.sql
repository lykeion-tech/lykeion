-- Deletes every proof, with its runs, records and comments, before the kind
-- goes: without it they would turn into studies.
DELETE FROM card WHERE kind = 'proof';

-- Teams and agents of the proof stage stay, without a stage. A laboratory
-- agent needs one, and only a laboratory agent is bound to a machine.
UPDATE field_pack SET stage = '' WHERE stage = 'proof';
UPDATE agent SET stage = '', laboratory = '', runtime_id = NULL WHERE stage = 'proof';
ALTER TABLE field_pack DROP CONSTRAINT field_pack_stage_check,
  ADD CONSTRAINT field_pack_stage_check CHECK (stage IN ('', 'grounding', 'hypotheses', 'experimentation', 'validation'));
ALTER TABLE agent DROP CONSTRAINT agent_stage_check,
  ADD CONSTRAINT agent_stage_check CHECK (stage IN ('', 'grounding', 'hypotheses', 'experimentation', 'validation'));

DROP FUNCTION card_run_waiting(uuid, uuid);
DROP FUNCTION proof_run_waiting(uuid, uuid);
ALTER TABLE runtime DROP COLUMN proofs, DROP COLUMN lean_pairs;
DROP TABLE proof;
DROP TRIGGER card_kind_fixed ON card;
DROP FUNCTION card_kind_fixed();
ALTER TABLE card DROP COLUMN kind;
