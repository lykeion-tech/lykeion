LOCK TABLE agent_run_message IN ACCESS EXCLUSIVE MODE;

DO $$
BEGIN
  IF EXISTS (SELECT FROM agent_run_message WHERE raw_content IS NOT NULL) THEN
    RAISE EXCEPTION 'cannot remove original agent run messages with data absent from their previews';
  END IF;
END
$$;

ALTER TABLE agent_run_message DROP COLUMN raw_content;
