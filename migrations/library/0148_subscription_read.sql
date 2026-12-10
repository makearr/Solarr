-- When a follow was last read for new titles: the sweep reads the longest-unread follows first.
CREATE TABLE subscription_read (
  subscription_id INTEGER PRIMARY KEY REFERENCES subscription(id) ON DELETE CASCADE,
  read_at         INTEGER NOT NULL
);
