-- name: ListProviderRanks :many
SELECT provider, category_id, rank FROM provider_rank ORDER BY provider, category_id;

-- name: DeleteProviderRanks :exec
DELETE FROM provider_rank;

-- name: AddProviderRank :exec
INSERT INTO provider_rank (provider, category_id, rank) VALUES (?, ?, ?);

-- A provider's fresh answer is about to be written: what it held before counts again only where the answer holds it.
-- name: ForgetDelivered :exec
UPDATE work_field SET delivered = 0, place = 999999 WHERE work_id = sqlc.arg(work_id) AND provider = sqlc.arg(provider) AND field <> sqlc.arg(kept_field);

-- name: PlaceWorkFields :exec
UPDATE work_field SET place = (SELECT v.place FROM work_field_place v
  WHERE v.work_id = work_field.work_id AND v.field = work_field.field AND v.provider = work_field.provider)
WHERE work_id IN (SELECT value FROM json_each(sqlc.arg(work_ids)));

-- name: ListPlacedWorks :many
SELECT DISTINCT work_id FROM work_field WHERE work_id > sqlc.arg(after) ORDER BY work_id LIMIT sqlc.arg(page);

-- name: StartProviderRankPass :exec
INSERT INTO provider_rank_pass (id, after_work_id) VALUES (1, 0) ON CONFLICT (id) DO UPDATE SET after_work_id = 0;

-- name: MoveProviderRankPass :exec
UPDATE provider_rank_pass SET after_work_id = sqlc.arg(after_work_id) WHERE id = 1;

-- name: GetProviderRankPass :one
SELECT after_work_id FROM provider_rank_pass WHERE id = 1;

-- name: EndProviderRankPass :exec
DELETE FROM provider_rank_pass;
