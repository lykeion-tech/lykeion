-- Deleted accounts stay anonymised; only their marker goes, so they read as
-- ordinary users named "Deleted user" that nobody can sign in to.
DROP FUNCTION delete_account(uuid);
DROP FUNCTION coresearch_hand_over(uuid);
ALTER TABLE "user" DROP COLUMN deleted_at;
