-- Transcoding: what was judged per file, how each kind is doing, and the picks the dispatcher makes. Column lists follow table order.

-- A judged row keeps its attempts, pass and result; a running one is not touched.
-- name: UpsertTranscodeItem :exec
INSERT INTO transcode_item (media_object_id, category_id, kind, state, lane, target_id, setup_revision, reasons_json, plan_json, warnings_json,
                            found_at, updated_at, size_ratio_pct, format_only)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (media_object_id) DO UPDATE SET
  attempts = CASE WHEN transcode_item.setup_revision <> excluded.setup_revision OR transcode_item.target_id <> excluded.target_id THEN 0 ELSE transcode_item.attempts END,
  pass = CASE WHEN transcode_item.setup_revision <> excluded.setup_revision OR transcode_item.target_id <> excluded.target_id THEN 0 ELSE transcode_item.pass END,
  failure_code = CASE WHEN transcode_item.setup_revision <> excluded.setup_revision OR transcode_item.target_id <> excluded.target_id THEN '' ELSE transcode_item.failure_code END,
  category_id = excluded.category_id,
  kind = excluded.kind,
  state = excluded.state,
  lane = excluded.lane,
  target_id = excluded.target_id,
  setup_revision = excluded.setup_revision,
  reasons_json = excluded.reasons_json,
  plan_json = excluded.plan_json,
  warnings_json = excluded.warnings_json,
  size_ratio_pct = excluded.size_ratio_pct,
  format_only = excluded.format_only,
  updated_at = excluded.updated_at
WHERE transcode_item.state <> 'running';

-- name: GetTranscodeItem :one
SELECT media_object_id, category_id, kind, state, lane, target_id, setup_revision, reasons_json, plan_json, warnings_json, override_json,
       attempts, pass, interrupted, failure_code, last_error, found_at, last_run_seq, replace_stage, work_path, original_recycle_id,
       original_size_bytes, result_size_bytes, result_ratio_pct, engine, encode_seconds, finished_at, updated_at, size_ratio_pct, format_only
FROM transcode_item WHERE media_object_id = ?;

-- Several items at once, ids given as a JSON array: the same columns as GetTranscodeItem.
-- name: ListTranscodeItemsOf :many
SELECT media_object_id, category_id, kind, state, lane, target_id, setup_revision, reasons_json, plan_json, warnings_json, override_json,
       attempts, pass, interrupted, failure_code, last_error, found_at, last_run_seq, replace_stage, work_path, original_recycle_id,
       original_size_bytes, result_size_bytes, result_ratio_pct, engine, encode_seconds, finished_at, updated_at, size_ratio_pct, format_only
FROM transcode_item WHERE media_object_id IN (SELECT value FROM json_each(sqlc.arg(ids))) ORDER BY media_object_id;

-- The mutable pipeline fields: everything a transition may change except the judged plan and the result.
-- name: SetTranscodeItemState :exec
UPDATE transcode_item SET
  state = ?, lane = ?, override_json = ?, attempts = ?, pass = ?, interrupted = ?, failure_code = ?, last_error = ?,
  last_run_seq = ?, updated_at = ?
WHERE media_object_id = ?;

-- name: SetTranscodeItemResult :exec
UPDATE transcode_item SET
  original_recycle_id = ?, original_size_bytes = ?, result_size_bytes = ?, result_ratio_pct = ?, engine = ?, encode_seconds = ?,
  finished_at = ?, updated_at = ?
WHERE media_object_id = ?;

-- name: SetTranscodeItemJournal :exec
UPDATE transcode_item SET replace_stage = ?, work_path = ?, original_recycle_id = ?, updated_at = ? WHERE media_object_id = ?;

-- A file of a root shared by several types of one library is judged for the type whose work owns it; one no work owns, for the type taking the unowned.
-- Audio, video and book (comic) files under the roots that were never judged, or were judged against another target or setup revision.
-- name: ListObjectsToAnalyze :many
SELECT o.id, o.size_bytes, o.kind, lp.root_folder_id, lp.rel_path
FROM media_object o
JOIN live_library_path lp ON lp.media_object_id = o.id
LEFT JOIN transcode_item ti ON ti.media_object_id = o.id
WHERE o.id > sqlc.arg(after_id)
  AND lp.root_folder_id IN (SELECT value FROM json_each(sqlc.arg(root_ids)))
  AND o.kind IN ('video', 'audio', 'book')
  AND (
    EXISTS (SELECT 1 FROM work_file wf JOIN desired_item d ON d.work_id = wf.work_id WHERE wf.media_object_id = o.id AND d.category_id = sqlc.arg(category_id))
    OR (sqlc.arg(takes_unowned) = 1 AND NOT EXISTS (
      SELECT 1 FROM work_file wf JOIN desired_item d ON d.work_id = wf.work_id
      WHERE wf.media_object_id = o.id AND d.category_id IN (SELECT value FROM json_each(sqlc.arg(sibling_ids)))))
  )
  AND (ti.media_object_id IS NULL OR (ti.state <> 'done' AND (ti.target_id <> sqlc.arg(target_id) OR ti.setup_revision <> sqlc.arg(setup_revision))))
ORDER BY o.id
LIMIT sqlc.arg(page_size);

-- name: PickNeededAlphabetical :many
SELECT ti.media_object_id, ti.lane, ti.last_run_seq, ti.interrupted, lp.root_folder_id, lp.rel_path
FROM transcode_item ti
JOIN live_library_path lp ON lp.media_object_id = ti.media_object_id
WHERE ti.state = 'needed' AND ti.category_id = ? AND ti.kind = ?
ORDER BY ti.interrupted DESC, lp.rel_path, ti.media_object_id
LIMIT ?;

-- name: PickNeededLargest :many
SELECT ti.media_object_id, ti.lane, ti.last_run_seq, ti.interrupted, lp.root_folder_id, lp.rel_path
FROM transcode_item ti
JOIN media_object o ON o.id = ti.media_object_id
JOIN live_library_path lp ON lp.media_object_id = ti.media_object_id
WHERE ti.state = 'needed' AND ti.category_id = ? AND ti.kind = ?
ORDER BY ti.interrupted DESC, o.size_bytes DESC, ti.media_object_id
LIMIT ?;

-- name: PickNeededSmallest :many
SELECT ti.media_object_id, ti.lane, ti.last_run_seq, ti.interrupted, lp.root_folder_id, lp.rel_path
FROM transcode_item ti
JOIN media_object o ON o.id = ti.media_object_id
JOIN live_library_path lp ON lp.media_object_id = ti.media_object_id
WHERE ti.state = 'needed' AND ti.category_id = ? AND ti.kind = ?
ORDER BY ti.interrupted DESC, o.size_bytes, ti.media_object_id
LIMIT ?;

-- name: PickNeededOldest :many
SELECT ti.media_object_id, ti.lane, ti.last_run_seq, ti.interrupted, lp.root_folder_id, lp.rel_path
FROM transcode_item ti
JOIN media_object o ON o.id = ti.media_object_id
JOIN live_library_path lp ON lp.media_object_id = ti.media_object_id
WHERE ti.state = 'needed' AND ti.category_id = ? AND ti.kind = ?
ORDER BY ti.interrupted DESC, o.first_seen_at, ti.media_object_id
LIMIT ?;

-- name: PickNeededNewest :many
SELECT ti.media_object_id, ti.lane, ti.last_run_seq, ti.interrupted, lp.root_folder_id, lp.rel_path
FROM transcode_item ti
JOIN media_object o ON o.id = ti.media_object_id
JOIN live_library_path lp ON lp.media_object_id = ti.media_object_id
WHERE ti.state = 'needed' AND ti.category_id = ? AND ti.kind = ?
ORDER BY ti.interrupted DESC, o.first_seen_at DESC, ti.media_object_id
LIMIT ?;

-- name: PickNeededFound :many
SELECT ti.media_object_id, ti.lane, ti.last_run_seq, ti.interrupted, lp.root_folder_id, lp.rel_path
FROM transcode_item ti
JOIN live_library_path lp ON lp.media_object_id = ti.media_object_id
WHERE ti.state = 'needed' AND ti.category_id = ? AND ti.kind = ?
ORDER BY ti.interrupted DESC, ti.found_at, ti.media_object_id
LIMIT ?;

-- Over the target by the largest share first; files of unknown bitrate (ratio 0) come last.
-- name: PickNeededMostOverTarget :many
SELECT ti.media_object_id, ti.lane, ti.last_run_seq, ti.interrupted, lp.root_folder_id, lp.rel_path
FROM transcode_item ti
JOIN live_library_path lp ON lp.media_object_id = ti.media_object_id
WHERE ti.state = 'needed' AND ti.category_id = ? AND ti.kind = ?
ORDER BY ti.interrupted DESC, ti.size_ratio_pct DESC, ti.media_object_id
LIMIT ?;

-- Files at or under the target that only need another codec or container first, the closest under it leading; the rest follow, nearest to the target first.
-- name: PickNeededLeastUnderTarget :many
SELECT ti.media_object_id, ti.lane, ti.last_run_seq, ti.interrupted, lp.root_folder_id, lp.rel_path
FROM transcode_item ti
JOIN live_library_path lp ON lp.media_object_id = ti.media_object_id
WHERE ti.state = 'needed' AND ti.category_id = ? AND ti.kind = ?
ORDER BY ti.interrupted DESC,
         (ti.format_only = 1 AND ti.size_ratio_pct BETWEEN 1 AND 100) DESC,
         CASE WHEN ti.format_only = 1 AND ti.size_ratio_pct BETWEEN 1 AND 100 THEN -ti.size_ratio_pct ELSE ti.size_ratio_pct END,
         ti.media_object_id
LIMIT ?;

-- The far end of the alphabet outside one top-level folder: a probe after failures must not land next to the files that failed.
-- name: PickNeededFarAway :many
SELECT ti.media_object_id, ti.lane, ti.last_run_seq, ti.interrupted, lp.root_folder_id, lp.rel_path
FROM transcode_item ti
JOIN live_library_path lp ON lp.media_object_id = ti.media_object_id
WHERE ti.state = 'needed' AND ti.category_id = ? AND ti.kind = ?
  AND NOT (lp.root_folder_id = sqlc.arg(avoid_root_id) AND substr(lp.rel_path, 1, length(CAST(sqlc.arg(avoid_prefix) AS TEXT))) = sqlc.arg(avoid_prefix))
ORDER BY lp.rel_path DESC, ti.media_object_id DESC
LIMIT sqlc.arg(page_size);

-- name: ListTranscodeItems :many
SELECT ti.media_object_id, ti.category_id, ti.kind, ti.state, ti.lane, ti.target_id, ti.setup_revision, ti.reasons_json, ti.plan_json,
       ti.warnings_json, ti.override_json, ti.attempts, ti.pass, ti.interrupted, ti.failure_code, ti.last_error, ti.found_at, ti.last_run_seq,
       ti.replace_stage, ti.work_path, ti.original_recycle_id, ti.original_size_bytes, ti.result_size_bytes, ti.result_ratio_pct, ti.engine,
       ti.encode_seconds, ti.finished_at, ti.updated_at, lp.root_folder_id, lp.rel_path, o.size_bytes,
       CAST(COALESCE((SELECT wf.work_id FROM work_file wf WHERE wf.media_object_id = ti.media_object_id ORDER BY wf.work_id LIMIT 1), 0) AS INTEGER) AS work_id
FROM transcode_item ti
JOIN media_object o ON o.id = ti.media_object_id
JOIN live_library_path lp ON lp.media_object_id = ti.media_object_id
WHERE ti.media_object_id > sqlc.arg(after_id)
  AND (CAST(sqlc.arg(category_id) AS INTEGER) = 0 OR ti.category_id = sqlc.arg(category_id))
  AND (CAST(sqlc.arg(state) AS TEXT) = '' OR ti.state = sqlc.arg(state))
  AND (CAST(sqlc.arg(kind) AS TEXT) = '' OR ti.kind = sqlc.arg(kind))
  AND (CAST(sqlc.arg(search) AS TEXT) = '' OR instr(lower(lp.rel_path), lower(CAST(sqlc.arg(search) AS TEXT))) > 0)
ORDER BY ti.media_object_id
LIMIT sqlc.arg(page_size);

-- The same page in an order a person chose, by position: a sort key is not unique, so a cursor by id cannot follow it.
-- name: ListTranscodeItemsSorted :many
SELECT ti.media_object_id, ti.category_id, ti.kind, ti.state, ti.lane, ti.target_id, ti.setup_revision, ti.reasons_json, ti.plan_json,
       ti.warnings_json, ti.override_json, ti.attempts, ti.pass, ti.interrupted, ti.failure_code, ti.last_error, ti.found_at, ti.last_run_seq,
       ti.replace_stage, ti.work_path, ti.original_recycle_id, ti.original_size_bytes, ti.result_size_bytes, ti.result_ratio_pct, ti.engine,
       ti.encode_seconds, ti.finished_at, ti.updated_at, lp.root_folder_id, lp.rel_path, o.size_bytes,
       CAST(COALESCE((SELECT wf.work_id FROM work_file wf WHERE wf.media_object_id = ti.media_object_id ORDER BY wf.work_id LIMIT 1), 0) AS INTEGER) AS work_id
FROM transcode_item ti
CROSS JOIN (SELECT CAST(sqlc.arg(sort) AS TEXT) AS sort_by, CAST(sqlc.arg(descending) AS INTEGER) AS descending) pick
JOIN media_object o ON o.id = ti.media_object_id
JOIN live_library_path lp ON lp.media_object_id = ti.media_object_id
WHERE (CAST(sqlc.arg(category_id) AS INTEGER) = 0 OR ti.category_id = sqlc.arg(category_id))
  AND (CAST(sqlc.arg(state) AS TEXT) = '' OR ti.state = sqlc.arg(state))
  AND (CAST(sqlc.arg(kind) AS TEXT) = '' OR ti.kind = sqlc.arg(kind))
  AND (CAST(sqlc.arg(search) AS TEXT) = '' OR instr(lower(lp.rel_path), lower(CAST(sqlc.arg(search) AS TEXT))) > 0)
ORDER BY CASE WHEN pick.descending = 0 THEN
           CASE pick.sort_by WHEN 'path' THEN lp.rel_path WHEN 'state' THEN ti.state
             WHEN 'size' THEN printf('%020d', o.size_bytes) ELSE printf('%020d', ti.attempts) END END,
         CASE WHEN pick.descending = 1 THEN
           CASE pick.sort_by WHEN 'path' THEN lp.rel_path WHEN 'state' THEN ti.state
             WHEN 'size' THEN printf('%020d', o.size_bytes) ELSE printf('%020d', ti.attempts) END END DESC,
         ti.media_object_id
LIMIT sqlc.arg(page_size) OFFSET sqlc.arg(page_offset);

-- The last converted files, newest first: the same columns as ListTranscodeItems.
-- name: ListRecentTranscodedItems :many
SELECT ti.media_object_id, ti.category_id, ti.kind, ti.state, ti.lane, ti.target_id, ti.setup_revision, ti.reasons_json, ti.plan_json,
       ti.warnings_json, ti.override_json, ti.attempts, ti.pass, ti.interrupted, ti.failure_code, ti.last_error, ti.found_at, ti.last_run_seq,
       ti.replace_stage, ti.work_path, ti.original_recycle_id, ti.original_size_bytes, ti.result_size_bytes, ti.result_ratio_pct, ti.engine,
       ti.encode_seconds, ti.finished_at, ti.updated_at, lp.root_folder_id, lp.rel_path, o.size_bytes,
       CAST(COALESCE((SELECT wf.work_id FROM work_file wf WHERE wf.media_object_id = ti.media_object_id ORDER BY wf.work_id LIMIT 1), 0) AS INTEGER) AS work_id
FROM transcode_item ti
JOIN media_object o ON o.id = ti.media_object_id
JOIN live_library_path lp ON lp.media_object_id = ti.media_object_id
WHERE ti.state = 'done'
  AND (CAST(sqlc.arg(category_id) AS INTEGER) = 0 OR ti.category_id = sqlc.arg(category_id))
  AND (CAST(sqlc.arg(kind) AS TEXT) = '' OR ti.kind = sqlc.arg(kind))
ORDER BY ti.finished_at DESC, ti.media_object_id DESC
LIMIT sqlc.arg(page_size);

-- Items by id, ids given as a JSON array: the same columns as ListTranscodeItems.
-- name: ListTranscodeItemsByIDs :many
SELECT ti.media_object_id, ti.category_id, ti.kind, ti.state, ti.lane, ti.target_id, ti.setup_revision, ti.reasons_json, ti.plan_json,
       ti.warnings_json, ti.override_json, ti.attempts, ti.pass, ti.interrupted, ti.failure_code, ti.last_error, ti.found_at, ti.last_run_seq,
       ti.replace_stage, ti.work_path, ti.original_recycle_id, ti.original_size_bytes, ti.result_size_bytes, ti.result_ratio_pct, ti.engine,
       ti.encode_seconds, ti.finished_at, ti.updated_at, lp.root_folder_id, lp.rel_path, o.size_bytes,
       CAST(COALESCE((SELECT wf.work_id FROM work_file wf WHERE wf.media_object_id = ti.media_object_id ORDER BY wf.work_id LIMIT 1), 0) AS INTEGER) AS work_id
FROM transcode_item ti
JOIN media_object o ON o.id = ti.media_object_id
JOIN live_library_path lp ON lp.media_object_id = ti.media_object_id
WHERE ti.media_object_id IN (SELECT value FROM json_each(sqlc.arg(ids)))
ORDER BY ti.media_object_id;

-- name: ListRunningTranscodeItems :many
SELECT media_object_id, category_id, kind, work_path, last_run_seq FROM transcode_item WHERE state = 'running' ORDER BY media_object_id;

-- name: ListJournalledTranscodeItems :many
SELECT media_object_id, category_id, kind, state, replace_stage, work_path, original_recycle_id FROM transcode_item WHERE replace_stage <> '' ORDER BY media_object_id;

-- name: CountFailedTranscodeItemsByCategory :many
SELECT category_id, CAST(COUNT(*) AS INTEGER) AS total FROM transcode_item WHERE state = 'failed' AND target_id = ? GROUP BY category_id;

-- A setup save is a new chance: every failed item of the target starts again.
-- name: ResetFailedTranscodeItems :exec
UPDATE transcode_item SET state = 'needed', attempts = 0, pass = 0, interrupted = 0, failure_code = '', last_error = '', updated_at = ?
WHERE state = 'failed' AND target_id = ?;

-- The truth a counter is corrected against.
-- name: CountTranscodeItemsByState :many
SELECT state, CAST(COUNT(*) AS INTEGER) AS total FROM transcode_item
WHERE CAST(sqlc.arg(category_id) AS INTEGER) = 0 OR category_id = sqlc.arg(category_id)
GROUP BY state;

-- name: GetTranscodeHealth :one
SELECT kind, consecutive_failures, mode, probes_left, backoff_step, backoff_until, last_failed_id, last_error, run_seq
FROM transcode_health WHERE kind = ?;

-- name: UpsertTranscodeHealth :exec
INSERT INTO transcode_health (kind, consecutive_failures, mode, probes_left, backoff_step, backoff_until, last_failed_id, last_error, run_seq)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (kind) DO UPDATE SET
  consecutive_failures = excluded.consecutive_failures,
  mode = excluded.mode,
  probes_left = excluded.probes_left,
  backoff_step = excluded.backoff_step,
  backoff_until = excluded.backoff_until,
  last_failed_id = excluded.last_failed_id,
  last_error = excluded.last_error,
  run_seq = excluded.run_seq;

-- The originals kept in the recycle bin after a conversion, for the size cap.
-- name: SumTranscodeOriginals :one
SELECT CAST(COALESCE(SUM(size_bytes), 0) AS INTEGER) AS total FROM recycle_bin WHERE reason = 'transcoded' AND restored_at IS NULL;

-- name: CountTranscodeOriginals :one
SELECT COUNT(*) AS kept, CAST(COALESCE(MIN(expires_at), 0) AS INTEGER) AS next_expiry FROM recycle_bin WHERE reason = 'transcoded' AND restored_at IS NULL;

-- name: ListTranscodeOriginalExpiries :many
SELECT id, expires_at FROM recycle_bin WHERE id IN (sqlc.slice('recycle_ids')) AND restored_at IS NULL;

-- The newest converted files' result-to-target ratios, the evidence for the "results outside the range" warning.
-- name: ListTranscodeDoneRatios :many
SELECT result_ratio_pct FROM transcode_item WHERE category_id = ? AND state = 'done' AND result_ratio_pct > 0 ORDER BY finished_at DESC, media_object_id DESC LIMIT 500;

-- name: ListOldestTranscodeOriginals :many
SELECT id, media_object_id, size_bytes, recycled_at FROM recycle_bin WHERE reason = 'transcoded' AND restored_at IS NULL ORDER BY recycled_at, id LIMIT ?;

-- What the probe measured of the given files, enough for the coarse analysis; a file never measured has a NULL attribute id.
-- name: ListTranscodeFacts :many
SELECT o.id, o.size_bytes, o.duration_ms, o.width, o.height, o.video_bitrate, o.audio_bitrate, o.overall_bitrate, o.measured_attributes_id,
       a.video_codec, a.hdr, a.audio_codec, a.audio_channels, a.bit_depth, a.languages, a.subtitles, a.frame_rate, a.scan_type, a.container, a.sample_rate
FROM media_object o
LEFT JOIN media_attributes a ON a.id = o.measured_attributes_id
WHERE o.id IN (SELECT value FROM json_each(sqlc.arg(ids)))
ORDER BY o.id;

-- The reasons, plan and warnings a conversion's own analysis or check found, for the item the dispatcher judged coarsely.
-- name: SetTranscodeItemJudgement :exec
UPDATE transcode_item SET reasons_json = ?, plan_json = ?, warnings_json = ?, updated_at = ? WHERE media_object_id = ?;

-- A conversion that could not replace a file on a read-only root lands beside it on a writable one: the converted file
-- takes the original's place in every item, and the original stays as a file nobody judges, plays or counts.
-- name: CopyPrimaryRolesToObject :exec
INSERT OR IGNORE INTO desired_item_file (desired_item_id, media_object_id, role, media_ref, added_at)
SELECT src.desired_item_id, sqlc.arg(new_id), 'primary', src.media_ref, sqlc.arg(added_at)
FROM desired_item_file src WHERE src.media_object_id = sqlc.arg(original_id) AND src.role = 'primary';

-- name: DemotePrimaryRolesOfObject :exec
UPDATE desired_item_file SET role = 'original' WHERE media_object_id = ? AND role = 'primary';

-- name: CopyWorkFilesToObject :exec
INSERT OR IGNORE INTO work_file (work_id, media_object_id, first_seen_at)
SELECT src.work_id, sqlc.arg(new_id), sqlc.arg(seen_at) FROM work_file src WHERE src.media_object_id = sqlc.arg(original_id);

-- name: GetMediaObjectInterlace :one
SELECT media_object_id, size_bytes, interlaced FROM media_object_interlace WHERE media_object_id = ?;

-- name: SetMediaObjectInterlace :exec
INSERT INTO media_object_interlace (media_object_id, size_bytes, interlaced) VALUES (?, ?, ?)
ON CONFLICT (media_object_id) DO UPDATE SET size_bytes = excluded.size_bytes, interlaced = excluded.interlaced;

-- name: InsertTranscodeCopy :exec
INSERT INTO transcode_copy (original_id, copy_id) VALUES (?, ?)
ON CONFLICT (original_id) DO UPDATE SET copy_id = excluded.copy_id;

-- A file with an unrestored recycle-bin entry, or lying in a recycle bin, is never converted.
-- name: ObjectHasRecycleEntry :one
SELECT EXISTS (SELECT 1 FROM recycle_bin WHERE media_object_id = ? AND restored_at IS NULL);

-- name: GetTranscodeCopyPath :one
SELECT c.copy_id, lp.root_folder_id, lp.rel_path
FROM transcode_copy c
JOIN library_path lp ON lp.media_object_id = c.copy_id AND lp.missing_since IS NULL
WHERE c.original_id = ?
ORDER BY lp.is_primary DESC, lp.id LIMIT 1;

-- name: DeleteTranscodeCopy :exec
DELETE FROM transcode_copy WHERE original_id = ?;

-- name: PromoteOriginalRoles :exec
UPDATE desired_item_file SET role = 'primary' WHERE media_object_id = ? AND role = 'original';

-- name: DeleteFileRoles :exec
DELETE FROM desired_item_file WHERE media_object_id = ?;

-- name: DeleteWorkFilesOfObject :exec
DELETE FROM work_file WHERE media_object_id = ?;

-- What the finished conversions of a time range came to, per library and engine; the engine is the one that encoded.
-- name: ListTranscodeFigures :many
SELECT category_id, engine, CAST(COUNT(*) AS INTEGER) AS files,
       CAST(COALESCE(SUM(original_size_bytes), 0) AS INTEGER) AS original_bytes,
       CAST(COALESCE(SUM(result_size_bytes), 0) AS INTEGER) AS result_bytes,
       CAST(COALESCE(SUM(encode_seconds), 0) AS INTEGER) AS encode_seconds
FROM transcode_item
WHERE state = 'done' AND finished_at >= sqlc.arg(from_at) AND finished_at < sqlc.arg(to_at)
GROUP BY category_id, engine
ORDER BY category_id, engine;
