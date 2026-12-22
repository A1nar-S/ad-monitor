-- name: Report :one
SELECT report FROM history_reports WHERE source = @source AND vehicle = @vehicle AND asked_at > @since;

-- name: SaveReport :exec
INSERT INTO history_reports (source, vehicle, report, asked_at)
VALUES (@source, @vehicle, @report, @asked_at)
ON CONFLICT (source, vehicle) DO UPDATE SET report = EXCLUDED.report, asked_at = EXCLUDED.asked_at;

-- name: ForgetReports :exec
DELETE FROM history_reports WHERE asked_at <= @before;

-- name: ForgetUse :exec
DELETE FROM history_use WHERE day < @before;

-- name: CountLookup :execrows
-- Counts a lookup, unless the user had as many as allowed that day.
INSERT INTO history_use AS u (user_id, day, lookups)
VALUES (@user_id, @day, 1)
ON CONFLICT (user_id, day) DO UPDATE SET lookups = u.lookups + 1 WHERE u.lookups < @per_day::int;
