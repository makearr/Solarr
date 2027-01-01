# Import rules

> **Level: 🟡 Advanced.** What an import accepts, and why.

What Radarr and Sonarr check before they import a downloaded file, and where each check lives in Solarr
(`internal/importing/rules`, ported from their import specifications; `ATTRIBUTION.md`). Every rule is a pure function of facts
the importer passes in and answers with a `model.Rejection` or nothing.

| Radarr / Sonarr rule | Solarr | Where it is applied |
|---|---|---|
| Hidden `._` file | `rules.HiddenFile` | `inspect` classification: junk, never imported |
| Dangerous (`.arj .lnk .lzh .ps1 .scr .vbs .zipx`) and executable (`.bat .cmd .exe .sh`) files | `rules.Extension` | `inspect` classification: junk |
| User-rejected extensions | `rules.Extension` with a list | not yet a setting |
| NotSample (runtime under 15 s / 90 s / 5 min / 10 min by the expected length; zero length; `.flv .strm .iso .img .m2ts` skipped) | `rules.Sample`, `rules.RejectSample` | TV importer (`Importer.screen`); the movie importer |
| HasAudioTrack | `rules.HasAudio` | TV importer; the movie importer |
| NotMultiPart (movie: `cd1`, `part 2`, `disc A` beside its sibling) | `rules.MultiPart` | the movie importer |
| NotUnpacking (`_UNPACK_`, `_FAILED_` folders) | `rules.Unpacking` | TV importer; the movie importer |
| FullSeason (one file named as a whole season) | `rules.FullSeason` | TV importer |
| SplitEpisode (one episode split over files) | `rules.SplitEpisode` | TV importer |
| EpisodeTitle (never / bulk season releases / always; TBA or empty, aired within 48 h) | `titleWait` in `internal/media/tv` | TV importer, by the library's **Episode Title Required** (always, the default; whole-season releases only; never): see `tv.IsTBA`, `TitleWaitAfterAiring` |
| MatchesGrab (episodes outside the grabbed release) | `rules.NotInRelease`, `rules.Unexpected` | pending |
| MatchesFolder (episodes unexpected by the folder name) | `rules.Unexpected` | pending (unimplemented in Radarr) |
| AlreadyImported (history by download id) | acquisition state per client reference | the poller |
| FreeSpace / MinimumFreeSpaceWhenImporting | the per-root free-space gate (`min_free_bytes`) | placement |
| Upgrade (not a quality or revision upgrade) | the strict-upgrade judge (Invariant 72) | search, RSS and the cutoff check |
| GrabbedReleaseQuality | log only upstream | not ported |
| UnverifiedSceneNumbering | TheXEM's map, read before placing (`sceneNumbers.partKeys`) | not ported as a rejection |

A file ffprobe cannot read is let through (upstream holds it): the tool is optional.

## Files a series' numbers cannot place

A scan takes a second look at a series folder's leftovers (`internal/media/tv/secondlook.go`). A file with no number is placed
when its name, or the part after the last " - ", is the exact title of one episode; two episodes of that title, or a near match,
stay in Review. A file numbered past its season's end (S01E19 of a season of 18) is never placed by itself: Review offers the
episode the number counts on to, "Duplicate episode: a second copy of S02E01" when that one is held, and picking it (with the
whole folder if asked) adds the file there, where the Duplicates report lists both copies and can link them.

## The name stage: a match before any file is read

The import job lists every unit first (folders and file names, no content read), records each as "Identifying", then asks the
library's importer for `NameMatches`: the work each unit's folder and file names alone resolve to, through the same resolver
the identifying pass uses but without nfo, tag, fingerprint or archive reads (music searches MusicBrainz with the folder's
artist and album). A match of at least `batch.NameMatchFloor` (0.90) is shown on the provisional unit (work and title) at once.
The identifying pass then reads the files as before; when it settles on another work than the names did, the unit is held in
Review (`batch.ReasonNameDisagrees`) instead of committed. Agreement commits as usual and stays revertible.

## A source that did not answer

A held unit that found no work while a source it asked was paused, refused or unavailable is not "nothing found". Its
reason is `SOURCE_SILENT|<source>|<until>` (`library.SilentReason`), which Review shows as a sentence. The
`import.place_unplaced` sweep matches such units again once that time has passed, one batch per session and library;
a unit a person has since decided, or whose session was dismissed or reverted, is left alone.

`httpx` records the silence: `httpx.Listen` collects the sources that did not answer the calls made under a context,
and `batch.Listening` gives each unit its own. A type that answers a search from memory calls `httpx.Heed` with the
kept error. Files brought for a known item are not matched again.

## A file whose names say nothing

When neither the file nor any folder above it names anything (a made-up post name, `00001`, `title_t03`), a library scan
reads the video's own title from the container instead, for films, series and scenes. A title without any number is not
used, being as often an advert, and ids from an nfo still come first.

## Which folder names a correction learns

A file's own name, and a folder name only when that folder is the release: not the source folder of an import unless it
was grabbed as that release or reads as the release its one unit's files are (`learned.ReleaseRoot`), not a folder
several units of the import lie in, not a folder that holds files of another work, never a generic name. A unit whose
work an earlier correction named carries the reason `LEARNED`.

