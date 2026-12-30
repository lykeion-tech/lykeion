-- OpenRouter starts the ids of its "latest" models with ~.
ALTER TABLE agent DROP CONSTRAINT agent_model_check,
  ADD CONSTRAINT agent_model_check CHECK (model ~ '^([A-Za-z0-9][A-Za-z0-9._:/@~-]{0,199})?$');
