# Duplicate videos

Finding the same video stored more than once, in another encode, size or container (ADR-35).

## Hashing

The probe sweep's last pass takes every video's **Stash phash** (`mediatool.StashPhash`): 25 frames from 5 to 95 % of the
container's length, each read with Stash's own ffmpeg command, laid out 5 by 5 and hashed by goimagehash's `PerceptionHash`
(`adult.md`, "Stash phash"). It is the one video hash: the finder, the import's duplicate check and crossover episodes use it, and
a stash-box server recognises a scene by it. One 64-bit value per file is stored in `media_object.phash`, and
`media_object_stash_phash` remembers each attempt (a failure too) with the size it was taken at, so a file whose bytes changed is
hashed again and an unreadable one is not read again until then. Solarr's earlier own multi-frame hash (ADR-35: nine moments, black
bars cropped, scene cuts) is gone, with its `video_frame_hash` table; the library migration cleared it and copied the phash
already taken. The files that failed it ("no usable video frames") were checked: a file ffmpeg cannot decode past some point
(a truncated download, `partial file`) fails Stash's frame reader the same way, so those stay unhashed until the file is replaced;
a path that no longer exists is not hashed.

Cost: about five times the own hash per file (measured 2026-11-03: 6.8 s against 1.45 s for 1080p, one core), one ffmpeg call per
frame. The pass runs by default; the switch is `scan.video_phash` (default on) under Storage > Duplicates, and
`scan.video_parallel_files` (default 2, 1 to 8) is how many files it reads at once. Raise it on a network share only after measuring.

Two videos are the same when their phashes differ by at most the level's bits and their durations agree (2% or 5 s).
Episodes of one show share an opening but not their 25 frames, and the length gate separates cuts.

## Previews

`scan.video_previews` (default off, Settings > General; turning it on turns `scan.video_phash` on) makes two pictures of each
video from nine moments read for the purpose (the previews keep that reading; it no longer hashes): a single frame (the third moment, 3/10 into the video, at most
720p) and a 3x3 sheet of each moment's most detailed frame (cells fitted into 426x240, 1278x720 for 16:9). Both are colour,
in the video's own shape, uncropped, JPEG. They live in `<config dir>/previews/<id/1000>/<id>-frame.jpg` and `-sheet.jpg`
(`internal/platform/previewstore`), belong to the file (`media_object`), and are listed in `video_preview` with the algorithm
version, so a hash bump makes them again. `GET /files/{id}/preview/{kind}` serves them to whoever may read the file. The web
interface shows the frame in front of each file on a work's own page (each episode row of the Overview tab, the File box of
a movie or scene, every row of the Files tab) and the sheet in look-alike duplicates, unless the person switched Settings >
Web UI > Show thumbnails off. The library lists (grid, overview, table) show no previews. Gap: previews of a deleted file stay on disk.

The pass is a setting, `scan.video_phash` (default off), edited by an administrator under Storage > Duplicates
(`GET/PUT /settings/video-hashing`). Off, nothing new is hashed; hashes already stored still serve the finder, and the
report says so (`hashing_enabled`). The tolerance is `scan.video_phash_frame_bits` (default 10, 2 to 20): the frame
distance at the medium level; exact, high, low and lowest scale it to 0, one half, 1.3 and 1.8 times.
`scan.video_parallel_files` (Advanced, default 1, 1 to 8) is how many videos the backfill reads at once, each already reading three moments at once. One keeps today's pace and is right for a network share; on a local disk three took a file from 1262 to 650 ms (measured). Raise it on a share only after measuring.

Limits: fast action can exceed the cut threshold between neighbouring frames, which leaves a window with one frame (the
offset tolerance is then gone for that moment); hard-coded subtitles that cover more than half a bar row crop the bar away.

## Levels

`level` on the report: `exact` (0 bits between the phashes), `high` (4), `medium` (8, the default), `low` (10), `lowest` (14; added 2026-11-07 because low showed no false positive at 10 bits).
The levels are the only tolerance: the old per-frame setting `scan.video_phash_frame_bits` is gone.

## Finding and resolving

- One library: `GET /categories/{id}/similar-videos`, on the library's Duplicates page; resolving needs manage access.
- Every library: `GET /duplicates/similar-videos`, Storage > Duplicates, administrators only.
- `POST .../duplicates/resolve` (one library) and `POST /duplicates/similar-videos/resolve` (all) keep the chosen file
  and, per other file, either merge it into the kept one (every path becomes a link; the old file waits in the recycle
  bin) or recycle it. Recycling needs no kept file: the request may omit `keep_media_object_id`, and the interface offers Delete on every file and Delete all. A merge across libraries is refused: a merged file would belong to two libraries.

The groups are not compared in the request. The job `library.similar_videos` (task "Compare videos that look alike", nightly, also queued by
the first look at a level with nothing stored and by `POST /duplicates/similar-videos/refresh`) compares every hashed video at each level and stores
the groups (the 1,000 largest) per level in `similar_report` with `computed_at`. A read filters the stored groups to the library's roots and to videos that
still have a live path, re-reads their facts, and drops a group left with one video; the report carries `computed_at` and the screen shows its age.
A rename after the comparison shows the old path until the next run.

A file linked at several paths (one media object, many paths) is one video in a group with a `path_count`, not several copies; a group needs two different files. Found live on the docu library, where 42 of 238 groups were one file listed repeatedly.

## At import

A downloaded TV episode gets its Stash phash and is compared with the hashed files of the series it resolved to,
at the medium level (`SimilarVideos.MatchInWork`). Only a held file of an episode the download is named as counts: a
picture never renames a file. Episodes of one series that share an opening, ending and length hash alike, as close as
0 bits apart (measured on a real library, see "Measured distances" below), so a picture match on another episode says
nothing about which episode a download is.

- The held file below its library's cutoff: the download is placed beside it and the cutoff step keeps the strictly better
  file (a tie keeps the held one), recycling the other.
- The held file at its cutoff: the unit is skipped with `batch.ReasonDuplicate`.
- Each placed file keeps its hash, so the check works without the background sweep for files imported later.

Settings (`GET/PUT /settings/import-duplicates`, administrators, Storage > Duplicates): `import.duplicate_check` (on) and
`import.duplicate_blocklist` (off). Blocklisting covers a download skipped as a duplicate and one the cutoff step recycled
as no better (reason `REJECTED_WORSE`, 30 days). Off, a duplicate download is only removed from the client; a later search
can grab the same release again. Music (Chromaprint is not stored for the library yet) and movies are not covered.

Two limits seen live (2026-11-04, real SABnzbd grabs): a different cut of an episode (a release running about 4% longer than
the held file) is not matched, by the duration gate above and because its frames land at other moments; and SABnzbd's own
duplicate detection refuses a second release of the same episode, so a repeat download of one episode needs another client.

The similarity level opens on **Exact** and remembers the one last chosen (a browser preference).

Settings > General has two buttons that start the on-demand `library.video_pictures` job whatever the switches say: "Generate
missing hashes" hashes every video without a hash, "Generate missing previews" also makes the pictures. On a work's page, a
video file with no picture yet shows a placeholder linking to Settings while previews and thumbnails are both on.

## Crossover episodes

Same-broadcast suggestions between series (`library.Crossovers.Suggestions`) come from two sources: episodes of two
series with one title on one day, and episodes of two series whose files look alike at the medium level
(`crossoverSimilarity`), whatever their titles and days. Both are tested with the finder's phash comparison
(`SameContentSuggestion.FilesMatch`). A pair whose pictures agree on the same day is certain and is linked by the pass
that links certain pairs; on two different days it is only suggested, because one video filed under two series is a
misfiled copy (a remake's folder holding the original's files) as often as a crossover. Episodes of one series are never
paired. Nothing is tested when either episode has no frame hash (hashing off or not yet reached).

## Measured distances

Every pair of the Stash-phashed videos of a real library (2026-12-18), lengths agreeing as the finder's gate requires.
Stash phashes set 32 of 64 bits, so distances are even.

| Pair | Hamming distance seen |
|---|---|
| One video under two series (crossover, spin-off, misfiled copy) | 0 to 6 |
| Unrelated episodes of two series | 10 and up, growing fast from 12 |
| Different episodes of one series | from 0: series with a fixed length and a shared opening collide at 0 to 8 |
| Two releases of one episode (other source or cut) | 4 to 14 |

So the crossover signal uses the medium level (8): it holds every same-video pair seen and stays below the first
unrelated pair. Within one series no level separates episodes, so the import judges copies only for the named episode and
Similar videos flags a group whose files of one series are named as different episodes (`SxxExx`); files of two series
carry different numbers by nature and are not flagged. Two releases of one episode reach 14 bits, so the finder's Lowest
level is what finds them.
