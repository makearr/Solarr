-- work_root_folder records on-disk presence: which root folder a scan found a work
-- under. It is no longer the sole ADR-27 visibility signal (desired_item.category_id
-- covers a work with no root folder yet, e.g. subscription-discovered), but it is
-- still real and still needed for that half.

-- name: LinkWorkRootFolder :exec
INSERT INTO work_root_folder (work_id, root_folder_id, first_seen_at)
VALUES (?, ?, ?)
ON CONFLICT (work_id, root_folder_id) DO NOTHING;

-- name: ListRootFoldersForWork :many
SELECT root_folder_id FROM work_root_folder WHERE work_id = ? ORDER BY root_folder_id;

-- The "works" count for one category: the union of on-disk presence
-- (work_root_folder) and desired-state membership (desired_item.category_id) --
-- a subscription-discovered work has no root folder yet but still belongs to its
-- category (private/next.md's work_root_folder retirement). Distinct because a
-- scanned, monitored work has rows on both sides and must count once.
-- Only works of the library's own media type: a series whose file lies in the movies folder is not a movie.
-- name: CountWorksVisibleToCategory :one
SELECT CAST(COUNT(DISTINCT visible.work_id) AS INTEGER) AS total FROM (
  SELECT work_id FROM work_root_folder
  WHERE root_folder_id IN (SELECT value FROM json_each(sqlc.arg(root_folder_ids)))
  UNION
  SELECT work_id FROM desired_item WHERE category_id = sqlc.arg(category_id)
) AS visible
JOIN work ON work.id = visible.work_id
WHERE sqlc.arg(media_type) = '' OR work.media_type = sqlc.arg(media_type);

-- Works per subtype for one category, by the same visibility as CountWorksVisibleToCategory: a level cut to some subtypes counts from these.
-- name: CountWorksBySubtypeVisibleToCategory :many
SELECT CAST(work.subtype AS TEXT) AS subtype, CAST(COUNT(DISTINCT visible.work_id) AS INTEGER) AS total FROM (
  SELECT work_id FROM work_root_folder
  WHERE root_folder_id IN (SELECT value FROM json_each(sqlc.arg(root_folder_ids)))
  UNION
  SELECT work_id FROM desired_item WHERE category_id = sqlc.arg(category_id)
) AS visible
JOIN work ON work.id = visible.work_id
WHERE work.subtype IS NOT NULL AND (sqlc.arg(media_type) = '' OR work.media_type = sqlc.arg(media_type))
GROUP BY work.subtype;

-- The Wanted page's total for one category: the works CountWorksVisibleToCategory counts that
-- have a monitored item not yet complete and a tracklist, the wanted list's own condition.
-- name: CountWantedWorksVisibleToCategory :one
SELECT CAST(COUNT(DISTINCT visible.work_id) AS INTEGER) AS total FROM (
  SELECT wrf.work_id FROM work_root_folder wrf
  WHERE wrf.root_folder_id IN (SELECT value FROM json_each(sqlc.arg(root_folder_ids)))
  UNION
  SELECT own.work_id FROM desired_item own WHERE own.category_id = sqlc.arg(category_id)
) AS visible
WHERE EXISTS (SELECT 1 FROM desired_item di
              WHERE di.work_id = visible.work_id AND di.monitored = 1 AND di.state IN ('MISSING', 'PARTIAL'))
  AND (EXISTS (SELECT 1 FROM work_part tracklist WHERE tracklist.work_id = visible.work_id)
       OR (sqlc.arg(wants_videos) = 1 AND EXISTS (SELECT 1 FROM work vw
           WHERE vw.id = visible.work_id AND vw.subtype IN (SELECT value FROM json_each(sqlc.arg(video_subtypes))))))
  AND (sqlc.arg(media_type) = '' OR EXISTS (SELECT 1 FROM work WHERE work.id = visible.work_id AND work.media_type = sqlc.arg(media_type)));

-- The "parts" count for one category (ADR-54's work_part-entity navigation levels,
-- e.g. music's Tracks): every work_part belonging to a work visible to the
-- category, by the same on-disk-or-desired union CountWorksVisibleToCategory uses.
-- name: CountWorkPartsVisibleToCategory :one
SELECT CAST(COUNT(*) AS INTEGER) AS total FROM work_part
WHERE work_id IN (
  SELECT work_id FROM work_root_folder
  WHERE root_folder_id IN (SELECT value FROM json_each(sqlc.arg(root_folder_ids)))
  UNION
  SELECT work_id FROM desired_item WHERE category_id = sqlc.arg(category_id)
) AND (sqlc.arg(media_type) = '' OR work_id IN (SELECT id FROM work WHERE media_type = sqlc.arg(media_type)));

-- The "artists" count for one category (ADR-54's person-entity navigation levels,
-- e.g. music's Artists): distinct persons credited with role 'artist' on a work
-- visible to the category. Hard-codes the 'artist' role, the same way
-- workArtistColumn already does (internal/db/library/works.go) -- generalising which
-- role counts as a level's "primary person" waits for a second media type that
-- needs a different one.
-- An artist monitored in this library counts at once, before enrichment has credited any work
-- to them (answered 2026-09-24: "Artists 0" right after adding one read as broken).
-- name: CountArtistCreditsVisibleToCategory :one
SELECT CAST(COUNT(DISTINCT person_id) AS INTEGER) AS total FROM (
  SELECT person_id FROM credit
  WHERE role = 'artist' AND work_id IN (
    SELECT work_id FROM work_root_folder
    WHERE root_folder_id IN (SELECT value FROM json_each(sqlc.arg(root_folder_ids)))
    UNION
    SELECT di.work_id FROM desired_item di WHERE di.category_id = sqlc.arg(category_id)
  ) AND (sqlc.arg(media_type) = '' OR work_id IN (SELECT id FROM work WHERE media_type = sqlc.arg(media_type)))
  UNION
  SELECT s.subject_id AS person_id FROM subscription s JOIN person p ON p.id = s.subject_id
  WHERE s.subject_type = 'person' AND s.enabled = 1 AND p.monitored = 1
    AND s.category_id = sqlc.arg(category_id)
);

-- Every file a work was resolved from, each once. A row goes with its file
-- (ON DELETE CASCADE).
-- name: LinkWorkFile :exec
INSERT INTO work_file (work_id, media_object_id, first_seen_at)
VALUES (?, ?, ?)
ON CONFLICT (work_id, media_object_id) DO NOTHING;

-- Where each named work's files live, every path of every one. The directories
-- they sit in are what a scoped rescan reads once the work's tracklist exists.
-- name: ListWorkFileLocations :many
SELECT f.work_id AS work_id, lp.root_folder_id AS root_folder_id, lp.rel_path AS rel_path
FROM work_file f
JOIN library_path lp ON lp.media_object_id = f.media_object_id
WHERE f.work_id IN (SELECT value FROM json_each(sqlc.arg(work_ids)))
ORDER BY f.work_id, lp.id;

-- The same, only the files a wanted album holds that met no track: a file already aligned has nothing to gain from
-- being read again, and on a first import that was half the library (live_test 35).
-- name: ListUnalignedWorkFileLocations :many
SELECT f.work_id AS work_id, lp.root_folder_id AS root_folder_id, lp.rel_path AS rel_path
FROM work_file f
JOIN library_path lp ON lp.media_object_id = f.media_object_id
WHERE f.work_id IN (SELECT value FROM json_each(sqlc.arg(work_ids)))
  AND EXISTS (SELECT 1 FROM desired_item d WHERE d.work_id = f.work_id)
  AND NOT EXISTS (SELECT 1 FROM desired_item_file df WHERE df.media_object_id = f.media_object_id)
ORDER BY f.work_id, lp.id;

-- The other works of one library that hold a file as an episode of the same feature; a work of another library or
-- of another kind is never listed, whatever else the file is attached to.
-- name: ListOtherEpisodeWorksOfFile :many
SELECT DISTINCT f.work_id AS work_id
FROM work_file f
JOIN work_external_id e ON e.work_id = f.work_id AND e.provider = sqlc.arg(episode_provider)
WHERE f.media_object_id = sqlc.arg(media_object_id) AND f.work_id <> sqlc.arg(work_id)
  AND EXISTS (SELECT 1 FROM desired_item d WHERE d.work_id = f.work_id AND d.category_id = sqlc.arg(category_id))
  AND NOT EXISTS (SELECT 1 FROM desired_item d WHERE d.work_id = f.work_id AND d.category_id <> sqlc.arg(category_id))
ORDER BY f.work_id;

-- name: UnlinkWorkFile :exec
DELETE FROM work_file WHERE work_id = ? AND media_object_id = ?;

-- name: DetachWorkFileFromItems :exec
DELETE FROM desired_item_file
WHERE media_object_id = sqlc.arg(media_object_id)
  AND desired_item_id IN (SELECT id FROM desired_item WHERE work_id = sqlc.arg(work_id));

-- Whether anything of a person's or the library's own points at a work, so that deleting it would lose it:
-- hearts, reading or playing position, requests, tags, downloads, monitoring, imports and packs.
-- name: WorkHoldsUserData :one
SELECT CAST(
  EXISTS (SELECT 1 FROM favorite fav WHERE fav.subject_type = 'work' AND fav.subject_id = sqlc.arg(work_id))
  OR EXISTS (SELECT 1 FROM playback_state ps WHERE ps.work_id = sqlc.arg(work_id))
  OR EXISTS (SELECT 1 FROM request rq WHERE rq.work_id = sqlc.arg(work_id))
  OR EXISTS (SELECT 1 FROM tag_assignment ta WHERE ta.subject_type = 'work' AND ta.subject_id = sqlc.arg(work_id))
  OR EXISTS (SELECT 1 FROM desired_item d WHERE d.work_id = sqlc.arg(work_id) AND d.monitored = 1)
  OR EXISTS (SELECT 1 FROM acquisition a JOIN desired_item d ON d.id = a.desired_item_id WHERE d.work_id = sqlc.arg(work_id))
  OR EXISTS (SELECT 1 FROM pack_item pi WHERE pi.work_id = sqlc.arg(work_id))
  OR EXISTS (SELECT 1 FROM import_unit iu WHERE iu.work_id = sqlc.arg(work_id))
  AS INTEGER) AS held;

-- The titles of the files a folder already holds, by path, for telling an episode's title from one shared by several files.
-- name: ListFolderFileTitles :many
SELECT lp.rel_path AS rel_path, w.canonical_title AS title
FROM library_path lp
JOIN work_file f ON f.media_object_id = lp.media_object_id
JOIN work w ON w.id = f.work_id
WHERE lp.root_folder_id = sqlc.arg(root_folder_id) AND lp.missing_since IS NULL
  AND lp.rel_path >= sqlc.arg(folder_prefix) AND lp.rel_path < sqlc.arg(folder_end)
ORDER BY lp.rel_path;
