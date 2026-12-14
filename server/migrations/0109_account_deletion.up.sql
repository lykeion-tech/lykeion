-- A person can delete their account. Labs others still use keep what they
-- wrote there, credited to a tombstone user row named "Deleted user".
ALTER TABLE "user" ADD COLUMN deleted_at timestamptz;

-- The Sign in with Apple refresh token, sealed under LYK_SECRET_KEY, kept so
-- deleting the account can revoke it as Apple requires. client is the app's
-- bundle id the token was issued to.
CREATE TABLE user_apple_token (
  user_id uuid PRIMARY KEY REFERENCES "user" ON DELETE CASCADE,
  client text NOT NULL,
  ciphertext bytea NOT NULL,
  updated_at timestamptz NOT NULL DEFAULT now()
);
GRANT SELECT, INSERT, UPDATE, DELETE ON user_apple_token TO lykeion_app;

-- coresearch_hand_over makes the lab's longest-standing other owner the owner
-- of every shared Coresearch project the departing caller alone owns, so the
-- departure that follows never refuses. Private Aristotle projects are left to
-- coresearch_depart, which archives them.
CREATE FUNCTION coresearch_hand_over(target uuid) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public AS $$
DECLARE heir uuid;
BEGIN
 IF public.app_user() IS DISTINCT FROM target OR NOT EXISTS(SELECT 1 FROM public.member m WHERE m.workspace_id=public.app_workspace() AND m.user_id=target) THEN
  RAISE EXCEPTION 'only a departing member hands over their projects' USING ERRCODE='42501';
 END IF;
 SELECT m.user_id INTO heir FROM public.member m WHERE m.workspace_id=public.app_workspace() AND m.user_id<>target AND m.role='owner'
 ORDER BY m.created_at, m.user_id LIMIT 1;
 IF heir IS NULL THEN RETURN; END IF;
 INSERT INTO public.coresearch_member(workspace_id, project_id, user_id, role)
 SELECT p.workspace_id, p.id, heir, 'owner' FROM public.coresearch_project p
 JOIN public.coresearch_member m ON m.workspace_id=p.workspace_id AND m.project_id=p.id AND m.user_id=target AND m.role='owner'
 WHERE p.workspace_id=public.app_workspace() AND p.conversation_owner_id IS NULL
  AND NOT EXISTS(SELECT 1 FROM public.coresearch_member o WHERE o.workspace_id=p.workspace_id AND o.project_id=p.id AND o.user_id<>target AND o.role='owner')
 ON CONFLICT (project_id, user_id) DO UPDATE SET role='owner';
END $$;
REVOKE ALL ON FUNCTION coresearch_hand_over(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION coresearch_hand_over(uuid) TO lykeion_app;

-- delete_account erases the calling person once they belong to no workspace.
-- Every foreign key to "user" is read from the catalog, so tables added later
-- are covered: ON DELETE CASCADE rows go, ON DELETE SET NULL columns are
-- cleared, and NO ACTION or RESTRICT rows stay, pointing at the tombstone.
CREATE FUNCTION delete_account(uid uuid) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public AS $$
DECLARE fk record; old_email text;
BEGIN
 IF public.app_user() IS DISTINCT FROM uid THEN
  RAISE EXCEPTION 'only the person can delete their account' USING ERRCODE='42501';
 END IF;
 SELECT u.email INTO old_email FROM public."user" u WHERE u.id=uid AND u.deleted_at IS NULL FOR UPDATE;
 IF NOT FOUND THEN
  RAISE EXCEPTION 'account not found' USING ERRCODE='P0002';
 END IF;
 IF EXISTS(SELECT 1 FROM public.member m WHERE m.user_id=uid) THEN
  RAISE EXCEPTION 'leave every workspace before deleting the account' USING ERRCODE='55000';
 END IF;
 FOR fk IN SELECT c.conrelid::regclass AS tbl, a.attname AS col, c.confdeltype AS action
  FROM pg_constraint c JOIN pg_attribute a ON a.attrelid=c.conrelid AND a.attnum=c.conkey[1]
  WHERE c.contype='f' AND c.confrelid='public."user"'::regclass AND array_length(c.conkey, 1)=1 -- a test refuses composite keys
  ORDER BY c.confdeltype, c.conrelid::regclass::text, a.attname
 LOOP
  CASE fk.action
   WHEN 'c' THEN EXECUTE format('DELETE FROM %s WHERE %I=$1', fk.tbl, fk.col) USING uid;
   WHEN 'n' THEN EXECUTE format('UPDATE %s SET %I=NULL WHERE %I=$1', fk.tbl, fk.col, fk.col) USING uid;
   WHEN 'd' THEN EXECUTE format('UPDATE %s SET %I=DEFAULT WHERE %I=$1', fk.tbl, fk.col, fk.col) USING uid;
   ELSE NULL; -- NO ACTION and RESTRICT: the anonymised content stays.
  END CASE;
 END LOOP;
 -- These go with research_profile_draft already; say so in case that changes.
 DELETE FROM public.research_profile_publication WHERE user_id=uid;
 DELETE FROM public.research_profile_snapshot WHERE user_id=uid;
 -- Codes and invitations are keyed by the address, not the id. A phone's
 -- code is keyed as handler.mobileCodeKey does.
 DELETE FROM public.verification_code WHERE email IN (old_email, 'mobile/' || encode(sha256(convert_to(old_email, 'UTF8')), 'hex'));
 DELETE FROM public.workspace_invitation WHERE lower(email)=lower(old_email);
 UPDATE public."user" SET email='deleted-' || id || '@deleted.invalid', name='Deleted user', google_sub=NULL, apple_sub=NULL,
  avatar_url='', timezone='UTC', career_stage='', deleted_at=now()
 WHERE id=uid;
END $$;
REVOKE ALL ON FUNCTION delete_account(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION delete_account(uuid) TO lykeion_app;
