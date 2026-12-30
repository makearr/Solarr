-- The last answer of each library's "wrong library" check, shown at once after a restart.
CREATE TABLE library_check (
  category_id INTEGER PRIMARY KEY,
  checked_at  INTEGER NOT NULL,
  result      TEXT    NOT NULL
);
