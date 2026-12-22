-- The file's modification time as the last scan saw it (nanoseconds): with its size, it proves a measured, attached file unchanged, so a full rescan does not probe it again.
ALTER TABLE library_path ADD COLUMN mtime_ns INTEGER NOT NULL DEFAULT 0;

-- A person took the file's match back: scans leave it in the identification queue until a person places it or releases the hold.
CREATE TABLE identification_hold (
  media_object_id INTEGER PRIMARY KEY REFERENCES media_object(id) ON DELETE CASCADE,
  held_at         INTEGER NOT NULL
);

-- A part made from a file's own claim because the provider does not list it (an issue past its list); a provider refresh that lists it adopts the row by media_ref and clears the mark.
CREATE TABLE work_part_local (
  part_id INTEGER PRIMARY KEY REFERENCES work_part(id) ON DELETE CASCADE
);

-- An *Arr episode is linked to the part it is here, beside works, people and organisations.
CREATE TABLE arr_link_new (
  instance_id INTEGER NOT NULL,
  source_kind TEXT    NOT NULL,
  source_id   TEXT    NOT NULL,
  local_kind  TEXT    NOT NULL CHECK (local_kind IN ('work', 'person', 'organisation', 'episode')),
  local_id    INTEGER NOT NULL,
  synced_monitored INTEGER,
  PRIMARY KEY (instance_id, source_kind, source_id)
) WITHOUT ROWID;
INSERT INTO arr_link_new (instance_id, source_kind, source_id, local_kind, local_id, synced_monitored)
  SELECT instance_id, source_kind, source_id, local_kind, local_id, synced_monitored FROM arr_link;
DROP TABLE arr_link;
ALTER TABLE arr_link_new RENAME TO arr_link;

-- The media types whose files are identified once attached to a part (episodes); written at start from the modules.
CREATE TABLE placed_by_part_type (
  media_type TEXT PRIMARY KEY
) WITHOUT ROWID;

-- How many chapter marks a probed file carries (NULL: never probed for them), judged against a target that keeps chapters.
ALTER TABLE media_attributes ADD COLUMN chapter_count INTEGER;

-- The work whose naming a further path of a shared file follows (a crossover's second series); 0 for every other path.
ALTER TABLE library_path ADD COLUMN owner_work_id INTEGER NOT NULL DEFAULT 0;

-- A video file's subtitles as the probe and its folder show them, embedded streams and sidecar files (ordinal = position in that list).
CREATE TABLE subtitle_track (
  media_object_id  INTEGER NOT NULL REFERENCES media_object(id) ON DELETE CASCADE,
  ordinal          INTEGER NOT NULL,
  source           TEXT    NOT NULL CHECK (source IN ('embedded', 'sidecar')),
  -- The sidecar's own file name; empty for an embedded stream.
  file_name        TEXT    NOT NULL DEFAULT '',
  language         TEXT    NOT NULL DEFAULT '',
  forced           INTEGER NOT NULL DEFAULT 0 CHECK (forced IN (0, 1)),
  hearing_impaired INTEGER NOT NULL DEFAULT 0 CHECK (hearing_impaired IN (0, 1)),
  format           TEXT    NOT NULL DEFAULT '',
  -- How far a downloaded sidecar was moved to meet the audio; NULL when its timing was never measured.
  sync_offset_ms   INTEGER,
  -- The provider and score of a sidecar Solarr downloaded; empty and 0 for every other track (a person's own file is never upgraded).
  provider         TEXT    NOT NULL DEFAULT '',
  score            INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (media_object_id, ordinal)
) WITHOUT ROWID;

-- A subtitle a person rejected for a file, so a search never offers it again.
CREATE TABLE subtitle_block (
  media_object_id INTEGER NOT NULL REFERENCES media_object(id) ON DELETE CASCADE,
  provider        TEXT    NOT NULL,
  subtitle_id     TEXT    NOT NULL,
  blocked_at      INTEGER NOT NULL,
  PRIMARY KEY (media_object_id, provider, subtitle_id)
) WITHOUT ROWID;

-- The wanted item an import created for a work that had none, which a revert removes; 0 for none.
ALTER TABLE import_unit ADD COLUMN created_item_id INTEGER NOT NULL DEFAULT 0;

-- A release record read from the file's own name (never grabbed); a grab overwrites it, never the reverse.
ALTER TABLE media_object_release ADD COLUMN from_name INTEGER NOT NULL DEFAULT 0;

-- A torrent turned away by its import that stays in the client until its seeding goal is met.
CREATE TABLE acquisition_seeding (
  acquisition_id INTEGER PRIMARY KEY REFERENCES acquisition(id) ON DELETE CASCADE
);

-- Release filters of a followed person or organisation, for every work of theirs without rules of its own.
CREATE TABLE follow_release_filter (
  id              INTEGER PRIMARY KEY,
  person_id       INTEGER REFERENCES person(id) ON DELETE CASCADE,
  organisation_id INTEGER REFERENCES organisation(id) ON DELETE CASCADE,
  kind            TEXT    NOT NULL CHECK (kind IN ('must_contain', 'must_not_contain', 'prefer', 'group_allow', 'group_deny')),
  value           TEXT    NOT NULL,
  is_regex        INTEGER NOT NULL DEFAULT 0 CHECK (is_regex IN (0, 1)),
  score           INTEGER NOT NULL DEFAULT 0,
  created_at      INTEGER NOT NULL,
  CHECK ((person_id IS NULL) <> (organisation_id IS NULL))
);
CREATE UNIQUE INDEX follow_release_filter_person ON follow_release_filter(person_id, kind, value) WHERE person_id IS NOT NULL;
CREATE UNIQUE INDEX follow_release_filter_organisation ON follow_release_filter(organisation_id, kind, value) WHERE organisation_id IS NOT NULL;

-- Who composed, produced and engineered a work's recordings, for the tag writer; recording '' is the whole release.
CREATE TABLE recording_credit (
  work_id   INTEGER NOT NULL REFERENCES work(id) ON DELETE CASCADE,
  recording TEXT    NOT NULL,
  role      TEXT    NOT NULL,
  name      TEXT    NOT NULL,
  artist_id TEXT    NOT NULL,
  position  INTEGER NOT NULL,
  PRIMARY KEY (work_id, recording, role, artist_id, name)
) WITHOUT ROWID;

-- Which release each work's credits were asked for, so the pass resumes and asks again only for another release.
CREATE TABLE recording_credit_asked (
  work_id    INTEGER PRIMARY KEY REFERENCES work(id) ON DELETE CASCADE,
  release_id TEXT    NOT NULL,
  asked_at   INTEGER NOT NULL
);
