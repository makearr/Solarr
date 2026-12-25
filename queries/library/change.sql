-- The library change log paired instances read.

-- name: CurrentChangeSeq :one
SELECT seq FROM change_seq WHERE id = 1;

-- name: NextChangeSeq :one
UPDATE change_seq SET seq = seq + 1 WHERE id = 1 RETURNING seq;

-- name: ChangeSeqOfWork :one
SELECT seq FROM work_change WHERE work_id = ?;

-- name: ListUnnumberedChanges :many
SELECT work_id FROM work_change WHERE seq = 0 ORDER BY work_id LIMIT sqlc.arg(page);

-- name: NumberChange :exec
UPDATE work_change SET seq = sqlc.arg(seq) WHERE work_id = sqlc.arg(work_id);

-- A removal a person made: one row per library the work is taken out of, before its wanted items go.
-- name: ListWorkLibraries :many
SELECT DISTINCT category_id FROM desired_item WHERE work_id = ? ORDER BY category_id;

-- name: InsertWorkGoneByPerson :exec
INSERT INTO work_gone (seq, category_id, external_ids_json, by_person, gone_at)
SELECT sqlc.arg(seq), sqlc.arg(category_id),
  CAST((SELECT json_group_array(json_object('provider', e.provider, 'id', e.external_id))
    FROM work_external_id e WHERE e.work_id = sqlc.arg(work_id)) AS TEXT), 1, sqlc.arg(gone_at)
WHERE EXISTS (SELECT 1 FROM work_external_id x WHERE x.work_id = sqlc.arg(work_id));

-- name: ListWorkGone :many
SELECT seq, category_id, external_ids_json, by_person, gone_at
FROM work_gone WHERE seq > sqlc.arg(after) AND category_id = sqlc.arg(category_id) AND by_person = 1
ORDER BY seq LIMIT sqlc.arg(page);

-- name: PruneWorkGone :execrows
DELETE FROM work_gone WHERE seq IN (SELECT g.seq FROM work_gone g WHERE g.gone_at < sqlc.arg(before) ORDER BY g.seq LIMIT sqlc.arg(page));
