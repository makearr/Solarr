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
