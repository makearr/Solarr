-- The last answer of each library's "wrong library" check, shown at once after a restart.
CREATE TABLE library_check (
  category_id INTEGER PRIMARY KEY,
  checked_at  INTEGER NOT NULL,
  result      TEXT    NOT NULL
);

-- How many files the other instance had of a work when last seen, for the list of what is here, there and on both.
ALTER TABLE peer_work ADD COLUMN their_files INTEGER NOT NULL DEFAULT 0;

-- When the newest of those files was attached there; -1 before it was first seen.
ALTER TABLE peer_work ADD COLUMN their_files_at INTEGER NOT NULL DEFAULT -1;

-- Cold storage: a part whose file stays with the paired instance, so it is not wanted here until a hot-set rule or a pin
-- brings it back.
CREATE TABLE cold_part (
  desired_item_id INTEGER NOT NULL REFERENCES desired_item(id) ON DELETE CASCADE,
  media_ref       TEXT    NOT NULL,
  size_bytes      INTEGER NOT NULL,
  added_at        INTEGER NOT NULL,
  -- Restored when the part comes back.
  was_monitored   INTEGER NOT NULL CHECK (was_monitored IN (0, 1)),
  left_at         INTEGER NOT NULL,
  PRIMARY KEY (desired_item_id, media_ref)
) WITHOUT ROWID;

-- Works kept on this instance whatever the hot-set rules say.
CREATE TABLE cold_pin (
  work_id INTEGER NOT NULL PRIMARY KEY REFERENCES work(id) ON DELETE CASCADE
);
