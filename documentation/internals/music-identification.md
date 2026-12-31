# Music identification

> **Level: 🔴 Expert.** How a music file is identified.

How a scanned or imported music file comes to belong to an album. Code: `internal/media/music/matcher.go`
(`music.Matcher`, the one the import and the library scan ask), `matcher_inplace.go` (a scan's passes, per folder),
`inspect_identify.go` (an import unit's chain), `album_match.go`, `album_identify.go`, `album_local.go`,
`edition_choice.go`. `consumer.go` only records what the Matcher answers. `scan_fixture_test.go` measures both over a
fixture library of invented folders, per folder.

## Grouping files into albums

A library scan and an import group a folder's files by one rule, `music.GroupByAlbumTags`; import
reaches it through the `inspect.TagGrouper` the music importer returns, so the walk itself knows no tags.

1. An embedded release id (`MUSICBRAINZ_ALBUMID`) is decisive: one id is one album, whatever its
   album tags, track numbers or artists say; two ids under one title are two editions.
2. Files without one group by album title, a trailing disc marker dropped (`Album (Disc 2)`,
   `Album [CD 2]`, `Album CD2`, but not `Abcd 2`), case and spaces folded. The track artist is not
   part of the key: a compilation without album-artist tags, or an album with "feat." tracks, is one
   album. A title splits by artist only where album-artist tags differ (files without one follow their
   track artist when it is one of them, else the largest) or where the title is a pile of singles:
   different artists, no album artist, track numbers absent or mostly colliding.
3. Such a title group joins the one release whose files all carry its title and whose artists
   (album artist, else track artist) include its own; a file with no album artist also joins a release
   without album artists. A second copy joins as well; album matching places it on the track it copies.
4. A folder of at least three files that all name Various Artists as album artist, carry no release id and repeat no
   album title (a compilation whose tracks kept their original albums' tags) is one group, so it is identified by
   its folder's name or stays one unidentified unit instead of splitting per track.
5. Files naming no album (no album tag, no release id; an artist alone says nothing) join the only
   group there is, else form a last group of their own, which import marks ambiguous. A folder where no
   file names an album falls through to import's structural signals.

Import and, since 2026-12-16, a library scan: an all-audio folder these rules split into more than one group stays one unit
when its own name parses as "Artist - Album" and a MusicBrainz release group of that artist and title
(edit penalty at most 0.2 each; one search, up to three groups' releases read) has a release whose
tracks, hidden pregaps not counted, are within a tenth of the folder's file count (at least one).
That is a compilation of singles, each file tagged as its single; a folder of loose singles names no
release of its size and stays split. The unit carries the signal `named_release` with the release
group, which album matching then always scores, and the files' own ids no longer answer for it: only
the whole tracklist identifies it (`music.FolderRelease`). A scan asks it only of a folder none of whose files its
embedded ids or a media server identified, and matches the folder album by album as before when the named release
is not identified.

Import only (2026-12-04): a unit no tracklist fitted (a vinyl rip whose lengths differ from MusicBrainz's)
whose fingerprints name two or more release groups equally (an album and a compilation holding the same
recordings) is settled on the one of those groups the folder's name names, confirmed the same way (title,
artist, track count). When the folder names several of the tied groups (an original and its reissue in a
group of its own), the folder's year must match exactly one group's first release year; otherwise the
unit stays tied and goes to review. The choice carries the evidence `tie_break` = `folder_name` and the
tie-break confidence 0.90, so it commits at the default threshold and never above an untied match
(`music.BreakTieByFolder`).

Chosen 2026-11-19 by running the earlier scan rule, the earlier import rule and this one over the
tags of the local test library and of a random sample of a full library. This rule changed no folder
of the sample and four of the test library, each toward the other pipeline's tested behaviour: a
disc-marked set scan split in two, a box set under one release id scan split per track artist, a
compilation import split per track artist, and a deluxe disc without ids beside its standard release,
which import kept apart and scan, like this rule, keeps with it.

## Passes

A scan batch is one directory's files. Each pass only sees what the previous ones left.

1. **Embedded MBIDs**, per file (`MBIDIdentifier`). Each distinct release group is looked up once
   per folder (cached; enrichment needs it anyway): a merged id is stored as the group it was
   merged into; a retired one, 404 at every source, is recorded `retired` and the files go on to
   album matching like untagged ones. An unreachable source trusts the tags.
   A release id without a release group id is resolved to its group once per folder (`ReleaseGroupOf`:
   MusicBrainz `/release/{id}?inc=release-groups`, the proxy's `/album/{release}` redirect), so the
   album is keyed as a followed one is; an unknown release is `retired` as above, an unreachable source
   leaves the files `failed` for the next scan rather than adding a second album keyed by the release.
   A merged *release* id is followed by enrichment instead: the edition takes the new id and keeps the
   old one as a lower-confidence alias, so files still tagged with it resolve to the same edition
   (tag write-back writes the new one). A placeholder that turns out to be an edition the work
   already has is folded into it (`foldEdition`).
2. **Album matching** (a release the files name -- their album tag as written, else their
   folder -- beats one they do not, whatever its release type): the remaining files, grouped into albums (below), scored together against
   whole release tracklists. A group that fits nothing as a whole while its track numbers
   collide is split by the track total each file claims ("3/10" against "3") and each part
   matched alone: an album's first half and its single's remixes under one album tag.
   Identified → every file the release has a track for gets the release group *and* the
   release (edition); a second copy of a track is placed on the track it copies, uncounted; a
   file it has no track for is recorded `unplaced`, matched once more
   against the other albums the folder's identified files name, and otherwise left to the later
   passes, where the folder's siblings usually join it — unless they disagree, as beside a
   single's own tagged files. Ambiguous → queued with the rival albums. Anything else → next pass.
3. **Per-file text search** (`SearchIdentifier`): the older title-only match. It never answers
   an album the album pass found no track for this file on: that is the tag claim the tracklist
   already contradicted.
4. **Fingerprints**: what is left is fingerprinted, named by AcoustID and matched as an album
   with those names (see below); a named file titled as a track of the album the folder's identified
   files agree on (the same title rule as below) is left to the passes after, never matched alone to another album. Skipped,
   and recorded as skipped, with no API key configured.
5. **Track by track** (`track_match`, 2026-09-27): a file whose folder settled as no album --
   a playlist, a track Lidarr sorted into the wrong album folder -- is identified on its own.
   Its recording is the one its fingerprint or embedded recording id names, else a recording
   search by artist and title within 5 s of its length. **The folder is a hint, never a
   certainty**: of every release group that recording is on -- the folder's own included, when
   another of its editions carries the track the matched edition lacks -- the album the folder,
   the album tag or the identified siblings name wins; otherwise a studio album before an EP, a
   single, then a compilation, live, remix or DJ-mix release, the earliest first. A file stays
   with the album its siblings agree on when that album has a track of its title -- descriptive
   qualifiers aside, never a mix, live, instrumental, demo or acoustic one, another recording, or when only a title search points elsewhere (one standard, many takes); a fingerprint or an embedded recording id
   of a song the album lacks moves it. An ambiguous album stays queued.
6. **Folder siblings**: an unresolved file joins the one album its identified siblings agree on,
   at a confidence of 0.5 -- with nothing contradicting it, the folder is the best hint left.

A file identified to another album than its folder's is not moved by the scan: the library
rename (Settings -> the library's naming, "apply to library") previews and moves it.

Import runs the chain per unit, then `RefineUnitByAlbum`, which replaces anything but an
embedded-MBID answer with an album match. An embedded release alone is rekeyed to its release
group the same way; unknown, the unit is album-matched; unreachable, it goes the way of any
unidentified unit (Review, or an unverified album) with no candidate keyed by the release (found
2026-11-20: a grabbed album became a second album and the followed one stayed missing).
Enrichment's edition choice for a work identified without an edition uses the same scorer
(`chooseRelease`): the best release a file fits, else the best-ranked release with a tracklist,
logged as not fitting, so the album never waits for metadata for ever.

An edition with more than four and a half times the tracks of the album's smallest official edition (six tracks at
least for an album, so a promo sampler does not measure it) is a box set and never picked by itself; choosing it by
hand works and nothing owned changes. Where the files on hand outnumber what every other edition holds, they are
the box set, and it is chosen as any edition (`chooseRelease`).

## Recall

Up to 10 release groups per folder, in evidence order: the release group the identified
siblings agree on; an artist + album search (the album tag cleaned of edition noise, and raw
when that differs — "(2008 mix)" is part of a real title); then, when the tags are missing or
recalled fewer than two groups, recording search on up to four track titles, keeping the five
release groups most tracks appear on, studio albums before compilations; last, the album the
folder names, when it differs from the tag — a malformed tag can hide the title — never counted
as the tags' recall, since a folder name misreads easily ("Mazotuz - The Remixes!"). Every release of each
group is scored. Releases and recording searches are cached like everything else.

The search index still lists merged release groups under their old ids, so one album can be
recalled twice and tie with itself. A release belongs to exactly one group, so two groups
sharing a release are one: it is scored once, under the id a lookup of the later one answers.
The artist is compared against both the credited name and the artists' own names, from search
and lookup alike ("Tupac" credits 2Ibe, "Gohudo" credits Gohudo Cosicatebi).

## Exact ids

Files that carry an ISRC tag, or a Spotify track link in their comment or URL tags, recall by id as well as by name.
Up to five files of a folder are resolved. An ISRC is asked of the recording search (`isrc:<code>`), whose answer
lists every release of the recording with its release group; the `/isrc` resource answers none. Every source that
searches recordings is asked in the library's provider order, and one that finds nothing passes the question on. A
Spotify link goes through the owner's Spotify credential to the track's ISRC and the album's barcode. The release
groups holding the most resolved files, at least 60 % of them, are scored like every other candidate; an id never
settles an album by itself, and a single holding one code of twelve loses to the album. A lookup that fails for another
reason than an unknown id is logged once per folder.

## Scoring

The method is Lidarr's distance as DroppedNeedle adapted it. A distance is the weighted mean of
penalties in [0,1].

Per file against per track: title (weight 3, normalised Levenshtein), length (2; free within
10 s, full at 40 s), position (1; absolute or per-disc), recording MBID (10). When at least
half the files share their disc and track with a different song, every disc claim in the folder
abstains: a three-disc set tagged disc 3 throughout is otherwise scored as if two of its discs
were misplaced. Copies of one song sharing a number prove only duplicate files. Files and tracks
are paired by optimal assignment (`match.Assign`), unpaired at cost 2.

Per release: artist (3), album title (3), year (1, over ten years), each pair's distance (2),
unmatched files (0.9), release type (3: album 0, EP 0.3, other 0.5, compilation or live 1).
The album title is the best of the tag, the cleaned tag and the folder's album name.
Missing tracks are never counted, so a partial album still matches its own release.

A value read from the path instead of a tag counts at half strength. The artist is read from the
tags, then the file name ("Artist - 03 - Title"), then the folders. A value that says nothing —
a placeholder such as "Unknown Artist", or a Windows short name such as "DORA9E~V" — gives way
to the next source, and abstains only when no source says more.

## Recording identity

One evaluator (`identify/match`, `AnotherRecording`) says whether two titles of one song name two recordings; the
folder-sibling rule, the track search, the part alignment and the release search all ask it.

- A qualifier in brackets, or after a dash or tilde when it reads as a version, names another recording when it holds a
  version word (mix, live, instrumental, demo, edit, extended, sped up, "X's Version" and so on). The whole qualifier is
  compared: two mixes or two live takes differ. Remaster, album version and credit qualifiers say nothing.
- Titles whose numbers disagree ("Vol. 2", "Vol. 3") are two recordings. Years are ignored.
- MusicBrainz often keeps the venue on the release, so where a fingerprint or the album vouches, a live named on one
  side only is the same recording; where a length agrees too, so is an edit.
- A part that names a version is never filled by a file without it; a file naming more than a plain part may fill it,
  after the part's own recording.
- A tribute, cover or karaoke act the files do not name is never taken for the artist.

The add search applies the same words to order its results: a tribute, karaoke or re-recorded hit the query did not name is listed after the rest, never dropped.

## Writing systems

Fullwidth and halfwidth forms, Traditional and Simplified Chinese, letters spaced out one by one and a Cyrillic "Я"
set into a Latin name read alike, and a title written in kana alone is compared in Latin letters. Where two writing
systems meet and nothing bridges them, the comparison is **unknown**, never a mismatch: a title or album name is left
out of the distance, and an artist passes the gate but ranks behind one that reads alike. Length, position and
recording ids then speak alone, and a folder still needs two supporting tracks.

## Decision

A release is **accepted** when its distance without release type is at most 0.20, at least 60%
of the files pair, the artist is plausibly the credited one, at least two files (one for a
single file) are supported by a close title or a matching recording, and no more than a
quarter of the files are **contradicted** — a same-named track whose length is more than 30 s
off, or a different recording MBID.

Accepted releases rank by distance, then official, track count closest to the folder, earliest
date. The best is **identified** unless a different release group's best is within 0.05, which
is **ambiguous** — except that an official release beats a rival known only as a promo or
bootleg, and a best release the folder fills exactly (every file paired, as many files as
tracks) beats rivals it only partly covers: 12 files are the 12-track album, not 12 of a
26-track compilation of the same name. Completeness never lifts a worse fit over a better one.
A perfect fit (distance 0: every claim agrees) beats any rival some claim contradicts, and
the album the folder's identified files agree on beats any close rival: their embedded ids
outweigh a tracklist near-tie for one untagged neighbour.
Nor is it ambiguous when every close rival holds the best's tracklist — as many tracks, every
file on the same recording: that is one album catalogued twice, decided by the ranking above. A contradicted folder falls through to text search rather than being queued: two
real singles were longer edits of the catalogued recording.

DroppedNeedle also refuses a win when the runner-up leaves some file without a supported
counterpart; its code does the opposite of its own docstring there, so that clause was not
taken.

## Confidence and precedence

Every identification carries two things (2026-09-24). **Precedence** is what kind of evidence it
is — asserted (an embedded MBID, a person's choice) > matched (a folder against a tracklist) >
searched (text or AcoustID lookup) > inferred (a folder sibling) — and alone decides that a
guess never outranks an assertion. **Confidence** is how likely it is to be right, calibrated on
the measurements below, and alone is compared with the one threshold,
`import.auto_commit_confidence` (0.90), for scan and import alike:

| Evidence | Confidence |
|---|---|
| Release group MBID / release MBID / recording MBID tag | 0.98 / 0.97 / 0.80 |
| Album match | 0.99 − 0.5 × distance (0.89 at the 0.20 accept limit) |
| Clean text search | 0.95 − 0.5 × distance |
| AcoustID | its own score |

An identified album below the threshold is held for review like an ambiguous one. Before this,
album matches were squeezed under 0.68 to rank below tags and then bypassed the threshold
entirely, so the setting did nothing for most imports. Scanning the test library gives the same
identity for all ~1,100 files before and after.

## Placed by a clear lead

A candidate no rule of its type placed is still placed when it is **clearly ahead** (`model.LeadRule`, every media type): it
scores at least 0.75 and at least 0.15 more than every other candidate. Never alone, never when a hard fact speaks against
it (another year, maker or sequel number, a length it cannot have, an id of the file's own that names nothing), never when
the next one is the same title and year under another id. The per-library setting `identification.clear_lead` (on) turns it
off. Where another media type also offers a reading, its candidates join the pool (`LeadRule.Rivals`): a second opinion
raises the threshold and so uses the rule only with those readings to weigh. An import defers the rule (`MatchRequest.DeferLead`) until
the other types were asked; a library scan asks every type for a file none of its own rules placed. It never places a file another
type reads about as well; it waits in Review with both (`batch.WeighOtherTypes`). The evidence is
`clear_lead: "<best> <next>"`.

For films, series, scenes, books and comics the score is `match.Fit`: 0.8 × title similarity cubed, plus 0.15 for the same
day, 0.08 for the same month or bare year, 0.05 for a year off by one, 0.1 for the same maker; the same maker on the same
day scores at least 0.85. Music uses its own confidence.

## The record, and the manual decision

Every run for a file its embedded MBIDs did not settle is stored (`identification_attempt`,
the newest five per file): the outcome — `identified`, `queued`, or `retry` after a lookup
failure — and each pass in order with its outcome and the candidates it weighed. A candidate's
evidence is structured: `title`, `artist`, `release_type`, `edition` and its `edition_title`,
`edition_date`, `edition_country`, `edition_status`, `edition_tracks`, `files_matched`,
`files_supported`, `distance`, `accepted`, `contradicted`, `recall`, `outcome`.

A queued file's **Review** page (`/unidentified/<media object>`,
`GET /library/unidentified/{id}/attempts`) shows the latest run pass by pass, every candidate
with its evidence, and lets the user pick any album, not only the top guess. An import unit
waiting for a decision shows its candidates the same way.

## What import keeps

A unit album matching identified is committed with the release it matched as the edition, and
each file is named from the track it matched rather than its own tags. Multi-disc releases
therefore name files `Artist - 1-06 - Title` (`music.TrackPosition`); single-disc releases keep
`Artist - 06 - Title`, so an existing single-disc library still proposes no renames. Without
this, enrichment chose the edition again from tags alone and picked a 15-track release for 17
matched files, and a 3-CD set put three files numbered `06` in one folder (found 2026-09-17).

## Fingerprints (AcoustID)

The last pass, for files no earlier one could name. Every still-unidentified file in the batch
is fingerprinted in one `fpcalc` call, each fingerprint is looked up, and what comes back is a
*name* — artist and title — not an album. Those names then go through the same album matching
pass 2 uses: whole tracklists, scored together, seeded with the release groups AcoustID named,
most agreed-on first. AcoustID identifies; the ordered metadata sources supply the data.

Asking a single file which album it belongs to is unanswerable: one recording appears on its
album, its single, and every compilation since. A folder answers it, which is why this pass
matches albums rather than files. With no album lookup configured it falls back to per-file
matching, which can answer only when AcoustID named exactly one release group.

Two rules earned by measuring against the real service (2026-09-18):

- **The folder outvotes a wrong link.** AcoustID's database is crowd-contributed, and a real
  Heka track came back with a recording by a band called Badtown Boys listed *first*. The
  artist most of the folder's files name decides which candidate each file is; one file cannot
  tell which of its own candidates is the wrong one.
- **The recording id is never asserted.** AcoustID names every recording MusicBrainz holds of
  one performance. Passing one of them to the matcher refutes every release that uses another
  — which is what happened: the correct album was rejected for all 12 of its tracks. Only the
  names and the file's own decoded length are used.

A match below 0.70 is dropped, and a match naming nothing identifies nothing. A work the
matcher identifies is named after its release group, not after the folder it sits in: an
untagged rip lives in "Ripped/CD01", and that is a fact about our directories, not the record.

It needs two keys, both entered under Settings → Metadata and stored sealed in `settings.db`,
neither ever returned by the API:

- the **application** key, free from https://acoustid.org/new-application (`metadata.acoustid.api_key`);
- the **user** key from your own account page, https://acoustid.org/api-key (`metadata.acoustid.user_key`,
  `PUT /metadata/providers/acoustid/userkey`). From 1 January 2027 AcoustID refuses a lookup without it
  (error 21, announced on blog.acoustid.org on 19 November 2026).

Without a user key the lookup is sent with the application key alone; once AcoustID refuses that, the pass
reports itself disabled until a user key is stored, and health names the missing key from the start.

With no key the pass reports itself disabled and does not fingerprint at all, so identification
keeps working with one fewer pass. Switching `metadata.acoustid` off does the same with a key
stored; switching it back on re-runs every file it skipped.

Every file's outcome is recorded on its own identification attempt, including
`fingerprint: disabled_no_key`: a file skipped for want of a key is not a file AcoustID had no
answer for, and only the record tells them apart once a key is entered.

The `meta` parameter is a **space**-separated list. Sent with a literal `+`, AcoustID answers
`ok` carrying bare AcoustID ids and no metadata rather than refusing, and every result is then
discarded as naming nothing.

## Lookup priority

MusicBrainz, BrainzMash and the Lidarr proxy each have one rate-limit bucket. Inside a bucket
a due request goes to the most urgent waiter (`httpx.WithPriority`, set by
`musicbrainz.Provider` from the caller's `Priority`): interactive, then identification, then
enrichment, backfill and refresh. A user's lookup therefore never queues behind a scan.

A bucket paces requests; it does not overlap them. BrainzMash answers in about a second, so a
sweep asking one album at a time reached under 1 req/s of its 10. Enrichment therefore asks a
batch's albums eight at a time and applies the answers one by one; their descriptions come from one
Wikidata request per batch (its action API wants serial requests, so volume goes in batches) and
Wikipedia summaries fetched in parallel. The artist photo and
biography backfill takes a configurable number of artists per run (Settings -> Metadata,
default 200).

## Measured, 2026-09-17

`/storage/media/music`, ~170 folders, ~1,100 files. In the 122 folders whose files agree on an
embedded release group, every MBID was hidden and the result compared against it:

| | Correct | Wrong | Unresolved |
|---|---|---|---|
| Text search per file, folder agreement | 105 | 0 | 17 |
| Album matching alone | 120 | 0 | 2 |
| Album matching, then text search | **122** | **0** | **0** |

The chosen edition equalled Lidarr's in 102 of 120; the rest were pressings with the same
track count and distance, differing only in country or date. Of the 47 folders without an
embedded release group, 46 were identified — all plausible on inspection — and one, a
74-track box set fitting two catalogued box sets within 0.007, was ambiguous.

## Unverified albums

An Import-screen run with **Add unrecognised folders** ticked (off unless asked; not in a preview, and never
for a finished download) still adds a folder nothing identified. It is placed like any album and named
by its own tags, else by its folder read as a release name. Its identity is `local:album`, keyed by the
source folder and the album name, so the same folder imported again is the same album and two
folders with the same sloppy tags stay two. The artist is credited as `local:artist`. The album is
**not monitored** and carries an "Unverified" badge in place of a track count.

The unit stays queued in the import's review. Committing it there with a candidate moves the placed
files onto that album (they are not placed a second time), deletes the unverified album unless a
person added it, and leaves the paths to a rename preview.

A **library scan** does the same for a folder in which nothing at all was identified: one unverified
album per folder, while every file also stays under Unidentified. Resolving a file there (or a later
scan identifying it) takes it off the unverified album, which goes with its last file unless a person
added it. The badge shows on the album page, posters, the albums table and the artist page.

"Identify as..." places a held unit as the album named whether identification found candidates or none. It and a
file's manual resolve are one form (`web/src/app/IdentifyAs.tsx`); the resolve goes through the file's library's
`media.PlacingFiles`, so a TV file is placed by series, season and episodes through the same request.

The other media types read the same setting: their folder-to-title rules report `FolderExactMatch` (1.0), `FolderSettledMatch`
(0.95, a title told apart by episode numbers) or `FolderLooseMatch` (0.9, near title, year off by one), so raising the setting sends
the looser rules to Review.

## A release group no source knows any more

Enrichment finding a release group 404 at every source queues the album's files in Review with the retired id as a hint and records
an attempt, so the history agrees with the queue. An identification is not taken away for want of a better one: the album stays as an
unverified album (D6), unmonitored, under the name a scan of its folder would give it, with its files. Only a person's wanted album
gives up its files and stays wanted.

An automatic refresh rescans only the folders of files that met no track of a wanted album; a person's refresh reads them all.

## Release-name parser

`internal/identify/parse` ports the vocabulary and cascades of Lidarr's `Parser.cs` and `QualityParser.cs` (ADR-18, commit in `ATTRIBUTION.md`):
music identity, the quality vocabulary and the media-type-independent regexes. Captures land on `model.Attributes`' orthogonal fields, never on
Lidarr's flat quality enum (ADR-18, ADR-40). The golden corpus in `testdata/releases` is the proof; there is no .NET runtime to compare against.

- **RE2 rewrites.** RE2 has no backreferences or lookaround. Each pattern that used one is an explicit two-pass match: match without the
  assertion, then check the neighbouring bytes (`versionRe` checks the three bytes before "v2" so "MP3" is not a version; the air-date regexes
  check the bytes around the date so an 8-digit id is not one; `NormalizeRegex` skips a filler word at either edge of the string).
- **Release group.** The original `ReleaseGroupRegex` reuses a group name across alternatives and uses lookahead. The rewrite collects every
  `-token` and `[-._ ]\[token\]$` candidate, drops those with a codec word after them and takes the last, as `MatchCollection.Last()` does. A name
  ending bare in a codec word is its own group, as in the original. A candidate that is wholly a codec or source name is never a group.
- **Differences from upstream.** The artist portion is stripped before group extraction (a hyphenated artist such as "Vay-K" would collide with
  the dash-token scan), so a bracketed anime sub-group is recognised only at the start of the album segment. The leading-artist alternative of
  `CleanReleaseGroupRegex` is not carried: `extractReleaseGroup` already takes the last valid candidate, and a leading strip risks eating a dash
  inside an artist name. The artist/album segmentation is the project's own; it measured more accurate than `ReportAlbumTitleRegex`.
- **Segmentation.** A lone remainder is checked first for a plain-dash scene-tag tail after the artist (`findUnspacedTagRun`, which fires only
  where the following token is recognised vocabulary or a bare barcode, and skips a year range such as "1969-1982"). `stripNoiseSegments` works
  from the end, trims word by word and drops the group by exact match on the group already extracted from the uncleaned title. Phrases are
  matched by whole word, never substring ("ep" inside a title word, "album" inside "Random Album Title").
- **Claims.** A container (M4A) is claimed on `Attributes.Container`, not as a codec. A barcode run is discarded from the title and not stored;
  `EnrichJob` sets it once a release is matched. Bare fixed-rate MP3 numbers ("320") and scene abbreviations (VLS, CDM, CDS) are public format
  conventions, not upstream code.

## Video works in a music library

A scan of a music library includes video features beside sound (`music.IsMusicFile`; extras and sample folders stay out).
`Consumer.observeVideos` registers each video and makes it one unverified work of media type `music` and subtype
`Concert video` or `Music video`, identity `local:video` keyed by the file path without extension, credited to the artist
named by the tags, the `Artist - Title (year)` file name or the parent folder, unmonitored, and left in the Unidentified
queue. The subtype follows the library kind (Concert videos, Music videos) and otherwise the running time (25 minutes or
more is a concert). `InspectVideo` is the pure part. The works are listed on the music module's Videos level (`Level.Subtypes`, a generic subtype filter of the works query); the Albums level (`Level.ExceptSubtypes`) and an artist's discography leave them out, and the Videos level counts from the per-subtype counters (`works.subtype.<subtype>`, written by `CategoryCounters`; a level cut by subtype adds or subtracts them, so Albums does not count videos). An import of video files (`Importer.ImportBatch`) queues a unit of video as such, never matching it as an album, and with unidentified units added places it through `Committer.CommitVideoUnit`: `Artist/Artist - Title (year).ext` under the library's artist folder format, one `local:video` work per file, credited to the artist, no wanted item; `Importer.Fit` rates a video-only folder possible, below a movie library. A unit with several videos reports only the first work in its placement. 

`IdentifyVideo` names a video from MusicBrainz before it is recorded (scan and import alike; the same 0.90 threshold,
and a second candidate within 0.05 leaves the choice to a person). A music video searches recordings flagged `video`
(`SearchVideoRecordings`, `video:true`) of the artist: the work is keyed `musicbrainz-video-recording` by the recording
and also holds `musicbrainz-video-album`, the earliest release group of that recording (id `<release group>/<recording>`, since a provider id belongs to one work and an album holds several videos). A concert searches release
groups of the artist with the secondary type Live: the work is keyed `musicbrainz-live-video` by that group (a claimed
year more than one off the album's costs 0.15). Confidence is one minus the mean of the title and artist edit penalties;
a claim without an artist is never committed. Sound already in the library is not re-examined: a video recorded before
this lookup existed stays `local:video`.

Videos on the pages: `GET /people/{id}` returns the credits whose subtype has a level of its own as `videos`, apart from `credits`, and the artist page lists them under their library with the shared Play button (`WorkStart`) and preview picture. An album page lists the videos tied to its release group through `GET /works?linked=provider=prefix,...` (any provider id starting with the prefix: `musicbrainz-live-video` is the release group itself, `musicbrainz-video-album` is `<release group>/<recording>`).

Music videos are wanted only where a library asks for it. The library's switch (`category_music_videos` in settings.db, edited from Settings > Libraries > Metadata through `PUT /categories/{id}/metadata-sources` field `music_videos`) is its stored choice, else on for the kinds `concert_videos` and `music_videos` and off for every other kind; `Snapshot.WantsMusicVideos` answers it. With the switch off a video work is shown and played but never wanted. With it on, the Wanted list, the Wanted counter and the category search walk (`ListIncompleteDesiredItems`) include video works that have no `work_part`: `library.WantedVideos` carries the libraries with the switch on and the video subtypes, and a desired item counts only when its own library is among them.

Where the switch is on the whole acquisition chain handles videos. An artist follow (`Following.FollowCandidates`) adds, beside the albums, the artist's music videos (recordings found by `arid:<mbid> AND video:true`: `musicbrainz-video-recording`, also `musicbrainz-video-album` = `<release group>/<recording>`) and concert films (live release groups with a release on a video medium, DVD, Blu-ray, VHS and the like: `musicbrainz-live-video`) as monitored works of one file each, credited to the artist, in the shipped movie quality profile `Movie HD 1080p` (`VideoProfileFor`, set as the item's own profile); `musicbrainz.Provider.ArtistVideos` reads and caches the list, and a run adds at most 50 missing videos (`videosPerRun`). `Search` hands a video item to the shared `works.Search` with `videoSpec` (a release is the video when its name carries every word of the artist and of the title, the year within one; queries are "artist title" with and without the year, asking the movie and audio/video categories besides the library's own); with the switch off the item is reported as not searchable. An import of one video file grabbed for a wanted video (`ImporterConfig.WantedVideo`, from the acquisition's item) is that work whatever the file says, and `attachVideoFile` fills its item, as it does for a scan that names a video already in the library; where the switch is off the scan keeps unmonitoring the video works it records.
