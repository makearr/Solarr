-- A work's release filters (stage 8 T2c): required, denied and preferred words, allowed and denied release groups.

-- name: ListWorkReleaseFilters :many
SELECT id, work_id, media_ref_prefix, kind, value, is_regex, score, created_at
FROM work_release_filter WHERE work_id = ? ORDER BY id;

-- name: CreateWorkReleaseFilter :exec
INSERT INTO work_release_filter (work_id, media_ref_prefix, kind, value, is_regex, score, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (work_id, media_ref_prefix, kind, value) DO UPDATE SET is_regex = excluded.is_regex, score = excluded.score;

-- name: DeleteWorkReleaseFilters :exec
DELETE FROM work_release_filter WHERE work_id = ?;

-- The rules of one followed person or organisation; exactly one of the two ids is given.
-- name: ListFollowReleaseFilters :many
SELECT id, person_id, organisation_id, kind, value, is_regex, score, created_at
FROM follow_release_filter WHERE person_id IS sqlc.narg(person_id) AND organisation_id IS sqlc.narg(organisation_id) ORDER BY id;

-- name: CreateFollowReleaseFilter :exec
INSERT OR REPLACE INTO follow_release_filter (person_id, organisation_id, kind, value, is_regex, score, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?);

-- name: DeleteFollowReleaseFilters :exec
DELETE FROM follow_release_filter WHERE person_id IS sqlc.narg(person_id) AND organisation_id IS sqlc.narg(organisation_id);

-- The rules a work inherits: of everyone credited in its lead person's role, and of its organisations.
-- name: ListInheritedReleaseFilters :many
SELECT id, person_id, organisation_id, kind, value, is_regex, score, created_at
FROM follow_release_filter f
WHERE f.person_id IN (
    SELECT c.person_id FROM work w
    JOIN credit c ON c.work_id = w.id AND c.edition_id = 0 AND c.part_id = 0
    WHERE w.id = sqlc.arg(work_id)
      AND c.role IN (SELECT l.role FROM credit l WHERE l.work_id = w.id AND l.person_id = w.lead_person_id))
  OR f.person_id = (SELECT lead_person_id FROM work WHERE work.id = sqlc.arg(work_id))
  OR f.organisation_id IN (SELECT organisation_id FROM work_organisation WHERE work_id = sqlc.arg(work_id))
ORDER BY f.id;
