-- name: ListCategorySubtitle :many
SELECT category_id, enabled, languages_json, forced, hearing_impaired, min_score FROM category_subtitle ORDER BY category_id;

-- name: UpsertCategorySubtitle :exec
INSERT INTO category_subtitle (category_id, enabled, languages_json, forced, hearing_impaired, min_score) VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT (category_id) DO UPDATE SET enabled = excluded.enabled, languages_json = excluded.languages_json, forced = excluded.forced,
  hearing_impaired = excluded.hearing_impaired, min_score = excluded.min_score;

-- name: ListSubtitleProviders :many
SELECT provider, enabled, credentials FROM subtitle_provider ORDER BY provider;

-- name: GetSubtitleProvider :one
SELECT provider, enabled, credentials FROM subtitle_provider WHERE provider = ?;

-- name: UpsertSubtitleProvider :exec
INSERT INTO subtitle_provider (provider, enabled, credentials) VALUES (?, ?, ?)
ON CONFLICT (provider) DO UPDATE SET enabled = excluded.enabled, credentials = excluded.credentials;
