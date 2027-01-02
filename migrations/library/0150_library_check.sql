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

-- Names from the user's alias lists and the bulk title dumps, apart from what providers stored: removing a list removes
-- only its rows. name_key and alias_key are the folded words of the title, without a leading article.
CREATE TABLE list_alias (
  id          INTEGER PRIMARY KEY,
  list_id     INTEGER NOT NULL,
  category_id INTEGER NOT NULL DEFAULT 0,
  media_type  TEXT    NOT NULL,
  entity      TEXT    NOT NULL CHECK (entity IN ('work', 'part', 'person', 'studio', 'label', 'publisher', 'network')),
  name        TEXT    NOT NULL DEFAULT '',
  name_key    TEXT    NOT NULL DEFAULT '',
  provider    TEXT    NOT NULL DEFAULT '',
  external_id TEXT    NOT NULL DEFAULT '',
  part_ref    TEXT    NOT NULL DEFAULT '',
  alias       TEXT    NOT NULL,
  alias_key   TEXT    NOT NULL,
  language    TEXT    NOT NULL DEFAULT '',
  kind        TEXT    NOT NULL DEFAULT 'alias',
  confidence  REAL    NOT NULL DEFAULT 1,
  -- Whose word counts when two lists disagree on a name: -1 the shipped list, 0 an added one, 1 the entries typed here.
  rank        INTEGER NOT NULL DEFAULT 0 CHECK (rank IN (-1, 0, 1))
);
CREATE INDEX list_alias_list ON list_alias(list_id);
CREATE INDEX list_alias_name ON list_alias(media_type, entity, name_key) WHERE name_key <> '';
CREATE INDEX list_alias_id ON list_alias(provider, external_id) WHERE provider <> '';
CREATE INDEX list_alias_alias ON list_alias(entity, alias_key);
CREATE INDEX list_alias_key ON list_alias(alias_key, id);

-- What a person's corrections taught: a name, or a name without its episode or quality, is (or is not) a work.
CREATE TABLE learned_rule (
  id            INTEGER PRIMARY KEY,
  -- NULL holds in every library.
  category_id   INTEGER,
  kind          TEXT    NOT NULL CHECK (kind IN ('name', 'pattern', 'provider', 'numbering', 'alias')),
  key           TEXT    NOT NULL,
  shown         TEXT    NOT NULL,
  refuses       INTEGER NOT NULL DEFAULT 0 CHECK (refuses IN (0, 1)),
  provider      TEXT    NOT NULL DEFAULT '',
  external_id   TEXT    NOT NULL DEFAULT '',
  work_id       INTEGER REFERENCES work(id) ON DELETE SET NULL,
  title         TEXT    NOT NULL DEFAULT '',
  -- The provider of the reading the person passed over.
  over_provider TEXT    NOT NULL DEFAULT '',
  origin        TEXT    NOT NULL CHECK (origin IN ('review', 'import', 'rematch', 'unmatch', 'search', 'suggestion')),
  state         TEXT    NOT NULL CHECK (state IN ('active', 'suggested', 'refused')),
  created_at    INTEGER NOT NULL,
  applied_count INTEGER NOT NULL DEFAULT 0,
  applied_at    INTEGER NOT NULL DEFAULT 0,
  -- The group and number a person placed the shown file on, for a numbering rule.
  part_group    INTEGER NOT NULL DEFAULT 0,
  part          INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX learned_rule_key ON learned_rule(key, kind);
CREATE INDEX learned_rule_work ON learned_rule(work_id) WHERE work_id IS NOT NULL;
CREATE INDEX learned_rule_target ON learned_rule(provider, external_id) WHERE external_id <> '';

-- Other names of a label, studio or publisher, and of a collection, as their providers give them.
CREATE TABLE organisation_alias (
  organisation_id INTEGER NOT NULL REFERENCES organisation(id) ON DELETE CASCADE,
  alias           TEXT    NOT NULL,
  alias_key       TEXT    NOT NULL,
  source          TEXT    NOT NULL,
  PRIMARY KEY (organisation_id, alias)
);
CREATE INDEX organisation_alias_key ON organisation_alias(alias_key);
CREATE TABLE collection_alias (
  collection_id INTEGER NOT NULL REFERENCES collection(id) ON DELETE CASCADE,
  alias         TEXT    NOT NULL,
  language      TEXT    NOT NULL DEFAULT '',
  source        TEXT    NOT NULL,
  PRIMARY KEY (collection_id, alias)
);

-- What was here before other names were all kept, read once more by the slow fill; it empties and stays empty.
CREATE TABLE alias_backlog (
  entity     TEXT    NOT NULL CHECK (entity IN ('work', 'label')),
  entity_id  INTEGER NOT NULL,
  not_before INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (entity, entity_id)
);
-- Music and book names were already kept; studios come with their scenes.
INSERT INTO alias_backlog (entity, entity_id)
SELECT 'work', id FROM work WHERE media_type IN ('movie', 'tv', 'comic', 'adult');
INSERT INTO alias_backlog (entity, entity_id)
SELECT 'label', organisation_id FROM organisation_external_id WHERE provider = 'musicbrainz:label' GROUP BY organisation_id;
-- The collection facts pass asks each again, now for its names too.
UPDATE collection SET facts_checked_at = 0 WHERE media_type = 'movie';

-- Files an import is placing, written before each one is placed and removed with the unit's decision: what is left
-- here after a stop is what the next start takes back. run names one placing of one process.
CREATE TABLE placing_file (
  run            TEXT    NOT NULL,
  dest_path      TEXT    NOT NULL,
  source_path    TEXT    NOT NULL,
  -- 0 and '' when the destination lies in no known root folder.
  root_folder_id INTEGER NOT NULL,
  rel_path       TEXT    NOT NULL,
  size_bytes     INTEGER NOT NULL,
  quick_hash     TEXT    NOT NULL,
  -- The catalogue knew this path before (a missing file), so its row is not the import's to delete.
  path_known     INTEGER NOT NULL CHECK (path_known IN (0, 1)),
  PRIMARY KEY (run, dest_path)
) WITHOUT ROWID;

-- What an import that is placing files created for them: released with them when it is taken back.
CREATE TABLE placing_made (
  run     TEXT    NOT NULL,
  kind    TEXT    NOT NULL CHECK (kind IN ('work', 'edition', 'item')),
  made_id INTEGER NOT NULL,
  work_id INTEGER NOT NULL,
  PRIMARY KEY (run, kind, made_id)
) WITHOUT ROWID;

-- 'limited' is an entry an import list's own limits held back; the table is rebuilt to widen its check.
CREATE TABLE import_list_entry_limited (
  list_id     INTEGER NOT NULL,
  provider    TEXT    NOT NULL,
  external_id TEXT    NOT NULL,
  outcome     TEXT    NOT NULL CHECK (outcome IN ('added', 'held', 'foreign', 'unresolved', 'limited')),
  work_id     INTEGER NOT NULL DEFAULT 0,
  title       TEXT    NOT NULL DEFAULT '',
  seen_at     INTEGER NOT NULL,
  PRIMARY KEY (list_id, provider, external_id)
);
INSERT INTO import_list_entry_limited (list_id, provider, external_id, outcome, work_id, title, seen_at)
SELECT list_id, provider, external_id, outcome, work_id, title, seen_at FROM import_list_entry;
DROP TABLE import_list_entry;
ALTER TABLE import_list_entry_limited RENAME TO import_list_entry;

-- The works of a collection a provider lists and the library lacks, as last counted; the row with no ids says it was counted.
CREATE TABLE collection_absent (
  collection_id INTEGER NOT NULL REFERENCES collection(id) ON DELETE CASCADE,
  provider      TEXT    NOT NULL,
  external_id   TEXT    NOT NULL,
  PRIMARY KEY (collection_id, provider, external_id)
) WITHOUT ROWID;

-- Counts stored before collection_absent are a provider's own: counted again.
UPDATE collection SET facts_checked_at = 0 WHERE kind = 'franchise';

-- The names each work is looked up by when sources list one work under two ids; strong is the title itself.
CREATE TABLE work_title_key (
  media_type TEXT    NOT NULL,
  key        TEXT    NOT NULL,
  work_id    INTEGER NOT NULL REFERENCES work(id) ON DELETE CASCADE,
  strong     INTEGER NOT NULL CHECK (strong IN (0, 1)),
  PRIMARY KEY (media_type, key, work_id)
) WITHOUT ROWID;
CREATE INDEX work_title_key_work ON work_title_key(work_id);

-- When a work's names were last written and when it was last compared with the works sharing one.
CREATE TABLE work_duplicate_check (
  work_id    INTEGER PRIMARY KEY REFERENCES work(id) ON DELETE CASCADE,
  indexed_at INTEGER NOT NULL,
  judged_at  INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX work_duplicate_check_unjudged ON work_duplicate_check(work_id) WHERE judged_at = 0;

ALTER TABLE work_merge_suggestion ADD COLUMN kind TEXT NOT NULL DEFAULT 'weak';
-- The facts a pair found by comparing rests on, comma-separated codes; '' for a suggestion made another way.
ALTER TABLE work_merge_suggestion ADD COLUMN reason TEXT NOT NULL DEFAULT '';
-- How strong the pair is; the list is read strongest first.
ALTER TABLE work_merge_suggestion ADD COLUMN score INTEGER NOT NULL DEFAULT 0;

-- Pairs a person said are two works; no foreign key, an unmerged work comes back under its id.
CREATE TABLE work_merge_refused (
  low_id     INTEGER NOT NULL,
  high_id    INTEGER NOT NULL,
  refused_at INTEGER NOT NULL,
  PRIMARY KEY (low_id, high_id)
) WITHOUT ROWID;
CREATE INDEX work_merge_refused_high ON work_merge_refused(high_id);

-- When the *Arr people sync made the follow a link stands for; 0: it made none, so it never ends it.
ALTER TABLE arr_link ADD COLUMN followed_at INTEGER NOT NULL DEFAULT 0;
