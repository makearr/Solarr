-- Discover's pool, feed state, dismissals and auto-add record. Column lists follow table order.

-- The pictures of the suggestions the given libraries' Discover shows, the most popular first.
-- name: ListRecommendationPosters :many
SELECT poster_url FROM recommendation
WHERE poster_url <> '' AND category_id IN (SELECT value FROM json_each(sqlc.arg(category_ids)))
GROUP BY poster_url ORDER BY MAX(popularity) DESC, poster_url
LIMIT sqlc.arg(page_size);

-- name: UpsertRecommendation :one
INSERT INTO recommendation (category_id, kind, provider, external_id, title, subtitle, overview, poster_url, year, released_on, popularity,
                            rating, votes, original_language, certification, networks_json, work_id, fetched_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (category_id, kind, provider, external_id) DO UPDATE SET
  title = excluded.title, subtitle = excluded.subtitle, overview = excluded.overview, poster_url = excluded.poster_url, year = excluded.year,
  released_on = excluded.released_on, popularity = excluded.popularity, rating = excluded.rating, votes = excluded.votes,
  original_language = excluded.original_language, certification = excluded.certification, networks_json = excluded.networks_json,
  work_id = excluded.work_id, fetched_at = excluded.fetched_at
RETURNING id;

-- name: DeleteRecommendationGenres :exec
DELETE FROM recommendation_genre WHERE recommendation_id = ?;

-- name: AddRecommendationGenre :exec
INSERT OR IGNORE INTO recommendation_genre (recommendation_id, genre) VALUES (?, ?);

-- name: UpsertRecommendationFeedItem :exec
INSERT INTO recommendation_feed_item (recommendation_id, type, source, rank) VALUES (?, ?, ?, ?)
ON CONFLICT (recommendation_id, type, source) DO UPDATE SET rank = excluded.rank;

-- name: ListRecommendationFeedItemKeys :many
SELECT r.kind, r.provider, r.external_id
FROM recommendation_feed_item f JOIN recommendation r ON r.id = f.recommendation_id
WHERE r.category_id = ? AND r.kind = ? AND f.type = ? AND f.source = ?;

-- What a refresh no longer names: this source's items of the list outside the new set.
-- name: DeleteStaleRecommendationFeedItems :exec
DELETE FROM recommendation_feed_item
WHERE type = sqlc.arg(type) AND source = sqlc.arg(source)
  AND recommendation_id IN (SELECT r.id FROM recommendation r WHERE r.category_id = sqlc.arg(category_id) AND r.kind = sqlc.arg(kind))
  AND recommendation_id NOT IN (SELECT value FROM json_each(sqlc.arg(keep_ids)));

-- name: DeleteOrphanRecommendations :exec
DELETE FROM recommendation
WHERE category_id = ? AND kind = ?
  AND NOT EXISTS (SELECT 1 FROM recommendation_feed_item f WHERE f.recommendation_id = recommendation.id);

-- name: GetRecommendationFeed :one
SELECT category_id, kind, type, source, pages_read, exhausted, refreshed_at, popularity_max, last_error FROM recommendation_feed
WHERE category_id = ? AND kind = ? AND type = ? AND source = ?;

-- name: ListRecommendationFeeds :many
SELECT category_id, kind, type, source, pages_read, exhausted, refreshed_at, popularity_max, last_error FROM recommendation_feed
WHERE category_id = ? ORDER BY kind, type, source;

-- name: SetRecommendationFeed :exec
INSERT INTO recommendation_feed (category_id, kind, type, source, pages_read, exhausted, refreshed_at, popularity_max, last_error)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (category_id, kind, type, source) DO UPDATE SET
  pages_read = excluded.pages_read, exhausted = excluded.exhausted, refreshed_at = excluded.refreshed_at, popularity_max = excluded.popularity_max,
  last_error = excluded.last_error;

-- What the person has not dismissed and is not already monitored, ranked by popularity, three times over for an item
-- crediting someone the person favoured; keyset on (rank, id), no OFFSET.
-- name: ListRecommendations :many
WITH favoured(recommendation_id) AS (
  SELECT c.recommendation_id FROM favorite f
  JOIN person_external_id pe ON f.subject_type = 'person' AND pe.person_id = f.subject_id
  JOIN recommendation_credit c ON c.subject_type = 'person' AND c.provider = pe.provider AND c.external_id = pe.external_id
  WHERE f.user_id = CAST(sqlc.arg(viewer_id) AS INTEGER)
  UNION
  SELECT c.recommendation_id FROM favorite f
  JOIN person p ON f.subject_type = 'person' AND p.id = f.subject_id
  JOIN recommendation_credit c ON c.subject_type = 'person' AND c.external_id = '' AND c.name = p.name COLLATE NOCASE
  WHERE f.user_id = CAST(sqlc.arg(viewer_id) AS INTEGER)
  UNION
  SELECT c.recommendation_id FROM favorite f
  JOIN organisation_external_id oe ON f.subject_type = 'organisation' AND oe.organisation_id = f.subject_id
  JOIN recommendation_credit c ON c.subject_type = 'organisation' AND c.provider = oe.provider AND c.external_id = oe.external_id
  WHERE f.user_id = CAST(sqlc.arg(viewer_id) AS INTEGER)
  UNION
  SELECT c.recommendation_id FROM favorite f
  JOIN organisation o ON f.subject_type = 'organisation' AND o.id = f.subject_id
  JOIN recommendation_credit c ON c.subject_type = 'organisation' AND c.external_id = '' AND c.name = o.name COLLATE NOCASE
  WHERE f.user_id = CAST(sqlc.arg(viewer_id) AS INTEGER)
),
ranked AS (
  SELECT r.id, r.category_id, r.kind, r.provider, r.external_id, r.title, r.subtitle, r.overview, r.poster_url, r.year, r.released_on, r.popularity,
         r.rating, r.votes, r.original_language, r.certification, r.networks_json, r.work_id, r.fetched_at, CAST(CASE CAST(sqlc.arg(order_by) AS TEXT)
      WHEN 'rating' THEN r.rating
      WHEN 'newest' THEN CAST(replace(r.released_on, '-', '') AS INTEGER)
      WHEN 'revenue' THEN -COALESCE((SELECT MIN(f.rank) FROM recommendation_feed_item f WHERE f.recommendation_id = r.id AND f.type = sqlc.arg(row_list)), 1000000)
      ELSE r.popularity * CASE WHEN r.id IN (SELECT recommendation_id FROM favoured) THEN 3.0 ELSE 1.0 END
    END AS REAL) AS ranking
  FROM recommendation r
  WHERE r.category_id IN (SELECT value FROM json_each(sqlc.arg(category_ids)))
    AND (sqlc.arg(kind) = '' OR r.kind = sqlc.arg(kind))
    AND (sqlc.arg(type) = '' OR EXISTS (SELECT 1 FROM recommendation_feed_item f WHERE f.recommendation_id = r.id AND f.type = sqlc.arg(type)))
    AND (sqlc.arg(genre) = '' OR EXISTS (SELECT 1 FROM recommendation_genre g WHERE g.recommendation_id = r.id AND g.genre = sqlc.arg(genre)))
    AND (sqlc.arg(title) = '' OR instr(lower(r.title), lower(sqlc.arg(title))) > 0)
    -- What only an own row read shows in that row alone.
    AND (CAST(sqlc.arg(row_list) AS TEXT) <> ''
         OR EXISTS (SELECT 1 FROM recommendation_feed_item f WHERE f.recommendation_id = r.id AND f.type NOT LIKE 'row:%'))
    AND (CAST(sqlc.arg(row_list) AS TEXT) = ''
         OR EXISTS (SELECT 1 FROM recommendation_feed_item f WHERE f.recommendation_id = r.id AND f.type = sqlc.arg(row_list))
         OR (CAST(sqlc.arg(match_pool) AS INTEGER) = 1
             AND (CAST(sqlc.arg(row_genre) AS TEXT) = ''
                  OR EXISTS (SELECT 1 FROM recommendation_genre g WHERE g.recommendation_id = r.id AND g.genre = sqlc.arg(row_genre) COLLATE NOCASE))
             AND (CAST(sqlc.arg(year_from) AS INTEGER) = 0 OR r.year >= sqlc.arg(year_from))
             AND (CAST(sqlc.arg(year_to) AS INTEGER) = 0 OR (r.year > 0 AND r.year <= sqlc.arg(year_to)))
             AND (CAST(sqlc.arg(language) AS TEXT) = '' OR r.original_language = sqlc.arg(language))
             AND r.rating >= CAST(sqlc.arg(min_rating) AS REAL) AND r.votes >= CAST(sqlc.arg(min_votes) AS INTEGER)
             AND (CAST(sqlc.arg(max_votes) AS INTEGER) = 0 OR r.votes <= sqlc.arg(max_votes))))
    AND NOT EXISTS (SELECT 1 FROM recommendation_dismissal d
                    WHERE d.user_id IN (sqlc.arg(user_id), 0) AND d.provider = r.provider AND d.external_id = r.external_id AND d.kind IN (r.kind, 'any')
                      AND d.media_type = COALESCE(json_extract(sqlc.arg(media_types), '$."' || r.category_id || '"'), d.media_type))
    AND NOT EXISTS (SELECT 1 FROM work_external_id e JOIN desired_item di ON di.work_id = e.work_id
                    WHERE e.provider = r.provider AND e.external_id = r.external_id AND di.monitored = 1)
)
SELECT id, category_id, kind, provider, external_id, title, subtitle, overview, poster_url, year, released_on, popularity,
       rating, votes, original_language, certification, networks_json, work_id, fetched_at, ranking
FROM ranked
WHERE (CAST(sqlc.arg(has_cursor) AS INTEGER) = 0 OR ranking < CAST(sqlc.arg(after_rank) AS REAL)
       OR (ranking = CAST(sqlc.arg(after_rank) AS REAL) AND id < CAST(sqlc.arg(after_id) AS INTEGER)))
ORDER BY ranking DESC, id DESC
LIMIT sqlc.arg(page_size);

-- name: DeleteRecommendationCredits :exec
DELETE FROM recommendation_credit WHERE recommendation_id = ?;

-- name: AddRecommendationCredit :exec
INSERT OR IGNORE INTO recommendation_credit (recommendation_id, subject_type, provider, external_id, name) VALUES (?, ?, ?, ?, ?);

-- name: ListRecommendationGenresOf :many
SELECT recommendation_id, genre FROM recommendation_genre WHERE recommendation_id IN (SELECT value FROM json_each(sqlc.arg(ids))) ORDER BY recommendation_id, genre;

-- name: ListRecommendationFeedTypesOf :many
SELECT DISTINCT recommendation_id, type FROM recommendation_feed_item WHERE recommendation_id IN (SELECT value FROM json_each(sqlc.arg(ids))) ORDER BY recommendation_id, type;

-- The genre facet of a library and kind.
-- name: ListRecommendationGenreCounts :many
SELECT g.genre, CAST(COUNT(*) AS INTEGER) AS items
FROM recommendation_genre g JOIN recommendation r ON r.id = g.recommendation_id
WHERE r.category_id = ? AND r.kind = ?
GROUP BY g.genre ORDER BY items DESC, g.genre;

-- name: DismissRecommendation :exec
INSERT OR IGNORE INTO recommendation_dismissal (user_id, media_type, kind, provider, external_id, title, created_at) VALUES (?, ?, ?, ?, ?, ?, ?);

-- Ignores a held work under every provider id it has, so every list that knows it by any of them leaves it out.
-- name: IgnoreHeldWork :exec
INSERT OR IGNORE INTO recommendation_dismissal (user_id, media_type, kind, provider, external_id, title, created_at, monitored_before)
SELECT sqlc.arg(user_id), w.media_type, 'any', e.provider, e.external_id, w.canonical_title, sqlc.arg(created_at),
       CAST(COALESCE((SELECT MAX(di.monitored) FROM desired_item di WHERE di.work_id = w.id), 0) AS INTEGER)
FROM work_external_id e JOIN work w ON w.id = e.work_id
WHERE w.id = sqlc.arg(work_id);

-- Whether the work was monitored when it was ignored.
-- name: WasHeldWorkMonitoredBeforeIgnore :one
SELECT CAST(COALESCE(MAX(monitored_before), 0) AS INTEGER) FROM recommendation_dismissal
WHERE user_id = sqlc.arg(user_id) AND kind = 'any'
  AND (provider, external_id) IN (SELECT e.provider, e.external_id FROM work_external_id e WHERE e.work_id = sqlc.arg(work_id));

-- name: UnignoreHeldWork :exec
DELETE FROM recommendation_dismissal
WHERE user_id = sqlc.arg(user_id) AND kind = 'any'
  AND (provider, external_id) IN (SELECT e.provider, e.external_id FROM work_external_id e WHERE e.work_id = sqlc.arg(work_id));

-- Ignores a held person under every provider id they have, scoped to the media type of the library asking.
-- name: IgnoreHeldPerson :exec
INSERT OR IGNORE INTO recommendation_dismissal (user_id, media_type, kind, provider, external_id, title, created_at)
SELECT sqlc.arg(user_id), sqlc.arg(media_type), 'any', e.provider, e.external_id, p.name, sqlc.arg(created_at)
FROM person_external_id e JOIN person p ON p.id = e.person_id
WHERE p.id = sqlc.arg(person_id);

-- name: UnignoreHeldPerson :exec
DELETE FROM recommendation_dismissal
WHERE user_id = sqlc.arg(user_id) AND kind = 'any' AND media_type = sqlc.arg(media_type)
  AND (provider, external_id) IN (SELECT e.provider, e.external_id FROM person_external_id e WHERE e.person_id = sqlc.arg(person_id));

-- What a person ignores, and what an administrator ignores for everyone (user 0), of one media type.
-- name: ListIgnoredKeys :many
SELECT provider, external_id FROM recommendation_dismissal WHERE user_id IN (sqlc.arg(user_id), 0) AND media_type = sqlc.arg(media_type);

-- The ignores of one media type with the owner; the person's own rows come before the everyone ones.
-- name: ListIgnoredItems :many
SELECT user_id, kind, provider, external_id FROM recommendation_dismissal
WHERE user_id IN (sqlc.arg(user_id), 0) AND media_type = sqlc.arg(media_type)   AND (user_id < sqlc.arg(after_user) OR (user_id = sqlc.arg(after_user) AND (provider > sqlc.arg(after_provider)
       OR (provider = sqlc.arg(after_provider) AND (external_id > sqlc.arg(after_external_id)
           OR (external_id = sqlc.arg(after_external_id) AND kind > sqlc.arg(after_kind)))))))
ORDER BY user_id DESC, provider, external_id, kind LIMIT sqlc.arg(row_limit);

-- Held works named by any ignore of the person or of everyone; everyone is 1 when an ignore for everyone names it.
-- name: ListIgnoredWorkIDs :many
SELECT e.work_id, CAST(MAX(CASE WHEN d.user_id = 0 THEN 1 ELSE 0 END) AS INTEGER) AS everyone
FROM recommendation_dismissal d
JOIN work_external_id e ON e.provider = d.provider AND e.external_id = d.external_id
JOIN work w ON w.id = e.work_id AND w.media_type = d.media_type
WHERE d.user_id IN (sqlc.arg(user_id), 0) AND d.media_type = sqlc.arg(media_type)
  AND d.external_id IN (SELECT value FROM json_each(sqlc.arg(external_ids)))
GROUP BY e.work_id ORDER BY e.work_id;

-- name: ListIgnoredPersonIDs :many
SELECT e.person_id, CAST(MAX(CASE WHEN d.user_id = 0 THEN 1 ELSE 0 END) AS INTEGER) AS everyone
FROM recommendation_dismissal d
JOIN person_external_id e ON e.provider = d.provider AND e.external_id = d.external_id
WHERE d.user_id IN (sqlc.arg(user_id), 0) AND d.media_type = sqlc.arg(media_type)
  AND d.external_id IN (SELECT value FROM json_each(sqlc.arg(external_ids)))
GROUP BY e.person_id ORDER BY e.person_id;

-- name: RestoreRecommendation :exec
DELETE FROM recommendation_dismissal WHERE user_id = ? AND provider = ? AND external_id = ? AND kind = ?;

-- name: ListRecommendationDismissals :many
SELECT user_id, media_type, kind, provider, external_id, title, created_at FROM recommendation_dismissal WHERE user_id = ? ORDER BY created_at DESC, external_id;

-- name: RecordRecommendationAutoAdd :exec
INSERT OR IGNORE INTO recommendation_auto_add (category_id, kind, provider, external_id, title, type, rating, votes, work_id, added_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- What the library's own auto-add added; a row's additions, typed "auto:<row>", count against that row's limit.
-- name: CountRecommendationAutoAddsSince :one
SELECT CAST(COUNT(*) AS INTEGER) FROM recommendation_auto_add WHERE category_id = ? AND added_at >= ? AND type NOT LIKE 'auto:%';

-- name: CountRecommendationAutoAddsOfTypeSince :one
SELECT CAST(COUNT(*) AS INTEGER) FROM recommendation_auto_add WHERE category_id = ? AND type = ? AND added_at >= ?;

-- What rows added, newest first, and whether the work is still there.
-- name: ListRecommendationAutoAddsByRow :many
SELECT a.category_id, a.type, a.title, a.work_id, a.added_at,
       CAST(EXISTS (SELECT 1 FROM work w WHERE w.id = a.work_id) AS INTEGER) AS held
FROM recommendation_auto_add a
WHERE a.type LIKE 'auto:%'
ORDER BY a.added_at DESC, a.work_id DESC
LIMIT sqlc.arg(page_size);

-- Everything auto-add ever added to a library: one read decides every candidate of a pass.
-- name: ListRecommendationAutoAddedKeys :many
SELECT kind, provider, external_id FROM recommendation_auto_add WHERE category_id = ?;

-- name: DeleteRecommendationsOfCategory :exec
DELETE FROM recommendation WHERE category_id = ?;

-- name: DeleteRecommendationFeedsOfCategory :exec
DELETE FROM recommendation_feed WHERE category_id = ?;

-- name: DeleteRecommendationAutoAddsOfCategory :exec
DELETE FROM recommendation_auto_add WHERE category_id = ?;

-- A work added by any path leaves the pool at once.
-- name: DeleteRecommendationsByExternalID :exec
DELETE FROM recommendation WHERE provider = ? AND external_id = ?;

-- The work a provider id names and whether any of its items is monitored.
-- name: GetHeldWorkByExternalID :one
SELECT e.work_id, CAST(EXISTS (SELECT 1 FROM desired_item d WHERE d.work_id = e.work_id AND d.monitored = 1) AS INTEGER) AS monitored
FROM work_external_id e WHERE e.provider = ? AND e.external_id = ?;

-- Members of a collection the library already holds one of, not monitored yet, named by the provider that names the collection.
-- name: ListCollectionRecommendationCandidates :many
SELECT c.name AS collection_name, w.id AS work_id, w.canonical_title, CAST(COALESCE(w.year, 0) AS INTEGER) AS year,
       CAST(COALESCE(w.description, '') AS TEXT) AS description,
       CAST(COALESCE(w.original_language, '') AS TEXT) AS original_language, e.provider, e.external_id
FROM collection c
JOIN collection_external_id ce ON ce.collection_id = c.id
JOIN collection_member m ON m.collection_id = c.id
JOIN work w ON w.id = m.work_id AND w.media_type = sqlc.arg(media_type)
JOIN work_external_id e ON e.work_id = w.id AND e.provider = ce.provider
WHERE EXISTS (SELECT 1 FROM collection_member held
              JOIN desired_item d ON d.work_id = held.work_id
              WHERE held.collection_id = c.id AND d.category_id = sqlc.arg(category_id) AND d.state IN ('COMPLETE', 'UPGRADABLE'))
  AND NOT EXISTS (SELECT 1 FROM desired_item d WHERE d.work_id = w.id AND d.monitored = 1)
ORDER BY c.name, m.ord, w.id
LIMIT sqlc.arg(page_size);

-- name: GetRecommendation :one
SELECT id, category_id, kind, provider, external_id, title, subtitle, overview, poster_url, year, released_on, popularity,
       rating, votes, original_language, certification, networks_json, work_id, fetched_at
FROM recommendation WHERE id = ?;

-- The artists with the most works held in a library, which seed the music feeds that follow its taste.
-- name: ListTopHeldArtistsOfCategory :many
SELECT p.name AS name, CAST(COUNT(DISTINCT c.work_id) AS INTEGER) AS works
FROM person p
JOIN credit c ON c.person_id = p.id AND c.role = 'artist' AND c.edition_id = 0 AND c.part_id = 0
JOIN desired_item di ON di.work_id = c.work_id AND di.category_id = sqlc.arg(category_id)
WHERE EXISTS (SELECT 1 FROM work_file wf WHERE wf.work_id = c.work_id)
GROUP BY p.id, p.name
ORDER BY works DESC, p.id
LIMIT sqlc.arg(page_size);

-- The genres of the most works in a library.
-- name: ListTopGenresOfCategory :many
SELECT t.name AS name, CAST(COUNT(DISTINCT di.work_id) AS INTEGER) AS works
FROM tag_assignment a
JOIN tag t ON t.id = a.tag_id AND t.genre_tree <> ''
JOIN desired_item di ON di.work_id = a.subject_id AND di.category_id = sqlc.arg(category_id)
WHERE a.subject_type = 'work'
GROUP BY t.id, t.name
ORDER BY works DESC, t.id
LIMIT sqlc.arg(page_size);

-- The popularity a stored 100 stands for, by source, over a library's lists.
-- name: ListRecommendationFeedScales :many
SELECT source, CAST(MAX(popularity_max) AS REAL) AS scale FROM recommendation_feed WHERE category_id = ? GROUP BY source ORDER BY source;

-- name: ListStaleRecommendationLists :many
SELECT DISTINCT type FROM recommendation_feed
WHERE category_id = ? AND type LIKE CAST(sqlc.arg(prefix) AS TEXT) || '%' AND refreshed_at < sqlc.arg(before)
ORDER BY type LIMIT 200;

-- name: DeleteRecommendationListItems :exec
DELETE FROM recommendation_feed_item
WHERE type = sqlc.arg(type) AND recommendation_id IN (SELECT r.id FROM recommendation r WHERE r.category_id = sqlc.arg(category_id));

-- name: DeleteRecommendationList :exec
DELETE FROM recommendation_feed WHERE category_id = ? AND type = ?;

-- name: DeleteUnlistedRecommendations :exec
DELETE FROM recommendation
WHERE category_id = ? AND NOT EXISTS (SELECT 1 FROM recommendation_feed_item f WHERE f.recommendation_id = recommendation.id);

-- The people a person favourited, and those followed, that TMDB names: the first choices of an own row by person.
-- name: ListFavouredPeople :many
SELECT DISTINCT e.external_id, p.name
FROM person p
JOIN person_external_id e ON e.person_id = p.id AND e.provider = sqlc.arg(provider)
WHERE p.id IN (SELECT f.subject_id FROM favorite f WHERE f.user_id = sqlc.arg(user_id) AND f.subject_type = 'person'
               UNION SELECT s.subject_id FROM subscription s WHERE s.subject_type = 'person')
ORDER BY p.name, e.external_id
LIMIT sqlc.arg(page_size);

-- The latest held titles of a library that a provider names: the first choices of "because you have".
-- name: ListHeldTitlesOfCategory :many
SELECT e.external_id, w.canonical_title, CAST(COALESCE(w.year, 0) AS INTEGER) AS year
FROM work w
JOIN work_external_id e ON e.work_id = w.id AND e.provider = sqlc.arg(provider)
WHERE EXISTS (SELECT 1 FROM desired_item d WHERE d.work_id = w.id AND d.category_id = sqlc.arg(category_id) AND d.state IN ('COMPLETE', 'UPGRADABLE'))
ORDER BY w.id DESC
LIMIT sqlc.arg(page_size);

-- The TV networks of the works a library holds, by the ids a source takes.
-- name: ListHeldNetworksOfCategory :many
SELECT DISTINCT e.external_id, o.name
FROM organisation o
JOIN organisation_external_id e ON e.organisation_id = o.id AND e.provider = sqlc.arg(provider)
JOIN work_organisation wo ON wo.organisation_id = o.id
WHERE o.kind = 'network'
  AND EXISTS (SELECT 1 FROM desired_item d WHERE d.work_id = wo.work_id AND d.category_id = sqlc.arg(category_id))
ORDER BY o.name, e.external_id
LIMIT sqlc.arg(page_size);

-- Season openers of a library's works dated since a day, or announced without a date by a work that aired since another.
-- name: ListSeasonOpenersOfCategory :many
SELECT w.id, w.canonical_title, CAST(COALESCE(w.year, 0) AS INTEGER) AS year, p.media_ref, CAST(COALESCE(p.date, '') AS TEXT) AS date
FROM work_part p
JOIN work w ON w.id = p.work_id
WHERE p.media_ref LIKE CAST(sqlc.arg(openers) AS TEXT)
  AND EXISTS (SELECT 1 FROM desired_item d WHERE d.work_id = p.work_id AND d.category_id = sqlc.arg(category_id))
  AND (COALESCE(p.date, '') >= CAST(sqlc.arg(since) AS TEXT)
       OR (COALESCE(p.date, '') = '' AND EXISTS (SELECT 1 FROM work_part a WHERE a.work_id = p.work_id AND a.sort_key < p.sort_key AND a.date >= CAST(sqlc.arg(active_since) AS TEXT))))
ORDER BY COALESCE(p.date, '') = '' DESC, p.date DESC, p.sort_key DESC, w.id DESC;
