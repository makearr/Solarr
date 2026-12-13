-- Paths a media server has still to be told about; server_id has no foreign key, settings.db is another file.
CREATE TABLE media_server_pending (
  id          INTEGER PRIMARY KEY,
  server_id   INTEGER NOT NULL,
  category_id INTEGER NOT NULL,
  path        TEXT    NOT NULL,
  change      TEXT    NOT NULL CHECK (change IN ('created', 'modified', 'deleted')),
  work_id     INTEGER NOT NULL DEFAULT 0,
  queued_at   INTEGER NOT NULL,
  attempts    INTEGER NOT NULL DEFAULT 0,
  UNIQUE (server_id, path, change)
);
CREATE INDEX media_server_pending_due ON media_server_pending(server_id, queued_at, id);

-- What each server user has played, by work and part (part 0 is the whole work), so an upgraded file keeps its history.
CREATE TABLE playback_state (
  server_id      INTEGER NOT NULL,
  server_user_id TEXT    NOT NULL,
  work_id        INTEGER NOT NULL REFERENCES work(id) ON DELETE CASCADE,
  part_id        INTEGER NOT NULL DEFAULT 0,
  played         INTEGER NOT NULL DEFAULT 0 CHECK (played IN (0, 1)),
  play_count     INTEGER NOT NULL DEFAULT 0,
  position_ms    INTEGER NOT NULL DEFAULT 0,
  duration_ms    INTEGER NOT NULL DEFAULT 0,
  last_played_at INTEGER,
  updated_at     INTEGER NOT NULL,
  PRIMARY KEY (server_id, server_user_id, work_id, part_id)
) WITHOUT ROWID;
CREATE INDEX playback_state_work ON playback_state(work_id, part_id, played);

-- The newest play already stored per server user: the next sync asks only for what changed since.
CREATE TABLE playback_sync (
  server_id      INTEGER NOT NULL,
  server_user_id TEXT    NOT NULL,
  since          INTEGER NOT NULL,
  PRIMARY KEY (server_id, server_user_id)
) WITHOUT ROWID;

-- A held covering part stands for the covered one (a collected edition for the issues it collects); source is a provider key or 'hand'.
CREATE TABLE part_coverage (
  covering_part_id INTEGER NOT NULL REFERENCES work_part(id) ON DELETE CASCADE,
  covered_part_id  INTEGER NOT NULL REFERENCES work_part(id) ON DELETE CASCADE,
  source           TEXT    NOT NULL,
  PRIMARY KEY (covering_part_id, covered_part_id)
) WITHOUT ROWID;
CREATE INDEX part_coverage_by_covered ON part_coverage(covered_part_id);

-- Webhook deliveries still to make; webhook_id has no foreign key, settings.db is another file.
CREATE TABLE webhook_pending (
  id         INTEGER PRIMARY KEY,
  webhook_id INTEGER NOT NULL,
  event      TEXT    NOT NULL,
  payload    TEXT    NOT NULL,
  queued_at  INTEGER NOT NULL,
  attempts   INTEGER NOT NULL DEFAULT 0,
  next_at    INTEGER NOT NULL
);
CREATE INDEX webhook_pending_due ON webhook_pending(next_at, id);

-- An episode's own IMDb score, filled by OMDb's season listing; null until a refresh finds one.
ALTER TABLE work_part ADD COLUMN rating REAL;
ALTER TABLE work_part ADD COLUMN votes INTEGER;

-- Which files the lyrics pass has asked LRCLIB about; found = 0 is asked again after a while, not on every run.
CREATE TABLE lyrics_attempt (
  media_object_id INTEGER PRIMARY KEY REFERENCES media_object(id) ON DELETE CASCADE,
  attempted_at    INTEGER NOT NULL,
  found           INTEGER NOT NULL CHECK (found IN (0, 1))
);

-- Discover (recommendations): the pool is a cache of provider answers after filtering, rebuilt by a job.
CREATE TABLE recommendation (
  id                INTEGER PRIMARY KEY,
  category_id       INTEGER NOT NULL,
  kind              TEXT    NOT NULL,
  provider          TEXT    NOT NULL,
  external_id       TEXT    NOT NULL,
  title             TEXT    NOT NULL,
  subtitle          TEXT    NOT NULL DEFAULT '',
  overview          TEXT    NOT NULL DEFAULT '',
  poster_url        TEXT    NOT NULL DEFAULT '',
  year              INTEGER NOT NULL DEFAULT 0,
  released_on       TEXT    NOT NULL DEFAULT '',
  popularity        REAL    NOT NULL DEFAULT 0,
  rating            REAL    NOT NULL DEFAULT 0,
  votes             INTEGER NOT NULL DEFAULT 0,
  original_language TEXT    NOT NULL DEFAULT '',
  certification     TEXT    NOT NULL DEFAULT '',
  networks_json     TEXT    NOT NULL DEFAULT '',
  work_id           INTEGER NOT NULL DEFAULT 0,
  fetched_at        INTEGER NOT NULL,
  UNIQUE (category_id, kind, provider, external_id)
);
CREATE INDEX recommendation_by_popularity ON recommendation(category_id, kind, popularity DESC, id DESC);

CREATE TABLE recommendation_genre (
  recommendation_id INTEGER NOT NULL REFERENCES recommendation(id) ON DELETE CASCADE,
  genre             TEXT    NOT NULL,
  PRIMARY KEY (recommendation_id, genre)
) WITHOUT ROWID;
CREATE INDEX recommendation_genre_by_genre ON recommendation_genre(genre, recommendation_id);

-- Which list of which source names an item; one item may be named by several sources of one list.
CREATE TABLE recommendation_feed_item (
  recommendation_id INTEGER NOT NULL REFERENCES recommendation(id) ON DELETE CASCADE,
  type              TEXT    NOT NULL,
  source            TEXT    NOT NULL,
  rank              INTEGER NOT NULL,
  PRIMARY KEY (recommendation_id, type, source)
) WITHOUT ROWID;

-- One source's read of one list; popularity_max is the raw popularity a stored 100 stands for.
CREATE TABLE recommendation_feed (
  category_id    INTEGER NOT NULL,
  kind           TEXT    NOT NULL,
  type           TEXT    NOT NULL,
  source         TEXT    NOT NULL,
  pages_read     INTEGER NOT NULL DEFAULT 0,
  exhausted      INTEGER NOT NULL DEFAULT 0 CHECK (exhausted IN (0, 1)),
  refreshed_at   INTEGER NOT NULL DEFAULT 0,
  popularity_max REAL    NOT NULL DEFAULT 0,
  last_error     TEXT    NOT NULL DEFAULT '',
  PRIMARY KEY (category_id, kind, type, source)
) WITHOUT ROWID;

-- A person's "not interested", by provider id so it survives a refresh; no foreign key, app_user lives in settings.db.
CREATE TABLE recommendation_dismissal (
  user_id     INTEGER NOT NULL,
  media_type  TEXT    NOT NULL,
  kind        TEXT    NOT NULL,
  provider    TEXT    NOT NULL,
  external_id TEXT    NOT NULL,
  title       TEXT    NOT NULL,
  created_at  INTEGER NOT NULL,
  -- Whether a held work was monitored when ignored, so stopping the ignore restores it.
  monitored_before INTEGER NOT NULL DEFAULT 0 CHECK (monitored_before IN (0, 1)),
  PRIMARY KEY (user_id, provider, external_id, kind)
) WITHOUT ROWID;

-- What auto-add added, so a work the person later removes is never added a second time.
CREATE TABLE recommendation_auto_add (
  category_id INTEGER NOT NULL,
  kind        TEXT    NOT NULL,
  provider    TEXT    NOT NULL,
  external_id TEXT    NOT NULL,
  title       TEXT    NOT NULL,
  type        TEXT    NOT NULL,
  rating      REAL    NOT NULL,
  votes       INTEGER NOT NULL,
  work_id     INTEGER NOT NULL DEFAULT 0,
  added_at    INTEGER NOT NULL,
  PRIMARY KEY (category_id, kind, provider, external_id)
) WITHOUT ROWID;
CREATE INDEX recommendation_auto_add_by_day ON recommendation_auto_add(category_id, added_at);

-- One row per audio or video file that transcoding judged; the state is what the pipeline reads and the counters mirror.
CREATE TABLE transcode_item (
  media_object_id INTEGER PRIMARY KEY REFERENCES media_object(id) ON DELETE CASCADE,
  -- No foreign key: the library lives in settings.db.
  category_id     INTEGER NOT NULL,
  kind            TEXT    NOT NULL CHECK (kind IN ('video', 'audio', 'comic', 'ebook')),
  state           TEXT    NOT NULL CHECK (state IN ('needed', 'running', 'done', 'not_needed', 'failed', 'blocked')),
  lane            TEXT    NOT NULL DEFAULT '' CHECK (lane IN ('', 'cpu', 'gpu', 'audio')),
  -- What it was judged against; a change of either makes the row stale.
  target_id       INTEGER NOT NULL,
  setup_revision  INTEGER NOT NULL,
  -- Structured reasons (code, stream, want, have) for the state, the plan of a conversion, and its warnings.
  reasons_json    TEXT    NOT NULL DEFAULT '',
  plan_json       TEXT    NOT NULL DEFAULT '',
  warnings_json   TEXT    NOT NULL DEFAULT '',
  -- A person's retry settings (quality, bitrate, preset, engine); empty is the setup's.
  override_json   TEXT    NOT NULL DEFAULT '',
  attempts        INTEGER NOT NULL DEFAULT 0,
  pass            INTEGER NOT NULL DEFAULT 0,
  interrupted     INTEGER NOT NULL DEFAULT 0 CHECK (interrupted IN (0, 1)),
  failure_code    TEXT    NOT NULL DEFAULT '',
  last_error      TEXT    NOT NULL DEFAULT '',
  -- Order of discovery, and the run that touched it last (never the same item twice in a row).
  found_at        INTEGER NOT NULL,
  last_run_seq    INTEGER NOT NULL DEFAULT 0,
  -- The replace journal: what a restart must finish or undo.
  replace_stage   TEXT    NOT NULL DEFAULT '' CHECK (replace_stage IN ('', 'recycling', 'placing', 'restoring')),
  work_path       TEXT    NOT NULL DEFAULT '',
  -- The result.
  original_recycle_id INTEGER REFERENCES recycle_bin(id) ON DELETE SET NULL,
  original_size_bytes INTEGER NOT NULL DEFAULT 0,
  result_size_bytes   INTEGER NOT NULL DEFAULT 0,
  result_ratio_pct    INTEGER NOT NULL DEFAULT 0,
  engine              TEXT    NOT NULL DEFAULT '',
  encode_seconds      INTEGER NOT NULL DEFAULT 0,
  finished_at         INTEGER,
  updated_at          INTEGER NOT NULL,
  -- The file's overall bitrate as a percentage of the target's expected one (0 unknown), and whether only a codec or container differs: what the two target-distance orders sort by.
  size_ratio_pct      INTEGER NOT NULL DEFAULT 0,
  format_only         INTEGER NOT NULL DEFAULT 0 CHECK (format_only IN (0, 1))
);
CREATE INDEX transcode_item_by_state ON transcode_item(state, category_id, media_object_id);
CREATE INDEX transcode_item_by_original ON transcode_item(original_recycle_id) WHERE original_recycle_id IS NOT NULL;

-- How each kind of conversion is doing, so a broken system is not mistaken for broken files.
CREATE TABLE transcode_health (
  kind                 TEXT PRIMARY KEY CHECK (kind IN ('video', 'audio', 'comic', 'ebook')),
  consecutive_failures INTEGER NOT NULL DEFAULT 0,
  -- 'ok', 'probing' (trying files further away), 'backoff' (waiting until backoff_until).
  mode                 TEXT    NOT NULL DEFAULT 'ok' CHECK (mode IN ('ok', 'probing', 'backoff')),
  probes_left          INTEGER NOT NULL DEFAULT 0,
  backoff_step         INTEGER NOT NULL DEFAULT 0,
  backoff_until        INTEGER,
  -- The file that failed last: the same file failing again says nothing new about the system.
  last_failed_id       INTEGER NOT NULL DEFAULT 0,
  last_error           TEXT    NOT NULL DEFAULT '',
  run_seq              INTEGER NOT NULL DEFAULT 0
) WITHOUT ROWID;

-- A file the probe found broken or incomplete, with why; a later good probe or a changed size clears it.
CREATE TABLE file_defect (
  media_object_id INTEGER PRIMARY KEY REFERENCES media_object(id) ON DELETE CASCADE,
  reason          TEXT    NOT NULL CHECK (reason IN ('unreadable', 'empty', 'decode_error')),
  detail          TEXT    NOT NULL DEFAULT '',
  size_bytes      INTEGER NOT NULL,
  detected_at     INTEGER NOT NULL
) WITHOUT ROWID;

-- Where each user stopped reading a file (a page number, an EPUB location, a PDF page); user_id has no foreign key, settings.db is another file.
CREATE TABLE reading_position (
  user_id         INTEGER NOT NULL,
  media_object_id INTEGER NOT NULL REFERENCES media_object(id) ON DELETE CASCADE,
  position        TEXT    NOT NULL,
  progress        REAL    NOT NULL DEFAULT 0,
  updated_at      INTEGER NOT NULL,
  PRIMARY KEY (user_id, media_object_id)
) WITHOUT ROWID;
CREATE INDEX reading_position_by_file ON reading_position(media_object_id);

-- What ffmpeg's idet found of a video's frames, kept for the size it was measured at so a changed file is measured again.
CREATE TABLE media_object_interlace (
  media_object_id INTEGER NOT NULL PRIMARY KEY REFERENCES media_object(id) ON DELETE CASCADE,
  size_bytes      INTEGER NOT NULL,
  interlaced      INTEGER NOT NULL CHECK (interlaced IN (0, 1))
) WITHOUT ROWID;

-- What a provider says of a series beyond its name and cover: a podcast's description and author.
CREATE TABLE collection_detail (
  collection_id INTEGER NOT NULL PRIMARY KEY REFERENCES collection(id) ON DELETE CASCADE,
  description   TEXT    NOT NULL DEFAULT '',
  author        TEXT    NOT NULL DEFAULT ''
) WITHOUT ROWID;

-- Which file a conversion of a read-only original wrote beside it, so the conversion can be undone.
CREATE TABLE transcode_copy (
  original_id INTEGER NOT NULL PRIMARY KEY REFERENCES media_object(id) ON DELETE CASCADE,
  copy_id     INTEGER NOT NULL REFERENCES media_object(id) ON DELETE CASCADE
) WITHOUT ROWID;
CREATE INDEX transcode_copy_by_copy ON transcode_copy(copy_id);

-- The part of a picture to keep, by the address it comes from, as fractions of its width and height: applied when the cached sizes are made, so every view shows it.
CREATE TABLE image_crop (
  address    TEXT    PRIMARY KEY,
  x          REAL    NOT NULL,
  y          REAL    NOT NULL,
  width      REAL    NOT NULL,
  height     REAL    NOT NULL,
  updated_at INTEGER NOT NULL
) WITHOUT ROWID;

-- The one definition of a file that is in the library and may be judged, picked or listed for conversion: its primary
-- path is present, outside every recycle bin, with no unrestored recycle-bin entry, and not held in Review by another
-- type's screen.
CREATE VIEW live_library_path AS
SELECT lp.id, lp.media_object_id, lp.root_folder_id, lp.rel_path
FROM library_path lp
WHERE lp.is_primary = 1 AND lp.missing_since IS NULL
  AND substr(lp.rel_path, 1, 12) <> 'recycle-bin/' AND substr(lp.rel_path, 1, 11) <> 'quarantine/'
  AND NOT EXISTS (SELECT 1 FROM recycle_bin rb WHERE rb.media_object_id = lp.media_object_id AND rb.restored_at IS NULL)
  AND NOT EXISTS (SELECT 1 FROM identification_queue q WHERE q.media_object_id = lp.media_object_id AND q.candidates_json LIKE '%"strategy":"screen"%');

-- A file's raw Chromaprint values, apart from media_object: inline they were nine tenths of its bytes and every read of
-- the columns after them walked their overflow pages. No row: not fingerprinted yet; an empty one: fpcalc could not read
-- the file (asked again only when its bytes change).
CREATE TABLE media_object_fingerprint (
  media_object_id INTEGER PRIMARY KEY REFERENCES media_object(id) ON DELETE CASCADE,
  audio_fp        BLOB    NOT NULL
);
INSERT INTO media_object_fingerprint (media_object_id, audio_fp)
SELECT id, audio_fp FROM media_object WHERE audio_fp IS NOT NULL;
ALTER TABLE media_object DROP COLUMN audio_fp;
-- Never written: fingerprints and probes keep their own progress, and oshash is the exact identity (ADR-35).
DROP INDEX media_object_unfp;
ALTER TABLE media_object DROP COLUMN fingerprinted_at;
ALTER TABLE media_object DROP COLUMN content_hash;

-- identification_queue_due (root_folder_id, next_try_at) serves every lookup by root alone.
DROP INDEX identification_queue_root;

-- An *Arr run keeps only the items a revert acts on (something created) and parked payloads; a matched item is in the
-- run's counts. Recurring companion pulls recorded every matched item of the app on every run.
DELETE FROM arr_import_item
WHERE person_created = 0 AND work_created = 0 AND desired_item_created = 0 AND payload_json IS NULL;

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
