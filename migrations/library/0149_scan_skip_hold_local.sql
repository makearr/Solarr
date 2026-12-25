-- The file's modification time as the last scan saw it (nanoseconds): with its size, it proves a measured, attached file unchanged, so a full rescan does not probe it again.
ALTER TABLE library_path ADD COLUMN mtime_ns INTEGER NOT NULL DEFAULT 0;

-- A person took the file's match back: scans leave it in the identification queue until a person places it or releases the hold.
CREATE TABLE identification_hold (
  media_object_id INTEGER PRIMARY KEY REFERENCES media_object(id) ON DELETE CASCADE,
  held_at         INTEGER NOT NULL
);

-- A part made from a file's own claim because the provider does not list it (an issue past its list); a provider refresh that lists it adopts the row by media_ref and clears the mark.
CREATE TABLE work_part_local (
  part_id INTEGER PRIMARY KEY REFERENCES work_part(id) ON DELETE CASCADE
);

-- An *Arr episode is linked to the part it is here, beside works, people and organisations.
CREATE TABLE arr_link_new (
  instance_id INTEGER NOT NULL,
  source_kind TEXT    NOT NULL,
  source_id   TEXT    NOT NULL,
  local_kind  TEXT    NOT NULL CHECK (local_kind IN ('work', 'person', 'organisation', 'episode')),
  local_id    INTEGER NOT NULL,
  synced_monitored INTEGER,
  PRIMARY KEY (instance_id, source_kind, source_id)
) WITHOUT ROWID;
INSERT INTO arr_link_new (instance_id, source_kind, source_id, local_kind, local_id, synced_monitored)
  SELECT instance_id, source_kind, source_id, local_kind, local_id, synced_monitored FROM arr_link;
DROP TABLE arr_link;
ALTER TABLE arr_link_new RENAME TO arr_link;

-- The media types whose files are identified once attached to a part (episodes); written at start from the modules.
CREATE TABLE placed_by_part_type (
  media_type TEXT PRIMARY KEY
) WITHOUT ROWID;

-- How many chapter marks a probed file carries (NULL: never probed for them), judged against a target that keeps chapters.
ALTER TABLE media_attributes ADD COLUMN chapter_count INTEGER;

-- The work whose naming a further path of a shared file follows (a crossover's second series); 0 for every other path.
ALTER TABLE library_path ADD COLUMN owner_work_id INTEGER NOT NULL DEFAULT 0;

-- A video file's subtitles as the probe and its folder show them, embedded streams and sidecar files (ordinal = position in that list).
CREATE TABLE subtitle_track (
  media_object_id  INTEGER NOT NULL REFERENCES media_object(id) ON DELETE CASCADE,
  ordinal          INTEGER NOT NULL,
  source           TEXT    NOT NULL CHECK (source IN ('embedded', 'sidecar')),
  -- The sidecar's own file name; empty for an embedded stream.
  file_name        TEXT    NOT NULL DEFAULT '',
  language         TEXT    NOT NULL DEFAULT '',
  forced           INTEGER NOT NULL DEFAULT 0 CHECK (forced IN (0, 1)),
  hearing_impaired INTEGER NOT NULL DEFAULT 0 CHECK (hearing_impaired IN (0, 1)),
  format           TEXT    NOT NULL DEFAULT '',
  -- How far a downloaded sidecar was moved to meet the audio; NULL when its timing was never measured.
  sync_offset_ms   INTEGER,
  -- The provider and score of a sidecar Solarr downloaded; empty and 0 for every other track (a person's own file is never upgraded).
  provider         TEXT    NOT NULL DEFAULT '',
  score            INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (media_object_id, ordinal)
) WITHOUT ROWID;

-- A subtitle a person rejected for a file, so a search never offers it again.
CREATE TABLE subtitle_block (
  media_object_id INTEGER NOT NULL REFERENCES media_object(id) ON DELETE CASCADE,
  provider        TEXT    NOT NULL,
  subtitle_id     TEXT    NOT NULL,
  blocked_at      INTEGER NOT NULL,
  PRIMARY KEY (media_object_id, provider, subtitle_id)
) WITHOUT ROWID;

-- The wanted item an import created for a work that had none, which a revert removes; 0 for none.
ALTER TABLE import_unit ADD COLUMN created_item_id INTEGER NOT NULL DEFAULT 0;

-- The bytes a file had when it was imported: tags are written into it right after, and its download is told by these.
ALTER TABLE import_unit_file ADD COLUMN placed_size_bytes INTEGER;
ALTER TABLE import_unit_file ADD COLUMN placed_quick_hash TEXT;

-- A release record read from the file's own name (never grabbed); a grab overwrites it, never the reverse.
ALTER TABLE media_object_release ADD COLUMN from_name INTEGER NOT NULL DEFAULT 0;

-- A torrent turned away by its import that stays in the client until its seeding goal is met.
CREATE TABLE acquisition_seeding (
  acquisition_id INTEGER PRIMARY KEY REFERENCES acquisition(id) ON DELETE CASCADE
);

-- Release filters of a followed person, organisation or tag, for every work of theirs without rules of its own.
CREATE TABLE subject_release_filter (
  id              INTEGER PRIMARY KEY,
  person_id       INTEGER REFERENCES person(id) ON DELETE CASCADE,
  organisation_id INTEGER REFERENCES organisation(id) ON DELETE CASCADE,
  tag_id          INTEGER REFERENCES tag(id) ON DELETE CASCADE,
  kind            TEXT    NOT NULL CHECK (kind IN ('must_contain', 'must_not_contain', 'prefer', 'group_allow', 'group_deny')),
  value           TEXT    NOT NULL,
  is_regex        INTEGER NOT NULL DEFAULT 0 CHECK (is_regex IN (0, 1)),
  score           INTEGER NOT NULL DEFAULT 0,
  created_at      INTEGER NOT NULL,
  CHECK ((person_id IS NOT NULL) + (organisation_id IS NOT NULL) + (tag_id IS NOT NULL) = 1)
);
CREATE UNIQUE INDEX subject_release_filter_person ON subject_release_filter(person_id, kind, value) WHERE person_id IS NOT NULL;
CREATE UNIQUE INDEX subject_release_filter_organisation ON subject_release_filter(organisation_id, kind, value) WHERE organisation_id IS NOT NULL;
CREATE UNIQUE INDEX subject_release_filter_tag ON subject_release_filter(tag_id, kind, value) WHERE tag_id IS NOT NULL;

-- Indexers limited to tags: one with rows here serves only items carrying one of them. indexer_id is settings.db's.
CREATE TABLE tag_indexer (
  tag_id     INTEGER NOT NULL REFERENCES tag(id) ON DELETE CASCADE,
  indexer_id INTEGER NOT NULL,
  PRIMARY KEY (tag_id, indexer_id)
) WITHOUT ROWID;

-- The quality profile a tag chooses, at most one per media type; quality_profile_id is settings.db's.
CREATE TABLE tag_profile (
  tag_id             INTEGER NOT NULL REFERENCES tag(id) ON DELETE CASCADE,
  quality_profile_id INTEGER NOT NULL,
  PRIMARY KEY (tag_id, quality_profile_id)
) WITHOUT ROWID;

-- Webhooks limited to tags: one with rows here hears of an item only if it carries one. webhook_id is settings.db's.
CREATE TABLE tag_webhook (
  tag_id     INTEGER NOT NULL REFERENCES tag(id) ON DELETE CASCADE,
  webhook_id INTEGER NOT NULL,
  PRIMARY KEY (tag_id, webhook_id)
) WITHOUT ROWID;

-- Who composed, produced and engineered a work's recordings, for the tag writer; recording '' is the whole release.
CREATE TABLE recording_credit (
  work_id   INTEGER NOT NULL REFERENCES work(id) ON DELETE CASCADE,
  recording TEXT    NOT NULL,
  role      TEXT    NOT NULL,
  name      TEXT    NOT NULL,
  artist_id TEXT    NOT NULL,
  position  INTEGER NOT NULL,
  sort_name TEXT    NOT NULL,
  PRIMARY KEY (work_id, recording, role, artist_id, name)
) WITHOUT ROWID;

-- Which release each work's credits were asked for, so the pass resumes and asks again only for another release.
CREATE TABLE recording_credit_asked (
  work_id    INTEGER PRIMARY KEY REFERENCES work(id) ON DELETE CASCADE,
  release_id TEXT    NOT NULL,
  asked_at   INTEGER NOT NULL
);

-- The computed sorts of a work list, stored so a page walks an index instead of computing every work (ADR-28).
CREATE TABLE work_sort_key (
  work_id    INTEGER PRIMARY KEY REFERENCES work(id) ON DELETE CASCADE,
  key_type   TEXT    NOT NULL,
  status     TEXT    NOT NULL DEFAULT '' COLLATE NOCASE,
  profile    INTEGER NOT NULL DEFAULT 0,
  genre      TEXT    NOT NULL DEFAULT '' COLLATE NOCASE,
  tag        TEXT    NOT NULL DEFAULT '' COLLATE NOCASE
);
INSERT INTO work_sort_key (work_id, key_type, status, profile, genre, tag)
SELECT w.id, w.media_type,
  COALESCE((SELECT di.state FROM desired_item di WHERE di.work_id = w.id AND di.monitored = 1
      ORDER BY di.satisfaction_kind = 'SET' DESC, di.id LIMIT 1), ''),
  COALESCE((SELECT MIN(pd.profile_id) FROM desired_item pd WHERE pd.work_id = w.id), 0),
  COALESCE((SELECT MIN(st.name) FROM tag_assignment sa JOIN tag st ON st.id = sa.tag_id
      WHERE sa.subject_type = 'work' AND sa.subject_id = w.id AND st.genre_tree <> ''), ''),
  COALESCE((SELECT MIN(st.name) FROM tag_assignment sa JOIN tag st ON st.id = sa.tag_id
      WHERE sa.subject_type = 'work' AND sa.subject_id = w.id AND st.genre_tree = ''), '')
FROM work w;
CREATE INDEX work_sort_key_status ON work_sort_key(key_type, status, work_id);
CREATE INDEX work_sort_key_profile ON work_sort_key(key_type, profile, work_id);
CREATE INDEX work_sort_key_genre ON work_sort_key(key_type, genre, work_id);
CREATE INDEX work_sort_key_tag ON work_sort_key(key_type, tag, work_id);

CREATE TRIGGER work_sort_key_work_insert AFTER INSERT ON work BEGIN
  INSERT INTO work_sort_key (work_id, key_type) VALUES (NEW.id, NEW.media_type);
END;
CREATE TRIGGER work_sort_key_work_type AFTER UPDATE OF media_type ON work BEGIN
  UPDATE work_sort_key SET key_type = NEW.media_type WHERE work_id = NEW.id;
END;
CREATE TRIGGER work_sort_key_item_insert AFTER INSERT ON desired_item BEGIN
  UPDATE work_sort_key SET
    status = COALESCE((SELECT di.state FROM desired_item di WHERE di.work_id = work_sort_key.work_id AND di.monitored = 1
      ORDER BY di.satisfaction_kind = 'SET' DESC, di.id LIMIT 1), ''),
    profile = COALESCE((SELECT MIN(pd.profile_id) FROM desired_item pd WHERE pd.work_id = work_sort_key.work_id), 0)
  WHERE work_id = NEW.work_id;
END;
CREATE TRIGGER work_sort_key_item_delete AFTER DELETE ON desired_item BEGIN
  UPDATE work_sort_key SET
    status = COALESCE((SELECT di.state FROM desired_item di WHERE di.work_id = work_sort_key.work_id AND di.monitored = 1
      ORDER BY di.satisfaction_kind = 'SET' DESC, di.id LIMIT 1), ''),
    profile = COALESCE((SELECT MIN(pd.profile_id) FROM desired_item pd WHERE pd.work_id = work_sort_key.work_id), 0)
  WHERE work_id = OLD.work_id;
END;
CREATE TRIGGER work_sort_key_item_update AFTER UPDATE OF work_id, state, monitored, satisfaction_kind, profile_id ON desired_item
WHEN OLD.work_id IS NOT NEW.work_id OR OLD.state IS NOT NEW.state OR OLD.monitored IS NOT NEW.monitored
  OR OLD.satisfaction_kind IS NOT NEW.satisfaction_kind OR OLD.profile_id IS NOT NEW.profile_id BEGIN
  UPDATE work_sort_key SET
    status = COALESCE((SELECT di.state FROM desired_item di WHERE di.work_id = work_sort_key.work_id AND di.monitored = 1
      ORDER BY di.satisfaction_kind = 'SET' DESC, di.id LIMIT 1), ''),
    profile = COALESCE((SELECT MIN(pd.profile_id) FROM desired_item pd WHERE pd.work_id = work_sort_key.work_id), 0)
  WHERE work_id IN (OLD.work_id, NEW.work_id);
END;
CREATE TRIGGER work_sort_key_label_insert AFTER INSERT ON tag_assignment
WHEN NEW.subject_type = 'work' BEGIN
  UPDATE work_sort_key SET
    genre = COALESCE((SELECT MIN(st.name) FROM tag_assignment sa JOIN tag st ON st.id = sa.tag_id
      WHERE sa.subject_type = 'work' AND sa.subject_id = work_sort_key.work_id AND st.genre_tree <> ''), ''),
    tag = COALESCE((SELECT MIN(st.name) FROM tag_assignment sa JOIN tag st ON st.id = sa.tag_id
      WHERE sa.subject_type = 'work' AND sa.subject_id = work_sort_key.work_id AND st.genre_tree = ''), '')
  WHERE work_id = NEW.subject_id;
END;
CREATE TRIGGER work_sort_key_label_delete AFTER DELETE ON tag_assignment
WHEN OLD.subject_type = 'work' BEGIN
  UPDATE work_sort_key SET
    genre = COALESCE((SELECT MIN(st.name) FROM tag_assignment sa JOIN tag st ON st.id = sa.tag_id
      WHERE sa.subject_type = 'work' AND sa.subject_id = work_sort_key.work_id AND st.genre_tree <> ''), ''),
    tag = COALESCE((SELECT MIN(st.name) FROM tag_assignment sa JOIN tag st ON st.id = sa.tag_id
      WHERE sa.subject_type = 'work' AND sa.subject_id = work_sort_key.work_id AND st.genre_tree = ''), '')
  WHERE work_id = OLD.subject_id;
END;
CREATE TRIGGER work_sort_key_label_update_old AFTER UPDATE OF tag_id, subject_type, subject_id ON tag_assignment
WHEN OLD.subject_type = 'work' BEGIN
  UPDATE work_sort_key SET
    genre = COALESCE((SELECT MIN(st.name) FROM tag_assignment sa JOIN tag st ON st.id = sa.tag_id
      WHERE sa.subject_type = 'work' AND sa.subject_id = work_sort_key.work_id AND st.genre_tree <> ''), ''),
    tag = COALESCE((SELECT MIN(st.name) FROM tag_assignment sa JOIN tag st ON st.id = sa.tag_id
      WHERE sa.subject_type = 'work' AND sa.subject_id = work_sort_key.work_id AND st.genre_tree = ''), '')
  WHERE work_id = OLD.subject_id;
END;
CREATE TRIGGER work_sort_key_label_update_new AFTER UPDATE OF tag_id, subject_type, subject_id ON tag_assignment
WHEN NEW.subject_type = 'work' BEGIN
  UPDATE work_sort_key SET
    genre = COALESCE((SELECT MIN(st.name) FROM tag_assignment sa JOIN tag st ON st.id = sa.tag_id
      WHERE sa.subject_type = 'work' AND sa.subject_id = work_sort_key.work_id AND st.genre_tree <> ''), ''),
    tag = COALESCE((SELECT MIN(st.name) FROM tag_assignment sa JOIN tag st ON st.id = sa.tag_id
      WHERE sa.subject_type = 'work' AND sa.subject_id = work_sort_key.work_id AND st.genre_tree = ''), '')
  WHERE work_id = NEW.subject_id;
END;
CREATE TRIGGER work_sort_key_label_renamed AFTER UPDATE OF name, genre_tree ON tag
WHEN OLD.name IS NOT NEW.name OR OLD.genre_tree IS NOT NEW.genre_tree BEGIN
  UPDATE work_sort_key SET
    genre = COALESCE((SELECT MIN(st.name) FROM tag_assignment sa JOIN tag st ON st.id = sa.tag_id
      WHERE sa.subject_type = 'work' AND sa.subject_id = work_sort_key.work_id AND st.genre_tree <> ''), ''),
    tag = COALESCE((SELECT MIN(st.name) FROM tag_assignment sa JOIN tag st ON st.id = sa.tag_id
      WHERE sa.subject_type = 'work' AND sa.subject_id = work_sort_key.work_id AND st.genre_tree = ''), '')
  WHERE work_id IN (SELECT subject_id FROM tag_assignment WHERE tag_id = NEW.id AND subject_type = 'work');
END;

-- An import's counts are taken again after every unit it commits: all they read is in the index.
CREATE INDEX import_unit_counts ON import_unit(session_id, decision, work_id, bytes);
DROP INDEX idx_import_unit_session;

-- The lead person's sort name is kept on each work for the artist order, and follows the person's own.
CREATE TRIGGER person_sort_name_to_works AFTER UPDATE OF sort_name ON person
WHEN OLD.sort_name IS NOT NEW.sort_name BEGIN
  UPDATE work SET lead_person_sort_name = NEW.sort_name WHERE lead_person_id = NEW.id;
END;
UPDATE work SET lead_person_sort_name = (SELECT p.sort_name FROM person p WHERE p.id = work.lead_person_id)
WHERE lead_person_id IS NOT NULL
  AND lead_person_sort_name IS NOT (SELECT p.sort_name FROM person p WHERE p.id = work.lead_person_id);

-- A credited person or studio without a provider id is looked up by name on every write, which read the whole table.
CREATE INDEX person_alias_nocase ON person_alias(alias COLLATE NOCASE, person_id);
CREATE INDEX organisation_name_nocase ON organisation(name COLLATE NOCASE, kind);
-- No query reads them, and every episode or title written updated them.
DROP INDEX work_part_available;
DROP INDEX work_title_norm;

-- SoulSync parity, ss-audio:
-- What an audio file's samples say against what it claims; measured again when its size or the measuring changes.
CREATE TABLE audio_facts (
  media_object_id INTEGER PRIMARY KEY REFERENCES media_object(id) ON DELETE CASCADE,
  algo_version    INTEGER NOT NULL,
  size_bytes      INTEGER NOT NULL,
  measured_at     INTEGER NOT NULL,
  container_ms    INTEGER NOT NULL,
  lossless        INTEGER NOT NULL CHECK (lossless IN (0, 1)),
  dsd             INTEGER NOT NULL CHECK (dsd IN (0, 1)),
  -- 0 when the full decode said nothing; the three figures below then mean nothing.
  decoded         INTEGER NOT NULL CHECK (decoded IN (0, 1)),
  decoded_ms      INTEGER NOT NULL,
  silence_ms      INTEGER NOT NULL,
  decode_errors   INTEGER NOT NULL,
  lossy_origin    TEXT    NOT NULL CHECK (lossy_origin IN ('none', 'suspect_128', 'unknown')),
  -- The measured slices behind lossy_origin, as JSON.
  slices_json     TEXT    NOT NULL DEFAULT '[]',
  flac_md5        TEXT    NOT NULL CHECK (flac_md5 IN ('ok', 'mismatch', 'unset', 'unknown'))
) WITHOUT ROWID;

-- A library problem a check raised about one subject, until it passes, is fixed or is set aside.
CREATE TABLE finding (
  id             INTEGER PRIMARY KEY,
  check_key      TEXT    NOT NULL,
  subject_kind   TEXT    NOT NULL CHECK (subject_kind IN ('file', 'work', 'root_folder')),
  subject_id     INTEGER NOT NULL,
  -- The root the subject is on, for the library filter; 0 when it is on none.
  root_folder_id INTEGER NOT NULL DEFAULT 0,
  -- Kept so a fixed finding still names what it was about after its file is gone.
  subject_label  TEXT    NOT NULL DEFAULT '',
  work_id        INTEGER NOT NULL DEFAULT 0,
  state          TEXT    NOT NULL CHECK (state IN ('open', 'fixed', 'dismissed')),
  evidence_json  TEXT    NOT NULL,
  created_at     INTEGER NOT NULL,
  evaluated_at   INTEGER NOT NULL,
  resolved_at    INTEGER NOT NULL DEFAULT 0,
  -- What closed it, as JSON: what a fix recycled and blocked, which undo reads.
  resolution     TEXT    NOT NULL DEFAULT '',
  batch_id       TEXT    NOT NULL DEFAULT '',
  -- When a fix last asked the providers about it; it stays open until a check passes.
  asked_at       INTEGER NOT NULL DEFAULT 0,
  UNIQUE (check_key, subject_kind, subject_id)
);
CREATE INDEX finding_by_state ON finding(state, id);
CREATE INDEX finding_by_work ON finding(work_id, state) WHERE work_id <> 0;
CREATE INDEX finding_by_batch ON finding(batch_id) WHERE batch_id <> '';
CREATE INDEX finding_by_subject ON finding(subject_kind, subject_id);

-- Open findings per root and check, so a page or a dashboard never counts the table.
CREATE TRIGGER finding_count_insert AFTER INSERT ON finding WHEN NEW.state = 'open' BEGIN
  INSERT OR IGNORE INTO counter (scope, metric, value, updated_at) VALUES ('findings:' || NEW.root_folder_id, NEW.check_key, 0, NEW.evaluated_at);
  UPDATE counter SET value = value + 1, updated_at = NEW.evaluated_at WHERE scope = 'findings:' || NEW.root_folder_id AND metric = NEW.check_key;
END;
CREATE TRIGGER finding_count_delete AFTER DELETE ON finding WHEN OLD.state = 'open' BEGIN
  UPDATE counter SET value = value - 1 WHERE scope = 'findings:' || OLD.root_folder_id AND metric = OLD.check_key;
END;
CREATE TRIGGER finding_count_leave AFTER UPDATE OF state, root_folder_id ON finding WHEN OLD.state = 'open' BEGIN
  UPDATE counter SET value = value - 1, updated_at = NEW.evaluated_at WHERE scope = 'findings:' || OLD.root_folder_id AND metric = OLD.check_key;
END;
CREATE TRIGGER finding_count_enter AFTER UPDATE OF state, root_folder_id ON finding WHEN NEW.state = 'open' BEGIN
  INSERT OR IGNORE INTO counter (scope, metric, value, updated_at) VALUES ('findings:' || NEW.root_folder_id, NEW.check_key, 0, NEW.evaluated_at);
  UPDATE counter SET value = value + 1, updated_at = NEW.evaluated_at WHERE scope = 'findings:' || NEW.root_folder_id AND metric = NEW.check_key;
END;

-- A file that is gone has nothing left to decide; what was fixed stays, for undo.
CREATE TRIGGER finding_file_gone AFTER DELETE ON media_object BEGIN
  DELETE FROM finding WHERE subject_kind = 'file' AND subject_id = OLD.id AND state <> 'fixed';
END;

-- SoulSync parity, ss-match:
-- A follow that existed before releases MusicBrainz lacks were listed takes only ones released from here on, so it
-- wants no back catalogue nobody asked for.
CREATE TABLE follow_catalogue_since (
  subscription_id INTEGER PRIMARY KEY REFERENCES subscription(id) ON DELETE CASCADE,
  since           INTEGER NOT NULL
);
INSERT INTO follow_catalogue_since (subscription_id, since) SELECT id, unixepoch() FROM subscription;
-- Following an artist used to bring the whole discography whatever this option said: those follows keep doing so.
UPDATE subscription SET monitor_back_catalogue = 1 WHERE subject_type = 'person' AND media_types_json LIKE '%"music"%';

-- Whether an edition is the explicit or the clean one, where a provider says.
CREATE TABLE edition_advisory (
  edition_id INTEGER PRIMARY KEY REFERENCES edition(id) ON DELETE CASCADE,
  advisory   TEXT    NOT NULL CHECK (advisory IN ('explicit', 'clean'))
) WITHOUT ROWID;

-- SoulSync parity, ss-system:
-- What the last searches of one wanted item came to: why it is still wanted, and its timeline.
CREATE TABLE item_search (
  id              INTEGER PRIMARY KEY,
  desired_item_id INTEGER NOT NULL REFERENCES desired_item(id) ON DELETE CASCADE,
  at              INTEGER NOT NULL,
  result          TEXT    NOT NULL CHECK (result IN ('unanswered', 'nothing', 'refused', 'found')),
  -- The rule that refused most releases, empty unless result is refused.
  refusal         TEXT    NOT NULL DEFAULT '',
  releases        INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX item_search_by_item ON item_search(desired_item_id, at DESC, id DESC);

-- The newest of each item's searches, so counting causes over every wanted item probes one row by rowid.
CREATE TABLE item_search_latest (
  desired_item_id INTEGER PRIMARY KEY REFERENCES desired_item(id) ON DELETE CASCADE,
  at              INTEGER NOT NULL,
  result          TEXT    NOT NULL,
  refusal         TEXT    NOT NULL
);
CREATE TRIGGER item_search_keeps_latest AFTER INSERT ON item_search BEGIN
  INSERT INTO item_search_latest (desired_item_id, at, result, refusal) VALUES (new.desired_item_id, new.at, new.result, new.refusal)
  ON CONFLICT (desired_item_id) DO UPDATE SET at = excluded.at, result = excluded.result, refusal = excluded.refusal
  WHERE excluded.at >= item_search_latest.at;
END;

-- A release refused by its own file list that a person then took off the blocklist: from then on it is taken as it is.
CREATE TABLE allowed_release (
  indexer_id INTEGER NOT NULL,
  guid       TEXT    NOT NULL,
  PRIMARY KEY (indexer_id, guid)
) WITHOUT ROWID;

-- SoulSync parity, ss-audio:
-- Every value the tag writer changed, so it can be shown and put back. No key to media_object: a file that is renamed or
-- split off a download copy keeps its history.
CREATE TABLE tag_write_log (
  id              INTEGER PRIMARY KEY,
  run_id          TEXT    NOT NULL,
  media_object_id INTEGER NOT NULL,
  root_folder_id  INTEGER NOT NULL,
  rel_path        TEXT    NOT NULL,
  -- A tag name, or 'cover'; before and after are what the file said, '' for nothing (a cover's after is its SHA-256).
  field           TEXT    NOT NULL,
  before          TEXT    NOT NULL,
  after           TEXT    NOT NULL,
  at              INTEGER NOT NULL,
  undone_at       INTEGER NOT NULL DEFAULT 0,
  -- The written file's audio stream MD5, '' unknown: the history ends where other audio takes its place.
  audio           TEXT    NOT NULL DEFAULT '',
  -- Set by an undo that found another file, or none, where the written one was.
  replaced        INTEGER NOT NULL DEFAULT 0 CHECK (replaced IN (0, 1))
);
CREATE INDEX tag_write_log_by_object ON tag_write_log(media_object_id);
CREATE INDEX tag_write_log_by_path ON tag_write_log(root_folder_id, rel_path);
CREATE INDEX tag_write_log_by_run ON tag_write_log(run_id, root_folder_id, id);

-- One row per run and root folder, so a page never counts the log.
CREATE TABLE tag_write_run (
  id             INTEGER PRIMARY KEY,
  run_id         TEXT    NOT NULL,
  root_folder_id INTEGER NOT NULL,
  -- 'write' is the tag writer, 'retag' an edition switch, 'fix' a library finding.
  kind           TEXT    NOT NULL CHECK (kind IN ('write', 'retag', 'fix')),
  files          INTEGER NOT NULL DEFAULT 0,
  fields         INTEGER NOT NULL DEFAULT 0,
  undone         INTEGER NOT NULL DEFAULT 0,
  at             INTEGER NOT NULL,
  UNIQUE (run_id, root_folder_id)
);

-- What a checked audio file's tags say, for the tag checks; a tag write drops the row so it is read again.
CREATE TABLE tag_facts (
  media_object_id    INTEGER PRIMARY KEY REFERENCES media_object(id) ON DELETE CASCADE,
  -- Folded, so two spellings of one album do not count as two.
  album_key          TEXT NOT NULL,
  album_artist_key   TEXT NOT NULL,
  -- The names of the basic fields the file leaves empty, space separated; '' when none is.
  missing            TEXT NOT NULL,
  release_group_mbid TEXT NOT NULL
) WITHOUT ROWID;

-- A work that is gone has nothing left to decide.
CREATE TRIGGER finding_work_gone AFTER DELETE ON work BEGIN
  DELETE FROM finding WHERE subject_kind = 'work' AND subject_id = OLD.id AND state <> 'fixed';
END;

-- SoulSync parity, ss-system:
-- The latest events of each kind, for a rule's dry run; facts is JSON and holds no path or address.
CREATE TABLE rule_event (
  id    INTEGER PRIMARY KEY,
  event TEXT    NOT NULL,
  at    INTEGER NOT NULL,
  facts TEXT    NOT NULL
);
CREATE INDEX rule_event_by_event ON rule_event (event, id);

-- What each rule did with an event, or why it did nothing. rule_id names a row of settings.db.
CREATE TABLE rule_run (
  id      INTEGER PRIMARY KEY,
  rule_id INTEGER NOT NULL,
  at      INTEGER NOT NULL,
  event   TEXT    NOT NULL,
  subject TEXT    NOT NULL,
  outcome TEXT    NOT NULL
);
CREATE INDEX rule_run_by_rule ON rule_run (rule_id, id);

-- SoulSync parity, ss-system:
-- The job or user that put an entry in the recycle bin.
CREATE TABLE recycle_actor (
  recycle_id INTEGER PRIMARY KEY REFERENCES recycle_bin(id) ON DELETE CASCADE,
  actor      TEXT    NOT NULL
);

-- The quality profile a grabbed release fit when it was judged, -1 for none of them; no row where nothing judged it.
CREATE TABLE acquisition_quality (
  acquisition_id     INTEGER PRIMARY KEY REFERENCES acquisition(id) ON DELETE CASCADE,
  quality_profile_id INTEGER NOT NULL
);
ALTER TABLE ready_queue ADD COLUMN quality_profile_id INTEGER NOT NULL DEFAULT 0;

-- What each merge of people moved and folded, so it can be undone; the ids name rows that may be gone.
CREATE TABLE person_merge_log (
  id          INTEGER PRIMARY KEY,
  drop_id     INTEGER NOT NULL,
  keep_id     INTEGER NOT NULL,
  drop_name   TEXT    NOT NULL,
  reason      TEXT    NOT NULL,
  merged_at   INTEGER NOT NULL,
  reverted_at INTEGER,
  snapshot    TEXT    NOT NULL
);
CREATE INDEX person_merge_log_by_keep ON person_merge_log(keep_id);

-- Two people whose merge was undone, which nothing automatic may merge again.
CREATE TABLE person_merge_refused (
  person_id INTEGER NOT NULL REFERENCES person(id) ON DELETE CASCADE,
  other_id  INTEGER NOT NULL REFERENCES person(id) ON DELETE CASCADE,
  PRIMARY KEY (person_id, other_id)
) WITHOUT ROWID;
CREATE INDEX person_merge_refused_by_other ON person_merge_refused(other_id);

-- Ids a person said are not this person's: no path gives them back by itself.
CREATE TABLE person_external_refused (
  person_id   INTEGER NOT NULL REFERENCES person(id) ON DELETE CASCADE,
  provider    TEXT    NOT NULL,
  external_id TEXT    NOT NULL,
  forgotten_at INTEGER NOT NULL,
  PRIMARY KEY (person_id, provider, external_id)
) WITHOUT ROWID;

CREATE TRIGGER person_external_refused_insert BEFORE INSERT ON person_external_id
WHEN EXISTS (SELECT 1 FROM person_external_refused r WHERE r.person_id = NEW.person_id AND r.provider = NEW.provider AND r.external_id = NEW.external_id)
BEGIN
  SELECT RAISE(IGNORE);
END;

CREATE TRIGGER person_external_refused_move BEFORE UPDATE OF person_id ON person_external_id
WHEN EXISTS (SELECT 1 FROM person_external_refused r WHERE r.person_id = NEW.person_id AND r.provider = NEW.provider AND r.external_id = NEW.external_id)
BEGIN
  SELECT RAISE(IGNORE);
END;

-- SoulSync parity, ss-match: the composition each recording performs, with its movement, kept with the credits.
CREATE TABLE recording_work (
  work_id         INTEGER NOT NULL REFERENCES work(id) ON DELETE CASCADE,
  recording       TEXT    NOT NULL,
  mb_work_id      TEXT    NOT NULL,
  composition     TEXT    NOT NULL,
  movement        TEXT    NOT NULL,
  movement_number INTEGER NOT NULL,
  movement_total  INTEGER NOT NULL,
  PRIMARY KEY (work_id, recording)
) WITHOUT ROWID;

-- The names a library's style prefers over an album's own: kind album, artist or track (by recording).
CREATE TABLE preferred_name (
    work_id   INTEGER NOT NULL REFERENCES work (id) ON DELETE CASCADE,
    style     TEXT    NOT NULL,
    kind      TEXT    NOT NULL,
    recording TEXT    NOT NULL,
    name      TEXT    NOT NULL,
    PRIMARY KEY (work_id, style, kind, recording)
) WITHOUT ROWID;

-- What was asked, so that "there is none" is asked once.
CREATE TABLE preferred_name_asked (
    work_id  INTEGER NOT NULL REFERENCES work (id) ON DELETE CASCADE,
    style    TEXT    NOT NULL,
    asked_at INTEGER NOT NULL,
    PRIMARY KEY (work_id, style)
) WITHOUT ROWID;

-- A peer's work and the one here it was paired with; peer_id has no foreign key, settings.db is another file.
CREATE TABLE peer_work (
  peer_id      INTEGER NOT NULL,
  peer_work_id INTEGER NOT NULL,
  work_id      INTEGER REFERENCES work(id) ON DELETE SET NULL,
  their_seq    INTEGER NOT NULL DEFAULT 0,
  declined_at  INTEGER,
  synced_at    INTEGER NOT NULL,
  -- Whether the peer had the work monitored when last seen, so only a change to monitored is taken over.
  their_monitored INTEGER NOT NULL DEFAULT 0,
  -- The peer's parts that were not monitored when last seen, as a JSON list; empty before the parts were first seen.
  their_parts_off TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (peer_id, peer_work_id)
) WITHOUT ROWID;
CREATE INDEX peer_work_by_work ON peer_work(work_id) WHERE work_id IS NOT NULL;

-- Titles of a paired instance the sync passed over for a library here, with why; again marks one a person asked for.
CREATE TABLE peer_skip (
  peer_id      INTEGER NOT NULL,
  category_id  INTEGER NOT NULL,
  peer_work_id INTEGER NOT NULL,
  reason       TEXT    NOT NULL CHECK (reason IN ('declined', 'ambiguous', 'no_ids', 'failed')),
  title        TEXT    NOT NULL,
  year         INTEGER NOT NULL DEFAULT 0,
  again        INTEGER NOT NULL DEFAULT 0,
  at           INTEGER NOT NULL,
  PRIMARY KEY (peer_id, category_id, peer_work_id)
) WITHOUT ROWID;

-- The library change log: what a paired instance has to look at again. Triggers only mark a work (seq 0); the reader
-- numbers the marked ones, so seq only rises, is never reused and a write pays for one row.
CREATE TABLE change_seq (id INTEGER PRIMARY KEY CHECK (id = 1), seq INTEGER NOT NULL);
CREATE TABLE work_change (
  work_id INTEGER PRIMARY KEY REFERENCES work(id) ON DELETE CASCADE,
  seq     INTEGER NOT NULL
);
CREATE INDEX work_change_seq ON work_change(seq);
-- A removed work, or one a person took out of a library; only by_person = 1 is a removal for a paired instance.
CREATE TABLE work_gone (
  seq               INTEGER PRIMARY KEY,
  category_id       INTEGER NOT NULL,
  external_ids_json TEXT    NOT NULL,
  by_person         INTEGER NOT NULL DEFAULT 0,
  gone_at           INTEGER NOT NULL
);
INSERT INTO work_change (work_id, seq) SELECT id, id FROM work;
INSERT INTO change_seq (id, seq) SELECT 1, COALESCE(MAX(id), 0) FROM work;

CREATE TRIGGER change_work_insert AFTER INSERT ON work BEGIN
  INSERT INTO work_change (work_id, seq) SELECT w.id, 0 FROM work w WHERE w.id = NEW.id
  ON CONFLICT (work_id) DO UPDATE SET seq = 0 WHERE seq <> 0;
END;
CREATE TRIGGER change_work_update AFTER UPDATE OF media_type, canonical_title, sort_title, year, subtype, original_language ON work
WHEN OLD.media_type IS NOT NEW.media_type OR OLD.canonical_title IS NOT NEW.canonical_title OR OLD.sort_title IS NOT NEW.sort_title OR OLD.year IS NOT NEW.year OR OLD.subtype IS NOT NEW.subtype OR OLD.original_language IS NOT NEW.original_language BEGIN
  INSERT INTO work_change (work_id, seq) SELECT w.id, 0 FROM work w WHERE w.id = NEW.id
  ON CONFLICT (work_id) DO UPDATE SET seq = 0 WHERE seq <> 0;
END;
CREATE TRIGGER change_external_insert AFTER INSERT ON work_external_id BEGIN
  INSERT INTO work_change (work_id, seq) SELECT w.id, 0 FROM work w WHERE w.id = NEW.work_id
  ON CONFLICT (work_id) DO UPDATE SET seq = 0 WHERE seq <> 0;
END;
CREATE TRIGGER change_external_delete AFTER DELETE ON work_external_id BEGIN
  INSERT INTO work_change (work_id, seq) SELECT w.id, 0 FROM work w WHERE w.id = OLD.work_id
  ON CONFLICT (work_id) DO UPDATE SET seq = 0 WHERE seq <> 0;
END;
CREATE TRIGGER change_external_update AFTER UPDATE OF provider, external_id, work_id ON work_external_id
WHEN OLD.provider IS NOT NEW.provider OR OLD.external_id IS NOT NEW.external_id OR OLD.work_id IS NOT NEW.work_id BEGIN
  INSERT INTO work_change (work_id, seq) SELECT w.id, 0 FROM work w WHERE w.id = NEW.work_id
  ON CONFLICT (work_id) DO UPDATE SET seq = 0 WHERE seq <> 0;
END;
CREATE TRIGGER change_external_moved AFTER UPDATE OF work_id ON work_external_id
WHEN OLD.work_id IS NOT NEW.work_id BEGIN
  INSERT INTO work_change (work_id, seq) SELECT w.id, 0 FROM work w WHERE w.id = OLD.work_id
  ON CONFLICT (work_id) DO UPDATE SET seq = 0 WHERE seq <> 0;
END;
CREATE TRIGGER change_part_insert AFTER INSERT ON work_part BEGIN
  INSERT INTO work_change (work_id, seq) SELECT w.id, 0 FROM work w WHERE w.id = NEW.work_id
  ON CONFLICT (work_id) DO UPDATE SET seq = 0 WHERE seq <> 0;
END;
CREATE TRIGGER change_part_delete AFTER DELETE ON work_part BEGIN
  INSERT INTO work_change (work_id, seq) SELECT w.id, 0 FROM work w WHERE w.id = OLD.work_id
  ON CONFLICT (work_id) DO UPDATE SET seq = 0 WHERE seq <> 0;
END;
CREATE TRIGGER change_part_update AFTER UPDATE OF work_id, media_ref, title, date, monitored ON work_part
WHEN OLD.work_id IS NOT NEW.work_id OR OLD.media_ref IS NOT NEW.media_ref OR OLD.title IS NOT NEW.title OR OLD.date IS NOT NEW.date OR OLD.monitored IS NOT NEW.monitored BEGIN
  INSERT INTO work_change (work_id, seq) SELECT w.id, 0 FROM work w WHERE w.id = NEW.work_id
  ON CONFLICT (work_id) DO UPDATE SET seq = 0 WHERE seq <> 0;
END;
CREATE TRIGGER change_part_external_insert AFTER INSERT ON work_part_external_id BEGIN
  INSERT INTO work_change (work_id, seq) SELECT w.id, 0 FROM work w WHERE w.id = (SELECT p.work_id FROM work_part p WHERE p.id = NEW.part_id)
  ON CONFLICT (work_id) DO UPDATE SET seq = 0 WHERE seq <> 0;
END;
CREATE TRIGGER change_part_external_delete AFTER DELETE ON work_part_external_id BEGIN
  INSERT INTO work_change (work_id, seq) SELECT w.id, 0 FROM work w WHERE w.id = (SELECT p.work_id FROM work_part p WHERE p.id = OLD.part_id)
  ON CONFLICT (work_id) DO UPDATE SET seq = 0 WHERE seq <> 0;
END;
CREATE TRIGGER change_field_insert AFTER INSERT ON work_field BEGIN
  INSERT INTO work_change (work_id, seq) SELECT w.id, 0 FROM work w WHERE w.id = NEW.work_id
  ON CONFLICT (work_id) DO UPDATE SET seq = 0 WHERE seq <> 0;
END;
CREATE TRIGGER change_field_delete AFTER DELETE ON work_field BEGIN
  INSERT INTO work_change (work_id, seq) SELECT w.id, 0 FROM work w WHERE w.id = OLD.work_id
  ON CONFLICT (work_id) DO UPDATE SET seq = 0 WHERE seq <> 0;
END;
CREATE TRIGGER change_field_update AFTER UPDATE OF value ON work_field
WHEN OLD.value IS NOT NEW.value BEGIN
  INSERT INTO work_change (work_id, seq) SELECT w.id, 0 FROM work w WHERE w.id = NEW.work_id
  ON CONFLICT (work_id) DO UPDATE SET seq = 0 WHERE seq <> 0;
END;
CREATE TRIGGER change_item_insert AFTER INSERT ON desired_item BEGIN
  INSERT INTO work_change (work_id, seq) SELECT w.id, 0 FROM work w WHERE w.id = NEW.work_id
  ON CONFLICT (work_id) DO UPDATE SET seq = 0 WHERE seq <> 0;
END;
CREATE TRIGGER change_item_delete AFTER DELETE ON desired_item BEGIN
  INSERT INTO work_change (work_id, seq) SELECT w.id, 0 FROM work w WHERE w.id = OLD.work_id
  ON CONFLICT (work_id) DO UPDATE SET seq = 0 WHERE seq <> 0;
END;
CREATE TRIGGER change_item_update AFTER UPDATE OF work_id, media_ref, category_id, monitored ON desired_item
WHEN OLD.work_id IS NOT NEW.work_id OR OLD.media_ref IS NOT NEW.media_ref OR OLD.category_id IS NOT NEW.category_id OR OLD.monitored IS NOT NEW.monitored BEGIN
  INSERT INTO work_change (work_id, seq) SELECT w.id, 0 FROM work w WHERE w.id = NEW.work_id
  ON CONFLICT (work_id) DO UPDATE SET seq = 0 WHERE seq <> 0;
END;
CREATE TRIGGER change_item_moved AFTER UPDATE OF work_id ON desired_item
WHEN OLD.work_id IS NOT NEW.work_id BEGIN
  INSERT INTO work_change (work_id, seq) SELECT w.id, 0 FROM work w WHERE w.id = OLD.work_id
  ON CONFLICT (work_id) DO UPDATE SET seq = 0 WHERE seq <> 0;
END;
CREATE TRIGGER change_tag_insert AFTER INSERT ON tag_assignment
WHEN NEW.subject_type = 'work' AND NEW.source = 'user' BEGIN
  INSERT INTO work_change (work_id, seq) SELECT w.id, 0 FROM work w WHERE w.id = NEW.subject_id
  ON CONFLICT (work_id) DO UPDATE SET seq = 0 WHERE seq <> 0;
END;
CREATE TRIGGER change_tag_delete AFTER DELETE ON tag_assignment
WHEN OLD.subject_type = 'work' AND OLD.source = 'user' BEGIN
  INSERT INTO work_change (work_id, seq) SELECT w.id, 0 FROM work w WHERE w.id = OLD.subject_id
  ON CONFLICT (work_id) DO UPDATE SET seq = 0 WHERE seq <> 0;
END;
CREATE TRIGGER change_file_insert AFTER INSERT ON work_file BEGIN
  INSERT INTO work_change (work_id, seq) SELECT w.id, 0 FROM work w WHERE w.id = NEW.work_id
  ON CONFLICT (work_id) DO UPDATE SET seq = 0 WHERE seq <> 0;
END;
CREATE TRIGGER change_file_delete AFTER DELETE ON work_file BEGIN
  INSERT INTO work_change (work_id, seq) SELECT w.id, 0 FROM work w WHERE w.id = OLD.work_id
  ON CONFLICT (work_id) DO UPDATE SET seq = 0 WHERE seq <> 0;
END;
CREATE TRIGGER change_work_delete BEFORE DELETE ON work
WHEN EXISTS (SELECT 1 FROM work_external_id e WHERE e.work_id = OLD.id) BEGIN
  UPDATE change_seq SET seq = seq + 1;
  INSERT INTO work_gone (seq, category_id, external_ids_json, by_person, gone_at)
  SELECT c.seq, 0, (SELECT json_group_array(json_object('provider', e.provider, 'id', e.external_id))
    FROM work_external_id e WHERE e.work_id = OLD.id), 0, unixepoch() FROM change_seq c;
END;

-- The order a person put the metadata providers in, per library, kept here so that the readers can sort by it.
CREATE TABLE provider_rank (
  provider    TEXT    NOT NULL,
  category_id INTEGER NOT NULL,
  rank        INTEGER NOT NULL,
  PRIMARY KEY (provider, category_id)
) WITHOUT ROWID;

-- The place of a value's provider in that order, best of the libraries holding the work; 999999 is none. delivered is 0
-- for a value the provider's last answer no longer held.
ALTER TABLE work_field ADD COLUMN place INTEGER NOT NULL DEFAULT 999999;
ALTER TABLE work_field ADD COLUMN delivered INTEGER NOT NULL DEFAULT 1;

-- Where the pass that places the stored values again has come to; no row is no pass.
CREATE TABLE provider_rank_pass (
  id            INTEGER PRIMARY KEY CHECK (id = 1),
  after_work_id INTEGER NOT NULL
);

CREATE VIEW work_field_place AS
SELECT f.work_id, f.field, f.provider,
       CASE WHEN f.delivered = 0 THEN 999999 ELSE COALESCE((SELECT MIN(r.rank) FROM provider_rank r WHERE r.provider = f.provider
         AND EXISTS (SELECT 1 FROM desired_item d WHERE d.work_id = f.work_id AND d.category_id = r.category_id)), 999999) END AS place
FROM work_field f;

-- A work joining or leaving a library may move its values.
CREATE TRIGGER place_item_insert AFTER INSERT ON desired_item
WHEN NOT EXISTS (SELECT 1 FROM desired_item d WHERE d.work_id = NEW.work_id AND d.category_id = NEW.category_id AND d.id <> NEW.id) BEGIN
  UPDATE work_field SET place = (SELECT v.place FROM work_field_place v WHERE v.work_id = work_field.work_id AND v.field = work_field.field AND v.provider = work_field.provider)
  WHERE work_id = NEW.work_id;
END;

CREATE TRIGGER place_item_delete AFTER DELETE ON desired_item
WHEN NOT EXISTS (SELECT 1 FROM desired_item d WHERE d.work_id = OLD.work_id AND d.category_id = OLD.category_id) BEGIN
  UPDATE work_field SET place = (SELECT v.place FROM work_field_place v WHERE v.work_id = work_field.work_id AND v.field = work_field.field AND v.provider = work_field.provider)
  WHERE work_id = OLD.work_id;
END;

CREATE TRIGGER place_item_move AFTER UPDATE OF category_id, work_id ON desired_item
WHEN OLD.category_id <> NEW.category_id OR OLD.work_id <> NEW.work_id BEGIN
  UPDATE work_field SET place = (SELECT v.place FROM work_field_place v WHERE v.work_id = work_field.work_id AND v.field = work_field.field AND v.provider = work_field.provider)
  WHERE work_id IN (OLD.work_id, NEW.work_id);
END;

-- Why a wanted item is left to a paired instance for now; reason_peer is who.
CREATE TABLE peer_wait (
  desired_item_id INTEGER PRIMARY KEY REFERENCES desired_item(id) ON DELETE CASCADE,
  peer_id         INTEGER NOT NULL,
  reason          TEXT    NOT NULL CHECK (reason IN ('peer_acquiring', 'peer_preferred', 'peer_no_client')),
  since           INTEGER NOT NULL
);

-- A file a wanted item is being given from a paired instance. A row that is done or failed keeps the same bytes from
-- being fetched for the item again.
CREATE TABLE peer_fetch (
  id                   INTEGER PRIMARY KEY,
  desired_item_id      INTEGER NOT NULL REFERENCES desired_item(id) ON DELETE CASCADE,
  peer_id              INTEGER NOT NULL,
  peer_media_object_id INTEGER NOT NULL,
  peer_root_id         INTEGER NOT NULL,
  rel_path             TEXT    NOT NULL,
  size_bytes           INTEGER NOT NULL,
  quick_hash           TEXT    NOT NULL,
  state                TEXT    NOT NULL CHECK (state IN ('wanted', 'importing', 'done', 'failed')),
  attempts             INTEGER NOT NULL DEFAULT 0,
  last_error           TEXT    NOT NULL DEFAULT '',
  created_at           INTEGER NOT NULL,
  updated_at           INTEGER NOT NULL,
  UNIQUE (desired_item_id, size_bytes, quick_hash)
);
CREATE INDEX peer_fetch_open ON peer_fetch(state, desired_item_id) WHERE state IN ('wanted', 'importing');

-- People a paired instance followed that were taken over once, so an unfollow here stays.
CREATE TABLE peer_followed (
  peer_id     INTEGER NOT NULL,
  category_id INTEGER NOT NULL,
  provider    TEXT NOT NULL,
  external_id TEXT NOT NULL,
  PRIMARY KEY (peer_id, category_id, provider, external_id)
);

-- Removals of a paired instance too many to follow without a person: how many held works, up to which place in its log,
-- and what was decided.
CREATE TABLE peer_removal_hold (
  peer_id          INTEGER NOT NULL,
  category_id      INTEGER NOT NULL,
  peer_category_id INTEGER NOT NULL,
  works            INTEGER NOT NULL,
  through_seq      INTEGER NOT NULL,
  decision         TEXT NOT NULL DEFAULT '' CHECK (decision IN ('', 'remove', 'keep')),
  PRIMARY KEY (peer_id, category_id, peer_category_id)
);
