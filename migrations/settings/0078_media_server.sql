-- A root folder also keeps a share of its size free, whichever of that and min_free_bytes is larger.
ALTER TABLE root_folder ADD COLUMN min_free_percent INTEGER NOT NULL DEFAULT 5 CHECK (min_free_percent BETWEEN 0 AND 90);
-- What the library holds on the root, measured by the capacity sweep.
ALTER TABLE root_folder ADD COLUMN library_bytes INTEGER NOT NULL DEFAULT 0;

-- The oldest youngest-viewer age an account may see (13 for PG-13); null is no limit.
ALTER TABLE app_user ADD COLUMN max_age INTEGER CHECK (max_age IS NULL OR max_age BETWEEN 0 AND 21);

-- When an API key stops working (unix seconds); null is never.
ALTER TABLE api_key ADD COLUMN expires_at INTEGER;

-- Media server connections (Jellyfin, Navidrome, ...): scan push, local metadata, watch state.
CREATE TABLE media_server (
  id            INTEGER PRIMARY KEY,
  kind          TEXT    NOT NULL,
  name          TEXT    NOT NULL UNIQUE,
  base_url      TEXT    NOT NULL,
  username      TEXT    NOT NULL DEFAULT '',
  credential    BLOB    NOT NULL,
  enabled       INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
  as_metadata   INTEGER NOT NULL DEFAULT 0 CHECK (as_metadata IN (0, 1)),
  push_files    INTEGER NOT NULL DEFAULT 0 CHECK (push_files IN (0, 1)),
  announce      INTEGER NOT NULL DEFAULT 0 CHECK (announce IN (0, 1)),
  sync_playback INTEGER NOT NULL DEFAULT 0 CHECK (sync_playback IN (0, 1)),
  created_at    INTEGER NOT NULL,
  updated_at    INTEGER NOT NULL,
  last_ok_at    INTEGER,
  last_error    TEXT    NOT NULL DEFAULT ''
);

CREATE TABLE media_server_library (
  server_id         INTEGER NOT NULL REFERENCES media_server(id) ON DELETE CASCADE,
  category_id       INTEGER NOT NULL REFERENCES category(id) ON DELETE CASCADE,
  server_library_id TEXT    NOT NULL,
  server_library    TEXT    NOT NULL DEFAULT '',
  PRIMARY KEY (server_id, category_id, server_library_id)
) WITHOUT ROWID;

CREATE INDEX media_server_library_category ON media_server_library(category_id);

CREATE TABLE media_server_path (
  server_id     INTEGER NOT NULL REFERENCES media_server(id) ON DELETE CASCADE,
  solarr_prefix TEXT    NOT NULL,
  server_prefix TEXT    NOT NULL,
  PRIMARY KEY (server_id, solarr_prefix)
) WITHOUT ROWID;

CREATE TABLE media_server_user (
  server_id      INTEGER NOT NULL REFERENCES media_server(id) ON DELETE CASCADE,
  server_user_id TEXT    NOT NULL,
  name           TEXT    NOT NULL,
  user_id        INTEGER REFERENCES app_user(id) ON DELETE SET NULL,
  counted        INTEGER NOT NULL DEFAULT 1 CHECK (counted IN (0, 1)),
  PRIMARY KEY (server_id, server_user_id)
) WITHOUT ROWID;

CREATE INDEX media_server_user_user ON media_server_user(user_id);

-- A comic target's aim: the median page edges (long and short, pixels) and the page image format and quality.
ALTER TABLE quality_target ADD COLUMN page_long INTEGER;
ALTER TABLE quality_target ADD COLUMN page_short INTEGER;
ALTER TABLE quality_target ADD COLUMN image_format TEXT NOT NULL DEFAULT '';
ALTER TABLE quality_target ADD COLUMN image_quality INTEGER;

INSERT INTO quality_target (id, name, media_type, container, tolerance_pct, label, description, builtin, page_long, page_short) VALUES (59, 'CBZ, any page size', 'book', 'cbz', 0, '', 'A CBZ archive of any page size.', 1, NULL, NULL);
INSERT INTO quality_target (id, name, media_type, container, tolerance_pct, label, description, builtin, page_long, page_short) VALUES (60, 'CBZ, SD (1968 x 1280)', 'book', 'cbz', 0, '', 'Smaller pages: a CBZ at least 1968 x 1280 pixels a page.', 1, 1968, 1280);
INSERT INTO quality_target (id, name, media_type, container, tolerance_pct, label, description, builtin, page_long, page_short) VALUES (61, 'CBZ, HD (3056 x 1988)', 'book', 'cbz', 0, 'Comic default', 'The default: a CBZ at least 3056 x 1988 pixels a page, as digital releases are.', 1, 3056, 1988);
INSERT INTO quality_target (id, name, media_type, container, tolerance_pct, label, description, builtin, page_long, page_short) VALUES (62, 'CBZ, manga HD (2400 x 1600)', 'book', 'cbz', 0, 'Manga default', 'Manga volumes as scanned: a CBZ at least 2400 x 1600 pixels a page.', 1, 2400, 1600);

INSERT INTO quality_profile (id, name, rules_json, upgrade_json, suggested_rank, media_type) VALUES (23, 'CBZ preferred', '{"quality_profile":"CBZ preferred","compare":["extension","source","score"],"tiers":{"extension":[["cbz"],["cb7"],["cbr"],["cbt"],["epub"],["pdf"]],"source":[["digital"],["webrip"],["hybrid","c2c"],["scan"]]}}', '{"min_delta":15,"min_file_age":"24h","max_per_window":3,"window":"168h"}', 1, 'comic');
INSERT INTO quality_profile (id, name, rules_json, upgrade_json, suggested_rank, media_type) VALUES (24, 'Any comic', '{"quality_profile":"Any comic","compare":["extension","score"],"tiers":{"extension":[["cbz"],["cb7"],["cbr"],["cbt"],["epub"],["pdf"]]}}', '{"min_delta":15,"min_file_age":"24h","max_per_window":3,"window":"168h"}', 2, 'comic');
INSERT INTO quality_profile (id, name, rules_json, upgrade_json, suggested_rank, media_type) VALUES (25, 'High resolution', '{"quality_profile":"High resolution","compare":["source","extension","score"],"tiers":{"source":[["digital"],["webrip"],["hybrid","c2c"],["scan"]],"extension":[["cbz"],["cb7"],["cbr"],["cbt"],["epub"],["pdf"]]}}', '{"min_delta":15,"min_file_age":"24h","max_per_window":3,"window":"168h"}', 3, 'comic');

-- Library settings a media type declares of its own (comics: date type, what a collected edition satisfies, reader files), as a JSON object.
ALTER TABLE category_file_management ADD COLUMN module_options TEXT NOT NULL DEFAULT '{}';

-- What a person set about a provider definition file (metadata, indexer, download, webhook); the file itself is the default.
CREATE TABLE provider_definition_state (
  kind           TEXT    NOT NULL,
  key            TEXT    NOT NULL,
  enabled        INTEGER CHECK (enabled IN (0, 1)),
  approved_hash  TEXT    NOT NULL DEFAULT '',
  approved_hosts TEXT    NOT NULL DEFAULT '[]',
  settings       BLOB,
  updated_at     INTEGER NOT NULL,
  PRIMARY KEY (kind, key)
) WITHOUT ROWID;

-- Outgoing webhooks: the address and the secret are sealed, since a chat or push address is itself the credential.
CREATE TABLE webhook (
  id            INTEGER PRIMARY KEY,
  name          TEXT    NOT NULL,
  enabled       INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
  preset        TEXT    NOT NULL,
  url           BLOB    NOT NULL,
  secret        BLOB,
  events        TEXT    NOT NULL DEFAULT '[]',
  category_ids  TEXT    NOT NULL DEFAULT '[]',
  include_paths INTEGER NOT NULL DEFAULT 0 CHECK (include_paths IN (0, 1)),
  include_adult INTEGER NOT NULL DEFAULT 0 CHECK (include_adult IN (0, 1)),
  last_status   INTEGER,
  last_error    TEXT    NOT NULL DEFAULT '',
  last_at       INTEGER,
  created_at    INTEGER NOT NULL
);

-- Incoming webhooks: only the SHA-256 of the token is kept, so the token is shown once. media_server_id has no foreign key (a connection delete is refused elsewhere).
CREATE TABLE webhook_inbound (
  id              INTEGER PRIMARY KEY,
  name            TEXT    NOT NULL,
  enabled         INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
  token_hash      TEXT    NOT NULL,
  actions         TEXT    NOT NULL DEFAULT '[]',
  category_ids    TEXT    NOT NULL DEFAULT '[]',
  media_server_id INTEGER NOT NULL DEFAULT 0,
  last_used_at    INTEGER,
  created_at      INTEGER NOT NULL
);

-- Mylar3 and Kapowarr join the apps an arr_instance can name; a CHECK cannot be altered, so the table is rebuilt as it was.
CREATE TABLE arr_instance_rebuilt (
  id               INTEGER PRIMARY KEY AUTOINCREMENT,
  app              TEXT    NOT NULL CHECK (app IN ('lidarr', 'sonarr', 'radarr', 'readarr', 'whisparr', 'prowlarr', 'mylar3', 'kapowarr')),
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

-- Discover (recommendations): one row per library that has ever been configured; a missing row is the defaults with Discover off.
CREATE TABLE category_discover (
  category_id        INTEGER PRIMARY KEY REFERENCES category(id) ON DELETE CASCADE,
  enabled            INTEGER NOT NULL DEFAULT 0 CHECK (enabled IN (0, 1)),
  total_amount       INTEGER NOT NULL DEFAULT 60 CHECK (total_amount BETWEEN 1 AND 500),
  classic_age_years  INTEGER NOT NULL DEFAULT 25 CHECK (classic_age_years BETWEEN 1 AND 150),
  min_rating         REAL    NOT NULL DEFAULT 7.0 CHECK (min_rating BETWEEN 0 AND 10),
  min_votes          INTEGER NOT NULL DEFAULT 1000 CHECK (min_votes >= 0),
  auto_add_per_day   INTEGER NOT NULL DEFAULT 5 CHECK (auto_add_per_day BETWEEN 0 AND 100),
  auto_add           INTEGER NOT NULL DEFAULT 0 CHECK (auto_add IN (0, 1)),
  auto_add_search    INTEGER NOT NULL DEFAULT 0 CHECK (auto_add_search IN (0, 1)),
  original_languages TEXT    NOT NULL DEFAULT '',
  languages_set      INTEGER NOT NULL DEFAULT 0 CHECK (languages_set IN (0, 1)),
  exclude_genres     TEXT    NOT NULL DEFAULT '',
  exclude_networks   TEXT    NOT NULL DEFAULT '',
  disabled_kinds     TEXT    NOT NULL DEFAULT ''
);

CREATE TABLE category_discover_type (
  category_id INTEGER NOT NULL REFERENCES category(id) ON DELETE CASCADE,
  type        TEXT    NOT NULL CHECK (type IN ('highest_rated', 'trending', 'upcoming', 'classics', 'collections')),
  enabled     INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
  amount      INTEGER NOT NULL DEFAULT 20 CHECK (amount BETWEEN 1 AND 200),
  PRIMARY KEY (category_id, type)
) WITHOUT ROWID;

-- Discover took over the TMDB chart import lists: a library that had one gets Discover on with trending auto-adding when the list
-- was enabled (popular becomes trending too), then the lists and the unused discovery jobs go. One way.
INSERT INTO category_discover (category_id, enabled, auto_add, auto_add_search)
SELECT category_id, 1, MAX(enabled), MAX(search_on_add) FROM import_list WHERE type IN ('tmdb_trending_tv', 'tmdb_popular_tv') GROUP BY category_id;
INSERT INTO category_discover_type (category_id, type, enabled, amount)
SELECT category_id, 'trending', 1, 20 FROM import_list WHERE type IN ('tmdb_trending_tv', 'tmdb_popular_tv') GROUP BY category_id;
INSERT OR REPLACE INTO instance_setting (key, value_json, updated_at)
SELECT 'discover.enabled', 'true', CAST(strftime('%s', 'now') AS INTEGER) WHERE EXISTS (SELECT 1 FROM import_list WHERE type IN ('tmdb_trending_tv', 'tmdb_popular_tv'));
DELETE FROM import_list WHERE type IN ('tmdb_trending_tv', 'tmdb_popular_tv');
DROP INDEX discovery_job_enabled;
DROP TABLE discovery_job;

-- Transcoding: one setup document per target quality, and per library the switch, priority and order.
CREATE TABLE transcode_setup (
  target_id  INTEGER PRIMARY KEY REFERENCES quality_target(id) ON DELETE CASCADE,
  -- Bumped on every save; an item remembers the revision it was judged and failed under.
  revision   INTEGER NOT NULL DEFAULT 1,
  -- The versioned document settings.TranscodeSetup; validated in Go, unknown fields refused.
  setup_json TEXT    NOT NULL,
  updated_at INTEGER NOT NULL
);

CREATE TABLE category_transcode (
  category_id INTEGER PRIMARY KEY REFERENCES category(id) ON DELETE CASCADE,
  enabled     INTEGER NOT NULL DEFAULT 0 CHECK (enabled IN (0, 1)),
  -- Higher runs first; equal priorities take turns.
  priority    INTEGER NOT NULL DEFAULT 0 CHECK (priority BETWEEN -100 AND 100),
  list_order  TEXT    NOT NULL DEFAULT 'most_over_target'
              CHECK (list_order IN ('alphabetical', 'largest', 'smallest', 'oldest', 'newest', 'found', 'most_over_target', 'least_under_target'))
);

-- Quality profiles: a 1080p profile ranks a 2160p release above a 720p one (the resolution gate's range follows the tier order, so
-- the range widens with it); music ranks AAC above Vorbis. Matched on the shipped text, so an edited profile stays as it was.
UPDATE quality_profile SET rules_json = REPLACE(rules_json,
  '"resolution":[["1080p","1080i"],["720p"],["576p","480p","360p"],["2160p"]]', '"resolution":[["1080p","1080i"],["2160p"],["720p"],["576p","480p","360p"]]')
WHERE id IN (4, 5, 7, 8, 11, 13, 21);
UPDATE quality_profile SET rules_json = REPLACE(rules_json,
  '"audio_codec":[["flac","alac"],["ogg","opus"],["aac"],["mp3"]]', '"audio_codec":[["flac","alac"],["opus"],["aac"],["ogg"],["mp3"]]')
WHERE id = 1;
UPDATE quality_profile SET rules_json = REPLACE(rules_json,
  '"audio_codec":[["mp3","aac","ogg","opus"],["flac","alac"]]', '"audio_codec":[["mp3","aac","opus"],["ogg"],["flac","alac"]]')
WHERE id = 2;

-- Quality targets: a release above the target beats one below it, and one below the target loses to everything at or above.
UPDATE quality_target SET prefer_over = 1, ignore_below = 1 WHERE builtin = 1;

-- Content profiles for the book family: the recommended target is the shipped target each one points at.
INSERT INTO target_profile (id, name, media_types, description, resolution, video_codec, frame_rate, max_frame_rate, crf, encoder_preset, encoder_tune, deinterlace, audio_codec, audio_channels, audio_bitrate_kbps, sample_rate_hz, bit_depth, bitrate_kbps, recommended_target, builtin) VALUES
  (13, 'Ebook EPUB', 'book', 'Novels and non-fiction: reflowable EPUB without DRM and with the cover embedded.', '', '', NULL, NULL, NULL, '', '', 0, '', '', NULL, NULL, NULL, NULL, 'EPUB, DRM-free, reflowable, embedded cover', 1),
  (14, 'Comic CBZ', 'book', 'Western comics: a CBZ archive with pages at digital-release size.', '', '', NULL, NULL, NULL, '', '', 0, '', '', NULL, NULL, NULL, NULL, 'CBZ, HD (3056 x 1988)', 1),
  (15, 'Manga CBZ', 'book', 'Manga volumes: a CBZ archive with pages at scanned-volume size.', '', '', NULL, NULL, NULL, '', '', 0, '', '', NULL, NULL, NULL, NULL, 'CBZ, manga HD (2400 x 1600)', 1);

-- A music library's own choice on video works (wanted, searched, grabbed); a library without a row follows its kind.
CREATE TABLE category_music_videos (
  category_id INTEGER PRIMARY KEY REFERENCES category(id) ON DELETE CASCADE,
  enabled     INTEGER NOT NULL
);

-- A library's own hunting choices; a library without a row takes the defaults.
CREATE TABLE category_hunt (
  category_id           INTEGER PRIMARY KEY REFERENCES category(id) ON DELETE CASCADE,
  -- Off, the automatic search leaves the library alone (its share stays as it was set).
  enabled               INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
  -- Whether missing items released before the freshness window are searched; NULL follows the general switch.
  hunt_old_missing      INTEGER CHECK (hunt_old_missing IN (0, 1)),
  -- Files below the library's target are upgrade-wanted and nothing else is; off, the cutoff decides.
  upgrades_below_target INTEGER NOT NULL DEFAULT 1 CHECK (upgrades_below_target IN (0, 1))
);

-- A library's part of the automatic search budget is search_share (a weight against the other libraries'); inside it the
-- budget splits over new releases, gaps and upgrades by the library's own split, or by the general one while search_split_default is on.
ALTER TABLE category ADD COLUMN search_split_new INTEGER NOT NULL DEFAULT 2 CHECK (search_split_new BETWEEN 0 AND 100);
ALTER TABLE category ADD COLUMN search_split_gap INTEGER NOT NULL DEFAULT 2 CHECK (search_split_gap BETWEEN 0 AND 100);
ALTER TABLE category ADD COLUMN search_split_upgrade INTEGER NOT NULL DEFAULT 1 CHECK (search_split_upgrade BETWEEN 0 AND 100);
ALTER TABLE category ADD COLUMN search_split_default INTEGER NOT NULL DEFAULT 1 CHECK (search_split_default IN (0, 1));

-- migrate:disable-foreign-keys
-- A library's id is never given to a later one (its rows in library.db are ended with it, but an old reference must never meet a new library): AUTOINCREMENT, by rebuilding the table as it is.
CREATE TABLE category_rebuilt (
  id            INTEGER PRIMARY KEY AUTOINCREMENT,
  media_type    TEXT    NOT NULL,
  name          TEXT    NOT NULL,
  priority_rank INTEGER NOT NULL DEFAULT 100,
  quality_profile_id INTEGER REFERENCES quality_profile(id),
  language_profile_id INTEGER REFERENCES language_profile(id),
  monitor_discovered TEXT NOT NULL DEFAULT 'monitored'
  CHECK (monitor_discovered IN ('monitored', 'unmonitored', 'none')),
  naming_profile_id INTEGER REFERENCES naming_profile(id),
  monitor_release_types TEXT NOT NULL
  DEFAULT '["Album","EP","Single"]',
  quality_cutoff_profile_id INTEGER REFERENCES quality_profile(id),
  quality_upgrades INTEGER NOT NULL DEFAULT 1 CHECK (quality_upgrades IN (0, 1)),
  preferred_protocol TEXT NOT NULL DEFAULT '' CHECK (preferred_protocol IN ('', 'usenet', 'torrent')),
  protocol_delay_minutes INTEGER NOT NULL DEFAULT 0 CHECK (protocol_delay_minutes >= 0),
  tv_monitor TEXT NOT NULL DEFAULT 'existing' CHECK (tv_monitor IN ('existing', 'all', 'none')),
  kind TEXT NOT NULL DEFAULT '',
  search_share INTEGER NOT NULL DEFAULT 1 CHECK (search_share BETWEEN 0 AND 100),
  max_age INTEGER,
  allow_unrated INTEGER NOT NULL DEFAULT 0 CHECK (allow_unrated IN (0, 1)),
  library_id INTEGER REFERENCES category(id),
  rules_json TEXT,
  search_split_new INTEGER NOT NULL DEFAULT 2 CHECK (search_split_new BETWEEN 0 AND 100),
  search_split_gap INTEGER NOT NULL DEFAULT 2 CHECK (search_split_gap BETWEEN 0 AND 100),
  search_split_upgrade INTEGER NOT NULL DEFAULT 1 CHECK (search_split_upgrade BETWEEN 0 AND 100),
  search_split_default INTEGER NOT NULL DEFAULT 1 CHECK (search_split_default IN (0, 1)),
  UNIQUE (media_type, name)
);
INSERT INTO category_rebuilt (id, media_type, name, priority_rank, quality_profile_id, language_profile_id, monitor_discovered, naming_profile_id,
  monitor_release_types, quality_cutoff_profile_id, quality_upgrades, preferred_protocol, protocol_delay_minutes, tv_monitor, kind, search_share,
  max_age, allow_unrated, library_id, rules_json, search_split_new, search_split_gap, search_split_upgrade, search_split_default)
SELECT id, media_type, name, priority_rank, quality_profile_id, language_profile_id, monitor_discovered, naming_profile_id,
  monitor_release_types, quality_cutoff_profile_id, quality_upgrades, preferred_protocol, protocol_delay_minutes, tv_monitor, kind, search_share,
  max_age, allow_unrated, library_id, rules_json, search_split_new, search_split_gap, search_split_upgrade, search_split_default FROM category;
DROP TABLE category;
ALTER TABLE category_rebuilt RENAME TO category;
