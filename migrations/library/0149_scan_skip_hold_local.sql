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
