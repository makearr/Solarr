-- One row per piece of work that failed, so a sweep skips it until next_try_at instead of failing at it every pass;
-- scope names the sweep, item what it works on (a hash for long keys). Rows leave when the item succeeds.
CREATE TABLE item_retry (
  scope       TEXT    NOT NULL,
  item        TEXT    NOT NULL,
  failures    INTEGER NOT NULL,
  next_try_at INTEGER NOT NULL,
  PRIMARY KEY (scope, item)
) WITHOUT ROWID;
