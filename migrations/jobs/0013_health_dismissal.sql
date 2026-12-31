-- Health warnings an administrator dismissed; a row goes when its warning is gone, so the next occurrence shows again.
CREATE TABLE health_dismissal (
  check_id     TEXT    NOT NULL PRIMARY KEY,
  dismissed_at INTEGER NOT NULL
) WITHOUT ROWID;
