# Database layout

> **Level: 🔴 Expert.** Which database a table lives in.

Four persistent databases, one disposable cache (ADR-2, revised 2026-10-04 by `statistics.db`). Each has one writer and a read pool
(ADR-3), and **no query joins across them** — compose in Go (architecture section 4.3).

| Database | Holds | Shape |
|---|---|---|
| `settings.db` | Configuration and credentials | Small, rarely written, **fully cached in memory** |
| `library.db` | Everything that scales with the library | Large, written constantly, never cached whole |
| `jobs.db` | The work queue, the append-only event log and the task pauses | Churns; retention-bounded |
| `statistics.db` | What was seen and done: download history, candidates, decisions and rollups | Append-mostly; **`library.db` is correct with it empty**: nothing that decides what to download, import, replace or delete reads it |

Whether an item is fresh because RSS showed it (ADR-55) is `rss_sighting` in `library.db`, written when a decision
on an RSS-found release is recorded; the planner and the Fresh filter read it, not the candidates.

`statistics.db` holds download history, the statistics rollup, and every release a search found (`candidate`) with
what was decided about it (`candidate_decision`, `decision_rollup`). A search writes its whole result list in one batch, and a finding
repeated with the same outcome and score is recorded once a day, not once a search: the decision counts are per day of change.
The planner, dispatch and Wanted never read them: a held release and an acquisition carry their own release, and
freshness reads `rss_sighting`. Interactive search and a person's send read the decisions from `statistics.db`;
`library.db`'s old candidate and rollup tables were dropped by migration 0117 and the start-up copy removed with them.
`download_speed` logs bytes and seconds per finished download and client (only downloads seen running), kept 90 days; the Clients page shows the 30-day average, and nothing chooses a client by it (F34).

Before revision 2 the paragraph below was true. There is no `history.db`. `decision_rollup` sat in `library.db` beside the decisions it
aggregates, so F1's "why wasn't this downloaded?" stays one join across both the recent and the
aged record. `event_log` sits in `jobs.db`, whose profile it shares: high churn,
retention-bounded, and not authoritative for library correctness. Under ADR-3's one writer per
file, putting the event log in `library.db` would queue every append against a library commit,
and an event is lossy notification data (ADR-9) that must never block one.

Download history is `statistics.db`'s `history` table: one row per grab, import, failure and removal (taken out of
the queue by a person), with the library, work, acquisition, release, indexer and client, and the work's title and
lead as they were then, so a row outlives its work. History and a work's History tab read it, newest
first by id; the API filters on the library. It used to be `event_log` rows in `jobs.db`, which is pruned; `event_id` keeps the
old event's number.
Downloads is not stored: `GET /queue` joins the in-flight `acquisition` rows to each
download client's live answer on every request, as Lidarr's queue does.

## Which database a table belongs in

The test is **what the row count scales with**, not what the table is about.

A table belongs in `settings.db` only if all three hold:

1. It is configuration or a credential — something a person set.
2. Its size is bounded by how much the operator configured, not by how much media they own.
3. Loading every row into memory on every reload is reasonable.

Everything else is `library.db`. Applying that test:

**`settings.db`** — `provider_definition_state` (what a person set about a definition file, sealed values included), `webhook` (outgoing webhooks, address and secret sealed), `app_user`, `user_category_access`, `user_preference`, `api_key`,
`user_blocked_tag`, `root_folder`, `category` with its `category_root_folder`, `category_file_management`,
`category_metadata_source`, `category_quality_profile`, `category_target` and `category_target_auto`, `placement_affinity`,
`quality_profile`, `quality_target`, `transcode_setup` (one versioned JSON document per target, `revision` raised on every save), `category_transcode`, `target_profile`, `default_language`, `language_profile`, `naming_profile`,
`naming_format`, `exclusion_pattern`, `indexer`, `downloader`, `download_folder`, `arr_instance`, `import_list`,
`calendar_feed`, `instance_setting`.

**`library.db`** — identity (`work`, `work_part`, `edition`, titles, external ids), files (`media_object`,
`library_path`, `media_attributes`), desired state (`desired_item`, `desired_item_file`,
`hunt_queue`, `counter`), acquisition (`candidate`, `acquisition`, `blocklisted_release`,
`recycleBin`), the placing journal (`placing_file`, `placing_made`: [an import cut short](../reference/file-management.md#an-import-cut-short)), people and organisations (`person`, `credit`, `organisation`), tags,
subscriptions, collections, `artwork`, learned reputation and the conversion pipeline (`transcode_item`, one row per judged file with its state, plan and result; `transcode_health`, the failure streak per kind). The statistics page's figures (`stat_rollup`, and the
discography coverage in it) are measured from `library.db` by the statistics job and stored in `statistics.db`; so are the conversions and bytes saved per day (`transcode_stat`).

People, credits, tags, collections, counters and reputation are **library data, not settings**.
`credit` alone runs to hundreds of thousands of rows at the ADR-22 design scale, and `counter`
is written on every state transition — neither survives the "fully cached in memory" property
that makes `settings.db` what it is.

`person_library` and `organisation_library` say which libraries a person or organisation appears in, by role
(role `''` is any role, each work counted once): the one People list of every media type reads them, and so
does the rule that decides whether a viewer may see someone. A work belongs to a library through its
`desired_item` rows. Both are rewritten for the people concerned in the same transaction as the change that
moves them: a credit, a work's first wanted item in a library, a work's removal, a merge, a network link
(`internal/db/library/peoplerollup.go`). A library set to add discovered albums as `none` therefore lists
no artist for files it does not want. An album's label is a `work_organisation` row (role `label`, kind `label`,
id `musicbrainz:label`); the `work_field` `label` from provider `musicbrainz` records that the album was asked, its
value the label or NULL for none, so each album is asked once.

`work_field` keeps one row per (work, field, provider). Which value a reader sees is one rule,
`internal/metadata/metaresolve`: a person's own (`__manual__`) wins, otherwise the newest non-empty value. A media type
applies its provider priority when it fetches and merges its sources, so what it stored last is its current answer;
the list's SQL orders by the same rule (`metaresolve.OrderSQL`).

## What the probe read

`media_probe` keeps each file's `probe_version` and the time of the probe (the decoded facts are in `media_attributes` and the `media_object` columns; the raw output is not kept): 1 read the streams, 2 also the lyrics
language, 3 also a video's picture, subtitle tracks and encoder's CRF (`library.ProbeVersion*`). A file probed
before what the probe reads now is found by number (`probe_version < 2` for any file, `< 3` for a video) and read
once more by the background probe.
`media_probe_failure` remembers a file ffprobe could not read, with the size it failed at: the probe sweep leaves it alone for a day,
two, four... up to thirty, or until the file's size changes.

`media_object.phash` of a video is its Stash phash, the one hash `library.SimilarVideos` compares by Hamming distance (`../reference/duplicate-videos.md`); the
probe sweep takes it for every video without an attempt at its size. `video_frame_hash` no longer exists.

`media_object.kind` is what the file is by its extension -- `audio`, `video`, `subtitle`, `image` or `other` -- set
when the file is registered, from the one table in `internal/platform/filekind` that the scan, the import classifier
and the TV consumer all read. "A video" above is `kind = 'video'`. Rows registered before the column (migration 0071)
are classified once at startup.

## Interned attributes against per-file measurements

`media_attributes` is interned: one row per distinct combination, referenced by many files.
That only works while every column in it is categorical and low-cardinality -- resolution,
source, codecs, hdr, channels, container, scan type, sample rate, frame rate, lossless. A few
thousand combinations cover 500k files, and "all my 2160p files" stays a small-table scan.

Measurements that are unique per file -- `duration_ms`, `width`, `height` and the three
bitrates -- are columns on `media_object` instead. Interning them would defeat the point:
duration alone is near-unique, so the table would grow one row per file and every attribute
read would become a join for nothing.

The division is not claimed-against-measured. `media_object` carries **both**
`claimed_attributes_id` and `measured_attributes_id` into the same interned table, so a release
name's claim and ffprobe's finding are two rows of one shape and ADR-39 compares them field by
field. A release name states no duration and no exact pixel dimensions, so the columns that
moved had no claimed counterpart to be compared against anyway.

A file's raw audio fingerprint (Chromaprint, up to about 4 KB) lives in `media_object_fingerprint`, not on
`media_object`. Inline it was nine tenths of the table's bytes, and SQLite reads a row's later columns through the
overflow pages of a large value before them, so every read of the measurements paid for the fingerprint. Apart, a
library of 330,000 files keeps `media_object` at about 40 MB, and a full pass over its measurements went from 226 to
under 30 ms. No row means not fingerprinted yet; an empty value means fpcalc could not read the file. New bytes drop it
(`resetObjectContent`). `audio_fp_prefix`, the lookup key, stays on `media_object`.

`media_object_stash_phash` holds each video's Stash phash attempt, one row per file with the size it was taken at: a NULL phash is a failed
attempt, and a file whose size changed is hashed again. A successful hash is also kept in `media_object.phash`.

## Crossing the boundary

`library.db` references `settings.db` rows by integer id and **carries no foreign key** — a
foreign key cannot cross a database file, and ADR-25 puts the integrity check in the
application instead.

The columns that do this: `work.added_by`, `library_path.root_folder_id`,
`desired_item.category_id`, `desired_item.profile_id`, `desired_item.added_by`,
`candidate.indexer_id`, `recycleBin.root_folder_id`, `subscription.category_id`,
`subscription.profile_id`, `subscription.user_id`, `import_list_entry.list_id`, `import_list_state.list_id`.

Deleting a referenced row is **refused, not cascaded** (Invariant 41). The references are
counted first and reported. The one exception is an import list's own record of what it did: deleting the list forgets
it (`library.ImportLists.Forget`), as it describes nothing but that list.

## Connections and page cache

Each database has one write connection, a read pool and one checkpointer. SQLite's
`cache_size` is **per connection**, so Solarr sets the *total* instead: `database.cache_size_kb` in `config.yml`
(default 384 MiB) is one ceiling for every connection of every database, and each database takes a share of it, split
over its connections (the read pool plus the writer, at least 1 MiB each). Settings → Cache edits the ceiling and reports
each database's cache use and hit ratio (SQLite's `sqlite3_db_status` counters, read on request, nothing on the query
path; modernc builds only). A value of 65536 from before the change reads as the new default, as it was the old
per-connection default. The pools and shares are in `cmd/solarr/app/serve.go`:

| Database | Read pool | Share of the ceiling | Why |
|---|---|---|---|
| `library.db` | 4 | 80% | The only one at ADR-22 scale |
| `jobs.db` | 2 | 8% | Small, hot, never queried across 500k rows |
| `statistics.db` | 2 | 8% | Append-mostly; read by History and the statistics |
| `settings.db` | 1 | 2% | Fully cached in Go already (ADR-25) |
| `metadata.db` | 1 | 2% | Disposable provider responses |
| any checkpointer | — | 2 MiB on top | Walks the log; a reader's cache would be idle |

`TestDatabaseProfiles_StayUnderTheOneCacheCeiling` fails if the connections' sizes added up pass the ceiling.

Two more pragmas, set on every connection and checked at start-up like the rest (`internal/db/store/dsn.go`):

- **`journal_size_limit`** equals the log limit (16 MiB). Automatic checkpointing is off and the checkpointer copies
  frames out beside the writer, but a log that a long reader let grow kept its largest size on disk without this:
  a live instance carried a 4.7 GB log beside a 2.2 GB database, and the writer took the "log over its limit" path on
  every 64th commit for good. SQLite now trims the file back whenever the log restarts.
- **`mmap_size`** of 256 MiB: reads map the file instead of copying pages through `read()`. Safe because databases
  are on local disk by design; an I/O error on the file then ends the process instead of failing one query.

**The driver is not configurable.** It is chosen by a build tag (`internal/db/store/
driver_modernc.go` and `driver_ncruces.go`, ADR-5) and reported at startup and in
`/api/v1/about`. `config.yml` naming one would be a setting that decides nothing.

## File permissions

Database files are created `0600` before the driver can create them, so they never exist
world-readable. The write-ahead log and shared-memory files inherit the mode, which is the part
that matters — they carry the same pages, so a restricted database beside a world-readable WAL
protects nothing.

## Migrations

One directory per database under `migrations/`, files named `NNNN_description.sql`, applied in
version order with a checksum per migration. An edited migration that has already been applied
is a hard failure naming both checksums.

Each directory starts with **one squashed baseline**, `NNNN_baseline.sql`: the schema and seed rows
every migration up to `NNNN` built, so a fresh database runs one file (plus anything newer). Its
`-- migrate:baseline replaces=<sha256>` line names the checksum of the last migration it absorbed:

| The database has applied | What happens |
|---|---|
| nothing | the baseline runs |
| version `NNNN` (the original, or the baseline itself) | already there; later migrations run |
| only versions below `NNNN` | refused (`store.ErrPredatesBaseline`): upgrade through a release that still ships them |

To squash again: build a database from the current chain, dump `sqlite_master` (shadow tables of
FTS5 excluded) and the seed rows into a new baseline at the last version, delete the older files,
and check that a database built from the baseline is identical (schema text, `table_xinfo`, foreign
keys, indexes, CHECKs, rows) both to the chain and to a live database. The original files stay in git history.
The last squash (2026-11-22: library 0146, settings 0077, jobs 0010, statistics 0008, metadata 0004) folded every
later migration into the previous baselines in Python's `sqlite3`, comments kept, columns added by `ALTER TABLE` written
inline. Only a database at those versions upgrades; anything older (release 2026.11.1.0882 included) is refused, by the user's decision.

Between releases each directory holds the shipped baseline and **at most one** further file, edited in place on
`dev` (a development database may need recreating). `TestEveryDatabase_KeepsTheShippedBaselineAndOneChangeFile` pins
the checksum of every shipped baseline, so editing one fails the build instead of every upgraded instance's start-up;
a release that squashes again updates the pins. Squashing across a release is not possible while its databases are
owed an upgrade: a database that applied only the old baseline is refused by a newer one (`ErrPredatesBaseline`), so
a fresh database runs two files until the next release folds them into one.

Every migration is preceded by a backup, and a failure restores from it rather than leaving a
half-applied schema (Invariant 7).

Going back to an older build is refused: a database a newer build migrated stops start-up with "database was migrated by a
newer build" and the path of the newest pre-migration copy. Start the newer build again, or restore that copy.

## Maintenance and backups

Both are scheduler tasks (Status -> Schedule, Maintenance), since 2026-09-24:

| Task | Default | What |
|---|---|---|
| Database maintenance | Sundays 04:00 | Per database in turn: `integrity_check`, `optimize`, `VACUUM`, `wal_checkpoint(TRUNCATE)` |
| Backup | Sundays 01:00 | One verified bundle of the four databases and `config.yml` (below) |
| Clean old backups | Sundays 01:30 | Keeps the newest N (default 7) or the last N days; never fewer than 3 |
| Clean recycling bin | daily 02:30 | Purges recycle bin entries past their library's retention ([file-management.md](../reference/file-management.md)) |
| Clean old search results | daily 03:10 | Decisions older than `retention.decisions_full` (90 days) are counted into `decision_rollup` per item, day and outcome, then deleted. A release past its expiry is deleted once no decision refers to it; a held download carries its own copy of the release. At most 250 pages of 200 a run, so an old backlog is worked off over several nights |
| Clean old jobs | daily 03:20 | Jobs that finished more than 14 days ago, with their attempts, 200 a transaction |
| Clean old history | daily | Finished imports, downloads and move jobs past **Keep import history for** (30 days), and activity past **Keep activity history for** (365 days) |

Every task can also be set to run **at startup** (Status -> Schedule, "Add at startup"), as one of its schedules or
as its only one (the cadence `startup` in the API). Database maintenance and
backup are heavy: their startup run waits five minutes and is skipped when the task last ran within its own
interval, so a restart two days after the weekly maintenance does not repeat it.

**Maintenance holds the writer for `optimize`, `VACUUM` and the checkpoint** (`store.Maintain`), so every write to that
database waits until they finish; the others keep working. The integrity check only reads and runs beside the writer, on
the store's backup connection; a failure stops that database's pass before `VACUUM`, which would otherwise rebuild it from
whatever it could still read. `VACUUM` runs only when at least 64 MiB or a tenth of the pages are free and the disk has
room for the database plus a tenth beside it; the log says which databases were rebuilt. It runs before the truncating
checkpoint because in WAL mode its rewrite lands in the log.

Backups and the RAM-to-disk snapshots (`VACUUM INTO`) read on that same connection, one copy per database at a time, and
never hold the writer. A copy pins the log while it runs, so checkpoints wait for it.

`settings.db` is backed up once at startup and then at most once a day, after a change, instead and pruned by `backup.keep_settings`. A value a sweep measured
(root capacity, the cache measurement, placement affinity) is not a change in this sense and takes no backup, or it
would push every real one out of the rotation. Backups are written `0600`, as the live file is.
`config.yml`'s `backup.schedule` and `backup.keep` are still accepted but ignored, with a warning.

**Every copy is checked.** `store.Backup` runs `quick_check` on the live database (at most two minutes; a check that
does not finish is logged, not held against it) and on the copy. A finding in either keeps the copy as `<name>...damaged`
(or, when `VACUUM INTO` itself fails on a damaged page, a note of the error under that name). Such a file is never listed
as a backup, restored or pruned, and health reports it until a later backup passes. Pruning never removes the newest copy
or bundle that still passes its check, even where the count or age rule would.

**The Backup task writes one bundle**, `solarr-backup.<timestamp>.tar.zst`, holding a copy of each of the four databases
and `config.yml`. Each copy is taken with `VACUUM INTO` into `backups/.staging` and must pass `PRAGMA integrity_check`
before it is packed; one failing copy fails the whole backup and leaves no bundle. The Clean old backups rule (count or
days, never below three) prunes bundles. Recovery at startup walks the bundles and the older single-database copies
together, newest first. Backups taken before a migration and `settings.db`'s on-change copies stay single files.

Settings -> Database also sets the **picture figures** (`images.*`, expert): the **format** (`images.format`: webp by default, jpg or png; one setting for item pictures and video previews, encoded in Go by `internal/platform/artwork`, PNG lossless), the longest edge and quality of stored covers (default 1000 px at 82) and of video previews (1280 at 80; frames are read 1280 wide, so a larger edge changes nothing and the perceptual hash reads the same frames either way). New pictures use them at once; changing the format starts the same background run, which converts every stored picture to the new format (stored files are found in any format meanwhile, so nothing goes missing; `artwork.FindFile`); **Recompress** makes the stored ones again in the background, keeping only what comes out smaller, and a `.recompressed` marker beside the covers records the figures of the last run so a repeat takes only pictures made since (lossy pictures lose a little each time they are remade).

Settings -> Database (expert, administrators) shows what the mediacover, previews, cache and backup folders hold, edits how many backups are kept, runs maintenance, backup and the keep rule by hand, and **Clear old backups**: it runs the full integrity check on the newest bundle and only then removes every older one (409 and nothing removed when the check fails).

## Corruption recovery at startup

Every database is verified before it is used (ADR-15, architecture section 15.1).
`store.OpenChecked` runs `PRAGMA quick_check`, confirms a failure with
`integrity_check` — `quick_check` has false positives — and then unpacks the backups
newest first to `<name>.db.restoring` until one checks out. Only then is the damaged file
moved aside as `<name>.db.corrupt.<timestamp>` and the checked copy put in its place. If none
checks out, the damaged file stays where it is and the process refuses to start rather than
running on data it cannot vouch for: an empty path would start as a fresh install the next time.
Nothing is ever deleted.

Only SQLite calling the file damaged (`SQLITE_CORRUPT`, `SQLITE_NOTADB`, or a finding of the
check) counts. A check cut short by a stop, or by a disk that did not answer, is an ordinary
startup error and replaces nothing.

**The check runs before `Open`, on a connection of its own.** `Open` settles
`page_size` by querying `sqlite_schema`, so it fails on a corrupt file before any of
the three real handles exist; probing first means recovery never has to close a live
`*Store`. A database that is not there yet is a fresh install with nothing to check —
and creating it during the probe would beat the `0600` creation above to it.

**The log cannot be preserved with the damaged file.** The driver discards an
unreadable `-wal` when the probe opens the database — including on `SQLITE_NOTADB`,
where SQLite never reads a page — so by the time anything is moved aside there is no
log left to move. `Restore` still clears stale sidecars, because a user-initiated
restore runs with no probe in front of it.

**Salvage is the last resort, for `library.db` only.** When no backup can replace it, `store.Salvage` keeps the damaged
file with its `-wal` and `-shm` as they are under `<db dir>/recovery/<timestamp>/`, builds an empty database from the
migrations, copies every readable row into it table by table (stepping over unreadable pages), checks the result and only
then puts it in the damaged file's place. The log names each table that lost rows, and post-restore reconciliation runs.
`solarr salvage` does the same by hand with the server stopped; both refuse a database that passes its check, and if not
one row can be read the process refuses to start as before.

- **Rows whose parent was lost** are resolved as the schema says: `ON DELETE SET NULL` empties the column, anything else
  removes the row, until `foreign_key_check` is empty. A dangling row would stop the next migration. The ids of lost rows
  are not handed out again (`id_high_water`).
- **Derived tables** are filled anew, since triggers are off during the copy: title search, sort keys, tag counts. The
  `counter` table has its own sweeps.
- **Disk**: an attempt needs three times the size of the damaged files and says so if that is not free. Its working copy
  is always removed, and a failed attempt removes its whole folder, so a restart loop cannot fill the disk.

Backup rotation removes nothing when no copy passes its check: a share that stops answering fails them all for a moment.

## The library sweep

`internal/scanning/scan` is section 10.4's mtime sweep: at ADR-22's 500k files a full rescan is
not an answer, so only directories whose mtime has moved are read. The whole tree is
still traversed — a directory's mtime moves when its **own** entries change, never
when a grandchild's do — but traversal is stat calls and reading is the expensive
half.

A folder moved into the library keeps its old mtime, and so does everything in it. Its **change time** does move, so
a directory whose parent changed and whose own change time is not before the watermark has arrived: it is read with
everything below it.

**The watermark is when the last completed sweep started**, not when it finished and
not the newest mtime it saw. A sweep over 500k files takes minutes and the library is
live throughout; a directory written after the walk has already passed it would sit
behind a later watermark and never be read again. Starting-time errs toward
re-reading, which is recoverable, over missing a change, which is not.

**The resume cursor is compared segment by segment, never as a string.** The walk
visits a directory's whole subtree before its next sibling, so the order is `a`,
`a/c`, `a-b` — while as plain strings `a-b` < `a/c`, because `-` is below `/`. A
string comparison silently skips that sibling. The cursor also advances only *after*
the caller has committed a batch, because it means "everything up to here is durable".

### Progress is persisted per batch

`scan_state` (migration 0011, 0102) holds one row per root folder. A sweep may span several job runs, each yielding after ten minutes: `run_started_at` and `run_full` carry it across them, so a resumed full sweep still proves paths gone and the watermark is the start of the whole sweep; `files_seen` is its running count, which the dashboard shows against the last `files_found`. **Only a completed sweep
moves the watermark**; a sweep that starts records only that it started, and one that
is interrupted leaves its cursor behind so a restart resumes rather than rescanning.
The cursor is written *after* the consumer has committed a batch — writing it first
means a crash between the two silently drops that batch.

A root folder is `settings.db` policy, referenced by id with no foreign key (ADR-25),
so the scan asks for it rather than reading the table. An offline root is a
**retryable** failure, never a conclusion: an unmounted disk must not look like the
loss of a library. An unconfigured root and an unreadable payload are terminal — they
will not become valid on a retry.

**A test must not mix a fake clock with the real filesystem here.** The sweep compares
the injected clock against filesystem mtimes, so a `clock.Fake` at epoch over real
files makes every directory look newer than every watermark. `internal/scanning/scan`'s job
tests walk an `fsx.Mem` on the same fake clock, with a real `library.db` beside it.

## Post-restore reconciliation

After any restore, and before workers start, `internal/db/recovery` fails every
unfinished job with a reason, marks every `desired_item` dirty so the planner
re-evaluates the whole library (ADR-6), reports the `settings.db` references the
restore orphaned — `library.db` holds no foreign key to it (ADR-25) — and writes all
of it to `event_log` under `database.restored`, which is what makes the notification
survive the restart that produced it.

It runs *after* migrations, where architecture section 15.1 puts it at step 3 before
them: it queries both databases at the current schema and needs `settings.db`'s
categories and root folders to find orphans, neither of which exists earlier. ADR-15
only requires that it precede workers, which it does.

The placing journal is emptied after a restore from a backup: its lines describe the disk as it was then, and an
import that has long been finished must not be taken back. A salvaged database keeps them.

In-flight downloads are compared with what each download client holds; a client that cannot be asked is named in the
report's `gaps`, as is the one check still missing: `candidate.indexer_id` and `acquisition.downloader_id` are not compared
with the indexers and clients now configured.
