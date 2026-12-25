-- name: ListProviderRanks :many
SELECT provider, category_id, rank FROM provider_rank ORDER BY provider, category_id;

-- name: DeleteProviderRanks :exec
DELETE FROM provider_rank;

-- name: AddProviderRank :exec
INSERT INTO provider_rank (provider, category_id, rank) VALUES (?, ?, ?);

-- name: ListProviderRanksOfWork :many
SELECT provider, CAST(MIN(rank) AS INTEGER) AS rank FROM provider_rank
WHERE category_id IN (SELECT category_id FROM desired_item WHERE work_id = sqlc.arg(work_id))
GROUP BY provider;
