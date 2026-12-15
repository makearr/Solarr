-- When a follow was last read for new titles: the sweep reads the longest-unread follows first.
CREATE TABLE subscription_read (
  subscription_id INTEGER PRIMARY KEY REFERENCES subscription(id) ON DELETE CASCADE,
  read_at         INTEGER NOT NULL
);

-- A video's Stash phash (the PHASH stash-box servers list): the one video hash, for the duplicate finder and for
-- recognising a scene. size_bytes is the size it was taken at, so changed bytes are hashed again; phash NULL: it failed.
CREATE TABLE media_object_stash_phash (
  media_object_id INTEGER PRIMARY KEY REFERENCES media_object(id) ON DELETE CASCADE,
  size_bytes      INTEGER NOT NULL,
  phash           INTEGER,
  attempted_at    INTEGER NOT NULL
);

-- A work the library check was told belongs where it is (Keep here, or Move back): it stops suggesting another library.
CREATE TABLE check_kept (
  work_id  INTEGER PRIMARY KEY REFERENCES work(id) ON DELETE CASCADE,
  kept_at  INTEGER NOT NULL
);

-- Whom a recommendation credits (performers and studio, a network, an artist, an author), as the feed named them: by a
-- provider id when it gave one, else by name. A favourite person or organisation among them ranks the item higher.
CREATE TABLE recommendation_credit (
  recommendation_id INTEGER NOT NULL REFERENCES recommendation(id) ON DELETE CASCADE,
  subject_type      TEXT    NOT NULL CHECK (subject_type IN ('person', 'organisation')),
  provider          TEXT    NOT NULL,
  external_id       TEXT    NOT NULL,
  name              TEXT    NOT NULL,
  PRIMARY KEY (recommendation_id, subject_type, provider, external_id, name)
) WITHOUT ROWID;
CREATE INDEX recommendation_credit_by_id ON recommendation_credit(subject_type, provider, external_id);
CREATE INDEX recommendation_credit_by_name ON recommendation_credit(subject_type, name COLLATE NOCASE) WHERE external_id = '';

-- Solarr's own multi-frame video hash is replaced by the Stash phash: its frames go, and media_object.phash of a video
-- becomes the Stash phash (empty until the probe sweep has taken it, or copied from a phash already taken).
DROP TABLE video_frame_hash;
CREATE INDEX media_object_phash ON media_object(phash) WHERE phash IS NOT NULL;
UPDATE media_object SET phash = (SELECT h.phash FROM media_object_stash_phash h
                                 WHERE h.media_object_id = media_object.id AND h.size_bytes = media_object.size_bytes)
WHERE kind = 'video';

-- How many works of each library carry a tag or one below it, for the library tag filter: kept by the triggers below,
-- because counting it live took seconds on a large library. A row may hold 0 until the reconcile sweep drops it.
CREATE TABLE category_tag_count (
  category_id INTEGER NOT NULL,
  tag_id      INTEGER NOT NULL,
  works       INTEGER NOT NULL,
  PRIMARY KEY (category_id, tag_id)
) WITHOUT ROWID;

INSERT INTO category_tag_count (category_id, tag_id, works)
SELECT m.category_id, c.ancestor_id, COUNT(DISTINCT a.subject_id)
FROM (SELECT DISTINCT d.work_id, d.category_id FROM desired_item d) m
JOIN tag_assignment a ON a.subject_type = 'work' AND a.subject_id = m.work_id
JOIN tag_closure c ON c.descendant_id = a.tag_id
WHERE true
GROUP BY m.category_id, c.ancestor_id;

-- A work starts carrying the ancestors of the new row that no other row of it reached.
CREATE TRIGGER tag_assignment_insert_counts AFTER INSERT ON tag_assignment WHEN NEW.subject_type = 'work' BEGIN
  INSERT INTO category_tag_count (category_id, tag_id, works)
  SELECT m.category_id, c.ancestor_id, 1
  FROM tag_closure c CROSS JOIN (SELECT DISTINCT d.category_id FROM desired_item d WHERE d.work_id = NEW.subject_id) m
  WHERE c.descendant_id = NEW.tag_id
    AND NOT EXISTS (SELECT 1 FROM tag_assignment o CROSS JOIN tag_closure k
                    WHERE o.subject_type = 'work' AND o.subject_id = NEW.subject_id
                      AND k.ancestor_id = c.ancestor_id AND k.descendant_id = o.tag_id
                      AND NOT (o.tag_id = NEW.tag_id AND o.source = NEW.source))
  ON CONFLICT (category_id, tag_id) DO UPDATE SET works = works + 1;
END;

CREATE TRIGGER tag_assignment_delete_counts AFTER DELETE ON tag_assignment WHEN OLD.subject_type = 'work' BEGIN
  UPDATE category_tag_count SET works = works - 1
  WHERE (category_id, tag_id) IN (
    SELECT m.category_id, c.ancestor_id
    FROM tag_closure c CROSS JOIN (SELECT DISTINCT d.category_id FROM desired_item d WHERE d.work_id = OLD.subject_id) m
    WHERE c.descendant_id = OLD.tag_id
      AND NOT EXISTS (SELECT 1 FROM tag_assignment o CROSS JOIN tag_closure k
                                     WHERE o.subject_type = 'work' AND o.subject_id = OLD.subject_id
                                       AND k.ancestor_id = c.ancestor_id AND k.descendant_id = o.tag_id));
END;

-- An update is the old row leaving and the new one arriving; the rows other than NEW are the state in between.
CREATE TRIGGER tag_assignment_update_old_counts AFTER UPDATE OF tag_id, subject_type, subject_id ON tag_assignment
WHEN OLD.subject_type = 'work' BEGIN
  UPDATE category_tag_count SET works = works - 1
  WHERE (category_id, tag_id) IN (
    SELECT m.category_id, c.ancestor_id
    FROM tag_closure c CROSS JOIN (SELECT DISTINCT d.category_id FROM desired_item d WHERE d.work_id = OLD.subject_id) m
    WHERE c.descendant_id = OLD.tag_id
      AND NOT EXISTS (SELECT 1 FROM tag_assignment o CROSS JOIN tag_closure k
                                     WHERE o.subject_type = 'work' AND o.subject_id = OLD.subject_id
                                       AND k.ancestor_id = c.ancestor_id AND k.descendant_id = o.tag_id
                                       AND NOT (o.tag_id = NEW.tag_id AND o.subject_type = NEW.subject_type
                                                AND o.subject_id = NEW.subject_id AND o.source = NEW.source)));
END;

CREATE TRIGGER tag_assignment_update_new_counts AFTER UPDATE OF tag_id, subject_type, subject_id ON tag_assignment
WHEN NEW.subject_type = 'work' BEGIN
  INSERT INTO category_tag_count (category_id, tag_id, works)
  SELECT m.category_id, c.ancestor_id, 1
  FROM tag_closure c CROSS JOIN (SELECT DISTINCT d.category_id FROM desired_item d WHERE d.work_id = NEW.subject_id) m
  WHERE c.descendant_id = NEW.tag_id
    AND NOT EXISTS (SELECT 1 FROM tag_assignment o CROSS JOIN tag_closure k
                    WHERE o.subject_type = 'work' AND o.subject_id = NEW.subject_id
                      AND k.ancestor_id = c.ancestor_id AND k.descendant_id = o.tag_id
                      AND NOT (o.tag_id = NEW.tag_id AND o.source = NEW.source))
  ON CONFLICT (category_id, tag_id) DO UPDATE SET works = works + 1;
END;

-- A work joining a library brings every tag it carries; a second item of the same work and library changes nothing.
CREATE TRIGGER desired_item_insert_tag_counts AFTER INSERT ON desired_item
WHEN NOT EXISTS (SELECT 1 FROM desired_item d WHERE d.work_id = NEW.work_id AND d.category_id = NEW.category_id AND d.id <> NEW.id) BEGIN
  INSERT INTO category_tag_count (category_id, tag_id, works)
  SELECT NEW.category_id, c.ancestor_id, 1
  FROM (SELECT DISTINCT k.ancestor_id FROM tag_assignment a JOIN tag_closure k ON k.descendant_id = a.tag_id
        WHERE a.subject_type = 'work' AND a.subject_id = NEW.work_id) c
  WHERE true
  ON CONFLICT (category_id, tag_id) DO UPDATE SET works = works + 1;
END;

CREATE TRIGGER desired_item_delete_tag_counts AFTER DELETE ON desired_item
WHEN NOT EXISTS (SELECT 1 FROM desired_item d WHERE d.work_id = OLD.work_id AND d.category_id = OLD.category_id) BEGIN
  UPDATE category_tag_count SET works = works - 1
  WHERE category_id = OLD.category_id
    AND tag_id IN (SELECT k.ancestor_id FROM tag_assignment a JOIN tag_closure k ON k.descendant_id = a.tag_id
                   WHERE a.subject_type = 'work' AND a.subject_id = OLD.work_id);
END;

CREATE TRIGGER desired_item_update_old_tag_counts AFTER UPDATE OF work_id, category_id ON desired_item
WHEN NOT EXISTS (SELECT 1 FROM desired_item d WHERE d.work_id = OLD.work_id AND d.category_id = OLD.category_id AND d.id <> NEW.id) BEGIN
  UPDATE category_tag_count SET works = works - 1
  WHERE category_id = OLD.category_id
    AND tag_id IN (SELECT k.ancestor_id FROM tag_assignment a JOIN tag_closure k ON k.descendant_id = a.tag_id
                   WHERE a.subject_type = 'work' AND a.subject_id = OLD.work_id);
END;

CREATE TRIGGER desired_item_update_new_tag_counts AFTER UPDATE OF work_id, category_id ON desired_item
WHEN NOT EXISTS (SELECT 1 FROM desired_item d WHERE d.work_id = NEW.work_id AND d.category_id = NEW.category_id AND d.id <> NEW.id) BEGIN
  INSERT INTO category_tag_count (category_id, tag_id, works)
  SELECT NEW.category_id, c.ancestor_id, 1
  FROM (SELECT DISTINCT k.ancestor_id FROM tag_assignment a JOIN tag_closure k ON k.descendant_id = a.tag_id
        WHERE a.subject_type = 'work' AND a.subject_id = NEW.work_id) c
  WHERE true
  ON CONFLICT (category_id, tag_id) DO UPDATE SET works = works + 1;
END;

-- A new path gives the ancestor to every work holding the descendant that no other path gave it.
CREATE TRIGGER tag_closure_insert_counts AFTER INSERT ON tag_closure BEGIN
  INSERT INTO category_tag_count (category_id, tag_id, works)
  SELECT d.category_id, NEW.ancestor_id, COUNT(DISTINCT d.work_id)
  FROM tag_assignment a JOIN desired_item d ON d.work_id = a.subject_id
  WHERE a.tag_id = NEW.descendant_id AND a.subject_type = 'work'
    AND NOT EXISTS (SELECT 1 FROM tag_assignment o CROSS JOIN tag_closure k
                    WHERE o.subject_type = 'work' AND o.subject_id = a.subject_id
                      AND k.ancestor_id = NEW.ancestor_id AND k.descendant_id = o.tag_id
                      AND o.tag_id <> NEW.descendant_id)
  GROUP BY d.category_id
  ON CONFLICT (category_id, tag_id) DO UPDATE SET works = works + excluded.works;
END;

CREATE TRIGGER tag_closure_delete_counts AFTER DELETE ON tag_closure BEGIN
  UPDATE category_tag_count SET works = works - (
    SELECT COUNT(DISTINCT d.work_id)
    FROM tag_assignment a JOIN desired_item d ON d.work_id = a.subject_id
    WHERE d.category_id = category_tag_count.category_id AND a.tag_id = OLD.descendant_id AND a.subject_type = 'work'
      AND NOT EXISTS (SELECT 1 FROM tag_assignment o CROSS JOIN tag_closure k
                      WHERE o.subject_type = 'work' AND o.subject_id = a.subject_id
                        AND k.ancestor_id = OLD.ancestor_id AND k.descendant_id = o.tag_id))
  WHERE tag_id = OLD.ancestor_id;
END;

CREATE TRIGGER tag_closure_update_old_counts AFTER UPDATE OF ancestor_id, descendant_id ON tag_closure BEGIN
  UPDATE category_tag_count SET works = works - (
    SELECT COUNT(DISTINCT d.work_id)
    FROM tag_assignment a JOIN desired_item d ON d.work_id = a.subject_id
    WHERE d.category_id = category_tag_count.category_id AND a.tag_id = OLD.descendant_id AND a.subject_type = 'work'
      AND NOT EXISTS (SELECT 1 FROM tag_assignment o CROSS JOIN tag_closure k
                      WHERE o.subject_type = 'work' AND o.subject_id = a.subject_id
                        AND k.ancestor_id = OLD.ancestor_id AND k.descendant_id = o.tag_id
                        AND NOT (k.ancestor_id = NEW.ancestor_id AND k.descendant_id = NEW.descendant_id)))
  WHERE tag_id = OLD.ancestor_id;
END;

CREATE TRIGGER tag_closure_update_new_counts AFTER UPDATE OF ancestor_id, descendant_id ON tag_closure BEGIN
  INSERT INTO category_tag_count (category_id, tag_id, works)
  SELECT d.category_id, NEW.ancestor_id, COUNT(DISTINCT d.work_id)
  FROM tag_assignment a JOIN desired_item d ON d.work_id = a.subject_id
  WHERE a.tag_id = NEW.descendant_id AND a.subject_type = 'work'
    AND NOT EXISTS (SELECT 1 FROM tag_assignment o CROSS JOIN tag_closure k
                    WHERE o.subject_type = 'work' AND o.subject_id = a.subject_id
                      AND k.ancestor_id = NEW.ancestor_id AND k.descendant_id = o.tag_id
                      AND o.tag_id <> NEW.descendant_id)
  GROUP BY d.category_id
  ON CONFLICT (category_id, tag_id) DO UPDATE SET works = works + excluded.works;
END;

-- A unit decided COMMIT whose library could not take it yet (no root, an episode still TBA) is waiting, not committed.
ALTER TABLE import_session ADD COLUMN units_waiting INTEGER NOT NULL DEFAULT 0;

-- What a work merge took from the dropped work, so an unmerge can put it back; no foreign keys, the work is gone.
CREATE TABLE work_merge_log (
  id           INTEGER PRIMARY KEY,
  drop_id      INTEGER NOT NULL,
  keep_id      INTEGER NOT NULL,
  drop_title   TEXT    NOT NULL,
  reason       TEXT    NOT NULL,
  merged_at    INTEGER NOT NULL,
  reverted_at  INTEGER,
  snapshot     TEXT    NOT NULL
);
CREATE INDEX work_merge_log_by_keep ON work_merge_log(keep_id);
