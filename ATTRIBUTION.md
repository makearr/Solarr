# Attribution

Solarr is licensed **AGPL-3.0-or-later** (see `LICENSE`).

This file records third-party code incorporated into Solarr and the obligations that come
with it. **Update it in the same commit as the code it describes** — reconstructing provenance
later is unreliable, and AGPL-3.0 §5 requires that modified files carry prominent notice.

---

## Incorporated code

### Books that are not the book — from Bindery (MIT) and LazyLibrarian (GPL-3.0)

- `internal/identify/parsebook/whole.go`: the shapes of a multi-book release from `internal/indexer/pack.go` of Bindery
  (`aa4f53a`, MIT, Copyright (c) 2026 vavallee), and its usenet fragment and video tokens (`usenet_fragment.go`,
  `content_filter.go`). Changed: a marker counts only when the wanted title does not say it; the trilogy, bare-range and
  title-list rules are Solarr's.
- `internal/identify/match/derivative.go`, book words: the guide, sample and summary kinds of LazyLibrarian's
  `lazylibrarian/samebook.py` (`e606d90`, GPL-3.0) and Narratarr's search filter, as phrases.

### Audio claim spellings — from Lidarr (GPL-3.0)

- `internal/identify/parse/spellings.go`: the shapes of `src/NzbDrone.Core/Parser/QualityParser.cs` and the rows of its
  fixtures (`418eef9`): WEBFLAC, FLAC24, Ogg quality steps, "@256", WavPack, tracker tags. Changed: rewritten into the
  form Solarr's vocabulary reads, with invented names in the tests.

### Release-name rules and words — from the group's upstream projects (2027-01-01)

Ported are patterns, word lists and test shapes; the program around them is Solarr's own, and the tests use invented names.

- **Pre-release and whole-disc sources**: Radarr `src/NzbDrone.Core/Parser/QualityParser.cs` at `7060903` (GPL-3.0),
  `SourceRegex` (cam, telesync, telecine, workprint, screener, regional, DVD-R) and `BRDISKRegex` (narrowed: a codec alone makes no disc), into
  `internal/identify/parsetv/prerelease.go`. Changed: words that are also title words count only behind the year or the
  resolution, and HD DVD alone no longer marks a disc.
- - Bazarr, `custom_libs/subliminal/score.py` at 5406d98 (GPL-3.0): the equivalent release groups; the source families and edition penalty follow its scoring, rewritten.
- **Release date layouts**: Whisparr `Parser/Parser.cs` and its `ParserTests` at `61176a2` (GPL-3.0), date patterns and studio placements, as shapes for `internal/identify/parseadult/date.go`.
- **Series title patterns**: Sonarr `Parser/Parser.cs` `ReportTitleRegex` at `47a6448` (GPL-3.0), regenerated into `internal/identify/parsetv/patterns.go`; two guards kept so a release year is no episode number.
- **Language words and codes**: Radarr (`7060903`) and Sonarr (`47a6448`) `Parser/LanguageParser.cs` (GPL-3.0) into `internal/identify/parsetv/languages.go`; the codes count only behind the year or resolution.
- **Streaming service tags**: Bazarr `libs/guessit/config/options.json` (guessit, LGPL-3.0), the codes that are no
  ordinary word, added to the service pattern in `internal/identify/parsetv/claims.go`.
- **Genre spellings**: beets `beetsplug/lastgenre/aliases.yaml` at `675c129` (MIT) into
  `internal/media/music/genretree.go`; LazyLibrarian `example.genres.json` at `e606d90` (GPL-3.0) into the book and
  comic trees. Changed: only spellings of genres the trees already hold.
- **Quality spellings**: Radarr `Parser/QualityParser.cs` at `7060903` (GPL-3.0), web and Blu-ray alternatives, into `internal/identify/parsetv/claims.go`.
- **Release groups**: Radarr `Parser/ReleaseGroupParser.cs` at `7060903` (GPL-3.0), the exact and bracketed exception lists, their order and the false endings, into `internal/identify/parsetv/parse.go`; test expectations follow Sonarr's current `ReleaseGroupParserFixture`.

### Import rules — from Radarr and Sonarr (GPL-3.0)

- Source: `github.com/Radarr/Radarr` and `github.com/Sonarr/Sonarr`, `develop` branch, fetched 2026-10-16 via
  `raw.githubusercontent.com`, on the project owner's explicit instruction to port their import rules (this is the
  decision `CLAUDE.md` asks to be raised first for anything beyond parser and quality definitions).
  - Radarr `src/NzbDrone.Core/MediaFiles/MovieImport/`: `DetectSample.cs`, `ImportDecisionMaker.cs`, and the
    specifications `NotSample`, `HasAudioTrack`, `NotMultiPart`, `NotUnpacking`, `AlreadyImported`, `FreeSpace`,
    `MatchesGrab`, `MatchesFolder`, `GrabbedReleaseQuality`, `Upgrade`; `MediaFiles/DownloadedMovieImportService.cs`.
  - Sonarr `src/NzbDrone.Core/MediaFiles/EpisodeImport/`: `DetectSample.cs` and the specifications `FullSeason`,
    `SplitEpisode`, `AbsoluteEpisodeNumber`, `EpisodeTitle`, `SameEpisodesImport`, `MatchesGrab`, `MatchesFolder`,
    `UnverifiedSceneNumbering`, `NotSample`, `Upgrade`; `RejectedFileExtensionService.cs`;
    `MediaFiles/DownloadedEpisodesImportService.cs`, `MediaFiles/FileExtensions.cs`.
- Taken, as pure Go functions in `internal/importing/rules` (each cites its rule name; the table of what each becomes
  is `documentation/reference/import-rules.md`): the dangerous, executable and user-rejected extension lists; the `._`
  hidden-file skip; the sample check by runtime with its four tiers and its skipped extensions; the audio-track check;
  the multi-part movie regexes (verbatim: `cd`, `dvd`, `part`, `disc` followed by a digit or a–d, not at the start of the
  name); the unpacking working-folder names (`_UNPACK_`, `_FAILED_`); the full-season and split-episode refusals; the
  unexpected-episode and grabbed-release checks. The episode-title wait is in `internal/media/tv` (`titleWait`).
- Changed:
  - **No database or disk reads inside a rule.** Radarr and Sonarr call services (history, episode files, ffprobe, disk
    provider); here the importer passes the answer in, so each rule is a function of its arguments and tested as one.
  - **An unreadable file is let through, not held.** Both reject a file whose runtime cannot be read ("unable to
    determine if file is a sample"); here ffprobe is optional (ADR-30), so an import must not stall without it.
  - **The unpacking rule is the Unix one**: a file under a client's working folder is refused, with no five-minute
    grace on modification time (that is their Windows branch).
  - **`AlreadyImported`, `FreeSpace`, `Upgrade` and `GrabbedReleaseQuality` are not ported as rules**: Solarr answers
    them in its own places (acquisition state per client reference, the per-root free-space gate, the strict-upgrade
    judge), and `MatchesFolder` is unimplemented in Radarr itself.
  - Rejections are `model.Rejection` data (rule, field, wanted, got), never the sentences they carry upstream.


### Release-name and quality parsing — from Lidarr (GPL-3.0)

- Source: `github.com/Lidarr/Lidarr`, `develop` branch, fetched 2026-09-04 via direct
  `raw.githubusercontent.com` access (verified working from this sandbox for the first time —
  earlier sessions had no outbound network at all and wrote an original grammar instead; see
  "Corpus data" below for that history).
  - `src/NzbDrone.Core/Parser/Parser.cs` (868 lines fetched)
  - `src/NzbDrone.Core/Parser/QualityParser.cs` (693 lines fetched)
- Taken, at the scope ADR-18's "The port, scoped" subsection decided:
  - Music identity: `ReportAlbumTitleRegex`'s 14 patterns (discography and artist/album/year
    shapes), `AirDateRegex`, `SixDigitAirDateRegex`. `ReportMusicTitleRegex` (per-track, not
    per-release) audited but not wired in — nothing in this codebase parses track filenames yet.
  - Quality vocabulary: `BitRateRegex`, `SampleSizeRegex`, `CodecRegex`, `WebRegex`,
    `ProperRegex`, `RepackRegex`, `VersionRegex`, `RealRegex`.
  - Media-type-independent (all 21 named in ADR-18): `NormalizeRegex`, `SimpleTitleRegex`,
    `WebsitePrefixRegex`, `WebsitePostfixRegex`, `ReleaseTokenPrefixRegex`,
    `CleanReleaseGroupRegex`, `CleanTorrentSuffixRegex`, `ReleaseGroupRegex`,
    `AnimeReleaseGroupRegex`, `ExceptionReleaseGroupRegex`, `ExceptionReleaseGroupRegexExact`,
    `RejectHashedReleasesRegex`, `RequestInfoRegex`, `CommonTagRegex`, `BracketRegex`,
    `AfterDashRegex`, `WordDelimiterRegex`, `PunctuationRegex`, `CommonWordRegex`,
    `DuplicateSpacesRegex`, `FileExtensionRegex`, `PercentRegex`.
- Changed:
  - **RE2 has no backreferences or lookaround.** `PercentRegex`, `NormalizeRegex`,
    `ReleaseGroupRegex`, `ExceptionReleaseGroupRegex`, `AnimeReleaseGroupRegex`, `VersionRegex`,
    `AirDateRegex` and `SixDigitAirDateRegex` all used one or the other. Each is rewritten in
    `internal/identify/parse/lidarr.go` as an explicit two-pass match — find without the assertion, then
    check the same condition directly against the surrounding bytes — documented at each
    function. No upstream pattern used an actual backreference (`\1`/`\k<name>`) in this scope;
    only lookaround needed rewriting. Proven against the golden corpus (`testdata/releases/`),
    not against the original .NET engine — this project has no .NET runtime to compare against.
  - `ReleaseGroupRegex`'s original also reuses one named group (`releasegroup`) across both
    alternatives, which Go's `regexp` rejects outright (duplicate group names), on top of its
    lookaround — a second, independent reason it needed the two-pass rewrite rather than a
    direct port.
  - **The flat `Quality` enum is not taken.** Lidarr collapses codec, bitrate and bit depth into
    values like `FLAC_24` and detects only 24-bit with no sample-rate concept; Solarr keeps
    the axes orthogonal (`model.Attributes.Format`/`BitrateKbps`/`BitDepth`), so the port takes
    the regex vocabulary and maps captures onto separate fields instead of an enum (ADR-40).
  - **Two known-good real-world regressions found live and fixed, deliberately diverging from
    a literal port**: (1) `ReleaseGroupRegex`'s bracket alternative has no codec-word exclusion
    the way its dash alternative does, so a trailing quality bracket like `[FLAC]` or `[WEB]`
    was captured as if it were the group on several golden-corpus titles that have no real scene
    group at all — excluded by value, not just by lookahead. (2) `ReleaseGroupRegex` runs on the
    *whole* release title upstream, which reads a hyphenated artist name ("Vay-K", "Bovo
    Thugs-n-Sabedup") as its own dash-token candidate; the artist portion is stripped first here
    (`stripArtistPrefixForGroup`) before the cascade runs. Both are recorded as behaviour changes
    per the reuse table's own obligation, not silent fixes.
  - `internal/identify/parse/parse.go`'s own artist/album segmentation (dash-splitting, per-segment
    trailing-token trimming) is **not** replaced by Lidarr's literal `ReportAlbumTitleRegex`
    cascade — it is a smaller, generic engine this project already had, hardened against real
    scene names during 2026-09-03's live verification, and measurably more accurate on at least
    one directly-comparable ambiguous case: Lidarr's own regex, run on
    `"Gotabam Bih-2007-The Sebitikoda Hopin-FTD"` vs `"Gotabam Bih-The Sebitikoda Hopin-2007-FTD"`,
    disagrees with itself on whether `FTD` is a release group depending on where the year falls,
    with no principled way to tell which answer is right. The corpus fixture for the first form
    was corrected 2026-09-04 to agree with the second (`release_group: "FTD"` in both), since
    genuine upstream behaviour, once actually available to test against, turned out to be the
    more consistent — and more defensible — answer than the guess an earlier session made without
    it.
- Files: `internal/identify/parse/lidarr.go` (new), `internal/identify/parse/parse.go` (wiring),
  `internal/identify/model/attributes.go` (`BitDepth`, `ProperRepack` fields).
- **Deferred, not forgotten** (ADR-18's own text: "so 'everything is ported' stays a checkable
  claim rather than an assumption"):

  | Regex group | Source | Status |
  |---|---|---|
  | TV identity — season/episode/absolute/daily/multi-episode | Sonarr `Parser.cs` | **Ported 2026-10-02** into `internal/identify/parsetv` (see "TV parser — from Sonarr" below) |
  | Movie identity — edition and year-disambiguation | Radarr `Parser.cs` | Not fetched. Lands at stage 10, when a consumer exists |

### Book parser and providers — from Readarr, Bookshelf and Audiobookshelf (GPL-3.0)

- Source: `github.com/readarr/readarr`, `github.com/pennydreadful/bookshelf` and `github.com/advplyr/audiobookshelf`,
  default branches, cloned 2026-10-25 on the project owner's instruction to follow their implementations of book and
  audiobook libraries; `github.com/anthonypdawson/LazyLibrarian` was read for its providers, nothing taken.
  - Readarr `src/NzbDrone.Core/Parser/Parser.cs` (`ReportBookTitleRegex`, `ParseBookTitleWithSearchCriteria`),
    `QualityParser.cs` (the format words), `Organizer/NamingConfig.cs` and `FileNameBuilder.cs` (the naming tokens).
  - Audiobookshelf `server/providers/Audible.js`, `Audnexus.js`, `OpenLibrary.js`, `GoogleBooks.js`: which endpoints
    are asked, the Audible regions, the series-position clean-up.
- Taken, rewritten in Go rather than copied: the release shapes "Author - Title (Year)", "Title by Author" and scene
  names; the format vocabulary (EPUB, AZW3, MOBI, PDF, M4B, MP3, FLAC); the search-criteria match (a release is the book
  when it names the title and the author); Readarr's slots and token spellings and its default formats; the Audible
  catalogue and Audnexus requests and the "Book 1" position clean-up.
- Changed: **no regex is taken verbatim**: `parsebook` splits on separators after removing bracketed tags, which RE2
  allows. The fuzzy title score is not ported: a title and an author must appear as whole words. Readarr's single
  metadata service is replaced by Open Library, Google Books and Audible in each library's order, steered by Wikidata.
- Files: `internal/identify/parsebook/`, `internal/media/book/`, `internal/metadata/openlibrary/`,
  `internal/metadata/googlebooks/`, `internal/metadata/audible/` (new).

When code is incorporated, record it as:

### Adult naming and metadata servers — from Whisparr and Stash (GPL-3.0 and AGPL-3.0)

- Source: `github.com/Whisparr/Whisparr` and `github.com/stashapp/stash-box`, read 2026-10-31 on the project owner's
  instruction to follow Whisparr's functionality and Stash's identification; no source file was copied.
  - Whisparr `src/NzbDrone.Core/MetadataSource/SkyHook/SkyHookProxy.cs`, `src/NzbDrone.Common/Cloud/WhisparrCloudRequestBuilder.cs`:
    the address and the `scene/search`, `site/search` and `site/{id}` routes of Whisparr's metadata server, found by asking it.
  - stash-box's GraphQL schema (`searchScene`, `findScene`, `searchPerformer`, `findPerformer`,
    `findScenesBySceneFingerprints`, `queryScenes`), as StashDB, FansDB and ThePornDB answer it; ThePornDB's `/movies` REST routes.
- Taken, rewritten in Go rather than copied: the scene and performer field names the servers return; Whisparr's studio-folder
  and scene-file naming slots and its `{Studio}`/`{Release Date}`/`{Performer Names}`-style tokens; Stash's `[Studio] Title
  (date)` file layout and its oshash fingerprint lookup.
- Changed: the three stash-box servers are one client with an endpoint, and Whisparr's single metadata service is one provider
  among them in each library's order. Performers are people with facts, not a separate entity.
- Stash `pkg/hash/videophash/phash.go`, `pkg/ffmpeg/transcoder/screenshot.go`, `pkg/ffmpeg/ffprobe.go` (read 2026-12-11): the
  videophash's sampling (25 moments from 5 to 95 % of the length rounded to hundredths), its screenshot command and 5 x 5
  sprite, rewritten in Go (`internal/platform/mediatool/stashphash.go`) so a file hashes to the PHASH the stash-box servers list.
- Files: `internal/media/adult/`, `internal/identify/parseadult/`, `internal/metadata/stashbox/`, `internal/metadata/theporndb/`, `internal/metadata/whisparr/`, `internal/platform/mediatool/stashphash.go` (new).

```
### TV parser — from Sonarr (GPL-3.0)

- Source: `github.com/Sonarr/Sonarr`, `develop` branch, fetched 2026-10-02 via `raw.githubusercontent.com`:
  `src/NzbDrone.Core/Parser/Parser.cs`, `QualityParser.cs`, `LanguageParser.cs`, and the test fixtures in
  `src/NzbDrone.Core.Test/ParserTests/`.
- Taken: the 98 `ReportTitleRegex` patterns and the 12 `PreSubstitutionRegex` rewrites verbatim
  (`internal/identify/parsetv/patterns.go`), the supporting regexes, `ParseMatchCollection`'s numbering logic,
  `ParseReleaseGroup`, the language vocabulary and the source/resolution/remux/revision regexes of the quality parser.
  The test cases that fit Solarr's typed output (about 540 title cases, 244 quality cases, 96 language cases) are
  the golden corpus in `internal/identify/parsetv/testdata/` (JSON Lines, extracted mechanically from the fixtures).
- Changed: **the patterns use lookaround, backreferences and duplicate group names, which RE2 rejects**, so the
  package runs them on `github.com/dlclark/regexp2` (a .NET-compatible engine, MIT) instead of being rewritten as in
  the music parser. **Sonarr's flat `Quality` enum is not taken**: claims keep resolution, source, remux, codec, HDR,
  audio and revision as separate fields (ADR-40). The air-date plausibility check takes the time as an argument.
  Languages are ISO codes, not Sonarr's `Language` objects. Subtitle-file language parsing is not ported yet.
- Files: `internal/identify/parsetv/` (new).

### Audio truth thresholds — from SoulSync (MIT)

- Source: `github.com/Nezreka/SoulSync`, `core/imports/lossless_check.py` and `core/imports/silence.py`, read on the
  project owner's instruction to reach parity with it.
- Taken: the figures, not the code. The 13-15.5 kHz band has to be at or above -72 dB for a slice to be judged; three 30 s
  slices at 0.2, 0.5 and 0.8 of the length, stopping at the first with real top end; a quieter slice is not a vote; no test
  below 44.1 kHz or 8 s. A file decoding to under 0.85 of its stated length is cut short; silence is -50 dB for 2 s or
  longer, and more than half a file of it is padding.
- Changed: the band above the cut is 17.5-19 kHz behind a linear-phase filter, and a drop of 30 dB marks the cut (theirs:
  above 19.5 kHz, at or below -85 dB, 32 dB). Measured on 39 lossless recordings and their 128 kbps MP3 and AAC encodes,
  their figures found 12 of 78 and these 76 of 78, neither with a false alarm. Written anew in Go; at least two readable slices are needed (one for a file with one slice), and every
  measurement fails open to "unknown".
- Files: `internal/identify/audiotruth/`, `internal/platform/mediatool/audiometer.go`, `internal/scanning/audiofacts/`.

### Sort names and sort titles — from calibre (GPL-3.0)

`internal/db/library/sorttitle.go`: the suffixes, honorifics, surname particles and corporate words of
`author_to_author_sort` and the articles of `per_language_title_sort_articles` (calibre's default tweaks,
`resources/default_tweaks.py`), extended by a few particles. The logic is written new.

### <component> — from <project> (<licence>)

- Source: <repository>, <commit or version>
- Taken:  <what exactly — files, functions, data tables>
- Changed: <how it was modified>
- Files:  <where it lives in this repository>
```

### Matching thresholds and word tables — from SoulSync (MIT)

- Source: `github.com/Nezreka/SoulSync`, `main`, read 2026-12-24. Copyright (c) the SoulSync authors, MIT licence.
- Taken, as data only, the code being written fresh in Go:
  - `core/text/title_match.py`, `core/matching_engine.py`, `core/matching/version_mismatch.py`: the version words that
    name another recording, the dash-tail rules (version word last, version words and padding only, a performance at a
    venue), the padding and venue words, the Japanese, Chinese and Korean version words, the numbers-conflict rule, the
    live-title exception, the words that mark a tribute, cover or karaoke act, and the length shares of another
    recording (over 15 % and 10 s short, over 25 % and 30 s long).
  - `core/matching_engine.py`: the Traditional to Simplified Chinese character pairs, the Cyrillic lookalike letter.
  - `core/imports/exact_id_discovery.py`: at most five id lookups per folder, and the 0.6 share a release group must
    hold to be recalled.
- Files: `internal/media/music/exact_id.go`, `internal/identify/match/recording.go`, `internal/identify/match/derivative.go`,
  `internal/identify/match/chinese.go`, `internal/identify/match/script.go`.

### Comic release shapes — from Comicarr (GPL-3.0)

- Source: `github.com/frankieramirez/comicarr`, commit 9d855a6, `comicarr/app/search/_release_title.py`.
- Taken: the comic eBook closing of a Usenet release name, the publisher words written before a series, the
  reading-order number and cover month before a series, and "No 08".
- Changed: written as Go regexps in the parser; upstream anchors them on the series searched for, here each needs its
  own shape (the closing words, a zero-padded number, "Comics -").
- Files: `internal/identify/parsecomic/`.

### Comic publisher names and imprints — from Issuarr and Comicarr (GPL-3.0)

- Source: `github.com/issuarr/issuarr`, commit b34fcd0, `data/imprints.json`; `github.com/frankieramirez/comicarr`,
  commit 9d855a6, `comicarr/app/search/_release_title.py`.
- Taken: which imprint belongs to which publisher, and the short and long forms of publisher names.
- Changed: written as rows of Solarr's alias list format; an imprint given to two publishers is left out.
- Files: `internal/service/namelist/default.csv`.

Everything else in that file (other titles of films, series and comics, artist and label names, pen names) is from
Wikidata (CC0-1.0).

### Volume and chapter words — from Kapowarr and Kavita (GPL-3.0)

- Source: `github.com/Casvt/Kapowarr`, commit c191dda, `base/file_extraction.py`; `github.com/Kareadita/Kavita`,
  commit 92063a6, `Kavita.Services/Scanner/Parser.cs` and `MangaParsingTests.cs`.
- Taken: the words for volume and chapter in Japanese, Chinese, Korean, Russian and Thai.
- Changed: a table of rewrites to "v" and "c" in front of the parser's own patterns; the test names are invented.
- Files: `internal/identify/parsecomic/`.

### Built-in block list — from TRaSH Guides (MIT) and Radarr (GPL-3.0)

- Source: `github.com/TRaSH-Guides/Guides`, commit 64dbf10, the Radarr and Sonarr custom formats `lq`,
  `bad-dual-groups`, `lq-release-title`, `3d` and `upscaled`. Copyright (c) 2021 TRaSH, MIT License. The early-copy and
  whole-disc sources are the ones Radarr's `QualityParser` reads.
- Taken: release group names and the words that mark 3D and upscaled releases.
- Changed: written as rows of Solarr's block list format; films take the Radarr lists, series the Sonarr ones. A title
  rule with a condition on the rest of the name is left out, as are regrades, bare "SBS", and extras.
- Files: `internal/service/namelist/default_blocks.csv`, whose other rows are Solarr's own.

---

### Release picks of the quality profile editor — from TRaSH Guides (MIT)

- Source: `github.com/TRaSH-Guides/Guides`, commit 64dbf10, the Radarr and Sonarr tier-01 release group custom formats
  (HD and UHD Bluray, WEB, remux) and `x265-hd`. Copyright (c) 2021 TRaSH, MIT License.
- Taken: release group names, and the idea of ranking x265 behind in HD unless it carries HDR or Dolby Vision.
- Changed: groups become a profile's preferred groups and the x265 format one scoring rule; neither is on until picked.
- Files: `web/src/lib/releasePicks.ts`, `web/src/lib/qualityRules.ts`.

---

## Corpus data (not code)

`internal/identify/parse/testdata/releases/seed.jsonl` — the ADR-18 parser golden corpus's original 45
seed entries use real release-name strings drawn from Lidarr's own public test fixtures
(`src/NzbDrone.Core.Test/ParserTests/ParserFixture.cs`, `Lidarr/Lidarr`, GPL-3.0). ADR-18 is
explicit that this needs no permission at all ("release names are facts and short strings;
collecting them raises no licensing concern") and it is not incorporated code — recorded here
anyway for transparency.

`internal/identify/parse/testdata/releases/download_folder.jsonl` (274 entries) and
`user_verified.jsonl` (15 entries) — grown 2026-09-04 from directory names in the user's own
real `/mnt/downloads/sabnzbd` folder (never the audio itself; ADR-18's "release names are facts
and short strings" applies the same way here). Adult-content and video-only names were excluded
as out of scope for a music corpus. Six real names whose correct parse is still ambiguous or
unhandled (an audiophile vinyl mastering code with no surrounding delimiter, a dual-format
`wav+mp3` suffix, and four comma-and-plus-joined boxset track listings) were deliberately left
out rather than encoded as if their current, imperfect output were ground truth.

**Historical note, kept for the record**: earlier sessions (through 2026-09-03) had no outbound
network access at all, so Lidarr's actual C# source could only have reached this project through
a summarising fetch — unsafe to trust for regex syntax, where one wrong escape changes behaviour
silently. `internal/identify/parse/parse.go`'s artist/album segmentation was written as an original
grammar instead, proven against the corpus above. **This sandbox gained real, verified network
access 2026-09-04** (a direct `curl` to `raw.githubusercontent.com` returns exact bytes), which
is what unblocked the real port recorded under "Incorporated code" above. The original grammar
was kept rather than replaced wholesale — see that entry for why.

## Sanctioned reuse

Radarr, Sonarr, Lidarr, Readarr, Whisparr and Prowlarr are **GPL-3.0**, which is compatible
with AGPL-3.0. Reuse is deliberately limited to two areas:

| Area | Rationale |
|---|---|
| **Release-name parsing** — regexes, token tables, season/episode format handling | A decade of accreted edge cases that is hard to rebuild and boring to get wrong |
| **Quality definitions** — resolution, source, codec and edition token vocabularies | Shared vocabulary with the wider ecosystem; divergence would be a bug, not a feature |

**Anything beyond these two areas requires an explicit decision** with the trade-offs stated
before it is taken. The reason is not legal but architectural: the more that is imported, the
more the design drifts back toward the one Solarr exists to move away from. When something
outside this scope looks worth taking, raise it — do not simply take it.

## Dependencies

Linked libraries, not incorporated code — they are not modified and AGPL-3.0 §5 does not
apply to them. They are listed because the About view surfaces this file to satisfy §13, and
a user offered the Corresponding Source should be able to see what the binary links.

| Module | Licence | Why |
|---|---|---|
| `modernc.org/sqlite` | BSD-3-Clause | Pure-Go SQLite. Keeps `CGO_ENABLED=0` building, which ADR-30 requires so the image can bundle its media tools rather than link them. Provisional pending the ADR-5 benchmark |
| `github.com/goccy/go-yaml` | MIT | `config.yml` parsing. Go has no stdlib YAML, and ADR-44 needs a parser that reports positions. Chosen over the archived `gopkg.in/yaml.v3` |
| `github.com/robfig/cron/v3` | MIT | Cron parsing for the scheduler's task cadences. The same parser validates on write and schedules later, so an accepted cadence cannot be rejected by the thing that runs it |
| `github.com/go-chi/chi/v5` | MIT | HTTP routing. Everything stays an `http.Handler`, so the router owns no part of the code's shape (ADR-31) |
| `golang.org/x/crypto` | BSD-3-Clause | argon2id password hashing (ADR-14). Not in the standard library, and hand-rolling a password hash is never the right call |
| `golang.org/x/image` | BSD-3-Clause | High-quality resampling (`draw.CatmullRom`) for section 21.6's artwork pipeline |
| `golang.org/x/text` | BSD-3-Clause | Unicode normalisation, to search an indexer without accents ("Björk" as "Bjork"), as Lidarr cleans its queries |
| `github.com/mayahiro/go-webp` | MIT | Pure-Go lossy (VP8) WebP encoder for section 21.6. ADR-30 rules out cgo's libwebp; chosen as the first of three candidates tried, verified by a real encode-then-decode round trip rather than trusting its README |
| `github.com/nwaples/rardecode/v2` | BSD-2-Clause | Pure-Go RAR decoder (ADR-49), including multi-volume sets. `zip`/`tar`/`gzip`/`bzip2` are stdlib and need no entry here |
| `github.com/bodgit/sevenzip` | BSD-3-Clause | Pure-Go 7z decoder (ADR-49) |
| `github.com/ulikunitz/xz` | BSD-3-Clause | Pure-Go xz decompression (ADR-49), for `.tar.xz` |
| `github.com/corona10/goimagehash` (with `github.com/nfnt/resize`, ISC) | BSD-2-Clause | The perceptual hash Stash takes of its video sprite; the same library, so a file's phash equals the PHASH stash-box servers list bit for bit |
| `github.com/dlclark/regexp2` | MIT | .NET-compatible regular expressions (lookaround, backreferences, duplicate group names) so Sonarr's TV parser patterns run as written (ADR-18, stage 8). Go's `regexp` rejects all three |
| `@noble/curves`, `@noble/hashes`, `@noble/ciphers` (npm, bundled into the web interface) | MIT | X25519, HKDF-SHA256 and AES-256-GCM in the browser, sealing passwords and API keys before they are sent (`web/src/api/seal.ts`). WebCrypto is unavailable on plain-HTTP pages, the very case this is for; audited, dependency-free |
| `epubjs` (npm, loaded only by the reader) and its dependencies (`jszip` used under its MIT option, `@xmldom/xmldom`, `localforage`, `lodash`, `core-js` and others) | BSD-2-Clause, MIT, Apache-2.0, ISC | Opens and paginates EPUB files in the web interface's reader (`web/src/app/reader/EpubReader.tsx`) |
| `pdfjs-dist` (npm, loaded only by the reader; Mozilla PDF.js) | Apache-2.0 | Renders PDF files in the web interface's reader (`web/src/app/reader/PdfReader.tsx`) |

Bundling `unrar` or p7zip was considered and rejected (ADR-49): the UnRAR licence forbids using
the source to recreate the RAR compression algorithm, which is exactly the kind of licence
friction this file exists to avoid inside an AGPL-3.0 image; p7zip's own RAR support inherits
the same code. `bodgit/sevenzip`'s own transitive dependencies —
`github.com/bodgit/plumbing`, `github.com/bodgit/windows`, `github.com/spf13/afero`,
`github.com/klauspost/compress`, `github.com/pierrec/lz4/v4`, `github.com/stangelandcl/ppmd`,
`github.com/nwaples/rardecode` (the non-v2 line, a 7z-embedded-RAR helper), `go4.org` and
`github.com/andybalholm/brotli` — are BSD or MIT. `go.mod` is the authoritative list.

`modernc.org/sqlite`'s transitive dependencies — `modernc.org/libc`, `modernc.org/memory`, `modernc.org/mathutil`,
`github.com/remyoudompheng/bigfft`, `github.com/dustin/go-humanize`, `github.com/google/uuid`,
`github.com/mattn/go-isatty`, `github.com/ncruces/go-strftime` and `golang.org/x/sys` — are all
BSD-3-Clause or MIT. `go.mod` is the authoritative list.

---

## Third-party services

**Servarr metadata proxies** — `skyhook.sonarr.tv`, `api.radarr.video`, `api.lidarr.audio` —
are supported as metadata providers. These are not covered by any source licence; they are
hosted services operated by the Servarr project for their own applications, with no published
terms permitting third-party use.

Conditions under which Solarr uses them:

- **Honest identification.** The User-Agent identifies Solarr and its version and links to
  this repository. It never impersonates another application, and no attempt is made to evade
  rate limiting or blocking.
- **Conservative request rates**, more conservative than for credentials Solarr owns.
- **Never a hard dependency.** They are one provider among several (ADR-8). Direct TMDB, TVDB
  and MusicBrainz providers are configurable as fallback, and the circuit breaker fails over
  automatically. If access is withdrawn or blocked, the library keeps working.
- **Aggressive caching** so a given lookup is made once (ADR-29).

They may change or withdraw access at any time without notice, and that is their prerogative.

**TheAudioDB** (`theaudiodb.com`) supplies artist photos and biographies, and album covers, where
Wikidata and the Cover Art Archive have none. Its free public API key is used unless the person
enters their own supporter key. The images and texts are contributed by TheAudioDB's users; they
are fetched for the person's own library and cached locally, never redistributed by this project.
It can be switched off under Settings -> Metadata, and removed from the cover sources.

**Anime id map** — `github.com/Fribb/anime-lists` (`anime-list-full.json`), made available under the **Open Database
License (ODbL-1.0)**. Downloaded at run time to link a TheTVDB series with its AniDB, AniList and MyAnimeList entries
and their season and episode offset; it is cached in memory and not redistributed. The episode mapping of
`Anime-Lists/anime-lists` carries no licence and is not read.

**Deutsche Nationalbibliothek** — the catalogue's SRU service at `services.dnb.de`, asked for German-language
editions of books and audiobooks. Its records are released under CC0 1.0. No key; one search at a time, at most
20 a minute. Covers are not read: they are not part of that release.

## Indexer specs — converted from Prowlarr's definitions

- Source: `github.com/Prowlarr/Indexers`, `definitions/v11`, commit `7cb7f2659ca503b956ef154403960a81c395cf5a`, fetched
  2026-11-08. 581 site definitions (name, addresses, categories, how to sign in and search, how to read a result).
- Taken: the data of each definition, converted by `scripts/gen-indexer-specs.py` into `internal/acquiring/indexer/spec/data/specs.json.gz`.
- Written out: at every start the embedded specs are also written as readable YAML to `<config>/providers/indexers/builtin/` (a mirror, rewritten each start; edits there are inert).
  Regenerate it with that script against a newer checkout. None of Prowlarr's or Jackett's code is used: the engine that
  runs the specs (`internal/acquiring/indexer/spec`) is Solarr's own.
- Licence: the repository carries no LICENSE file. The project owner decided on 2026-11-08 to include the converted data;
  if its maintainers object, remove `data/specs.json.gz` and the spec indexers go with it.

## Not sanctioned

- Trademarks and branding. The names and logos are not covered by the source licence.
- Impersonating another application's User-Agent, or any evasion of rate limits or blocks.

---

## Obligations this licence creates

1. **Source availability on network use** (AGPL §13). Anyone running a modified Solarr as
   a network service must offer users its complete source. The web UI carries a visible link
   to the source for the running version — see `documentation/contributing/licence-compliance.md`.
2. **Modified files carry notice** of the change and its date.
3. **Copyright notices are preserved** in anything derived from another project.
4. **Derivative works stay AGPL-3.0-or-later.**
