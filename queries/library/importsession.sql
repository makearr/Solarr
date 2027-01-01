-- ADR-48 (migration 0018). Column lists follow table order, or sqlc stops
-- reusing models.

-- name: CreateImportSession :one
INSERT INTO import_session (source_path, origin, acquisition_id, category_id, state,
                             threshold, started_at, preview)
VALUES (sqlc.arg(source_path), sqlc.arg(origin), sqlc.arg(acquisition_id),
        sqlc.arg(category_id), 'INSPECTING', sqlc.arg(threshold), sqlc.arg(started_at), sqlc.arg(preview))
RETURNING id, source_path, origin, acquisition_id, category_id, state, threshold,
          units_total, units_committed, units_queued, bytes_imported, extract_dir,
          started_at, finished_at, error, units_skipped, units_failed, units_estimated, dismissed_at, preview, units_waiting;

-- name: GetImportSession :one
SELECT id, source_path, origin, acquisition_id, category_id, state, threshold,
       units_total, units_committed, units_queued, bytes_imported, extract_dir,
       started_at, finished_at, error, units_skipped, units_failed, units_estimated, dismissed_at, preview, units_waiting
FROM import_session WHERE id = ?;

-- Small, operator-facing list -- session counts never approach library scale
-- (Invariant 22 is about files, not import runs), so this is a plain list
-- rather than cursor-paginated, newest first per idx_import_session_state.
-- filter_by_state=0 means unfiltered, the same two-argument shape ListUnidentified
-- already uses -- an "arg = '' OR ..." single-argument form leaves sqlc unable to
-- infer a concrete type for the argument.
-- Where the units of sessions without a library of their own went; category 0 is no library yet.
-- name: ListImportSessionLibraries :many
SELECT session_id, CAST(COALESCE(category_id, 0) AS INTEGER) AS category_id,
       CAST(SUM(CASE WHEN work_id IS NULL THEN 1 ELSE 0 END) AS INTEGER) AS unplaced
FROM import_unit
WHERE session_id IN (SELECT value FROM json_each(sqlc.arg(session_ids))) AND decision <> 'SKIP'
GROUP BY session_id, category_id
ORDER BY session_id, category_id;

-- name: ListImportSessions :many
SELECT id, source_path, origin, acquisition_id, category_id, state, threshold,
       units_total, units_committed, units_queued, bytes_imported, extract_dir,
       started_at, finished_at, error, units_skipped, units_failed, units_estimated, dismissed_at, preview, units_waiting
FROM import_session
WHERE (sqlc.arg(filter_by_state) = 0 OR state = sqlc.arg(state))
  AND (sqlc.arg(include_dismissed) = 1 OR dismissed_at IS NULL)
ORDER BY started_at DESC;

-- Hides a finished session from the Import screen without deleting anything:
-- the row is still what a revert reads. Only from a state that has stopped,
-- so a run in progress cannot be dismissed out from under itself. :execrows
-- distinguishes "no such session, or still running" from "now hidden".
-- name: DismissImportSession :execrows
UPDATE import_session SET dismissed_at = sqlc.arg(dismissed_at)
WHERE id = sqlc.arg(id) AND dismissed_at IS NULL
  AND state IN ('DONE', 'FAILED', 'CANCELLED', 'REVERTED');

-- Hides one bounded batch of stopped sessions that hold nothing for review; hiding never deletes.
-- name: DismissFinishedImportSessions :execrows
UPDATE import_session SET dismissed_at = sqlc.arg(dismissed_at)
WHERE id IN (SELECT s.id FROM import_session s
             WHERE s.dismissed_at IS NULL AND s.state IN ('DONE', 'FAILED', 'CANCELLED', 'REVERTED') AND s.units_queued = 0
             ORDER BY s.id LIMIT sqlc.arg(batch_size));

-- From no category, or a no-op onto the same one -- the second form is what
-- makes re-running the placement catch-up idempotent (a caller retrying
-- after a transient placement failure, e.g. capacity not probed yet, sends
-- the same category_id again). Re-pointing at a *different* category is out
-- of scope, still refused. :execrows lets the caller tell that apart from
-- "no such session".
-- name: SetImportSessionCategory :execrows
UPDATE import_session SET category_id = sqlc.arg(category_id)
WHERE id = sqlc.arg(id) AND (category_id IS NULL OR category_id = sqlc.arg(category_id));

-- Set once, the first time a session's estimate is computed (todo 4.21's ETA);
-- never recomputed on a later resume of the same session.
-- name: SetImportSessionUnitsEstimated :exec
UPDATE import_session SET units_estimated = ? WHERE id = ?;

-- name: FinishImportSession :exec
UPDATE import_session SET state = sqlc.arg(state), finished_at = sqlc.arg(finished_at),
                           error = sqlc.arg(error)
WHERE id = sqlc.arg(id);

-- Only from INSPECTING: refuses a no-op cancel of an already-terminal session
-- and never overwrites CANCELLING with itself. :execrows lets the caller
-- distinguish "already stopped/never running" (0 rows) from "now stopping".
-- name: RequestImportSessionCancel :execrows
UPDATE import_session SET state = 'CANCELLING'
WHERE id = sqlc.arg(id) AND state = 'INSPECTING';

-- Recomputed from import_unit rather than incremented as units are added or
-- redecided -- the same drift-and-repair shape CategoryCounters already uses,
-- cheaper to reason about than keeping a running total consistent through
-- every future call site that can change a unit's decision.
-- name: RecomputeImportSessionCounts :exec
UPDATE import_session SET
  units_total = (SELECT COUNT(*) FROM import_unit iu WHERE iu.session_id = sqlc.arg(session_id)),
  units_committed = (SELECT COUNT(*) FROM import_unit iu
                      WHERE iu.session_id = sqlc.arg(session_id) AND iu.decision = 'COMMIT' AND iu.work_id IS NOT NULL),
  units_waiting = CASE WHEN state = 'REVERTED' THEN 0 ELSE (SELECT COUNT(*) FROM import_unit iu
                    WHERE iu.session_id = sqlc.arg(session_id) AND iu.decision = 'COMMIT' AND iu.work_id IS NULL) END,
  units_queued = (SELECT COUNT(*) FROM import_unit iu
                   WHERE iu.session_id = sqlc.arg(session_id) AND iu.decision = 'QUEUE' AND COALESCE(iu.reason, '') <> 'IDENTIFYING'),
  units_skipped = (SELECT COUNT(*) FROM import_unit iu
                     WHERE iu.session_id = sqlc.arg(session_id) AND iu.decision = 'SKIP'),
  units_failed = (SELECT COUNT(*) FROM import_unit iu
                    WHERE iu.session_id = sqlc.arg(session_id) AND iu.decision = 'FAILED'),
  bytes_imported = (SELECT COALESCE(SUM(iu.bytes), 0) FROM import_unit iu
                      WHERE iu.session_id = sqlc.arg(session_id) AND iu.decision = 'COMMIT' AND iu.work_id IS NOT NULL)
WHERE id = sqlc.arg(session_id);

-- Units a pass recorded but could not finish, so a resumed walk inspects them again.
-- name: DeleteImportUnits :exec
DELETE FROM import_unit WHERE session_id = sqlc.arg(session_id) AND id IN (sqlc.slice('ids'));

-- name: InsertImportUnit :one
INSERT INTO import_unit (session_id, rel_path, shape, file_count, bytes, confidence,
                          decision, work_id, edition_id, evidence_json, candidates_json,
                          reason, category_id)
VALUES (sqlc.arg(session_id), sqlc.arg(rel_path), sqlc.arg(shape), sqlc.arg(file_count),
        sqlc.arg(bytes), sqlc.arg(confidence), sqlc.arg(decision), sqlc.arg(work_id),
        sqlc.arg(edition_id), sqlc.arg(evidence_json), sqlc.arg(candidates_json),
        sqlc.arg(reason), sqlc.arg(category_id))
RETURNING id, session_id, rel_path, shape, file_count, bytes, confidence, decision,
          work_id, edition_id, evidence_json, candidates_json, reason, work_created,
          edition_created, pack_id, category_id, created_item_id;

-- name: ListImportUnits :many
SELECT id, session_id, rel_path, shape, file_count, bytes, confidence, decision,
       work_id, edition_id, evidence_json, candidates_json, reason, work_created,
       edition_created, pack_id, category_id, created_item_id
FROM import_unit WHERE session_id = ? ORDER BY id;

-- The units of one folder of the source, in the order the walk found them.
-- name: ListImportUnitIDsInFolder :many
SELECT id FROM import_unit WHERE session_id = sqlc.arg(session_id) AND rel_path = sqlc.arg(rel_path) ORDER BY id;

-- Cursor-paginated, unlike ListImportUnits above: a session's own unit count
-- is not bounded the way a session count is (Invariant 22 is exactly the
-- "500k+ files" case a whole-library adoption run can hit), so the API layer
-- needs a real page, not the whole session's units in one response.
-- ListImportUnits itself stays as-is for the job's own small, in-process needs
-- (resumeOrCreate's "the last unit committed so far" lookup).
-- name: ListImportUnitsPage :many
SELECT id, session_id, rel_path, shape, file_count, bytes, confidence, decision,
       work_id, edition_id, evidence_json, candidates_json, reason, work_created,
       edition_created, pack_id, category_id, created_item_id
FROM import_unit
WHERE session_id = sqlc.arg(session_id) AND id > sqlc.arg(after_id)
  AND (sqlc.arg(filter_by_decision) = 0 OR decision = sqlc.arg(decision))
ORDER BY id
LIMIT sqlc.arg(page_size);

-- name: GetImportUnit :one
SELECT id, session_id, rel_path, shape, file_count, bytes, confidence, decision,
       work_id, edition_id, evidence_json, candidates_json, reason, work_created,
       edition_created, pack_id, category_id, created_item_id
FROM import_unit WHERE id = ?;

-- The only mutation IDENTIFY needs once it exists: a unit starts QUEUE with no
-- identity (F29's own default) and this is what fills in a real result later,
-- without this package needing to know how that result was produced.
-- name: SetImportUnitDecision :exec
UPDATE import_unit SET decision = sqlc.arg(decision), confidence = sqlc.arg(confidence),
                        work_id = sqlc.arg(work_id), edition_id = sqlc.arg(edition_id),
                        candidates_json = sqlc.arg(candidates_json), reason = sqlc.arg(reason)
WHERE id = sqlc.arg(id);

-- name: SetImportUnitReason :exec
UPDATE import_unit SET reason = sqlc.arg(reason) WHERE id = sqlc.arg(id);

-- A unit split by a partial pairing keeps only the files that were placed.
-- name: SetImportUnitSize :exec
UPDATE import_unit SET file_count = sqlc.arg(file_count), bytes = sqlc.arg(bytes) WHERE id = sqlc.arg(id);

-- A Best match unit that its first library's type could not identify, taken by the next best type's library.
-- name: SetImportUnitCategory :exec
UPDATE import_unit SET category_id = sqlc.arg(category_id) WHERE id = sqlc.arg(id);

-- Every unit this session decided COMMIT but has not yet actually placed --
-- decision alone means "confidence cleared the threshold", not "in the
-- library" (job.go's own doc comment); work_id staying NULL after DECIDE is
-- what distinguishes the two, since nothing sets it before the IMPORTING
-- phase runs.
-- name: ListUnplacedCommitUnits :many
SELECT id, session_id, rel_path, shape, file_count, bytes, confidence, decision,
       work_id, edition_id, evidence_json, candidates_json, reason, work_created,
       edition_created, pack_id, category_id, created_item_id
FROM import_unit
WHERE session_id = ? AND decision = 'COMMIT' AND work_id IS NULL
ORDER BY id;

-- The sessions holding a unit their library could not take yet, for the import retry: only those that finished
-- and have a library to place into, their own or the unit's; a reverted or cancelled session places nothing again.
-- name: ListSessionsWithUnplacedCommits :many
SELECT DISTINCT u.session_id
FROM import_unit u
JOIN import_session s ON s.id = u.session_id
WHERE u.decision = 'COMMIT' AND u.work_id IS NULL AND u.session_id > sqlc.arg(after_id)
  AND (s.category_id IS NOT NULL OR u.category_id IS NOT NULL) AND s.state IN ('DONE', 'FAILED')
ORDER BY u.session_id
LIMIT sqlc.arg(page_size);

-- The IMPORTING phase's own write, once placement.Resolve, the move and
-- ResolveWorksDetailed have all succeeded for one unit -- work_id becoming
-- non-null is what "actually placed" means from here on.
-- name: SetImportUnitPlacement :exec
UPDATE import_unit SET work_id = sqlc.arg(work_id), edition_id = sqlc.arg(edition_id),
                        work_created = sqlc.arg(work_created),
                        edition_created = sqlc.arg(edition_created),
                        created_item_id = sqlc.arg(created_item_id)
WHERE id = sqlc.arg(id);

-- library_path_id is nullable: 0029's own migration comment explains why
-- (which path this unit's own placement created, when it can be known).
-- name: InsertImportUnitFile :exec
INSERT INTO import_unit_file (unit_id, media_object_id, library_path_id, transfer_method, placed_size_bytes, placed_quick_hash)
SELECT sqlc.arg(unit_id), mo.id, sqlc.narg(library_path_id), sqlc.narg(transfer_method), mo.size_bytes, mo.quick_hash
FROM media_object mo WHERE mo.id = sqlc.arg(media_object_id);

-- What was known of the release a file came in, kept with the file (QUAL-1).
-- name: UpsertMediaObjectRelease :exec
INSERT INTO media_object_release (media_object_id, release_title, source, release_group, revision, indexer_id, grabbed_at)
VALUES (?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (media_object_id) DO UPDATE SET
  release_title = excluded.release_title,
  source = excluded.source,
  release_group = excluded.release_group,
  revision = excluded.revision,
  indexer_id = excluded.indexer_id,
  grabbed_at = excluded.grabbed_at,
  from_name = 0;

-- name: ListImportUnitFilesForSession :many
SELECT iuf.unit_id, iuf.media_object_id, iuf.library_path_id, iuf.transfer_method, iuf.placed_size_bytes, iuf.placed_quick_hash
FROM import_unit_file iuf
JOIN import_unit iu ON iu.id = iuf.unit_id
WHERE iu.session_id = ?
ORDER BY iuf.id;

-- Import revert's own first step for one unit (todo 4.9): work_id/edition_id
-- going back to NULL is what makes it safe to then delete the work/edition
-- row itself (import_unit's own FK to either carries no ON DELETE CASCADE,
-- and every unit that ever referenced a work -- created or only matched --
-- must be cleared before that work can be deleted, not only the unit that
-- created it).
-- name: ClearImportUnitPlacement :exec
UPDATE import_unit SET work_id = NULL, edition_id = NULL, work_created = 0, edition_created = 0, created_item_id = 0
WHERE id = ?;

-- One row per (unit, method) for a whole session, so the import screen can
-- say how each unit's files actually arrived without reading every file row.
-- Mirrors ListImportUnitFilesForSession's own join and filter; rows written
-- before migration 0034 carry no method and are left out rather than guessed.
-- name: CountImportUnitTransferMethodsForSession :many
SELECT iuf.unit_id, iuf.transfer_method, CAST(COUNT(*) AS INTEGER) AS file_count
FROM import_unit_file iuf
JOIN import_unit iu ON iu.id = iuf.unit_id
WHERE iu.session_id = ? AND iuf.transfer_method IS NOT NULL
GROUP BY iuf.unit_id, iuf.transfer_method
ORDER BY iuf.unit_id, iuf.transfer_method;

-- A download folder imports each entry once: any session, finished or dismissed, counts.
-- name: CountImportSessionsForSource :one
SELECT CAST(COUNT(*) AS INTEGER) FROM import_session WHERE source_path = ?;

-- name: InsertImportUnitExtra :exec
INSERT INTO import_unit_extra (unit_id, root_folder_id, rel_path) VALUES (?, ?, ?);

-- name: ListImportUnitExtrasForSession :many
SELECT iue.id, iue.unit_id, iue.root_folder_id, iue.rel_path
FROM import_unit_extra iue
JOIN import_unit iu ON iu.id = iue.unit_id
WHERE iu.session_id = ?
ORDER BY iue.id;

-- name: DeleteImportUnitExtras :exec
DELETE FROM import_unit_extra WHERE unit_id = ?;

-- Every import a download's poll started (an archive and its loose files are two), oldest first.
-- name: ListImportSessionsForAcquisition :many
SELECT id, source_path, origin, acquisition_id, category_id, state, threshold,
       units_total, units_committed, units_queued, bytes_imported, extract_dir,
       started_at, finished_at, error, units_skipped, units_failed, units_estimated, dismissed_at, preview, units_waiting
FROM import_session WHERE acquisition_id = ? ORDER BY id;

-- The imports of one source folder in one state, newest first; dismissed ones included.
-- name: ListImportSessionsBySourcePath :many
SELECT id, source_path, origin, acquisition_id, category_id, state, threshold,
       units_total, units_committed, units_queued, bytes_imported, extract_dir,
       started_at, finished_at, error, units_skipped, units_failed, units_estimated, dismissed_at, preview, units_waiting
FROM import_session WHERE source_path = ? AND state = ? ORDER BY started_at DESC, id DESC;

-- name: InsertImportUnitMedia :exec
INSERT INTO import_unit_media (unit_id, rel_path, size_bytes) VALUES (?, ?, ?);

-- name: ListImportUnitMedia :many
SELECT unit_id, rel_path, size_bytes FROM import_unit_media WHERE unit_id = ? ORDER BY rel_path;

-- One page of sessions, newest first. Attention is what a person may need to act on: running, held, failed, or started by hand lately.
-- name: ListImportSessionsPage :many
SELECT id, source_path, origin, acquisition_id, category_id, state, threshold,
       units_total, units_committed, units_queued, bytes_imported, extract_dir,
       started_at, finished_at, error, units_skipped, units_failed, units_estimated, dismissed_at, preview, units_waiting
FROM import_session
WHERE (sqlc.arg(filter_by_state) = 0 OR state = sqlc.arg(state))
  AND (sqlc.arg(include_dismissed) = 1 OR dismissed_at IS NULL)
  AND (sqlc.arg(attention) = 0
       OR state IN ('INSPECTING', 'IMPORTING', 'CANCELLING', 'FAILED')
       OR units_queued > 0 OR units_failed > 0
       OR (origin = 'manual' AND started_at >= sqlc.arg(recent_since)))
  AND (sqlc.arg(has_cursor) = 0 OR started_at < sqlc.arg(before_started_at)
       OR (started_at = sqlc.arg(before_started_at) AND id < sqlc.arg(before_id)))
ORDER BY started_at DESC, id DESC
LIMIT sqlc.arg(row_limit);

-- Old finished sessions that placed nothing still in the library and hold nothing for a person; a pack keeps its session.
-- A placed unit with no recorded file, or with a file that still has a live path, is what a revert acts on.
-- name: DeleteOldImportSessions :execrows
DELETE FROM import_session WHERE id IN (
  SELECT s.id FROM import_session s
  WHERE s.state IN ('DONE', 'FAILED', 'CANCELLED', 'REVERTED')
    AND s.finished_at IS NOT NULL AND s.finished_at < sqlc.arg(finished_before)
    AND (s.state = 'REVERTED' OR NOT EXISTS (
      SELECT 1 FROM import_unit u WHERE u.session_id = s.id AND (u.decision = 'QUEUE' OR (u.work_id IS NOT NULL AND (
        NOT EXISTS (SELECT 1 FROM import_unit_file f WHERE f.unit_id = u.id)
        OR EXISTS (SELECT 1 FROM import_unit_file f JOIN library_path lp ON lp.media_object_id = f.media_object_id AND lp.missing_since IS NULL
                   WHERE f.unit_id = u.id))))))
    AND NOT EXISTS (SELECT 1 FROM pack p WHERE p.session_id = s.id)
    AND NOT EXISTS (SELECT 1 FROM pack_item pi JOIN import_unit u2 ON u2.id = pi.import_unit_id WHERE u2.session_id = s.id)
  ORDER BY s.id
  LIMIT sqlc.arg(row_limit));

-- Old finished downloads nothing needs any more: none of their files is still in the library (that is what
-- "which search caused this file" reads), and an unfinished download is never touched.
-- name: DeleteOldAcquisitions :execrows
DELETE FROM acquisition WHERE id IN (
  SELECT a.id FROM acquisition a
  WHERE a.state IN ('CLEANED', 'FAILED', 'CANCELLED') AND a.updated_at < sqlc.arg(updated_before)
    AND NOT EXISTS (SELECT 1 FROM acquisition_file f WHERE f.acquisition_id = a.id AND f.media_object_id IS NOT NULL)
  ORDER BY a.id
  LIMIT sqlc.arg(row_limit));

-- A move job that finished or was cancelled long ago; its items and plan go with it.
-- name: DeleteOldMoveJobs :execrows
DELETE FROM move_job WHERE id IN (
  SELECT j.id FROM move_job j
  WHERE j.state IN ('DONE', 'CANCELLED') AND j.finished_at IS NOT NULL AND j.finished_at < sqlc.arg(finished_before)
  ORDER BY j.id
  LIMIT sqlc.arg(row_limit));

-- name: ListProvisionalImportUnits :many
SELECT id, rel_path FROM import_unit WHERE session_id = ? AND decision = 'QUEUE' AND reason = 'IDENTIFYING' ORDER BY id;

-- The folders of imports that may still be read: unfinished, failed and not dismissed, or with units waiting in Review.
-- name: ListPendingImportSources :many
SELECT DISTINCT source_path FROM import_session
WHERE state IN ('INSPECTING', 'IMPORTING')
   OR (dismissed_at IS NULL AND (state = 'FAILED'
       OR EXISTS (SELECT 1 FROM import_unit WHERE import_unit.session_id = import_session.id AND import_unit.decision = 'QUEUE')));

-- name: ListSilentUnits :many
-- Held units whose match a source did not answer, for the retry sweep; a person's decision leaves QUEUE.
SELECT id, session_id, reason FROM import_unit
WHERE id > sqlc.arg(after_id) AND decision = 'QUEUE' AND reason LIKE 'SOURCE_SILENT|%'
ORDER BY id LIMIT sqlc.arg(page_size);
