-- migrate:disable-foreign-keys
-- A library holds a further kind of a type it already has (a section) under the library's name: the name is unique per type and kind.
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
  UNIQUE (media_type, name, kind)
);
INSERT INTO category_rebuilt (id, media_type, name, priority_rank, quality_profile_id, language_profile_id, monitor_discovered, naming_profile_id,
  monitor_release_types, quality_cutoff_profile_id, quality_upgrades, preferred_protocol, protocol_delay_minutes, tv_monitor, kind, search_share,
  max_age, allow_unrated, library_id, rules_json, search_split_new, search_split_gap, search_split_upgrade, search_split_default)
SELECT id, media_type, name, priority_rank, quality_profile_id, language_profile_id, monitor_discovered, naming_profile_id,
  monitor_release_types, quality_cutoff_profile_id, quality_upgrades, preferred_protocol, protocol_delay_minutes, tv_monitor, kind, search_share,
  max_age, allow_unrated, library_id, rules_json, search_split_new, search_split_gap, search_split_upgrade, search_split_default FROM category;
DROP TABLE category;
ALTER TABLE category_rebuilt RENAME TO category;
