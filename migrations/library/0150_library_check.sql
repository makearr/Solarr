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

-- The one rule for "kept by the paired instance": something of the work stays there, nothing of it is here, and nothing
-- else of it is wanted. Every list, filter and badge reads this.
CREATE VIEW work_elsewhere AS
SELECT d.work_id FROM cold_part c JOIN desired_item d ON d.id = c.desired_item_id
WHERE NOT EXISTS (SELECT 1 FROM work_file wf JOIN library_path lp ON lp.media_object_id = wf.media_object_id
                  WHERE wf.work_id = d.work_id AND lp.missing_since IS NULL)
  AND NOT EXISTS (SELECT 1 FROM desired_item g WHERE g.work_id = d.work_id AND g.monitored = 1 AND g.state IN ('MISSING', 'PARTIAL')
                  AND (COALESCE(g.required_count, 0) > 0
                       OR NOT EXISTS (SELECT 1 FROM cold_part gc WHERE gc.desired_item_id = g.id AND gc.media_ref <> '')));

-- A failed fetch from a paired instance comes back: at retry_at when the transfer broke, or with another version when the
-- import refused the file (refused_by is the version that did).
ALTER TABLE peer_fetch ADD COLUMN retry_at INTEGER NOT NULL DEFAULT 0;
ALTER TABLE peer_fetch ADD COLUMN refused_by TEXT NOT NULL DEFAULT '';
-- Why the last try failed, in kinds the page words for a person; last_error keeps the raw text.
ALTER TABLE peer_fetch ADD COLUMN problem TEXT NOT NULL DEFAULT '';

-- The name a person has in a name style, asked once; empty says the source gives none.
CREATE TABLE person_name_style (
  person_id INTEGER NOT NULL REFERENCES person(id) ON DELETE CASCADE,
  style     TEXT    NOT NULL,
  name      TEXT    NOT NULL,
  PRIMARY KEY (person_id, style)
) WITHOUT ROWID;

-- The name a person is listed and sorted under when a name style picks another; name stays the one everything works with.
ALTER TABLE person ADD COLUMN shown_name TEXT;
CREATE INDEX person_shown_sort ON person(COALESCE(shown_name, sort_name) COLLATE NOCASE);

-- Works sort by their lead person as listed.
CREATE TRIGGER person_shown_name_sorts AFTER UPDATE OF shown_name ON person
WHEN OLD.shown_name IS NOT NEW.shown_name BEGIN
  UPDATE work SET lead_person_sort_name = COALESCE(NEW.shown_name, NEW.sort_name) WHERE lead_person_id = NEW.id;
END;
CREATE TRIGGER work_lead_sorts_as_shown AFTER UPDATE OF lead_person_id, lead_person_sort_name ON work
WHEN EXISTS (SELECT 1 FROM person p WHERE p.id = NEW.lead_person_id AND p.shown_name IS NOT NEW.lead_person_sort_name AND p.shown_name IS NOT NULL) BEGIN
  UPDATE work SET lead_person_sort_name = (SELECT p.shown_name FROM person p WHERE p.id = NEW.lead_person_id) WHERE id = NEW.id;
END;
CREATE TRIGGER work_lead_sorts_as_shown_new AFTER INSERT ON work
WHEN EXISTS (SELECT 1 FROM person p WHERE p.id = NEW.lead_person_id AND p.shown_name IS NOT NULL) BEGIN
  UPDATE work SET lead_person_sort_name = (SELECT p.shown_name FROM person p WHERE p.id = NEW.lead_person_id) WHERE id = NEW.id;
END;

-- What tells an album apart from another of its title, as the provider says it; a side table so work keeps its column list.
CREATE TABLE work_disambiguation (
  work_id INTEGER PRIMARY KEY REFERENCES work(id) ON DELETE CASCADE,
  text    TEXT    NOT NULL
) WITHOUT ROWID;
