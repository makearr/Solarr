-- Whether the library keeps this picture address anywhere: an artwork source, a collection or recommendation poster, or inside
-- the JSON a work or person carries its pictures in. The needles are the address as JSON quotes it, with and without &.
-- name: PictureAddressHeld :one
SELECT CAST(
  EXISTS(SELECT 1 FROM artwork WHERE source_url = sqlc.arg(address))
  OR EXISTS(SELECT 1 FROM collection WHERE poster_url = sqlc.arg(address))
  OR EXISTS(SELECT 1 FROM recommendation WHERE poster_url = sqlc.arg(address))
  OR EXISTS(SELECT 1 FROM work_field WHERE field IN ('images', 'season_images', 'episode_images', 'cast')
            AND (instr(value, sqlc.arg(quoted)) > 0 OR instr(value, sqlc.arg(quoted_escaped)) > 0))
  OR EXISTS(SELECT 1 FROM person WHERE fields_json IS NOT NULL
            AND (instr(fields_json, sqlc.arg(quoted)) > 0 OR instr(fields_json, sqlc.arg(quoted_escaped)) > 0))
AS INTEGER) AS held;
