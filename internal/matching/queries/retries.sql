-- name: PlanRetry :exec
-- An ad already waiting keeps its turn.
INSERT INTO ad_retries (source, external_id, listing, next_at)
VALUES (@source, @external_id, @listing, now() + make_interval(secs => @wait_seconds::float8))
ON CONFLICT (source, external_id) DO NOTHING;

-- name: ClaimRetry :one
-- The ad due the longest, its attempt counted. It is leased: due again only
-- after lease_seconds, should this attempt never end.
UPDATE ad_retries SET attempts = attempts + 1, next_at = now() + make_interval(secs => @lease_seconds::float8)
WHERE (source, external_id) = (
    SELECT r.source, r.external_id FROM ad_retries r WHERE r.next_at <= now()
    ORDER BY r.next_at LIMIT 1 FOR UPDATE SKIP LOCKED
)
RETURNING *;

-- name: PostponeRetry :exec
UPDATE ad_retries SET next_at = now() + make_interval(secs => @wait_seconds::float8)
WHERE source = @source AND external_id = @external_id;

-- name: DeleteRetry :exec
DELETE FROM ad_retries WHERE source = @source AND external_id = @external_id;
