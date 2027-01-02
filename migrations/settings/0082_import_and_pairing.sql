-- Import folders: Best match instead of one library, its own answer to adding unknown items (NULL follows the setting)
-- and what an item it adds is monitored for.
ALTER TABLE download_folder ADD COLUMN best_match INTEGER NOT NULL DEFAULT 0 CHECK (best_match IN (0, 1));
ALTER TABLE download_folder ADD COLUMN add_unknown INTEGER CHECK (add_unknown IN (0, 1));
ALTER TABLE download_folder ADD COLUMN monitor TEXT NOT NULL DEFAULT 'none' CHECK (monitor IN ('none', 'all', 'future', 'library'));

-- A name given to a pairing here; empty shows the name the other instance reports.
ALTER TABLE peer ADD COLUMN local_name TEXT NOT NULL DEFAULT '';

-- Per linked library: send new files to the other side, take what it sends at once, and keep removals made here to itself.
ALTER TABLE peer_library ADD COLUMN send_new INTEGER NOT NULL DEFAULT 0 CHECK (send_new IN (0, 1));
ALTER TABLE peer_library ADD COLUMN accept_new INTEGER NOT NULL DEFAULT 0 CHECK (accept_new IN (0, 1));
ALTER TABLE peer_library ADD COLUMN keep_removals INTEGER NOT NULL DEFAULT 0 CHECK (keep_removals IN (0, 1));

-- Where the exchange of cached metadata answers with a paired instance has come to.
ALTER TABLE peer ADD COLUMN answers_cursor TEXT NOT NULL DEFAULT '';

-- Whether this instance works for the paired one as a worker node.
ALTER TABLE peer ADD COLUMN work_for INTEGER NOT NULL DEFAULT 0 CHECK (work_for IN (0, 1));

-- Whether accounts are taken over with the paired instance; both sides have to say so.
ALTER TABLE peer ADD COLUMN sync_users INTEGER NOT NULL DEFAULT 0 CHECK (sync_users IN (0, 1));

-- What the last user sync saw of one account, so only a change on the other side since then is applied.
CREATE TABLE peer_account (
  peer_id      INTEGER NOT NULL REFERENCES peer(id) ON DELETE CASCADE,
  peer_user_id INTEGER NOT NULL,
  -- NULL once the account was deleted here: it is not made again.
  user_id      INTEGER REFERENCES app_user(id) ON DELETE SET NULL,
  created      INTEGER NOT NULL CHECK (created IN (0, 1)),
  their_hash   TEXT    NOT NULL,
  their_role   TEXT    NOT NULL,
  their_access TEXT    NOT NULL,
  our_hash     TEXT    NOT NULL,
  our_role     TEXT    NOT NULL,
  our_access   TEXT    NOT NULL,
  -- A higher role the other side has, waiting for an administrator here.
  offered_role TEXT    NOT NULL DEFAULT '' CHECK (offered_role IN ('', 'admin', 'user')),
  PRIMARY KEY (peer_id, peer_user_id)
) WITHOUT ROWID;
CREATE INDEX peer_account_by_user ON peer_account(user_id) WHERE user_id IS NOT NULL;

-- Cold storage per linked library: keep only the hot set here, the other side holds everything.
ALTER TABLE peer_library ADD COLUMN cold INTEGER NOT NULL DEFAULT 0 CHECK (cold IN (0, 1));
ALTER TABLE peer_library ADD COLUMN cold_next INTEGER NOT NULL DEFAULT 5 CHECK (cold_next >= 0);
ALTER TABLE peer_library ADD COLUMN cold_new_days INTEGER NOT NULL DEFAULT 30 CHECK (cold_new_days >= 0);
ALTER TABLE peer_library ADD COLUMN cold_watched_days INTEGER NOT NULL DEFAULT 7 CHECK (cold_watched_days >= 0);
ALTER TABLE peer_library ADD COLUMN cold_limit_gb INTEGER NOT NULL DEFAULT 0 CHECK (cold_limit_gb >= 0);

-- Chaptarr and Comicarr join the apps an arr_instance can name; a CHECK cannot be altered, so the table is rebuilt as it was.
CREATE TABLE arr_instance_rebuilt (
  id               INTEGER PRIMARY KEY AUTOINCREMENT,
  app              TEXT    NOT NULL CHECK (app IN ('lidarr', 'sonarr', 'radarr', 'readarr', 'chaptarr', 'whisparr', 'prowlarr', 'mylar3', 'kapowarr', 'comicarr')),
  name             TEXT    NOT NULL,
  base_url         TEXT    NOT NULL,
  api_key          BLOB    NOT NULL,
  category_id      INTEGER REFERENCES category(id),
  enabled          INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
  created_at       INTEGER NOT NULL,
  updated_at       INTEGER NOT NULL,
  last_synced_at   INTEGER,
  last_sync_error  TEXT,
  push_monitoring INTEGER NOT NULL DEFAULT 0 CHECK (push_monitoring IN (0, 1)),
  last_pushed_at INTEGER,
  sync_json TEXT,
  UNIQUE (app, name)
);
INSERT INTO arr_instance_rebuilt (id, app, name, base_url, api_key, category_id, enabled, created_at, updated_at, last_synced_at, last_sync_error, push_monitoring, last_pushed_at, sync_json)
SELECT id, app, name, base_url, api_key, category_id, enabled, created_at, updated_at, last_synced_at, last_sync_error, push_monitoring, last_pushed_at, sync_json FROM arr_instance;
DROP TABLE arr_instance;
ALTER TABLE arr_instance_rebuilt RENAME TO arr_instance;

-- What the last send of monitoring back did, as JSON; empty until one has run.
ALTER TABLE arr_instance ADD COLUMN last_push_json TEXT NOT NULL DEFAULT '';

-- Folders found by their content alone may be copies, so what was found is checked again with a proof.
ALTER TABLE peer_path ADD COLUMN confirmed INTEGER NOT NULL DEFAULT 0;
UPDATE peer_path SET state = 'unknown', local_path = NULL WHERE source = 'auto' AND state = 'shared';
UPDATE node_path SET verified = 0;
UPDATE node_path SET writable = 0 WHERE source = 'auto';

-- A list of names: other names a title goes by (rows in library.db), or names a release may not carry (block_entry).
CREATE TABLE name_list (
  id            INTEGER PRIMARY KEY,
  name          TEXT    NOT NULL,
  purpose       TEXT    NOT NULL CHECK (purpose IN ('alias', 'block')),
  kind          TEXT    NOT NULL CHECK (kind IN ('url', 'file', 'anidb', 'imdb', 'default', 'own')),
  location      TEXT    NOT NULL DEFAULT '',
  format        TEXT    NOT NULL DEFAULT 'json' CHECK (format IN ('json', 'csv')),
  category_id   INTEGER NOT NULL DEFAULT 0,
  enabled       INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
  refresh_hours INTEGER NOT NULL DEFAULT 168,
  etag          TEXT    NOT NULL DEFAULT '',
  checked_at    INTEGER NOT NULL DEFAULT 0,
  loaded_at     INTEGER NOT NULL DEFAULT 0,
  entries       INTEGER NOT NULL DEFAULT 0,
  report_json   TEXT    NOT NULL DEFAULT ''
);
-- The lists shipped with Solarr, read from the binary, and the entries typed here; they can be turned off, not removed.
INSERT INTO name_list (name, purpose, kind, format, refresh_hours)
VALUES ('Solarr', 'alias', 'default', 'csv', 24), ('Own entries', 'alias', 'own', 'csv', 24),
       ('Solarr', 'block', 'default', 'csv', 24), ('Own entries', 'block', 'own', 'csv', 24);
-- The shipped block list's release groups apart and off: on, they refuse much of what people download today.
INSERT INTO name_list (name, purpose, kind, location, format, enabled, refresh_hours)
VALUES ('Solarr: low-quality groups', 'block', 'default', 'groups', 'csv', 0, 24);

-- One entry of a block list; media_type '' is every type, allow switches the entry off in the other lists.
CREATE TABLE block_entry (
  id         INTEGER PRIMARY KEY,
  list_id    INTEGER NOT NULL REFERENCES name_list(id) ON DELETE CASCADE,
  media_type TEXT    NOT NULL DEFAULT '',
  match_kind TEXT    NOT NULL CHECK (match_kind IN ('source', 'word', 'group', 'pattern')),
  value      TEXT    NOT NULL,
  value_key  TEXT    NOT NULL,
  name       TEXT    NOT NULL DEFAULT '',
  category   TEXT    NOT NULL CHECK (category IN ('source', 'fake', 'group', 'version', 'junk')),
  note       TEXT    NOT NULL DEFAULT '',
  origin     TEXT    NOT NULL DEFAULT '',
  licence    TEXT    NOT NULL DEFAULT '',
  allow      INTEGER NOT NULL DEFAULT 0 CHECK (allow IN (0, 1))
);
CREATE INDEX block_entry_list ON block_entry(list_id);
CREATE INDEX block_entry_value ON block_entry(value_key, id);

-- Which subtitle files a profile keeps: forced ones, and what to do with those for the hearing impaired.
ALTER TABLE quality_profile ADD COLUMN subtitle_forced TEXT NOT NULL DEFAULT 'keep' CHECK (subtitle_forced IN ('keep', 'keep_search', 'drop'));
ALTER TABLE quality_profile ADD COLUMN subtitle_hearing_impaired TEXT NOT NULL DEFAULT 'fallback' CHECK (subtitle_hearing_impaired IN ('keep', 'drop', 'prefer', 'fallback'));

ALTER TABLE quality_target ADD COLUMN subtitle_forced TEXT NOT NULL DEFAULT 'keep' CHECK (subtitle_forced IN ('keep', 'keep_search', 'drop'));
ALTER TABLE quality_target ADD COLUMN subtitle_hearing_impaired TEXT NOT NULL DEFAULT 'fallback' CHECK (subtitle_hearing_impaired IN ('keep', 'drop', 'prefer', 'fallback'));

-- The libraries' old rules move to what each is judged by: its quality profiles (its own, else its type's), else its target
-- when it has one, else the default profile.
CREATE TABLE subtitle_move (category_id INTEGER NOT NULL, on_target INTEGER NOT NULL, ref INTEGER NOT NULL);
INSERT INTO subtitle_move
SELECT l.category_id, 0, p.value FROM library_setting l, json_each(l.value_json) p WHERE l.key = 'quality.profiles';
INSERT INTO subtitle_move
SELECT c.id, 0, p.value FROM category c, instance_setting i, json_each(i.value_json, '$.' || c.media_type || '.quality_profile_ids') p
WHERE i.key = 'library.type_defaults'
  AND NOT EXISTS (SELECT 1 FROM library_setting l WHERE l.category_id = c.id AND l.key = 'quality.profiles');
INSERT INTO subtitle_move
SELECT c.id, 1, COALESCE(t.target_id, json_extract(i.value_json, '$.' || c.media_type || '.target_id'))
FROM category c
LEFT JOIN category_target t ON t.category_id = c.id
LEFT JOIN instance_setting i ON i.key = 'library.type_defaults'
  AND NOT EXISTS (SELECT 1 FROM category_target_auto a WHERE a.category_id = c.id)
WHERE c.id NOT IN (SELECT category_id FROM subtitle_move)
  AND COALESCE(t.target_id, json_extract(i.value_json, '$.' || c.media_type || '.target_id')) IS NOT NULL;
INSERT INTO subtitle_move
SELECT c.id, 0, q.id FROM category c JOIN quality_profile q ON q.media_type = c.media_type AND q.name IN ('Any', 'Movie Any')
WHERE c.id NOT IN (SELECT category_id FROM subtitle_move);

-- Libraries that share a profile or a target and disagree leave the default. Forced "also" meant search for them too.
UPDATE quality_profile SET subtitle_forced = (
  SELECT CASE WHEN COUNT(DISTINCT s.forced) = 1 AND MIN(s.forced) = 'also' THEN 'keep_search' ELSE 'keep' END
  FROM subtitle_move m JOIN category_subtitle s ON s.category_id = m.category_id WHERE m.on_target = 0 AND m.ref = quality_profile.id
), subtitle_hearing_impaired = (
  SELECT CASE WHEN COUNT(DISTINCT s.hearing_impaired) = 1
              THEN CASE MIN(s.hearing_impaired) WHEN 'ignore' THEN 'drop' WHEN 'only' THEN 'prefer' ELSE 'fallback' END
              ELSE 'fallback' END
  FROM subtitle_move m JOIN category_subtitle s ON s.category_id = m.category_id WHERE m.on_target = 0 AND m.ref = quality_profile.id
);
UPDATE quality_target SET subtitle_forced = (
  SELECT CASE WHEN COUNT(DISTINCT s.forced) = 1 AND MIN(s.forced) = 'also' THEN 'keep_search' ELSE 'keep' END
  FROM subtitle_move m JOIN category_subtitle s ON s.category_id = m.category_id WHERE m.on_target = 1 AND m.ref = quality_target.id
), subtitle_hearing_impaired = (
  SELECT CASE WHEN COUNT(DISTINCT s.hearing_impaired) = 1
              THEN CASE MIN(s.hearing_impaired) WHEN 'ignore' THEN 'drop' WHEN 'only' THEN 'prefer' ELSE 'fallback' END
              ELSE 'fallback' END
  FROM subtitle_move m JOIN category_subtitle s ON s.category_id = m.category_id WHERE m.on_target = 1 AND m.ref = quality_target.id
);
DROP TABLE subtitle_move;
ALTER TABLE category_subtitle DROP COLUMN forced;
ALTER TABLE category_subtitle DROP COLUMN hearing_impaired;

-- Own Discover rows that add their new matches to their library by themselves.
CREATE TABLE discover_auto_row (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  category_id INTEGER NOT NULL REFERENCES category(id) ON DELETE CASCADE,
  name        TEXT    NOT NULL,
  -- The own row of the Discover page it was made from.
  row_key     TEXT    NOT NULL DEFAULT '',
  filter_json TEXT    NOT NULL,
  per_day     INTEGER NOT NULL CHECK (per_day BETWEEN 1 AND 100),
  min_rating  REAL    NOT NULL DEFAULT 0 CHECK (min_rating BETWEEN 0 AND 10),
  search      INTEGER NOT NULL DEFAULT 0 CHECK (search IN (0, 1))
);
CREATE INDEX discover_auto_row_category ON discover_auto_row(category_id);

-- Whether performers, studios and person lists are kept in step, and since when: older follows are never sent.
ALTER TABLE arr_instance ADD COLUMN sync_people INTEGER NOT NULL DEFAULT 1 CHECK (sync_people IN (0, 1));
ALTER TABLE arr_instance ADD COLUMN people_synced_at INTEGER NOT NULL DEFAULT 0;
