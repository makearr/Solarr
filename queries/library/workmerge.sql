-- One work folded into another of its type: everything that pointed at the dropped work points at the kept one.
-- Each statement moves one kind of row; Identity.MergeWork runs them in one transaction.

-- name: CountWorkMerge :one
SELECT
  CAST((SELECT COUNT(*) FROM work_file wf WHERE wf.work_id = sqlc.arg(drop_id)) AS INTEGER) AS files,
  CAST((SELECT COUNT(*) FROM desired_item d WHERE d.work_id = sqlc.arg(drop_id)) AS INTEGER) AS wanted_items,
  CAST((SELECT COUNT(*) FROM acquisition a JOIN desired_item d ON d.id = a.desired_item_id
        WHERE d.work_id = sqlc.arg(drop_id)) AS INTEGER) AS acquisitions,
  CAST((SELECT COUNT(*) FROM import_unit u WHERE u.work_id = sqlc.arg(drop_id)) AS INTEGER) AS import_units;

-- name: MergeWorkFiles :exec
INSERT OR IGNORE INTO work_file (work_id, media_object_id, first_seen_at)
SELECT sqlc.arg(keep_id), wf.media_object_id, wf.first_seen_at FROM work_file wf WHERE wf.work_id = sqlc.arg(drop_id);

-- name: MergeWorkRootFolders :exec
INSERT OR IGNORE INTO work_root_folder (work_id, root_folder_id, first_seen_at)
SELECT sqlc.arg(keep_id), r.root_folder_id, r.first_seen_at FROM work_root_folder r WHERE r.work_id = sqlc.arg(drop_id);

-- A file keeps covering a part only where the kept work has that part; the media type places the rest again.
-- name: MergeDesiredItemFiles :exec
INSERT OR IGNORE INTO desired_item_file (desired_item_id, media_object_id, role, media_ref, added_at)
SELECT sqlc.arg(to_item_id), f.media_object_id, f.role, f.media_ref, f.added_at
FROM desired_item_file f
WHERE f.desired_item_id = sqlc.arg(from_item_id)
  AND (f.media_ref = '' OR EXISTS (SELECT 1 FROM work_part p WHERE p.work_id = sqlc.arg(keep_id) AND p.media_ref = f.media_ref));

-- name: MoveAcquisitionsToItem :exec
UPDATE acquisition SET desired_item_id = sqlc.arg(to_item_id) WHERE desired_item_id = sqlc.arg(from_item_id);

-- An item the kept work has no counterpart for moves over whole, without the dropped work's edition.
-- name: MoveDesiredItemToWork :exec
UPDATE desired_item SET work_id = sqlc.arg(keep_id), edition_id = NULL, dirty = 1 WHERE id = sqlc.arg(item_id);

-- name: DropUnplacedItemFiles :exec
DELETE FROM desired_item_file
WHERE desired_item_id = sqlc.arg(item_id) AND media_ref <> ''
  AND NOT EXISTS (SELECT 1 FROM work_part p WHERE p.work_id = sqlc.arg(keep_id) AND p.media_ref = desired_item_file.media_ref);

-- name: MergeWorkImportUnits :exec
UPDATE import_unit SET work_id = sqlc.arg(keep_id),
  edition_id = CASE WHEN edition_id IN (SELECT e.id FROM edition e WHERE e.work_id = sqlc.arg(drop_id)) THEN NULL ELSE edition_id END
WHERE work_id = sqlc.arg(drop_id) OR edition_id IN (SELECT e.id FROM edition e WHERE e.work_id = sqlc.arg(drop_id));

-- name: MergeWorkPackItems :exec
UPDATE pack_item SET work_id = sqlc.arg(keep_id),
  edition_id = CASE WHEN edition_id IN (SELECT e.id FROM edition e WHERE e.work_id = sqlc.arg(drop_id)) THEN NULL ELSE edition_id END
WHERE work_id = sqlc.arg(drop_id) OR edition_id IN (SELECT e.id FROM edition e WHERE e.work_id = sqlc.arg(drop_id));

-- name: MergeWorkArrImportItems :exec
UPDATE arr_import_item SET work_id = sqlc.arg(keep_id) WHERE work_id = sqlc.arg(drop_id);

-- name: MergeWorkRequests :exec
UPDATE request SET work_id = sqlc.arg(keep_id) WHERE work_id = sqlc.arg(drop_id);

-- name: MergeWorkManualIdentifications :exec
UPDATE manual_identification SET work_id = sqlc.arg(keep_id) WHERE work_id = sqlc.arg(drop_id);

-- name: MergeWorkTags :exec
INSERT OR IGNORE INTO tag_assignment (tag_id, subject_type, subject_id, source)
SELECT a.tag_id, a.subject_type, sqlc.arg(keep_id), a.source FROM tag_assignment a
WHERE a.subject_type = 'work' AND a.subject_id = sqlc.arg(drop_id);

-- name: DeleteWorkTags :exec
DELETE FROM tag_assignment WHERE subject_type = 'work' AND subject_id = ?;

-- name: MergeWorkFavorites :exec
INSERT OR IGNORE INTO favorite (user_id, subject_type, subject_id, created_at)
SELECT f.user_id, f.subject_type, sqlc.arg(keep_id), f.created_at FROM favorite f
WHERE f.subject_type = 'work' AND f.subject_id = sqlc.arg(drop_id);

-- Per-work release rules are the user's own input; a cascade would lose them with the dropped work.
-- name: MergeWorkReleaseFilters :exec
INSERT OR IGNORE INTO work_release_filter (work_id, media_ref_prefix, kind, value, is_regex, score, created_at)
SELECT sqlc.arg(keep_id), r.media_ref_prefix, r.kind, r.value, r.is_regex, r.score, r.created_at FROM work_release_filter r
WHERE r.work_id = sqlc.arg(drop_id);

-- name: MergeWorkCollectionMembersByHand :exec
INSERT OR IGNORE INTO collection_member (collection_id, work_id, part_id, ord, by_hand)
SELECT m.collection_id, sqlc.arg(keep_id), m.part_id, m.ord, 1 FROM collection_member m
WHERE m.work_id = sqlc.arg(drop_id) AND m.by_hand = 1;

-- Rows that name a work by (subject_type, subject_id) have no foreign key, so deleting the work does not reach them.
-- name: DeleteWorkFavorites :exec
DELETE FROM favorite WHERE subject_type = 'work' AND subject_id = ?;

-- name: DeleteWorkArtwork :exec
DELETE FROM artwork WHERE subject_type = 'work' AND subject_id = ?;

-- name: DeleteWorkArtworkMisses :exec
DELETE FROM artwork_miss WHERE subject_type = 'work' AND subject_id = ?;

-- The dropped work's ids keep resolving, to the kept work, as aliases.
-- name: MergeWorkExternalIDs :exec
UPDATE work_external_id SET work_id = sqlc.arg(keep_id), confidence = MIN(confidence, CAST(sqlc.arg(confidence) AS REAL))
WHERE work_id = sqlc.arg(drop_id);

-- name: FindEditionByLabel :one
SELECT id FROM edition WHERE work_id = sqlc.arg(work_id) AND kind = sqlc.arg(kind) AND label = sqlc.arg(label)
ORDER BY id LIMIT 1;

-- name: MoveEditionToWork :exec
UPDATE edition SET work_id = sqlc.arg(keep_id), is_default = 0 WHERE id = sqlc.arg(edition_id);

-- name: SuggestWorkMerge :exec
INSERT INTO work_merge_suggestion (work_id, into_work_id, found_at) VALUES (?, ?, ?)
ON CONFLICT (work_id) DO UPDATE SET into_work_id = excluded.into_work_id, found_at = excluded.found_at;

-- name: GetWorkMergeSuggestion :one
SELECT s.into_work_id, w.canonical_title, CAST(COALESCE(p.name, '') AS TEXT) AS lead_name
FROM work_merge_suggestion s
JOIN work w ON w.id = s.into_work_id
LEFT JOIN person p ON p.id = w.lead_person_id
WHERE s.work_id = ?;

-- The same book held twice under another id (a second ASIN or ISBN): same title, lead person and series position,
-- unless a person undid that very merge.
-- name: ListSameTitleWorkPairs :many
SELECT b.id AS drop_id, a.id AS keep_id
FROM work a
JOIN work b ON b.media_type = a.media_type AND b.id > a.id AND b.lead_person_id = a.lead_person_id
           AND LOWER(TRIM(b.canonical_title)) = LOWER(TRIM(a.canonical_title))
WHERE a.media_type = ? AND a.lead_person_id IS NOT NULL
  AND COALESCE((SELECT f.value FROM work_field f WHERE f.work_id = a.id AND f.field = 'series_position' AND f.value <> ''
              ORDER BY f.provider = '__manual__' DESC, f.place, f.fetched_at DESC, f.provider LIMIT 1), '')
    = COALESCE((SELECT f.value FROM work_field f WHERE f.work_id = b.id AND f.field = 'series_position' AND f.value <> ''
              ORDER BY f.provider = '__manual__' DESC, f.place, f.fetched_at DESC, f.provider LIMIT 1), '')
  AND NOT EXISTS (SELECT 1 FROM work_merge_log l WHERE l.drop_id = b.id AND l.keep_id = a.id AND l.reverted_at IS NOT NULL)
ORDER BY b.id, a.id
LIMIT ?;

-- Works of a media type that carry an id of one provider (an ISBN), in id order, for a pass that asks that provider about each.
-- name: ListWorksWithProviderID :many
SELECT w.id, e.external_id, w.lead_person_id, w.canonical_title
FROM work w JOIN work_external_id e ON e.work_id = w.id AND e.provider = ?
WHERE w.media_type = ? AND w.id > ? AND w.lead_person_id IS NOT NULL
ORDER BY w.id
LIMIT ?;

-- Merges into a work that were not undone, newest first.
-- name: ListWorkMergesInto :many
SELECT id, drop_id, drop_title, reason, merged_at FROM work_merge_log WHERE keep_id = ? AND reverted_at IS NULL ORDER BY id DESC;

-- Other works of the same lead person at the same position of a series as the given work, for a translation that
-- names no original title; two rows are enough to tell the answer is not unique.
-- name: ListWorksAtSeriesPositionOf :many
SELECT w.id FROM work w
JOIN work_field f ON f.work_id = w.id AND f.field = 'series_position' AND f.value <> ''
WHERE w.media_type = sqlc.arg(media_type) AND w.lead_person_id = sqlc.arg(lead_person_id) AND w.id <> sqlc.arg(work_id)
  AND f.value = (SELECT g.value FROM work_field g WHERE g.work_id = sqlc.arg(work_id) AND g.field = 'series_position' AND g.value <> ''
                 ORDER BY g.provider = '__manual__' DESC, g.place, g.fetched_at DESC, g.provider LIMIT 1)
GROUP BY w.id
ORDER BY w.id
LIMIT 2;

-- Works of a media type with a lead person, in id order, with the lead's name and one id of a provider (an ISBN) when held,
-- for a pass that matches their titles against what other providers list.
-- name: ListLeadWorks :many
SELECT w.id, w.lead_person_id, w.canonical_title, p.name AS lead_name,
       CAST(COALESCE((SELECT MIN(e.external_id) FROM work_external_id e WHERE e.work_id = w.id AND e.provider = sqlc.arg(provider)), '') AS TEXT) AS external_id
FROM work w JOIN person p ON p.id = w.lead_person_id
WHERE w.media_type = sqlc.arg(media_type) AND w.id > sqlc.arg(after_id)
ORDER BY w.id
LIMIT sqlc.arg(page_size);

-- What both records know stays with the kept work: kinds of classification are united, a second "primary" is not one.
-- name: MergeWorkClassifications :exec
INSERT OR IGNORE INTO work_classification (work_id, kind, value, source)
SELECT sqlc.arg(keep_id), c.kind, c.value, c.source FROM work_classification c
WHERE c.work_id = sqlc.arg(drop_id) AND c.kind <> sqlc.arg(state_kind)
  AND (c.kind <> 'primary' OR NOT EXISTS (SELECT 1 FROM work_classification k WHERE k.work_id = sqlc.arg(keep_id) AND k.kind = 'primary'));

-- A role the kept work already fills keeps its own organisation: a studio is one field, not a list.
-- name: MergeWorkOrganisations :exec
INSERT OR IGNORE INTO work_organisation (work_id, organisation_id, role)
SELECT sqlc.arg(keep_id), o.organisation_id, o.role FROM work_organisation o
WHERE o.work_id = sqlc.arg(drop_id)
  AND NOT EXISTS (SELECT 1 FROM work_organisation k WHERE k.work_id = sqlc.arg(keep_id) AND k.role = o.role);

-- An empty field is filled from the dropped work; a hand-set value fills over any source's but never over a hand-set one.
-- name: MergeWorkFields :exec
INSERT OR IGNORE INTO work_field (work_id, field, provider, value, fetched_at, place, delivered)
SELECT sqlc.arg(keep_id), f.field, f.provider, f.value, f.fetched_at, f.place, f.delivered FROM work_field f
WHERE f.work_id = sqlc.arg(drop_id)
  AND NOT EXISTS (SELECT 1 FROM work_field k WHERE k.work_id = sqlc.arg(keep_id) AND k.field = f.field
                  AND (f.provider <> '__manual__' OR k.provider = '__manual__'));

-- The best-ranked source of a work's fields: which record its unmarked text came from.
-- name: ListWorkSourcePlaces :many
SELECT provider, CAST(MIN(place) AS INTEGER) AS place FROM work_field
WHERE work_id = ? AND provider <> '__manual__' GROUP BY provider ORDER BY 2, 1;

-- name: ListWorkManualFields :many
SELECT field, CAST(COALESCE(value, '') AS TEXT) AS value FROM work_field
WHERE work_id = ? AND provider = '__manual__' ORDER BY field;

-- name: SetWorkMergedFacts :exec
UPDATE work SET year = ?, runtime_ms = ?, original_language = ?, lead_person_id = ?, description = ? WHERE id = ?;

-- name: ListWorkCreditsNamed :many
SELECT c.person_id, p.name, c.role, c.character, c.ord
FROM credit c JOIN person p ON p.id = c.person_id
WHERE c.work_id = ? AND c.edition_id = 0 AND c.part_id = 0
ORDER BY c.person_id, c.role, c.character;

-- name: AddWorkCreditIfAbsent :exec
INSERT OR IGNORE INTO credit (person_id, work_id, edition_id, part_id, role, character, ord) VALUES (?, ?, 0, 0, ?, ?, ?);

-- name: DeleteWorkCredit :exec
DELETE FROM credit WHERE person_id = ? AND work_id = ? AND edition_id = 0 AND part_id = 0 AND role = ? AND character = ?;
