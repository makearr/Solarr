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

-- The rules of one followed person, organisation or tag; exactly one of the three ids is given.
-- name: ListSubjectReleaseFilters :many
SELECT id, person_id, organisation_id, tag_id, kind, value, is_regex, score, created_at
FROM subject_release_filter
WHERE person_id IS sqlc.narg(person_id) AND organisation_id IS sqlc.narg(organisation_id) AND tag_id IS sqlc.narg(tag_id)
ORDER BY id;

-- name: CreateSubjectReleaseFilter :exec
INSERT OR REPLACE INTO subject_release_filter (person_id, organisation_id, tag_id, kind, value, is_regex, score, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?);

-- name: DeleteSubjectReleaseFilters :exec
DELETE FROM subject_release_filter
WHERE person_id IS sqlc.narg(person_id) AND organisation_id IS sqlc.narg(organisation_id) AND tag_id IS sqlc.narg(tag_id);

-- The rules a work inherits: of everyone credited in its lead person's role, of its organisations, and of its tags
-- and the tags above them.
-- name: ListInheritedReleaseFilters :many
SELECT id, person_id, organisation_id, tag_id, kind, value, is_regex, score, created_at
FROM subject_release_filter f
WHERE f.person_id IN (
    SELECT c.person_id FROM work w
    JOIN credit c ON c.work_id = w.id AND c.edition_id = 0 AND c.part_id = 0
    WHERE w.id = sqlc.arg(work_id)
      AND c.role IN (SELECT l.role FROM credit l WHERE l.work_id = w.id AND l.person_id = w.lead_person_id))
  OR f.person_id = (SELECT lead_person_id FROM work WHERE work.id = sqlc.arg(work_id))
  OR f.organisation_id IN (SELECT organisation_id FROM work_organisation WHERE work_id = sqlc.arg(work_id))
  OR f.tag_id IN (SELECT k.value FROM json_each(CAST(sqlc.arg(tag_ids) AS TEXT)) k)
ORDER BY f.id;

-- name: MergeTagReleaseFiltersInto :exec
UPDATE OR IGNORE subject_release_filter SET tag_id = sqlc.arg(into_id) WHERE tag_id = sqlc.arg(from_id);
