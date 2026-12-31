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
