-- name: CreateProof :one
INSERT INTO proof (workspace_id, card_id, asked_in, lean_version, mathlib_revision, mathlib_commit, source_card_id, given_title)
SELECT c.workspace_id, c.id, @asked_in, @lean_version, @mathlib_revision, @mathlib_commit, sqlc.narg(source_card_id)::uuid, c.title
FROM card c WHERE c.workspace_id = @workspace_id AND c.id = @card_id
RETURNING *;

-- Gives the proof a title, unless a person gave it one.
-- name: GiveProofTitle :exec
WITH given AS (
  UPDATE proof p SET given_title = @title FROM card c
  WHERE p.workspace_id = @workspace_id AND p.card_id = @card_id AND c.workspace_id = p.workspace_id AND c.id = p.card_id AND c.title = p.given_title
  RETURNING p.card_id
)
UPDATE card SET title = @title, version = version + 1 FROM given WHERE card.workspace_id = @workspace_id AND card.id = given.card_id;

-- A person's title: with no given_title to match, no agent's replaces it.
-- name: RenameProof :one
WITH named AS (
  UPDATE proof SET given_title = '' WHERE workspace_id = @workspace_id AND card_id = @card_id RETURNING card_id
)
UPDATE card SET title = @title, version = version + 1 FROM named WHERE card.workspace_id = @workspace_id AND card.id = named.card_id
RETURNING sqlc.embed(card);

-- name: ApproveProofStatement :exec
UPDATE proof SET statement = @statement::text, statement_sha256 = @statement_sha256::text, statement_check = @statement_check::text,
  approved_by = @approved_by::uuid, approved_at = @approved_at::timestamptz
WHERE workspace_id = @workspace_id AND card_id = @card_id;

-- name: ClearProofApproval :exec
UPDATE proof SET statement = NULL, statement_sha256 = NULL, statement_check = NULL, approved_by = NULL, approved_at = NULL,
  rounds_left = 3, recheck_timeouts = 0
WHERE workspace_id = @workspace_id AND card_id = @card_id;

-- Proves or disproves the approved statement: only an accepted recheck of that
-- exact text runs this, and only once.
-- name: SettleProof :execrows
UPDATE proof SET result = @result
WHERE workspace_id = @workspace_id AND card_id = @card_id AND result = '' AND statement_sha256 = @statement_sha256::text;

-- name: EndProofNotSettled :execrows
UPDATE proof SET result = 'not_settled' WHERE workspace_id = @workspace_id AND card_id = @card_id AND result = '';

-- A new round writes a new proof, whose recheck has its own retry.
-- name: UseProofRound :one
UPDATE proof SET rounds_left = GREATEST(rounds_left - 1, 0), recheck_timeouts = 0 WHERE workspace_id = @workspace_id AND card_id = @card_id
RETURNING rounds_left;

-- name: CountRecheckTimeout :one
UPDATE proof SET recheck_timeouts = recheck_timeouts + 1 WHERE workspace_id = @workspace_id AND card_id = @card_id
RETURNING recheck_timeouts;

-- A person lets the proof go on: three rounds again if none was left.
-- name: RenewProofRounds :exec
UPDATE proof SET rounds_left = CASE WHEN rounds_left > 0 THEN rounds_left ELSE 3 END, recheck_timeouts = 0
WHERE workspace_id = @workspace_id AND card_id = @card_id;

-- The approved statement and the solution to recheck against it: that of the
-- check named by the newest hand-in of the Proof stage, once that check found
-- it finished. No row when there is none.
-- name: ProofSolution :one
SELECT sqlc.embed(p), h.round AS handed_in, k.key, k.body FROM proof p
JOIN LATERAL (
  SELECT r.round, r.body->'hand_in' AS hand_in FROM record r
  WHERE r.workspace_id = p.workspace_id AND r.card_id = p.card_id AND r.kind = 'hand_in' AND r.board_column = 'experimentation'
    AND r.role IN ('leader', 'agent') AND r.superseded_at IS NULL
  ORDER BY r.round DESC, r.created_at DESC, r.id DESC LIMIT 1
) h ON h.hand_in->>'status' = 'done'
JOIN record k ON k.workspace_id = p.workspace_id AND k.card_id = p.card_id AND k.key = h.hand_in->>'check' AND k.round = h.round
  AND k.kind = 'proof_check' AND k.superseded_at IS NULL AND k.body->>'tool' = 'check_proof'
WHERE p.workspace_id = @workspace_id AND p.card_id = @card_id AND p.statement IS NOT NULL
  AND k.body->>'statement_sha256' = p.statement_sha256 AND k.body->'accepted' = 'true' AND k.body->>'finished' IN ('proved', 'disproved');

-- A proof whose owner left goes on under another person, on their machines.
-- name: SetProofOwner :exec
UPDATE card SET owner_id = @owner_id, machine = NULL, version = version + 1
WHERE workspace_id = @workspace_id AND id = @card_id AND kind = 'proof';

-- name: GetProof :one
SELECT * FROM proof WHERE workspace_id = @workspace_id AND card_id = @card_id;

-- What a proof's run starts from: the approved statement with the check it was
-- approved from, or the latest check of a statement; and the latest check of a
-- solution to the approved statement. A record with no readable statement is
-- passed over.
-- name: ProofWork :one
SELECT p.lean_version, p.mathlib_revision, p.mathlib_commit,
  COALESCE(p.statement, s.body->>'statement', '')::text AS statement,
  COALESCE(s.body->>'examples', '')::text AS examples,
  COALESCE(s.body->>'messages', '')::text AS statement_messages,
  COALESCE(k.body->>'solution', '')::text AS solution,
  COALESCE(k.body->>'messages', '')::text AS solution_messages
FROM proof p
LEFT JOIN LATERAL (
  SELECT r.body FROM record r
  WHERE r.workspace_id = p.workspace_id AND r.card_id = p.card_id AND r.kind = 'proof_check'
    AND jsonb_typeof(r.body->'statement') = 'string' AND COALESCE(r.body->>'solution', '') = ''
    AND CASE WHEN p.statement IS NULL THEN r.superseded_at IS NULL ELSE r.key = p.statement_check END
  ORDER BY r.created_at DESC, r.id DESC LIMIT 1
) s ON true
LEFT JOIN LATERAL (
  SELECT r.body FROM record r
  WHERE r.workspace_id = p.workspace_id AND r.card_id = p.card_id AND r.kind = 'proof_check' AND r.superseded_at IS NULL
    AND r.body->>'solution' <> '' AND r.body->>'statement_sha256' = p.statement_sha256
  ORDER BY r.created_at DESC, r.id DESC LIMIT 1
) k ON true
WHERE p.workspace_id = @workspace_id AND p.card_id = @card_id;

-- Every proof, or one, or a project's. step is the role of the run at work, ""
-- for none; the steps are those of the latest solution to the approved
-- statement that builds.
-- name: ProofRows :many
SELECT sqlc.embed(c), sqlc.embed(p),
  COALESCE(NULLIF(u.name, ''), u.email)::text AS owner_name,
  f.id AS team_id, COALESCE(a.name, f.name, '')::text AS assignee_name,
  COALESCE((SELECT w FROM agent_run t, card_run_waiting(t.workspace_id, t.id) w
    WHERE t.workspace_id = c.workspace_id AND t.card_id = c.id AND t.status = 'queued' AND w IS NOT NULL
    ORDER BY t.created_at, t.id LIMIT 1), '')::text AS waiting,
  COALESCE((SELECT t.role FROM agent_run t WHERE t.workspace_id = c.workspace_id AND t.card_id = c.id
    AND t.status IN ('dispatched', 'running') ORDER BY t.created_at DESC, t.id DESC LIMIT 1), '')::text AS step,
  COALESCE(k.done, 0)::int AS steps_done, COALESCE(k.total, 0)::int AS steps_total,
  GREATEST(c.created_at, (SELECT max(e.created_at) FROM event e WHERE e.workspace_id = c.workspace_id AND e.card_id = c.id))::timestamptz AS updated_at
FROM proof p
JOIN card c ON c.workspace_id = p.workspace_id AND c.id = p.card_id
JOIN "user" u ON u.id = c.owner_id
LEFT JOIN agent a ON a.workspace_id = c.workspace_id AND a.id = c.assignee_id
LEFT JOIN card_team ct ON ct.workspace_id = c.workspace_id AND ct.card_id = c.id AND ct.board_column = 'grounding'
LEFT JOIN field_pack f ON f.workspace_id = ct.workspace_id AND f.id = ct.pack_id
LEFT JOIN LATERAL (
  SELECT count(*) AS total, count(*) FILTER (WHERE (s->>'done')::boolean) AS done
  FROM jsonb_array_elements((SELECT r.body->'steps' FROM record r
    WHERE r.workspace_id = p.workspace_id AND r.card_id = p.card_id AND r.kind = 'proof_check' AND r.superseded_at IS NULL
      AND r.body->>'solution' <> '' AND r.body->>'statement_sha256' = p.statement_sha256
      AND jsonb_typeof(r.body->'steps') = 'array' -- absent when the solution doesn't build
    ORDER BY r.created_at DESC, r.id DESC LIMIT 1)) s
) k ON true
WHERE p.workspace_id = @workspace_id
  AND (sqlc.narg(card_id)::uuid IS NULL OR p.card_id = sqlc.narg(card_id))
  AND (sqlc.narg(research_id)::uuid IS NULL OR c.research_id = sqlc.narg(research_id))
ORDER BY updated_at DESC, c.number DESC;

-- The open question each proof waits on, or one proof's: its statement's
-- approval before any other, then the newest.
-- name: OpenProofDecisions :many
SELECT DISTINCT ON (i.card_id) i.* FROM inbox_item i JOIN proof p ON p.workspace_id = i.workspace_id AND p.card_id = i.card_id
WHERE i.workspace_id = @workspace_id AND (sqlc.narg(card_id)::uuid IS NULL OR i.card_id = sqlc.narg(card_id))
  AND i.status = 'open' AND i.resolved_at IS NULL AND i.archived_at IS NULL
  AND i.kind NOT IN ('manual_decision', 'study_report') AND (jsonb_array_length(i.options) > 0 OR i.question_set IS NOT NULL)
ORDER BY i.card_id, i.cause IS NOT DISTINCT FROM 'statement_approval' DESC, i.created_at DESC, i.id DESC;

-- The records a proof's page shows, oldest first. An approval stays in the
-- history once another replaces it. A proof can have hundreds of large checks,
-- so only those shown are read: the latest of a statement; of the solutions to
-- the approved one, the latest and the latest that builds; and the one that the
-- accepted recheck names. solution is already in order, so PostgreSQL 17 needs no
-- sort for each ORDER BY, and each LIMIT stops at its first match.
-- name: ProofRecords :many
WITH solution AS MATERIALIZED (
  SELECT r.id, r.created_at, r.body FROM record r
  WHERE r.workspace_id = @workspace_id AND r.card_id = @card_id AND r.kind = 'proof_check' AND r.superseded_at IS NULL AND r.board_column = 'experimentation'
  ORDER BY r.created_at DESC, r.id DESC
), named AS (
  SELECT p.statement_sha256, (SELECT a.body->>'solution_sha256' FROM record a
    WHERE a.workspace_id = p.workspace_id AND a.card_id = p.card_id AND a.kind = 'proof_recheck' AND a.superseded_at IS NULL
      AND a.body->>'verdict' = 'accepted' ORDER BY a.created_at DESC, a.id DESC LIMIT 1) AS rechecked
  FROM proof p WHERE p.workspace_id = @workspace_id AND p.card_id = @card_id
)
SELECT * FROM record WHERE record.workspace_id = @workspace_id AND record.card_id = @card_id
  AND (kind = 'proof_approval' OR superseded_at IS NULL AND (kind = 'proof_recheck' OR id IN (
    (SELECT s.id FROM record s WHERE s.workspace_id = @workspace_id AND s.card_id = @card_id AND s.kind = 'proof_check' AND s.superseded_at IS NULL
      AND s.board_column IN ('grounding', 'hypotheses') ORDER BY s.created_at DESC, s.id DESC LIMIT 1)
    UNION ALL (SELECT l.id FROM solution l WHERE l.body->>'statement_sha256' = (SELECT n.statement_sha256 FROM named n)
      ORDER BY l.created_at DESC, l.id DESC LIMIT 1)
    UNION ALL (SELECT b.id FROM solution b WHERE b.body->>'statement_sha256' = (SELECT n.statement_sha256 FROM named n)
      AND (b.body->'accepted' = 'true' OR jsonb_typeof(b.body->'steps') = 'array')
      ORDER BY b.created_at DESC, b.id DESC LIMIT 1)
    UNION ALL (SELECT x.id FROM solution x WHERE (SELECT n.rechecked FROM named n) IS NOT NULL
      AND x.body->>'statement_sha256' = (SELECT n.statement_sha256 FROM named n)
      AND encode(sha256(convert_to(x.body->>'solution', 'UTF8')), 'hex') = (SELECT n.rechecked FROM named n)
      ORDER BY x.created_at DESC, x.id DESC LIMIT 1))))
ORDER BY created_at, id;
