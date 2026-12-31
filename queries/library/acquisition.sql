-- Candidates, decisions and provenance. Column lists follow table order.

-- A client that is given the same download again answers the same reference (a torrent's info hash), which one row per
-- reference holds: a row that is no longer in flight gives it up.
-- name: RetireAcquisitionClientRef :exec
UPDATE acquisition SET download_client_ref = download_client_ref || '#' || id
WHERE downloader_id = ? AND download_client_ref = ? AND state IN ('IMPORTED', 'CLEANED', 'FAILED', 'CANCELLED');

-- name: CreateAcquisition :one
INSERT INTO acquisition (id, desired_item_id, candidate_id, indexer_id, candidate_guid,
                         candidate_title, search_terms, downloader_id,
                         download_client_ref, download_dir, client_category,
                         client_fingerprint, protocol, ddl_resolved_url,
                         ddl_bytes_done, ddl_resumable, state, last_error,
                         created_at, updated_at, content_hash, size_bytes, parts_json)
VALUES ((SELECT MAX(COALESCE((SELECT MAX(id) FROM acquisition), 0), COALESCE((SELECT value FROM id_high_water WHERE name = 'acquisition'), 0)) + 1), ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
RETURNING id, desired_item_id, candidate_id, indexer_id, candidate_guid,
          candidate_title, search_terms, downloader_id, download_client_ref,
          download_dir, client_category, client_fingerprint, protocol,
          ddl_resolved_url, ddl_bytes_done, ddl_resumable, state, last_error,
          created_at, updated_at, content_hash, size_bytes, parts_json;

-- name: RecordAcquisitionQuality :exec
INSERT INTO acquisition_quality (acquisition_id, quality_profile_id) VALUES (?, ?)
ON CONFLICT (acquisition_id) DO UPDATE SET quality_profile_id = excluded.quality_profile_id;

-- name: GetAcquisitionQuality :one
SELECT quality_profile_id FROM acquisition_quality WHERE acquisition_id = ?;

-- name: GetAcquisition :one
SELECT id, desired_item_id, candidate_id, indexer_id, candidate_guid,
       candidate_title, search_terms, downloader_id, download_client_ref,
       download_dir, client_category, client_fingerprint, protocol,
       ddl_resolved_url, ddl_bytes_done, ddl_resumable, state, last_error,
       created_at, updated_at, content_hash, size_bytes, parts_json
FROM acquisition WHERE id = ?;

-- The downloads on their way for parts that are the same broadcast as a part of this item's work: its part, the other
-- part, and what the download and its item cover there.
-- name: ListLinkedActiveDownloads :many
SELECT p.media_ref AS part_ref, op.media_ref AS other_ref, di.media_ref AS other_item_ref, a.parts_json
FROM desired_item mine
JOIN work_part p ON p.work_id = mine.work_id
JOIN (SELECT from_id AS part_id, to_id AS other_part_id FROM relationship
      WHERE kind = 'same_content' AND from_type = 'part' AND to_type = 'part'
      UNION ALL
      SELECT to_id, from_id FROM relationship WHERE kind = 'same_content' AND from_type = 'part' AND to_type = 'part') l
  ON l.part_id = p.id
JOIN work_part op ON op.id = l.other_part_id
JOIN desired_item di ON di.work_id = op.work_id
JOIN acquisition a ON a.desired_item_id = di.id AND a.state NOT IN ('IMPORTED', 'CLEANED', 'FAILED', 'CANCELLED')
WHERE mine.id = ?
ORDER BY p.media_ref, a.id;

-- Every download of an item still on its way, with the parts each covers (several may run at once).
-- name: ListActiveAcquisitionsForItem :many
SELECT id, desired_item_id, candidate_id, indexer_id, candidate_guid,
       candidate_title, search_terms, downloader_id, download_client_ref,
       download_dir, client_category, client_fingerprint, protocol,
       ddl_resolved_url, ddl_bytes_done, ddl_resumable, state, last_error,
       created_at, updated_at, content_hash, size_bytes, parts_json
FROM acquisition
WHERE desired_item_id = ? AND state NOT IN ('IMPORTED', 'CLEANED', 'FAILED', 'CANCELLED');

-- Startup reconciliation polls every non-terminal acquisition (section 10.9).
-- name: ListActiveAcquisitions :many
SELECT id, desired_item_id, candidate_id, indexer_id, candidate_guid,
       candidate_title, search_terms, downloader_id, download_client_ref,
       download_dir, client_category, client_fingerprint, protocol,
       ddl_resolved_url, ddl_bytes_done, ddl_resumable, state, last_error,
       created_at, updated_at, content_hash, size_bytes, parts_json
FROM acquisition
WHERE state NOT IN ('IMPORTED', 'CLEANED', 'FAILED', 'CANCELLED')
ORDER BY id;

-- Imported downloads still in their client: kept there to seed until a client's goal is met.
-- name: KeepSeedingAcquisition :exec
INSERT INTO acquisition_seeding (acquisition_id) VALUES (?) ON CONFLICT (acquisition_id) DO NOTHING;

-- name: ForgetSeedingAcquisition :exec
DELETE FROM acquisition_seeding WHERE acquisition_id = ?;

-- name: ListSeedingAcquisitions :many
SELECT id, desired_item_id, candidate_id, indexer_id, candidate_guid,
       candidate_title, search_terms, downloader_id, download_client_ref,
       download_dir, client_category, client_fingerprint, protocol,
       ddl_resolved_url, ddl_bytes_done, ddl_resumable, state, last_error,
       created_at, updated_at, content_hash, size_bytes, parts_json
FROM acquisition
WHERE id IN (SELECT acquisition_id FROM acquisition_seeding)
ORDER BY id;

-- name: ListImportedAcquisitions :many
SELECT id, desired_item_id, candidate_id, indexer_id, candidate_guid,
       candidate_title, search_terms, downloader_id, download_client_ref,
       download_dir, client_category, client_fingerprint, protocol,
       ddl_resolved_url, ddl_bytes_done, ddl_resumable, state, last_error,
       created_at, updated_at, content_hash, size_bytes, parts_json
FROM acquisition
WHERE state = 'IMPORTED'
ORDER BY id;

-- A client's queue as Solarr fills it: sent and not finished downloading (ADR-57).
-- name: CountQueuedOnDownloader :one
SELECT CAST(COUNT(*) AS INTEGER) FROM acquisition
WHERE downloader_id = ? AND state IN ('QUEUED', 'DOWNLOADING');

-- Everything not finished through one client: a delete or a change of address would orphan these (DEL-1).
-- name: CountOpenOnDownloader :one
SELECT CAST(COUNT(*) AS INTEGER) FROM acquisition
WHERE downloader_id = ? AND state NOT IN ('IMPORTED', 'CLEANED', 'FAILED', 'CANCELLED');

-- name: CountOpenFromIndexer :one
SELECT CAST(COUNT(*) AS INTEGER) FROM acquisition
WHERE indexer_id = ? AND state NOT IN ('IMPORTED', 'CLEANED', 'FAILED', 'CANCELLED');

-- name: CountHeldFromIndexer :one
SELECT CAST(COUNT(*) AS INTEGER) FROM ready_queue WHERE indexer_id = ?;

-- name: SetAcquisitionState :exec
UPDATE acquisition SET state = ?, last_error = ?, updated_at = ? WHERE id = ?;

-- A transition names the state the caller read, so a row the user cancelled meanwhile is not written back.
-- name: TransitionAcquisitionState :execrows
UPDATE acquisition SET state = sqlc.arg(to_state), last_error = sqlc.arg(last_error), updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id) AND state = sqlc.arg(from_state);

-- name: SetAcquisitionPath :exec
UPDATE acquisition SET download_dir = ?, updated_at = ? WHERE id = ?;

-- name: BlocklistRelease :one
INSERT INTO blocklisted_release (indexer_id, guid, content_hash, title,
                                 desired_item_id, reason, detail_json, source,
                                 expires_at, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
RETURNING id, indexer_id, guid, content_hash, title, desired_item_id, reason,
          detail_json, source, expires_at, created_at;

-- The pipeline filters against this between dedupe and evaluate (section 10.11).
-- name: IsBlocklisted :one
SELECT COUNT(*) AS blocked FROM blocklisted_release
WHERE (expires_at IS NULL OR expires_at > sqlc.arg(now))
  AND ((indexer_id = sqlc.arg(indexer_id) AND guid = sqlc.arg(guid))
       OR (content_hash IS NOT NULL AND content_hash = sqlc.arg(content_hash)));

-- Which of a result list's guids an indexer has blocklisted: one read for the list.
-- name: BlockedGuidsAmong :many
SELECT guid FROM blocklisted_release
WHERE indexer_id = sqlc.arg(indexer_id) AND guid IN (sqlc.slice('guids'))
  AND (expires_at IS NULL OR expires_at > sqlc.arg(now));

-- How many of a wanted item's releases are blocked for one recorded reason, which is what its next search waits on.
-- name: CountBlocksByCode :one
SELECT CAST(COUNT(*) AS INTEGER) AS blocks FROM blocklisted_release
WHERE desired_item_id = sqlc.arg(desired_item_id) AND (expires_at IS NULL OR expires_at > sqlc.arg(now))
  AND json_extract(detail_json, '$.code') = CAST(sqlc.arg(code) AS TEXT);

-- name: ListBlocklist :many
SELECT id, indexer_id, guid, content_hash, title, desired_item_id, reason,
       detail_json, source, expires_at, created_at
FROM blocklisted_release
WHERE id > sqlc.arg(after_id) ORDER BY id LIMIT sqlc.arg(page_size);

-- A second refusal of one listing refreshes its entry.
-- name: BlockRefusedFileList :exec
INSERT INTO blocklisted_release (indexer_id, guid, content_hash, title, desired_item_id, reason, detail_json, source, expires_at, created_at)
VALUES (sqlc.arg(indexer_id), sqlc.arg(guid), NULL, sqlc.arg(title), sqlc.arg(desired_item_id), 'CORRUPT', sqlc.arg(detail_json), 'auto', NULL, sqlc.arg(created_at))
ON CONFLICT (indexer_id, guid) WHERE guid IS NOT NULL DO UPDATE SET
  title = excluded.title, desired_item_id = excluded.desired_item_id, reason = excluded.reason, detail_json = excluded.detail_json,
  source = excluded.source, expires_at = NULL, created_at = excluded.created_at;

-- Taking such an entry off is the person's word that the release may be taken as it is.
-- name: AllowRefusedRelease :exec
INSERT OR IGNORE INTO allowed_release (indexer_id, guid)
SELECT indexer_id, guid FROM blocklisted_release
WHERE id = ? AND indexer_id IS NOT NULL AND guid IS NOT NULL
  AND CASE WHEN json_valid(detail_json) THEN json_extract(detail_json, '$.code') END IN ('payload_executable', 'payload_not_lossless');

-- name: CountAllowedReleases :one
SELECT COUNT(*) FROM allowed_release WHERE indexer_id = ? AND guid = ?;

-- name: RemoveFromBlocklist :exec
DELETE FROM blocklisted_release WHERE id = ?;

-- Auto entries expire because indexers repair things; manual ones do not.
-- name: PurgeExpiredBlocklist :exec
DELETE FROM blocklisted_release WHERE expires_at IS NOT NULL AND expires_at <= ?;

-- name: RecycleBin :one
INSERT INTO recycle_bin (original_path, recycled_path, root_folder_id,
                        media_object_id, acquisition_id, reason, size_bytes,
                        recycled_at, expires_at, restored_at, replaced_by_media_object_id)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
RETURNING id, original_path, recycled_path, root_folder_id, media_object_id,
          acquisition_id, reason, size_bytes, recycled_at, expires_at, restored_at, replaced_by_media_object_id;

-- What an upgrade displaced in favour of this file and the bin still holds.
-- name: ListRecycledInFavourOf :many
SELECT id, original_path, recycled_path, root_folder_id, media_object_id,
       acquisition_id, reason, size_bytes, recycled_at, expires_at, restored_at, replaced_by_media_object_id
FROM recycle_bin
WHERE replaced_by_media_object_id = ? AND restored_at IS NULL
ORDER BY id;

-- name: SetRecycleBinPath :exec
UPDATE recycle_bin SET recycled_path = ? WHERE id = ?;

-- :execrows so a caller can tell "already restored" (0 rows) from "restored
-- just now" (1 row) without a separate read first -- nothing calls this yet,
-- so tightening it here does not touch a working caller.
-- name: MarkRecycleBinRestored :execrows
UPDATE recycle_bin SET restored_at = ? WHERE id = ? AND restored_at IS NULL;

-- name: DeleteRecycleBinEntry :exec
DELETE FROM recycle_bin WHERE id = ?;

-- Recycled bytes count against the free-space gate, so they are summed per
-- root rather than assumed to be free (ADR-12).
-- name: RecycledBytesForRoot :one
SELECT CAST(COALESCE(SUM(size_bytes), 0) AS INTEGER) AS held FROM recycle_bin
WHERE root_folder_id = ? AND restored_at IS NULL;

-- name: ListExpiredRecycleBin :many
SELECT id, original_path, recycled_path, root_folder_id, media_object_id,
       acquisition_id, reason, size_bytes, recycled_at, expires_at, restored_at,
       replaced_by_media_object_id
FROM recycle_bin
WHERE restored_at IS NULL AND expires_at <= ? ORDER BY expires_at LIMIT ?;

-- name: GetRecycleBin :one
SELECT id, original_path, recycled_path, root_folder_id, media_object_id,
       acquisition_id, reason, size_bytes, recycled_at, expires_at, restored_at,
       replaced_by_media_object_id
FROM recycle_bin WHERE id = ?;

-- The global counterpart to RecycledBytesForRoot, for the config.max_bytes
-- guard (section 10.8) -- a budget across every root, not one at a time.
-- name: SumRecycledBytes :one
SELECT CAST(COALESCE(SUM(size_bytes), 0) AS INTEGER) AS held FROM recycle_bin
WHERE restored_at IS NULL;

-- Oldest-first eviction order for the max_bytes guard -- distinct from
-- ListExpiredRecycleBin, which is age-of-expiry, not age-of-entry.
-- name: ListActiveRecycleBinOldestFirst :many
SELECT id, original_path, recycled_path, root_folder_id, media_object_id,
       acquisition_id, reason, size_bytes, recycled_at, expires_at, restored_at,
       replaced_by_media_object_id
FROM recycle_bin
WHERE restored_at IS NULL ORDER BY recycled_at LIMIT ?;

-- name: CountRecycleBin :one
SELECT CAST(COUNT(*) AS INTEGER) AS held FROM recycle_bin WHERE restored_at IS NULL;

-- name: ListActiveRecycleBinNewestFirst :many
SELECT id, original_path, recycled_path, root_folder_id, media_object_id,
       acquisition_id, reason, size_bytes, recycled_at, expires_at, restored_at,
       replaced_by_media_object_id
FROM recycle_bin
WHERE restored_at IS NULL ORDER BY recycled_at DESC, id DESC LIMIT ?;

-- The per-root counterpart, for the max_percent_of_root guard.
-- name: ListActiveRecycleBinByRootOldestFirst :many
SELECT id, original_path, recycled_path, root_folder_id, media_object_id,
       acquisition_id, reason, size_bytes, recycled_at, expires_at, restored_at,
       replaced_by_media_object_id
FROM recycle_bin
WHERE restored_at IS NULL AND root_folder_id = sqlc.arg(root_folder_id)
ORDER BY recycled_at LIMIT sqlc.arg(limit);

-- name: RecordAcquiredFile :one
INSERT INTO acquisition_file (acquisition_id, source_path, media_object_id,
                              library_path_id, imported_at)
VALUES (?, ?, ?, ?, ?)
RETURNING id, acquisition_id, source_path, media_object_id, library_path_id, imported_at;

-- The client's own name and size, recorded when first seen (section 10.9's fingerprint).
-- name: SetAcquisitionFingerprint :exec
UPDATE acquisition SET client_fingerprint = ?, updated_at = ? WHERE id = ?;

-- What a library's downloads still on their way will take when they land, so the free-space gate
-- does not count the same room twice between capacity measurements (ADR-12).
-- name: InFlightBytesForCategory :one
SELECT CAST(COALESCE(SUM(a.size_bytes), 0) AS INTEGER) AS total
FROM acquisition a
JOIN desired_item di ON di.id = a.desired_item_id
WHERE di.category_id = ? AND a.state IN ('QUEUED', 'DOWNLOADING', 'COMPLETED', 'IMPORTING');

-- The largest release of the item that failed since the cutoff; an automatic retry may not jump far above it.
-- name: LargestFailedBytesForItem :one
SELECT CAST(COALESCE(MAX(size_bytes), 0) AS INTEGER) AS largest
FROM acquisition
WHERE desired_item_id = ? AND state = 'FAILED' AND updated_at >= ?;

-- Retention: decisions age into decision_rollup, then go; a candidate goes once nothing refers to it.

-- name: GetAcquisitionStall :one
SELECT acquisition_id, strikes, left_bytes, progress_at, checked_at, importing_finished FROM acquisition_stall WHERE acquisition_id = ?;

-- name: SetAcquisitionStall :exec
INSERT INTO acquisition_stall (acquisition_id, strikes, left_bytes, progress_at, checked_at, importing_finished)
VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT (acquisition_id) DO UPDATE SET
  strikes = excluded.strikes, left_bytes = excluded.left_bytes,
  progress_at = excluded.progress_at, checked_at = excluded.checked_at, importing_finished = excluded.importing_finished;

-- name: DeleteAcquisitionStall :exec
DELETE FROM acquisition_stall WHERE acquisition_id = ?;

-- name: GetAcquisitionMissingSince :one
SELECT since FROM acquisition_missing WHERE acquisition_id = ?;

-- name: MarkAcquisitionMissing :exec
INSERT OR IGNORE INTO acquisition_missing (acquisition_id, since) VALUES (?, ?);

-- name: DeleteAcquisitionMissing :exec
DELETE FROM acquisition_missing WHERE acquisition_id = ?;

-- Every reference a client was given for a download, of any state: what the client holds that is not here is untracked (TRACK-18).
-- name: ListAcquisitionClientRefs :many
SELECT downloader_id, download_client_ref FROM acquisition
WHERE download_client_ref <> '' AND downloader_id <> 0;

-- What holds an item's next automatic upgrade back (section 9.2): its newest file and its imports since a time.
-- name: UpgradeHistoryForItem :one
SELECT CAST(COALESCE((SELECT a.arrived_at FROM work_arrival a WHERE a.work_id = di.work_id), 0) AS INTEGER) AS arrived_at,
       CAST((SELECT COUNT(*) FROM acquisition aq WHERE aq.desired_item_id = di.id AND aq.state = 'IMPORTED'
             AND aq.updated_at >= sqlc.arg(imports_since)) AS INTEGER) AS recent_imports
FROM desired_item di WHERE di.id = sqlc.arg(item_id);
