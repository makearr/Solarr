# File management

> **Level: 🟡 Advanced.** Folders, recycle bin, file dates and permissions.

Sonarr's *Media Management → Folders, File Management, Permissions*, per library (asked for
2026-09-19, answered 2026-09-24). Library → Configuration → **File management** (normal level; Propers, Rescan,
Change file date and Permissions from advanced),
`GET/PUT /categories/{id}/file-management`, table `category_file_management` in `settings.db`. The page draws
its controls from the settings registry (`GET/PATCH /libraries/{id}/settings`): a key names its card, a switch it
hangs on and the media type's File Management setting that offers it (`LibrarySettingDef.Declared`). The server holds no words:
the web catalogue has `librarySetting.<key>.*`, and a type's own under the prefix its declaration names (`Text`);
the type's own choices stay in the `PUT` form. A
library that never saved keeps Sonarr's defaults. Exported with the library in the settings
document (`categories[].file_management`).

| Setting | Default | When it acts | Where |
|---|---|---|---|
| Create Empty Artist Folders | off | every disk scan: a monitored artist of this library with no folder on any of its roots gets one, on the root an import would choose (affinity, then the library's "New items go to") | `music.Housekeeping` |
| Delete Empty Folders | off | every disk scan, from the empty folders the sweep met; and when files are deleted (remove album/track, import revert) | `music.Housekeeping`, `housekeeping.Sweep` (TV, movies), `library.RecycleBin.Put` |
| Unmonitor Deleted Tracks | off | a **full** scan: an album holding a file the scan found missing is unmonitored. Only a full scan is evidence of absence (section 10.4) | `library.Desired.UnmonitorItemsLosingFiles` |
| Unmonitor Deleted Episodes (a TV library's name for the same switch) | off | a **full** scan: the episode whose only file the scan found missing is unmonitored, not its season (`Desired.UnmonitorPartsLosingFiles`, `tv.Housekeeping`), so a file deleted on purpose is not fetched again |
| Merge Artists Stored Under Several Names | off | every disk scan: a local artist named like an identified artist (or one of its MusicBrainz aliases) joins it; local artists named alike (case and punctuation ignored) join the one with most albums. Never two identified artists, never an artist with work in another library; files stay put | `library.People.PlanArtistMerges`, `MergeArtists` |
| Propers and Repacks | Prefer and Upgrade | search: a proper or repack ranks after quality, before the additive score, and a later revision (REPACK2, v3) above an earlier one. *Prefer and Upgrade* and *Do not Upgrade Automatically* behave alike today, upgrades included; *Do not Prefer* ignores the revision | `judge.WithRevision` |
| Rescan Artist Folder after Refresh | Always | after an artist refresh (the artist page's Refresh is manual; the weekly *Refresh people* task is not) and after enrichment refines an album, its folders are rescanned: always, only after a manual refresh, or never. Files are attached to a newly enriched tracklist either way, from where scan or import placed them (`file_track_claim`) | `app.realigner`, `music.AlignClaimedFiles` |
| Change File Date | None | import, and every scan of a writable root: a file's date becomes its release date (the `date` tag). Never on a read-only root (Invariant 69) | `music.Committer`, `works.Consumer` (music's `FileDate`) |
| Recycling Bin Cleanup (advanced) | 7 days | how long recycle bin keeps what this library removes; the *Clean recycling bin* task (daily 02:30) purges what is past it, and then the oldest while a space limit is passed (Files → Recycle bin: all bins together, 0 by default, and 10% of each root) | `adapters.RecyclingFor`, `library.RecycleBin.Sweep`, `settings.RecycleBinLimits` |
| Jellyfin and Kodi files (TV, "Media servers") | off | the daily task *Write Jellyfin and Kodi files* (04:30) and at once when switched on: `tvshow.nfo`, `season.nfo` in each season folder, `<episode>.nfo` with the TheTVDB ids, and `poster`/`fanart`/`banner`/`clearlogo` as the provider serves them. Only where nothing of the name exists; never on a read-only, offline or unwritable root | `tv.ServerFiles`, `tv.ServerFilesJob`, `movie.ServerFilesJob` |
| Shared episodes across disks (TV, "Media servers") | Second copy | an episode listed under two series (T23) is linked into the second series' folder, reflink then hardlink; when the folders are on different filesystems, a second copy or a symbolic link | `tv.SharedFiles` |
| Set Permissions, chmod Folder, chown Group | off, 755, unchanged | import and library rename: the file gets the folder mode without execute bits, every folder between it and the root gets the folder mode, both the group | `mover.ApplyPermissions` |

Rules worth knowing:

- **A folder that was just listed in full speaks for its own files.** A folder rescanned after a change (the watcher's) or
  read again by an incremental scan marks the files it no longer holds as gone, the same way; a vanished top-level folder
  of an empty root is taken as an unmounted share and marks nothing, and a rescan that would mark more than 50 files
  marks none and asks for a full scan.
- **A file a full scan found gone stops counting as held** (both types): its album or season turns partial or missing and
  is searched for again, unless *Unmonitor deleted* is on. A file with another path still on disk counts; a file found
  again counts again at once. **A mass vanish is held**: a full scan that would mark more than 50 of a root's files *and*
  more than one in twenty of them marks none, says so under the bell, and waits. Run a full scan once the disk is back (an incremental one skips folders
  whose date did not change, as a remounted one's does not), or
  **Accept as gone** on Storage (`POST /rootfolders/{id}/vanished/accept`), which marks what that scan
  missed and runs *Unmonitor deleted*. An offline root is never scanned, so nothing on it goes missing
  (`scan.MassVanish`, `adapters.VanishedFiles`).
  The same hold applies when one folder below the root with more than 100 files would lose more than half of them,
  however small a share of the root that is: a file system mounted inside the root (a ZFS child dataset, say) has gone.

- **The recycling bin is recycle bin** (section 10.8): there is no bin path. Removed files go to
  `<root>/recycle-bin/<date>/`, renamed there, or across filesystems copied, verified and only then
  unlinked; a restore does the same in reverse. A file in two libraries is kept as long as
  either wants and its folders removed only when both say so.
- **The root folder itself is never touched**: no mode, no group, never deleted. Host
  permissions are reported, never corrected (section 20.2); `chmod Folder` must leave the owner
  `7`, or Solarr would lock itself out.
- **Hardlinks share the source's inode**, so a mode, group or date set on an imported hardlink
  changes the download too, as in Sonarr. A symlinked import is left alone: its bytes are the
  source's.
- **An artist folder survives Delete Empty Folders while Create Empty Artist Folders is on**, as
  Sonarr keeps a series folder; empty album folders always go.
- **A group name** is looked up in the container's own group database; use the gid on network
  filesystems or when the name exists only on the host.
- A permission or date that cannot be set is logged, never a failed import.

## Tags written into files

Per library, on the **Naming** page beside the file name formats (widened
2026-09-29). The `tag_writeback` task writes them once enrichment has identified a file: it runs
after every enrichment run that refined albums, after every cover sweep, when the options are
saved, and hourly.

| Option | Default | Writes |
|---|---|---|
| Write MusicBrainz IDs | on | `musicbrainz_releasegroupid`, `musicbrainz_albumid`, `musicbrainz_trackid`, `musicbrainz_albumartistid` (Picard's names, which Navidrome and Lidarr read), **fill-only**: a key the file has is kept |
| Replace existing MusicBrainz IDs | off | the same ids, overwriting a value that differs from the current one (only with the first) |
| Write other tags | off | `album`, `albumartist`, `title`, `tracknumber`, `discnumber`, `date` (the release's year), `genre` (MusicBrainz genres joined by `; `), overwriting what the file says. No track artist: Solarr keeps no per-track credits yet |
| Embed cover art | off | the fetched album cover as a JPEG front cover, only into a file that carries no picture |
| Navidrome profile (D10) | off | also fills `musicbrainz_artistid`, `artist`, `artists`, `albumartist` and `albumartists` (fill-only: what a file has is kept) and writes a `cover.jpg` into each album folder that has no cover file (`cover`/`folder`/`front`, jpg or png); never replaces either | `music.TagWritebackJob` |

The Navidrome profile also fills who made each track (`composer`, `lyricist`, `arranger`, `conductor`, `producer`, `engineer`, `mixer`, `djmixer`, `remixer`, each with `musicbrainz_<role>id`, several values where several people are credited). The credits come from MusicBrainz's relationships, one request per release, by the task **Fetch recording credits** (hourly, 500 releases, only libraries with the profile on, behind every other MusicBrainz request). A file that already names a role keeps it and gets no ids for it. From the same answer each track's `originaldate` is filled with the date its recording first came out, which on a compilation is not the album's date.

**Classical tagging** (per library: **albums with a classical genre**, the default; **every album**; or **off**) writes,
for a matched album and when fill-empty, other tags or the Navidrome profile is on: `composer`, `conductor`, `lyricist`,
`work`, `musicbrainz_workid`, `composersort` (the composers' MusicBrainz
sort names, only where each has one, only ever filled), and for a movement of a larger work `grouping` (the work), `movement`, `movementtotal` and
`movementname` (Picard's places in ID3, MP4 and Vorbis). Empty fields are filled; with **Write other tags** the work and
movement replace what the file says. Where MusicBrainz relates a track to no work, a title like
"Work: II. Movement" is read instead, fill-only and without an id. An album's page heads the movements of a work with
its title. How many movements a work has is asked once per work, for at most 12 works of a release. Works come from
MusicBrainz itself only; the BrainzMash and Servarr mirrors carry none.

The same credits give a music library the facet **Composer** (who composed most of an album's tracks: a list column, a
filter and a sort by surname) and an artist's page the order **Composer** (then year), offered when any release there has
one. Credits are asked for the libraries named above, so other libraries show none.

An album with no matched MusicBrainz release gets only `artist`, `artists`, `albumartist` and `albumartists`, fill-only, when metadata writing or the Navidrome profile is on.

- **Only the library's own root folders**, never a download folder, and never a root that is
  read-only, offline or not writable, whatever the library says (Invariant 69).
- **Only once the album has a release**: a file identified to a release group but no edition
  waits for enrichment to choose one.
- **Written again only when something changes.** `tag_writeback` (`library.db`) keeps a digest
  of what was last asked of each file; new ids, metadata, a new cover or changed options make it
  differ. The helper compares with what the file holds and saves only when a value changes.
- An album showing its artist's photo has no cover of its own; nothing is embedded for it.
- A run writes at most 2,000 files; a large library is written over successive runs.
- The written file keeps its identity: a known path keeps its `media_object`.

## Lyrics beside tracks

A music library's **Lyrics** setting (off by default) lets the `lyrics` task (daily, off at startup) ask LRCLIB (keyless, one
request a second) for each identified track: a synced result becomes `<track>.lrc`, a plain one `<track>.txt`. A track that
already has either file is never asked about and never overwritten; roots that are read-only, offline or not writable are skipped.
Each file is asked once (`lyrics_attempt` in `library.db`); one LRCLIB had nothing for is asked again after 30 days. A run asks about 500 tracks.

## Reverting an import

A revert recycles every file the session placed, then removes the works and editions it created, and only then forgets each unit's placement: a revert that stops part-way (a busy disk, a shutdown) finishes the other units and can simply be run again. Sessions reverted before this was so can have left works with no files behind; a work with no files and no request is removed from the library screen.

## An import cut short

A stop (crash, kill, restart) while an import is placing files is undone, never half kept. Each file is written down in
`library.db` (`placing_file`) before it is placed, and so is every work, edition and item created for it (`placing_made`); the
unit's decision removes those lines in its own transaction. Whatever is still listed at the next start, before the next import or
after a decision that could not be recorded is taken back, and the unit can then be imported and reverted as if nothing had happened
(the pass that links a shared episode into a second series is journalled the same way and ends its lines with the attachment):

| What is found | What happens |
|---|---|
| The download is there, the library file too, both alike | The library file is removed; the download stays |
| The download is gone (a move), the library file is the one written down | It is moved back into the download folder |
| The library file differs from what was written down, or the download is now only a link to it | Nothing is touched; the file stays in the library and the log names it |
| The root folder is not reachable, or the download's folder is missing | It waits, and importing that download waits with it; after 24 hours the file stays in the library |

Files are compared by size and by a hash of their beginning and end. A work is released only when nothing else has a file of it or
wants it. Taking back can itself be stopped and is finished at the next start.

**Not covered**: a power loss or a crash of the whole machine can lose the last lines written, as can a stop in the mode that keeps
the databases in memory. The file is then left in the library, neither catalogued nor removed. Empty folders made for the import stay.

## Name style

A music library's **Names** setting (Naming and tags) chooses which names lead: as MusicBrainz has them (default),
English, or Latin script. Album and track titles come from the release group's **pseudo-release** (English: a tracklist
in English; Latin script: one in Latin script that is not English); the artist's name from the alias MusicBrainz marks
with that locale (`en`, `en_*`; `*_Latn`): only an alias of type "Artist name" or of none, the primary one, else the
only one there is. Few artists have a `*_Latn` alias, so for a name written in another script the English alias in Latin
script stands in; a name already in Latin script stays. Nothing is guessed: without such a source the name
stays as it is.

The artist name chosen here is also the one pages show and sort by: lists, search results, credits and artist pages.
It changes no stored name (`person.shown_name` sits beside it), so identification, search, *Arr sync, folders and tags
keep matching as before; the shown form becomes an alias, the artist page lists the original, and a name typed by hand
stays. The recording credits task applies it, asking MusicBrainz once per artist and style; switching back asks nothing.
One person is shown one way, so where music libraries differ the first choice other than MusicBrainz's is used.
People in film and TV libraries follow the metadata language instead.

The style is used in tags (only as the library's tag switches allow), in the names of files placed by later imports, in
the rename preview, and on the album's page, which shows the album's own title beside it. Album and track titles in
lists stay MusicBrainz's. Folders already there change only through the rename preview.

The names are fetched by **Fetch recording credits and names**: for each album with files, one request for its releases
and one for its artist, both cached, once per album and style, at most 500 albums a run.

