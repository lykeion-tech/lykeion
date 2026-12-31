-- NOT VALID: agents saved with such a model stay.
ALTER TABLE agent DROP CONSTRAINT agent_model_check,
  ADD CONSTRAINT agent_model_check CHECK (model ~ '^([A-Za-z0-9][A-Za-z0-9._:/@-]{0,199})?$') NOT VALID;
