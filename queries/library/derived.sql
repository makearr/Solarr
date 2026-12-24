-- Tables derived from others, filled anew after a salvage: rows were copied without the triggers that keep them.

-- name: ClearTitleSearch :exec
DELETE FROM title_search;

-- name: IndexWorkTitles :exec
INSERT INTO title_search(rowid, title, work_id, media_type)
SELECT w.id * 4, w.canonical_title, w.id, w.media_type FROM work w;

-- name: IndexOtherWorkTitles :exec
INSERT INTO title_search(rowid, title, work_id, media_type)
SELECT t.id * 4 + 1, t.title, t.work_id, w.media_type FROM work_title t JOIN work w ON w.id = t.work_id;

-- name: IndexPartTitles :exec
INSERT INTO title_search(rowid, title, work_id, media_type)
SELECT p.id * 4 + 2, p.title, p.work_id, w.media_type FROM work_part p JOIN work w ON w.id = p.work_id
WHERE p.title IS NOT NULL;

-- name: IndexOtherPartTitles :exec
INSERT INTO title_search(rowid, title, work_id, media_type)
SELECT t.id * 4 + 3, t.title, p.work_id, w.media_type
FROM work_part_title t JOIN work_part p ON p.id = t.part_id JOIN work w ON w.id = p.work_id;

-- name: ClearWorkSortKeys :exec
DELETE FROM work_sort_key;

-- name: FillWorkSortKeys :exec
INSERT INTO work_sort_key (work_id, key_type, status, profile, genre, tag)
SELECT w.id, w.media_type,
  COALESCE((SELECT di.state FROM desired_item di WHERE di.work_id = w.id AND di.monitored = 1
      ORDER BY di.satisfaction_kind = 'SET' DESC, di.id LIMIT 1), ''),
  COALESCE((SELECT MIN(pd.profile_id) FROM desired_item pd WHERE pd.work_id = w.id), 0),
  COALESCE((SELECT MIN(st.name) FROM tag_assignment sa JOIN tag st ON st.id = sa.tag_id
      WHERE sa.subject_type = 'work' AND sa.subject_id = w.id AND st.genre_tree <> ''), ''),
  COALESCE((SELECT MIN(st.name) FROM tag_assignment sa JOIN tag st ON st.id = sa.tag_id
      WHERE sa.subject_type = 'work' AND sa.subject_id = w.id AND st.genre_tree = ''), '')
FROM work w;

-- name: ClearCategoryTagCounts :exec
DELETE FROM category_tag_count;

-- name: FillCategoryTagCounts :exec
INSERT INTO category_tag_count (category_id, tag_id, works)
SELECT m.category_id, c.ancestor_id, COUNT(DISTINCT a.subject_id)
FROM (SELECT DISTINCT d.work_id, d.category_id FROM desired_item d) m
JOIN tag_assignment a ON a.subject_type = 'work' AND a.subject_id = m.work_id
JOIN tag_closure c ON c.descendant_id = a.tag_id
WHERE true
GROUP BY m.category_id, c.ancestor_id;

-- name: ClearWorkWriteDigests :exec
DELETE FROM work_write_digest;
