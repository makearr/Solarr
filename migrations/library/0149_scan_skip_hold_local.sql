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
