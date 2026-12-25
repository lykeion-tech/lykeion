ALTER TABLE agent_run ADD COLUMN requires_lean_check boolean NOT NULL DEFAULT false;
-- A rerun that replays only the study's Lean checks, not its scripts.
ALTER TABLE agent_run ADD COLUMN lean_only boolean NOT NULL DEFAULT false;
