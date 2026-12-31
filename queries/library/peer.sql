-- What the library keeps about paired instances.

-- name: DeletePeerWorks :execrows
DELETE FROM peer_work WHERE (peer_id, peer_work_id) IN
  (SELECT p.peer_id, p.peer_work_id FROM peer_work p WHERE p.peer_id = sqlc.arg(peer_id) ORDER BY p.peer_work_id LIMIT sqlc.arg(page));

-- name: ListLibraryWorkIDs :many
SELECT DISTINCT work_id FROM desired_item WHERE category_id = sqlc.arg(category_id) ORDER BY work_id;

-- name: CountLibraryWorks :one
SELECT CAST(COUNT(DISTINCT work_id) AS INTEGER) AS total FROM desired_item WHERE category_id = sqlc.arg(category_id);

-- name: ListLibrariesOfWorks :many
SELECT DISTINCT work_id, category_id FROM desired_item WHERE work_id IN (SELECT value FROM json_each(sqlc.arg(work_ids)));

-- The keys a paired instance is asked about these files by.
-- name: ListFileKeys :many
SELECT id, size_bytes, quick_hash FROM media_object WHERE id IN (SELECT value FROM json_each(sqlc.arg(ids)));

-- What was computed of the files with these quick hashes in these roots.
-- name: ListFileFacts :many
SELECT o.id, o.size_bytes, o.quick_hash, h.phash, f.audio_fp,
       v.algorithm_version, v.has_frame, v.has_sheet
FROM media_object o
JOIN library_path lp ON lp.media_object_id = o.id AND lp.missing_since IS NULL
LEFT JOIN media_object_stash_phash h ON h.media_object_id = o.id AND h.size_bytes = o.size_bytes
LEFT JOIN media_object_fingerprint f ON f.media_object_id = o.id
LEFT JOIN video_preview v ON v.media_object_id = o.id
WHERE o.quick_hash IN (SELECT value FROM json_each(sqlc.arg(quick_hashes)))
  AND lp.root_folder_id IN (SELECT value FROM json_each(sqlc.arg(root_folder_ids)))
ORDER BY o.id;

-- The work and part of a wanted item, as paired instances are asked about it.
-- name: PeerWantedItem :one
SELECT w.media_type, d.work_id, d.media_ref, d.category_id, d.state FROM desired_item d JOIN work w ON w.id = d.work_id WHERE d.id = ?;

-- name: ListWorkExternalIDsByType :many
SELECT e.work_id FROM work_external_id e JOIN work w ON w.id = e.work_id
WHERE e.provider = sqlc.arg(provider) AND e.external_id = sqlc.arg(external_id) AND w.media_type = sqlc.arg(media_type);

-- name: ListPeerItems :many
SELECT id FROM desired_item
WHERE work_id = sqlc.arg(work_id) AND media_ref = sqlc.arg(media_ref) AND category_id IN (SELECT value FROM json_each(sqlc.arg(category_ids)));

-- name: ListPeerItemFiles :many
SELECT o.id, o.size_bytes, o.quick_hash, f.media_ref, lp.root_folder_id, lp.rel_path, f.added_at
FROM desired_item_file f
JOIN media_object o ON o.id = f.media_object_id
JOIN library_path lp ON lp.media_object_id = o.id AND lp.is_primary = 1 AND lp.missing_since IS NULL
WHERE f.desired_item_id = sqlc.arg(desired_item_id) AND f.role = 'primary'
ORDER BY o.id, f.media_ref;

-- name: SetPeerWait :exec
INSERT INTO peer_wait (desired_item_id, peer_id, reason, since) VALUES (?, ?, ?, ?)
ON CONFLICT (desired_item_id) DO UPDATE SET
  since = CASE WHEN peer_wait.peer_id = excluded.peer_id AND peer_wait.reason = excluded.reason THEN peer_wait.since ELSE excluded.since END,
  peer_id = excluded.peer_id, reason = excluded.reason;

-- name: GetPeerWait :one
SELECT desired_item_id, peer_id, reason, since FROM peer_wait WHERE desired_item_id = ?;

-- name: DeletePeerWait :exec
DELETE FROM peer_wait WHERE desired_item_id = ?;

-- name: DeletePeerWaitsOfPeer :exec
DELETE FROM peer_wait WHERE peer_id = ?;

-- name: InsertPeerFetch :exec
INSERT INTO peer_fetch (desired_item_id, peer_id, peer_media_object_id, peer_root_id, rel_path, size_bytes, quick_hash, state, created_at, updated_at)
VALUES (sqlc.arg(desired_item_id), sqlc.arg(peer_id), sqlc.arg(peer_media_object_id), sqlc.arg(peer_root_id), sqlc.arg(rel_path),
        sqlc.arg(size_bytes), sqlc.arg(quick_hash), 'wanted', sqlc.arg(at), sqlc.arg(at))
ON CONFLICT (desired_item_id, size_bytes, quick_hash) DO NOTHING;

-- name: ListPeerFetches :many
SELECT id, desired_item_id, peer_id, peer_media_object_id, peer_root_id, rel_path, size_bytes, quick_hash, state, attempts, last_error, created_at, updated_at, retry_at, refused_by, problem
FROM peer_fetch WHERE desired_item_id = ? ORDER BY id;

-- name: ListOpenPeerFetches :many
SELECT id, desired_item_id, peer_id, peer_media_object_id, peer_root_id, rel_path, size_bytes, quick_hash, state, attempts, last_error, created_at, updated_at, retry_at, refused_by, problem
FROM peer_fetch WHERE state IN ('wanted', 'importing') OR (state = 'failed' AND updated_at >= sqlc.arg(failed_since))
ORDER BY state = 'failed', id LIMIT sqlc.arg(page);

-- name: ListPartsOfWorks :many
SELECT p.work_id, p.id, p.media_ref, p.monitored, e.provider, e.external_id
FROM work_part p LEFT JOIN work_part_external_id e ON e.part_id = p.id
WHERE p.work_id IN (SELECT value FROM json_each(sqlc.arg(ids)))
ORDER BY p.work_id, p.id, e.provider, e.external_id;

-- Items of works paired with a peer that still lack files, none waiting for the import or refused; one still wanted is
-- asked about too, since its job may have given up.
-- name: ListItemsToAskPeersAgain :many
SELECT DISTINCT d.id FROM peer_work p JOIN desired_item d ON d.work_id = p.work_id AND d.category_id = sqlc.arg(category_id)
WHERE p.peer_id = sqlc.arg(peer_id) AND p.declined_at IS NULL AND d.state IN ('MISSING', 'PARTIAL') AND d.id > sqlc.arg(after_id)
  AND NOT EXISTS (SELECT 1 FROM peer_fetch f WHERE f.desired_item_id = d.id AND f.state = 'importing')
ORDER BY d.id LIMIT sqlc.arg(page);

-- name: ListItemsWithImportingFetches :many
SELECT DISTINCT desired_item_id FROM peer_fetch WHERE state = 'importing' AND desired_item_id > sqlc.arg(after_id) ORDER BY desired_item_id LIMIT sqlc.arg(page);

-- name: SetPeerFetchState :exec
UPDATE peer_fetch SET state = sqlc.arg(state), attempts = attempts + sqlc.arg(tried), last_error = sqlc.arg(last_error), updated_at = sqlc.arg(at),
  retry_at = 0, refused_by = '', problem = ''
WHERE id = sqlc.arg(id);

-- name: SetPeerFetchProblem :exec
UPDATE peer_fetch SET problem = sqlc.arg(problem) WHERE id = sqlc.arg(id);

-- name: FailPeerFetch :exec
UPDATE peer_fetch SET state = 'failed', attempts = attempts + sqlc.arg(tried), last_error = sqlc.arg(last_error), updated_at = sqlc.arg(at),
  retry_at = sqlc.arg(retry_at), refused_by = sqlc.arg(refused_by)
WHERE id = sqlc.arg(id);

-- The failed fetches to try again: the wait is over, or another version refused them; not while the item's files are importing.
-- name: ListDuePeerFetches :many
SELECT f.id, f.desired_item_id FROM peer_fetch f JOIN desired_item d ON d.id = f.desired_item_id
WHERE f.state = 'failed' AND f.id > sqlc.arg(after_id) AND d.state IN ('MISSING', 'PARTIAL')
  AND ((f.retry_at > 0 AND f.retry_at <= sqlc.arg(now)) OR (f.retry_at = 0 AND f.refused_by <> sqlc.arg(version)))
  AND NOT EXISTS (SELECT 1 FROM peer_fetch g WHERE g.desired_item_id = f.desired_item_id AND g.state = 'importing')
ORDER BY f.id LIMIT sqlc.arg(page);

-- Every failed fetch, or the one named, for a person who asks for another try.
-- name: ListFailedPeerFetches :many
SELECT f.id, f.desired_item_id FROM peer_fetch f
WHERE f.state = 'failed' AND f.id > sqlc.arg(after_id) AND (sqlc.arg(only) = 0 OR f.id = sqlc.arg(only))
ORDER BY f.id LIMIT sqlc.arg(page);

-- A person's try starts the count over; the sweep keeps it, so the wait grows.
-- name: RetryPeerFetch :exec
UPDATE peer_fetch SET state = 'wanted', attempts = CASE WHEN CAST(sqlc.arg(afresh) AS INTEGER) = 1 THEN 0 ELSE attempts END,
  last_error = '', retry_at = 0, refused_by = '', problem = '', updated_at = sqlc.arg(at)
WHERE id = sqlc.arg(id) AND state = 'failed';

-- A failed fetch of a file the other instance has since replaced is dropped with the new one recorded.
-- name: DeleteReplacedPeerFetches :exec
DELETE FROM peer_fetch WHERE desired_item_id = sqlc.arg(desired_item_id) AND peer_id = sqlc.arg(peer_id)
  AND peer_media_object_id = sqlc.arg(peer_media_object_id) AND state = 'failed'
  AND (size_bytes <> sqlc.arg(size_bytes) OR quick_hash <> sqlc.arg(quick_hash));

-- name: DeletePeerFetchesOfPeer :exec
DELETE FROM peer_fetch WHERE peer_id = ? AND state <> 'done';

-- name: ListChangedWorks :many
SELECT c.work_id, c.seq FROM work_change c
WHERE c.seq > sqlc.arg(after)
  AND EXISTS (SELECT 1 FROM desired_item d WHERE d.work_id = c.work_id AND d.category_id = sqlc.arg(category_id))
ORDER BY c.seq LIMIT sqlc.arg(page);

-- The works of the ids that the library holds, with whether any of their items there is monitored.
-- name: ListSharedWorks :many
SELECT w.id, w.media_type, w.canonical_title, w.year, CAST(MAX(d.monitored) AS INTEGER) AS monitored,
  CAST((SELECT COUNT(DISTINCT f.media_object_id) FROM desired_item i JOIN desired_item_file f ON f.desired_item_id = i.id AND f.role = 'primary'
    JOIN library_path lp ON lp.media_object_id = f.media_object_id AND lp.missing_since IS NULL
    WHERE i.work_id = w.id AND i.category_id = sqlc.arg(category_id)) AS INTEGER) AS files,
  CAST(COALESCE((SELECT MAX(f.added_at) FROM desired_item i JOIN desired_item_file f ON f.desired_item_id = i.id AND f.role = 'primary'
    WHERE i.work_id = w.id AND i.category_id = sqlc.arg(category_id)), 0) AS INTEGER) AS files_at
FROM work w JOIN desired_item d ON d.work_id = w.id
WHERE d.category_id = sqlc.arg(category_id) AND w.id IN (SELECT value FROM json_each(sqlc.arg(ids)))
GROUP BY w.id ORDER BY w.id;

-- name: ListUserTagNamesOfWorks :many
SELECT a.subject_id, t.name FROM tag_assignment a JOIN tag t ON t.id = a.tag_id
WHERE a.subject_type = 'work' AND a.source = 'user' AND a.subject_id IN (SELECT value FROM json_each(sqlc.arg(ids)))
ORDER BY a.subject_id, t.name;

-- name: ListFollowedPeople :many
SELECT DISTINCT e.person_id, e.provider, e.external_id FROM subscription s
JOIN person_external_id e ON e.person_id = s.subject_id
WHERE s.subject_type = 'person' AND s.enabled = 1 AND s.category_id = sqlc.arg(category_id)
ORDER BY e.person_id, e.provider;

-- name: GetPeerWork :one
SELECT work_id, their_seq, declined_at, their_monitored, their_parts_off, their_files_at FROM peer_work WHERE peer_id = ? AND peer_work_id = ?;

-- name: SetPeerWork :exec
INSERT INTO peer_work (peer_id, peer_work_id, work_id, their_seq, declined_at, synced_at, their_monitored, their_parts_off, their_files, their_files_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (peer_id, peer_work_id) DO UPDATE SET
  work_id = excluded.work_id, their_seq = excluded.their_seq, declined_at = excluded.declined_at,
  synced_at = excluded.synced_at, their_monitored = excluded.their_monitored,
  their_parts_off = excluded.their_parts_off, their_files = excluded.their_files, their_files_at = excluded.their_files_at;

-- The titles of a library with files here, at the paired instance or both, by title. A side of -1 takes either.
-- name: ListPeerCompare :many
SELECT c.id, c.canonical_title, c.sort_title, c.year, c.here, c.there FROM (
  SELECT w.id, w.canonical_title, w.sort_title, w.year,
    CAST(EXISTS (SELECT 1 FROM desired_item i JOIN desired_item_file f ON f.desired_item_id = i.id AND f.role = 'primary'
      JOIN library_path lp ON lp.media_object_id = f.media_object_id AND lp.missing_since IS NULL
      WHERE i.work_id = w.id AND i.category_id = sqlc.arg(category_id)) AS INTEGER) AS here,
    CAST(EXISTS (SELECT 1 FROM peer_work p WHERE p.work_id = w.id AND p.peer_id = sqlc.arg(peer_id) AND p.their_files > 0) AS INTEGER) AS there
  FROM work w
  WHERE (w.sort_title > sqlc.arg(after_title) OR (w.sort_title = sqlc.arg(after_title) AND w.id > sqlc.arg(after_id)))
    AND EXISTS (SELECT 1 FROM desired_item d WHERE d.work_id = w.id AND d.category_id = sqlc.arg(category_id))
) AS c
WHERE (c.here = 1 OR c.there = 1)
  AND (sqlc.arg(want_here) = -1 OR c.here = sqlc.arg(want_here))
  AND (sqlc.arg(want_there) = -1 OR c.there = sqlc.arg(want_there))
ORDER BY c.sort_title, c.id LIMIT sqlc.arg(page);

-- A person who removes a work keeps paired instances from bringing it back.
-- name: DeclinePeerWork :exec
UPDATE peer_work SET declined_at = sqlc.arg(at) WHERE work_id = sqlc.arg(work_id);

-- name: MonitorWorkInLibrary :exec
UPDATE desired_item SET monitored = 1, dirty = 1 WHERE work_id = sqlc.arg(work_id) AND category_id = sqlc.arg(category_id) AND monitored = 0;

-- name: ListWorkItemsInLibrary :many
SELECT id FROM desired_item WHERE work_id = sqlc.arg(work_id) AND category_id = sqlc.arg(category_id) ORDER BY id;

-- name: NewestChange :one
SELECT CAST(COALESCE(MAX(c.seq), 0) AS INTEGER) FROM work_change c
WHERE EXISTS (SELECT 1 FROM desired_item d WHERE d.work_id = c.work_id AND d.category_id = sqlc.arg(category_id));

-- name: CountPeerFollowed :one
SELECT COUNT(*) FROM peer_followed WHERE peer_id = ? AND category_id = ? AND provider = ? AND external_id = ?;

-- name: SetPeerFollowed :exec
INSERT INTO peer_followed (peer_id, category_id, provider, external_id) VALUES (?, ?, ?, ?) ON CONFLICT DO NOTHING;

-- name: DeletePeerFollowedOfPeer :exec
DELETE FROM peer_followed WHERE peer_id = ?;

-- name: CountRemovedByPerson :one
SELECT COUNT(*) FROM work_gone g, json_each(g.external_ids_json) e
WHERE g.by_person = 1 AND g.category_id = sqlc.arg(category_id)
  AND json_extract(e.value, '$.provider') = CAST(sqlc.arg(provider) AS TEXT) AND json_extract(e.value, '$.id') = CAST(sqlc.arg(external_id) AS TEXT);

-- name: DropPeerWorkOfWork :exec
DELETE FROM peer_work WHERE peer_id = sqlc.arg(peer_id) AND work_id = sqlc.arg(work_id);

-- name: CountPeerWorkOfWork :one
SELECT COUNT(*) FROM peer_work WHERE peer_id = sqlc.arg(peer_id) AND work_id = sqlc.arg(work_id);

-- A removal this instance only followed is not a person's: it neither keeps the work away nor travels on.
-- name: UnmarkFollowedRemoval :exec
UPDATE work_gone SET by_person = 0 WHERE by_person = 1 AND seq > sqlc.arg(after);

-- name: NewestGone :one
SELECT CAST(COALESCE(MAX(seq), 0) AS INTEGER) FROM work_gone;

-- name: GetPeerRemovalHold :one
SELECT works, through_seq, decision FROM peer_removal_hold WHERE peer_id = ? AND category_id = ? AND peer_category_id = ?;

-- name: SetPeerRemovalHold :exec
INSERT INTO peer_removal_hold (peer_id, category_id, peer_category_id, works, through_seq, decision) VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT (peer_id, category_id, peer_category_id) DO UPDATE SET works = excluded.works, through_seq = excluded.through_seq, decision = excluded.decision;

-- name: DecidePeerRemovalHold :execrows
UPDATE peer_removal_hold SET decision = sqlc.arg(decision)
WHERE peer_id = sqlc.arg(peer_id) AND category_id = sqlc.arg(category_id) AND peer_category_id = sqlc.arg(peer_category_id);

-- name: DeletePeerRemovalHold :exec
DELETE FROM peer_removal_hold WHERE peer_id = ? AND category_id = ? AND peer_category_id = ?;

-- name: ListPeerRemovalHolds :many
SELECT peer_id, category_id, peer_category_id, works FROM peer_removal_hold WHERE decision = '' ORDER BY peer_id, category_id, peer_category_id;

-- name: DeletePeerRemovalHoldsOfPeer :exec
DELETE FROM peer_removal_hold WHERE peer_id = ?;

-- name: SumPeerFetched :one
SELECT COUNT(*) AS files, CAST(COALESCE(SUM(size_bytes), 0) AS INTEGER) AS bytes FROM peer_fetch WHERE peer_id = ? AND state = 'done';

-- What one paired instance has sent for a library's items, and what is still to come.
-- name: CountPeerFetchesOfPair :one
SELECT CAST(COALESCE(SUM(f.state = 'done'), 0) AS INTEGER) AS files,
       CAST(COALESCE(SUM(CASE WHEN f.state = 'done' THEN f.size_bytes ELSE 0 END), 0) AS INTEGER) AS bytes,
       CAST(COALESCE(SUM(f.state IN ('wanted', 'importing')), 0) AS INTEGER) AS pending,
       CAST(COALESCE(SUM(f.state = 'failed'), 0) AS INTEGER) AS failed
FROM peer_fetch f JOIN desired_item d ON d.id = f.desired_item_id
WHERE f.peer_id = sqlc.arg(peer_id) AND d.category_id = sqlc.arg(category_id);

-- name: CountOpenPeerFetches :one
SELECT COUNT(*) FROM peer_fetch WHERE peer_id = sqlc.arg(peer_id) AND state IN ('wanted', 'importing');

-- name: SetPeerSkip :exec
INSERT INTO peer_skip (peer_id, category_id, peer_work_id, reason, title, year, again, at)
VALUES (sqlc.arg(peer_id), sqlc.arg(category_id), sqlc.arg(peer_work_id), sqlc.arg(reason), sqlc.arg(title), sqlc.arg(year), 0, sqlc.arg(at))
ON CONFLICT (peer_id, category_id, peer_work_id) DO UPDATE SET
  reason = excluded.reason, title = excluded.title, year = excluded.year, again = 0, at = excluded.at;

-- name: DropPeerSkip :exec
DELETE FROM peer_skip WHERE peer_id = ? AND category_id = ? AND peer_work_id = ?;

-- A person's removal is listed at once, though nothing changed over there to bring a pass to it.
-- name: SkipRemovedPeerWork :exec
INSERT INTO peer_skip (peer_id, category_id, peer_work_id, reason, title, year, again, at)
SELECT p.peer_id, d.category_id, p.peer_work_id, 'declined', w.canonical_title, COALESCE(w.year, 0), 0, sqlc.arg(at)
FROM peer_work p JOIN work w ON w.id = p.work_id
JOIN (SELECT DISTINCT work_id, category_id FROM desired_item) d ON d.work_id = p.work_id
WHERE p.work_id = sqlc.arg(work_id)
ON CONFLICT (peer_id, category_id, peer_work_id) DO UPDATE SET reason = 'declined', again = 0, at = excluded.at;

-- name: ListPeerSkips :many
SELECT peer_work_id, reason, title, year, again FROM peer_skip
WHERE peer_id = sqlc.arg(peer_id) AND category_id = sqlc.arg(category_id)
  AND (title > sqlc.arg(after_title) OR (title = sqlc.arg(after_title) AND peer_work_id > sqlc.arg(after_id)))
ORDER BY title, peer_work_id LIMIT sqlc.arg(page);

-- name: CountPeerSkips :many
SELECT reason, COUNT(*) AS works FROM peer_skip WHERE peer_id = ? AND category_id = ? GROUP BY reason;

-- name: AskPeerSkipAgain :execrows
UPDATE peer_skip SET again = 1 WHERE peer_id = ? AND category_id = ? AND peer_work_id = ? AND reason = 'declined';

-- name: ListPeerSkipsAskedAgain :many
SELECT peer_work_id FROM peer_skip WHERE peer_id = ? AND category_id = ? AND again = 1 ORDER BY peer_work_id LIMIT sqlc.arg(page);

-- name: DeletePeerSkipsOfPeer :exec
DELETE FROM peer_skip WHERE peer_id = ?;
