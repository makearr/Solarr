-- What each library wants for subtitles (F28): off by default, languages in order of preference.
CREATE TABLE category_subtitle (
  category_id      INTEGER PRIMARY KEY REFERENCES category(id) ON DELETE CASCADE,
  enabled          INTEGER NOT NULL DEFAULT 0 CHECK (enabled IN (0, 1)),
  languages_json   TEXT    NOT NULL DEFAULT '[]',
  forced           TEXT    NOT NULL DEFAULT 'ignore' CHECK (forced IN ('ignore', 'also')),
  hearing_impaired TEXT    NOT NULL DEFAULT 'any' CHECK (hearing_impaired IN ('ignore', 'only', 'any')),
  min_score        INTEGER NOT NULL DEFAULT 60 CHECK (min_score BETWEEN 0 AND 100)
);

-- A subtitle provider the owner switched on; credentials is one sealed secret (secrets.Cipher), absent for a provider without an account.
CREATE TABLE subtitle_provider (
  provider    TEXT    PRIMARY KEY,
  enabled     INTEGER NOT NULL DEFAULT 0 CHECK (enabled IN (0, 1)),
  credentials BLOB
);

-- One library's value for a key the registry defines (plan/09 section 13); a key without a row holds its default.
CREATE TABLE library_setting (
  category_id INTEGER NOT NULL REFERENCES category(id) ON DELETE CASCADE,
  key         TEXT    NOT NULL,
  value_json  TEXT    NOT NULL,
  PRIMARY KEY (category_id, key)
) WITHOUT ROWID;

-- The delay profile and the upgrades switch move here; the category columns stay, unread.
INSERT INTO library_setting (category_id, key, value_json)
SELECT id, 'acquisition.preferred_protocol', json_quote(preferred_protocol) FROM category WHERE preferred_protocol <> '';
INSERT INTO library_setting (category_id, key, value_json)
SELECT id, 'acquisition.protocol_delay_minutes', CAST(protocol_delay_minutes AS TEXT) FROM category WHERE protocol_delay_minutes <> 0;
INSERT INTO library_setting (category_id, key, value_json)
SELECT id, 'acquisition.quality_upgrades', 'false' FROM category WHERE quality_upgrades = 0;
INSERT INTO library_setting (category_id, key, value_json)
SELECT id, 'monitoring.monitor_discovered', json_quote(monitor_discovered) FROM category WHERE monitor_discovered <> 'monitored';
INSERT INTO library_setting (category_id, key, value_json)
SELECT id, 'monitoring.release_types', monitor_release_types FROM category WHERE monitor_release_types <> '["Album","EP","Single"]';
INSERT INTO library_setting (category_id, key, value_json)
SELECT id, 'monitoring.tv_monitor', json_quote(tv_monitor) FROM category WHERE tv_monitor <> 'existing';
INSERT INTO library_setting (category_id, key, value_json)
SELECT id, 'search.share', CAST(search_share AS TEXT) FROM category WHERE search_share <> 1;
INSERT INTO library_setting (category_id, key, value_json)
SELECT id, 'access.max_age', CAST(max_age AS TEXT) FROM category WHERE max_age IS NOT NULL;
INSERT INTO library_setting (category_id, key, value_json)
SELECT id, 'access.allow_unrated', 'true' FROM category WHERE allow_unrated = 1;

-- Group 2: file management; recycle_retention_days is read nowhere and stays behind.
INSERT INTO library_setting (category_id, key, value_json)
SELECT category_id, 'files.propers_repacks', json_quote(propers_repacks) FROM category_file_management WHERE propers_repacks <> 'prefer_and_upgrade';
INSERT INTO library_setting (category_id, key, value_json)
SELECT category_id, 'files.rescan_after_refresh', json_quote(rescan_after_refresh) FROM category_file_management WHERE rescan_after_refresh <> 'always';
INSERT INTO library_setting (category_id, key, value_json)
SELECT category_id, 'files.change_file_date', json_quote(change_file_date) FROM category_file_management WHERE change_file_date <> 'none';
INSERT INTO library_setting (category_id, key, value_json)
SELECT category_id, 'files.delete_empty_folders', 'true' FROM category_file_management WHERE delete_empty_folders = 1;
INSERT INTO library_setting (category_id, key, value_json)
SELECT category_id, 'files.create_empty_artist_folders', 'true' FROM category_file_management WHERE create_empty_artist_folders = 1;
INSERT INTO library_setting (category_id, key, value_json)
SELECT category_id, 'files.unmonitor_deleted', 'true' FROM category_file_management WHERE unmonitor_deleted = 1;
INSERT INTO library_setting (category_id, key, value_json)
SELECT category_id, 'files.set_permissions', 'true' FROM category_file_management WHERE set_permissions = 1;
INSERT INTO library_setting (category_id, key, value_json)
SELECT category_id, 'files.chmod_folder', json_quote(chmod_folder) FROM category_file_management WHERE chmod_folder <> '755';
INSERT INTO library_setting (category_id, key, value_json)
SELECT category_id, 'files.chown_group', json_quote(chown_group) FROM category_file_management WHERE chown_group <> '';
INSERT INTO library_setting (category_id, key, value_json)
SELECT category_id, 'files.import_extra_files', CASE import_extra_files WHEN 1 THEN 'true' ELSE 'false' END FROM category_file_management WHERE import_extra_files IS NOT NULL;
INSERT INTO library_setting (category_id, key, value_json)
SELECT category_id, 'files.extra_file_extensions', extra_file_extensions FROM category_file_management WHERE extra_file_extensions IS NOT NULL;
INSERT INTO library_setting (category_id, key, value_json)
SELECT category_id, 'files.media_server_files', 'true' FROM category_file_management WHERE media_server_files = 1;
INSERT INTO library_setting (category_id, key, value_json)
SELECT category_id, 'files.shared_file_fallback', json_quote(shared_file_fallback) FROM category_file_management WHERE shared_file_fallback <> 'copy';

-- Group 3: tagging.
INSERT INTO library_setting (category_id, key, value_json)
SELECT category_id, 'tagging.write_ids_to_tags', 'false' FROM category_file_management WHERE write_ids_to_tags = 0;
INSERT INTO library_setting (category_id, key, value_json)
SELECT category_id, 'tagging.replace_ids_in_tags', 'true' FROM category_file_management WHERE replace_ids_in_tags = 1;
INSERT INTO library_setting (category_id, key, value_json)
SELECT category_id, 'tagging.write_metadata_to_tags', 'true' FROM category_file_management WHERE write_metadata_to_tags = 1;
INSERT INTO library_setting (category_id, key, value_json)
SELECT category_id, 'tagging.embed_cover_in_tags', 'true' FROM category_file_management WHERE embed_cover_in_tags = 1;
INSERT INTO library_setting (category_id, key, value_json)
SELECT category_id, 'tagging.merge_artist_aliases', 'true' FROM category_file_management WHERE merge_artist_aliases = 1;
INSERT INTO library_setting (category_id, key, value_json)
SELECT category_id, 'tagging.navidrome_profile', 'true' FROM category_file_management WHERE navidrome_profile = 1;
INSERT INTO library_setting (category_id, key, value_json)
SELECT category_id, 'tagging.tag_copy_linked_files', 'true' FROM category_file_management WHERE tag_copy_linked_files = 1;

-- Group 4: the TV module's two keys.
INSERT INTO library_setting (category_id, key, value_json)
SELECT category_id, 'tv.monitor_new_seasons', 'false' FROM category_file_management WHERE ignore_new_seasons = 1;
INSERT INTO library_setting (category_id, key, value_json)
SELECT category_id, 'tv.episode_title_required', json_quote(episode_title_required) FROM category_file_management WHERE episode_title_required <> 'always';

-- Group 5: the profiles a library points at; the columns and the list table are emptied so a profile can be deleted.
INSERT INTO library_setting (category_id, key, value_json)
SELECT category_id, 'quality.profiles', json_group_array(quality_profile_id)
FROM (SELECT category_id, quality_profile_id FROM category_quality_profile ORDER BY category_id, ord) GROUP BY category_id;
INSERT INTO library_setting (category_id, key, value_json)
SELECT id, 'quality.cutoff_profile', CAST(quality_cutoff_profile_id AS TEXT) FROM category WHERE quality_cutoff_profile_id IS NOT NULL;
INSERT INTO library_setting (category_id, key, value_json)
SELECT id, 'quality.language_profile', CAST(language_profile_id AS TEXT) FROM category WHERE language_profile_id IS NOT NULL;
UPDATE category SET quality_profile_id = NULL, quality_cutoff_profile_id = NULL, language_profile_id = NULL;
DELETE FROM category_quality_profile;

-- SoulSync parity, ss-match:
-- Which of an explicit and a clean edition a music library ranks first; no row is no preference.
CREATE TABLE category_advisory (
  category_id INTEGER PRIMARY KEY REFERENCES category(id) ON DELETE CASCADE,
  prefer      TEXT    NOT NULL CHECK (prefer IN ('explicit', 'clean'))
);

-- SoulSync parity, ss-system:
-- A rule sends an event that meets its conditions to one connection; 0 and '' are "any". webhook_id has no foreign key: deleting a used connection is refused.
CREATE TABLE rule (
  id          INTEGER PRIMARY KEY,
  name        TEXT    NOT NULL,
  enabled     INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
  event       TEXT    NOT NULL,
  category_id INTEGER NOT NULL DEFAULT 0,
  media_type  TEXT    NOT NULL DEFAULT '',
  tag_id      INTEGER NOT NULL DEFAULT 0,
  reason      TEXT    NOT NULL DEFAULT '',
  quality_profile_id INTEGER NOT NULL DEFAULT 0,
  webhook_id  INTEGER NOT NULL,
  created_at  INTEGER NOT NULL
);

-- Federation and nodes: a key can be switched off without being lost and can be limited to one protocol.
ALTER TABLE api_key ADD COLUMN disabled_at INTEGER;
ALTER TABLE api_key ADD COLUMN purpose TEXT NOT NULL DEFAULT 'full' CHECK (purpose IN ('full', 'node', 'federation'));
ALTER TABLE api_key ADD COLUMN created_by INTEGER;

-- Worker nodes: who does delegable work and what each may take; the built-in row is this instance.
CREATE TABLE node (
  id            INTEGER PRIMARY KEY,
  instance_id   TEXT    NOT NULL UNIQUE,
  name          TEXT    NOT NULL,
  builtin       INTEGER NOT NULL DEFAULT 0 CHECK (builtin IN (0, 1)),
  state         TEXT    NOT NULL CHECK (state IN ('pending', 'enabled', 'disabled')),
  paused        INTEGER NOT NULL DEFAULT 0 CHECK (paused IN (0, 1)),
  priority      INTEGER NOT NULL DEFAULT 0,
  priorities_json TEXT  NOT NULL DEFAULT '{}',
  max_parallel  INTEGER NOT NULL DEFAULT 1,
  groups_json   TEXT    NOT NULL,
  lanes_json    TEXT    NOT NULL,
  allow_transfer INTEGER NOT NULL DEFAULT 0 CHECK (allow_transfer IN (0, 1)),
  version       TEXT,
  hardware_json TEXT,
  last_seen_at  INTEGER,
  created_at    INTEGER NOT NULL
);

-- Federation: the instances this one is paired with.
CREATE TABLE peer (
  id               INTEGER PRIMARY KEY,
  instance_id      TEXT    NOT NULL UNIQUE,
  name             TEXT    NOT NULL,
  url              TEXT    NOT NULL,
  key_sealed       BLOB,
  inbound_key_id   INTEGER REFERENCES api_key(id) ON DELETE SET NULL,
  state            TEXT    NOT NULL CHECK (state IN ('offered', 'waiting', 'active', 'disabled')),
  accepts_changes  INTEGER NOT NULL DEFAULT 1 CHECK (accepts_changes IN (0, 1)),
  ip_mode          TEXT    NOT NULL DEFAULT 'auto' CHECK (ip_mode IN ('auto', 'same', 'different')),
  share_metadata   INTEGER NOT NULL DEFAULT 1 CHECK (share_metadata IN (0, 1)),
  share_facts      INTEGER NOT NULL DEFAULT 1 CHECK (share_facts IN (0, 1)),
  fetch_files      INTEGER NOT NULL DEFAULT 1 CHECK (fetch_files IN (0, 1)),
  sync_watch       INTEGER NOT NULL DEFAULT 0 CHECK (sync_watch IN (0, 1)),
  fetch_limit_kbps INTEGER NOT NULL DEFAULT 0,
  created_at       INTEGER NOT NULL
);
CREATE INDEX peer_by_inbound_key ON peer(inbound_key_id) WHERE inbound_key_id IS NOT NULL;

-- A peer's root folders and where each is found here.
CREATE TABLE peer_path (
  peer_id      INTEGER NOT NULL REFERENCES peer(id) ON DELETE CASCADE,
  peer_root_id INTEGER NOT NULL,
  peer_path    TEXT    NOT NULL,
  local_path   TEXT,
  source       TEXT    NOT NULL CHECK (source IN ('auto', 'manual')),
  state        TEXT    NOT NULL CHECK (state IN ('shared', 'unique', 'unknown', 'disabled')),
  checked_at   INTEGER,
  PRIMARY KEY (peer_id, peer_root_id)
) WITHOUT ROWID;

-- A library linked to a peer's; direction is from this side.
CREATE TABLE peer_library (
  peer_id          INTEGER NOT NULL REFERENCES peer(id) ON DELETE CASCADE,
  category_id      INTEGER NOT NULL,
  peer_category_id INTEGER NOT NULL,
  peer_name        TEXT    NOT NULL,
  direction        TEXT    NOT NULL CHECK (direction IN ('off', 'pull', 'serve', 'both')),
  files            TEXT    NOT NULL DEFAULT 'wanted' CHECK (files IN ('none', 'wanted', 'all')),
  sync_removals    INTEGER NOT NULL DEFAULT 0 CHECK (sync_removals IN (0, 1)),
  acquire          TEXT    NOT NULL DEFAULT 'either' CHECK (acquire IN ('either', 'me', 'peer')),
  sync_watch       INTEGER NOT NULL DEFAULT 0 CHECK (sync_watch IN (0, 1)),
  cursor           TEXT    NOT NULL DEFAULT '',
  PRIMARY KEY (peer_id, category_id, peer_category_id)
) WITHOUT ROWID;

-- Whose account over there is whose here, for watch state.
CREATE TABLE peer_user (
  peer_id       INTEGER NOT NULL REFERENCES peer(id) ON DELETE CASCADE,
  peer_user_id  INTEGER NOT NULL,
  peer_username TEXT    NOT NULL,
  user_id       INTEGER REFERENCES app_user(id) ON DELETE CASCADE,
  PRIMARY KEY (peer_id, peer_user_id)
) WITHOUT ROWID;
CREATE INDEX peer_user_by_user ON peer_user(user_id) WHERE user_id IS NOT NULL;

-- Worker nodes: the key a node is approved with, why it is held back, and what its tools are.
ALTER TABLE node ADD COLUMN key_id INTEGER;
ALTER TABLE node ADD COLUMN problem TEXT;
ALTER TABLE node ADD COLUMN tools_json TEXT NOT NULL DEFAULT '{}';

-- Where each root folder is on a node; a row a person set is never replaced by detection.
CREATE TABLE node_path (
  node_id        INTEGER NOT NULL REFERENCES node(id) ON DELETE CASCADE,
  root_folder_id INTEGER NOT NULL REFERENCES root_folder(id) ON DELETE CASCADE,
  path           TEXT,
  source         TEXT    NOT NULL CHECK (source IN ('auto', 'manual')),
  state          TEXT    NOT NULL CHECK (state IN ('mapped', 'missing', 'unknown', 'disabled')),
  writable       INTEGER NOT NULL DEFAULT 0 CHECK (writable IN (0, 1)),
  verified       INTEGER NOT NULL DEFAULT 0 CHECK (verified IN (0, 1)),
  local          INTEGER NOT NULL DEFAULT 0 CHECK (local IN (0, 1)),
  checked_at     INTEGER,
  PRIMARY KEY (node_id, root_folder_id)
) WITHOUT ROWID;
CREATE INDEX node_path_root ON node_path (root_folder_id);

-- The languages a library's conversions keep, comma separated and best first; empty follows the target and the language profile.
ALTER TABLE category_transcode ADD COLUMN keep_audio TEXT NOT NULL DEFAULT '';
ALTER TABLE category_transcode ADD COLUMN keep_subtitles TEXT NOT NULL DEFAULT '';

-- Recorded slides: few frames, speech in mono.
INSERT INTO quality_target (name, media_type, audio_codec, container, bitrate_kbps, tolerance_pct, resolution, video_codec, hdr, audio_channels, audio_languages, subtitle_languages, audio_bitrate_kbps, video_bitrate_kbps, frame_rate, crf, prefer_over, ignore_below, label, description, sample_rate_hz, bit_depth, encoder_preset, max_frame_rate, chapters, builtin, profile_id, encoder_tune, deinterlace)
SELECT '1080p, source fps (max 10), H.265, MP4, AAC mono 64 kbit/s, 160 kbit/s or CRF 28, slower', 'video', 'aac', 'mp4', NULL, 0, '1080p', 'h265', '', '1.0', '', '', 64, 160, NULL, 28.0, 1, 1, 'Presentation', 'Recorded talks and lessons with slides: 1080p at up to 10 fps with a keyframe a minute, speech in mono.', NULL, NULL, 'slower', 10.0, 0, 1, NULL, '', 0
WHERE NOT EXISTS (SELECT 1 FROM quality_target WHERE media_type = 'video' AND name = '1080p, source fps (max 10), H.265, MP4, AAC mono 64 kbit/s, 160 kbit/s or CRF 28, slower');
