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
