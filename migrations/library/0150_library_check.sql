-- The last answer of each library's "wrong library" check, shown at once after a restart.
CREATE TABLE library_check (
  category_id INTEGER PRIMARY KEY,
  checked_at  INTEGER NOT NULL,
  result      TEXT    NOT NULL
);

-- How many files the other instance had of a work when last seen, for the list of what is here, there and on both.
ALTER TABLE peer_work ADD COLUMN their_files INTEGER NOT NULL DEFAULT 0;
