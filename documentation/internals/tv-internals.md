# TV: what exists and how it fits

> **Level: 🔴 Expert.** How the TV parser, providers and storage fit together.



## Parsing a release or file name (`internal/identify/parsetv`)

Sonarr's pattern table, run unchanged on `dlclark/regexp2` because the patterns need lookaround, backreferences and
duplicate group names that Go's `regexp` rejects (ADR-18, `ATTRIBUTION.md`). `Parse(name, now)` returns an `Info`:
series title and aliases (`A / B`, `A (B)`, `A AKA B`), season, episodes, absolute numbers, air date, full-season,
partial-season, multi-season, mini-series, special and split-episode flags, release group and hash, and `Claims`
(resolution, source, remux, codec, HDR, audio, streaming service, revision, languages). `ParsePath` combines the folder
and file name as Sonarr does. Time is an argument: an air date in the future is refused.

Claims keep resolution and source apart (ADR-40); Sonarr's single `Quality` enum is not used. A dimension the name does
not state is zero. The golden corpus (`testdata/*.jsonl`) is Sonarr's own test fixtures extracted mechanically.

## Providers (`internal/metadata/{skyhook,tvmaze,tmdb,tvdb}`)

Skyhook is Sonarr's TheTVDB proxy (series, episodes in aired order with absolute numbers, cast, artwork); TVmaze is keyless
and the best source of air times (`airstamp`) and the network's timezone. **TMDB** needs the user's own key (Settings →
Metadata; a v4 read token or a v3 key, sent as bearer or parameter) and adds the overview, genres, certification, artwork,
networks with logos, keywords, alternative titles and the credits: aggregate cast, key crew jobs, and per season the guest
stars and each episode's director and writers. **TheTVDB v4** (login reused, Solarr's own project key as the default) is asked directly for what Skyhook does not carry: the other orderings by season type, translated episode titles and a person's credits. **AniList** (GraphQL, no key) is asked for each cour Skyhook
lists an AniList id for (up to five) and adds the romaji, English and native titles and the synonyms as aliases, plus the
banner: release groups name anime by those, so they are what title matching needs. Each provider has its own rate bucket (ADR-13).

`internal/media/tv` maps each into a `Series` and `Merge`s them. **Skyhook sets the identity and the numbering basis** (title,
year, dates, status, ids, the episode list), so a library named after TheTVDB keeps its names; each later source then fills only what an earlier one left empty, and TVmaze adds air times (`high` airstamp, `medium` TVDB UTC,
`low` date only) and aliases. TMDB carries **no episode list**: its default order is not the basis, so an episode-scoped
credit is kept only when its episode aired on the same date under the basis (`guardEpisodeCredits`). TVmaze alone is enough
to list episodes; without a TMDB key everything works on the other two. **Only when no other source lists episodes** (a show TheTVDB
lacks, typically new or announced) TMDB's own list becomes the basis, stored as `numbering_basis` `tmdb:default`. Search asks Skyhook,
and TMDB too when keyed, dropping a TMDB hit already found at Skyhook (by TMDB id, else by title without "(US)" and year); a
TMDB-only hit is added by its TMDB id (`provider: tmdb`), and TheTVDB's id is looked up from TMDB's external ids when it has one.

## Storage (`library.Series.Upsert`)

A series is a `work` (media type `tv`), an episode a `work_part` with `media_ref` `s03e10` and `sort_key` `s0003e0010`.
The writer finds the work by any provider id it carries (never stealing an id another work owns), keeps a manual title,
replaces one provider's aliases, writes network, genres, rating and dates, and upserts parts in 200-row transactions. **A
refresh never changes a part's monitoring and never removes a part.** Part availability (`available_at`, confidence,
basis), part-level collection members and per-work release filters are the generic columns and tables of migration 0059.

A write whose content hash equals the one stored in `work_write_digest` (hash of the `SeriesWrite` plus `seriesWriteVersion`) stores nothing
but the work's `updated_at`, which orders the refresh sweep. Triggers on `work_part` and `credit` drop the digest when another writer changes
either; the person's Refresh button sets `Force`. Bump `seriesWriteVersion` whenever `Upsert` starts to store something new.

Credits are `person` rows keyed by `tmdb:<id>` and `credit` rows on the work (cast, creator, crew roles) or on the episode
(`part_id`: guest star, director, writer); the person's photo URL lives in `fields_json`, the biography fills in when the
person page asks TMDB what the person is known for (`tv.Profiling`, `GET /people/{id}/known-for`). Networks are
`organisation` rows (`kind` network, logo in `fields_json`) linked by `work_organisation`; keywords are
`work_classification` rows. A refresh adds and updates credits and never removes one. The Cast and Networks levels are
the one people and organisations list of every media type (`GET /people`, `GET /organisations`, `person_library` and
`organisation_library` in `database-layout.md`), and a person or network has one page (`/people/{id}`, `/organisations/{id}`).

## Monitoring a held series (`Service.ApplyMonitor`)

`POST /works/{id}/monitor` with an `option` (TV's `media.Monitoring`; the same endpoint takes a season as `group`
and episodes as `parts`, for every media type) re-applies one of Sonarr's nine monitor choices to what is already held: every episode becomes
monitored or not as the choice says ("existing" wants the episodes with a file, "missing" those without) and each season item
follows (`Desired.ApplyPartMonitoring`, one transaction per season). A season item is monitored exactly when one of its
episodes is, also when one episode is toggled by hand, so wanting a single episode of an unmonitored season reaches the
planner. `PUT /works/{id}/edit` gives every season of a series its own quality profile (the album precedent,
`desired_profile_override`) and changes monitoring only when the person changed it, so saving tags keeps a series'
season-by-season choice; `POST /works/bulk/edit` applies a monitor option, the profile, tags and the series type to a
selection, which replaced the Season pass screen.

## When an episode counts as missing (`library.PartOut`, `Desired.RecountComingOut`)

A season owes its monitored episodes that are **out**, not all of them, so a season still airing is Complete
between episodes instead of Partial until its finale. The rule is the core's, on `work_part`'s availability columns,
and holds for any media type whose parts come out one at a time:

| What the part has | Out when |
|---|---|
| A time (`available_at`) | that time plus the part's grace (`available_grace`): by confidence, high 2 h, medium 12 h, low or unknown 36 h by default |
| A day only (`date`) | the low grace (36 h by default) after the day begins (UTC): the whole day in an unknown zone |
| Neither, and announced (`available_basis = unannounced`, what TV writes for an episode without a date) | never, until it gets one |
| Neither (a track) | always |

The three graces are advanced settings (Settings -> Metadata -> Air times, `availability.grace_*_hours`, 0-336 h). The TV
write stamps them on each part; a part stamped before keeps its value until **Count what has come out** (every 15
minutes, and at once when the settings change) re-stamps every part whose grace differs (`Series.StampGrace`, 200 a batch),
then re-counts the season items of works with a part whose time or day is within the longest grace plus 36 h or still
ahead, writing only those whose count changed; the planner sees them as dirty. A season owing nothing yet carries its next
episode's time as `desired_item.available_from` (basis `parts`): its header reads "Not out yet", lists "Not released yet".

A series' **Air time zone** (Edit, an editable facet that refreshes the series) is the person's word over the providers':
every dated episode then airs at the series' local air time in that zone (confidence medium, basis "series air time"). The season search asks for an episode by the same rule,
grace included. Wanted > Missing lists an episode from its time or day without the grace. An episode stored before
this rule with neither time nor date counts as owed until the series is next refreshed.

## Deleting, series type, pictures

`POST /works/{id}/remove` removes a work of any type; `delete_files` sends its files to the recycle bin (never deleted directly)
and `exclude` writes every id the work carries to `work_exclusion`, so a follow and an import list leave it out. TV declares
`ScanHonoursExclusions` (the scan leaves an excluded series' files alone, not queued), so an excluded series goes with its
episodes, credits and desired items although its files stay; an album with files stays. Adding it by hand lifts the exclusion.
`POST /works/{id}/refresh` reads a work again through its type's `media.Refreshing` (a series at once, an album in the
background). `GET /works/{id}/artwork/options` and `PUT /works/{id}/artwork` choose a work's picture through its type's
`media.Picturing`: a series lists the posters its sources gave and keeps the pick first in its `__manual__` `images` field. A type with no picture choice of its own (or one wired without it) falls back to the same provider-poster list (`adapters.ProviderPictures`). `GET /organisations/{id}/artwork/options` and `PUT /organisations/{id}/artwork` do it for a studio or network: every logo a provider named is kept in `organisation.fields_json.logos`, a pick sets `logo` and `logo_chosen`, and later refreshes add to the list without replacing a chosen logo. The add form sends `root_folder_id` (recorded as the placement affinity of the series title), `tags` and `fields` (the editable facets: series type, `season_folder` = `no` for a flat series folder) with `POST /works`; the API applies tags and fields through the Edit save. **Series type** (`series_type`
field) is detected on every add and refresh (anime: Japanese and listed by AniList, AniDB or MyAnimeList; daily: a talk, news, soap
or game show) and the user's own choice (`__manual__`, set as the editable `series_type` facet through `PUT /works/{id}/edit`'s `fields`) wins; naming reads it, and an anime season is also searched by absolute
number ("Title 062", up to five missing episodes) with absolute-only releases matched to their episode. Provider pictures are
served by `GET /images/remote` from `internal/platform/remoteimage`: fetched once from an allow-listed https image host or any public https address the library itself holds as a picture (`library.HeldPictures`: artwork sources, work and person picture lists, collection and recommendation posters; the SSRF guard still applies), resized
to the three cover sizes and stored in the flat `cache/images` directory (so the budget evicts them), and the browser never
contacts a provider's CDN.

## One person across libraries (`library.People.LinkWikidata`, `tv.BridgeJob`)

The Wikidata QID is a `person_external_id` (provider `wikidata`, unique): linking a QID another person already holds merges the two
with the music-artist person surviving (`mergeArtist`, the loser's name becomes an alias; a follow held by both keeps the
survivor's). The QID comes from MusicBrainz (stored by artist refresh and backfill) and from TMDB's `external_ids.wikidata_id`
(stored when a person page opens and by the daily `people.bridge` sweep, which only asks about TMDB people whose `sort_name`
equals a music artist's, 300 a run; `wikidata:none` records an answer of "no item"). The one person page then shows their
works in every library the viewer may read. Merging on name alone is deliberately not done, and never at all between an adult performer id (`*:performer`) and any other domain; `SplitAdultPeople` (start of the converge task) undoes old joins. The sweep also asks Wikidata (`MusicBrainzArtists`, property P434) which music artist an item is, so an actor is merged into the artist the library already holds even before that artist's own refresh recorded an item; measured on the real library: 42 people merged at once (a singer in a series' guest cast is one person in both libraries).

## Following people and networks (`internal/media/tv/follow.go`)

Following is one model for every media type (`internal/service/follow`): a `subscription` row per subject, user and
library (migration 0065), with roles, the media type's options in `filters_json` and a back-catalogue flag. The sweep
`follow.expand` (task "Add the works of followed people") asks each follow's media type for candidates
(`media.Following`), skips what the library holds or excluded (`work_exclusion`), and adds up to the type's limit; the
preview (`POST /people/{id}/follow/preview`, `/organisations/{id}/follow/preview`) runs the same candidates. TV's
candidates come from TMDB: a person's combined credits (tv only, the followed roles, first aired since the follow was
made less 30 days, or a regular role with 3+ episodes for a back-catalogue follow) or `/discover/tv` for a network. Each
show is added with the follow's `monitor` option, **at most 5 per follow per run** (25 for a back catalogue). A show
whose TMDB id has no TheTVDB id is skipped (no episode list). Making or changing a follow enqueues its own run.

A scan's monitoring of series it finds is the library's `tv_monitor` (`category.tv_monitor`): `existing` (default; only the episodes
on disk), `all` (Sonarr's adoption: hunts every gap) or `none` (nothing, also not the episodes found).

## Naming (`internal/media/tv/naming.go`)

Sonarr's six formats (standard, daily, anime, series folder, season folder, specials folder), its token spellings and
the six multi-episode styles. The shipped default reproduces the user's library: `Season 3` unpadded, `Specials`,
`S03E10-E11` and several episode titles joined with `+`. The style is stored as one more entry of the profile's formats
(`multi_episode_style`) and is stripped before template validation. Plex and Jellyfin presets write their id folders with
the engine's escapes: `{{` and `}}` for braces, `[[` and `]]` for brackets.

## Identifying a folder (`Resolver`, `RetryJob`)

A folder is named in this order: `{tvdb-N}` in the name, a title or alias already in the library, then the providers' search. `pick`
accepts the one candidate whose title matches (ignoring TheTVDB's "(2014)" or "(US)" qualifier and TMDB's original title, which
travels as `Candidate.AltTitles`); when several match, or none does and the folder has at least 8 numbered files, `byEpisodes` fetches the
top candidates from Skyhook and takes the one that has at least 80 % of the files' season/episode (or absolute) numbers and leads the next
by 15 points. Anything less sure is queued for a person. A scan only hands over new or changed files, so `RetryJob` (the shared `identify_retry` task, daily; it replaced `tv_retry`,
and the Review page's button) feeds the waiting files through `Consumer.Observe` again. Measured on the user's 1,062-series library: 5,553 of
55,970 series files were waiting before.

Speed: the season directories of one series are read side by side by the scan (eight directories at once), so a lock per folder (`Resolver.Locks`) makes them ask the providers once between them, and TVmaze's cast is skipped when a TMDB key is stored (its bucket is the slowest). Measured 2026-10-03 on 60
real series (2,167 files, probing included): 300 s before, 130 s after.

## Measured video facts and quality (`probe`, `judge.WithTarget`, `quality.Judge`)

The probe (`internal/scanning/probe`) reads a video file's resolution, codec (`hevc` becomes `h265`), HDR (`dolby-vision`, `hdr10plus`, `hdr10`,
`hlg`; empty is sdr), frame rate, scan type, audio codec and channel layout, and subtitle languages: embedded tracks plus sidecar files
named like the video (`probe.sidecarSubtitleLanguages`; a sidecar with no language in its name is `und`). They are interned in
`media_attributes` as the measured half (ADR-39). Files measured before this are read again (`ListStaleVideoProbes`, keyed on the stored probe
JSON lacking `SubtitleLanguages`), a batch at a time (the tool runs 16 ffprobe processes side by side).
A TV library's target is resolution, video codec, HDR, audio codec and file type (`settings.QualityTarget`, migration 0034); `judge.WithTarget` makes
the named resolution/codec/HDR the best tier of their dimension and puts them first in the comparison, inside the profile's own gates, and
`quality.MeetsTarget` judges a file (every named part equal). `quality.Judge` over the held files (`works.Cutoff`) feeds Wanted > Cutoff unmet.

## Upgrades

A monitored season whose episodes are all present is judged by `tv.cutoff_check` (nightly and after every import of that series) against the library's target or cutoff, using what the probe measured: any monitored episode file below it makes the season UPGRADABLE, the state the planner already hunts as an upgrade (24 h minimum file age for automatic searches; a person's own search or grab ignores it, three imports a week by default, from the profile's `upgrade` block). A season that still has gaps stays PARTIAL and hunts its gaps first.

A download grabbed for a season the cutoff check has not marked yet (a person's Send from Cutoff unmet) still replaces the episodes below the cutoff: the importer treats a COMPLETE seed season as replaceable per episode.

The search of an UPGRADABLE season wants only the episodes below the cutoff and rejects a release that does not beat the file it replaces on the quality tiers (a tie keeps the owned file). Source, release group and repack are left out of that comparison: a release name states them and a measured file does not, so they would make every release look better. The importer places an upgrade next to the owned file (suffix ` [upgrade]` when both are named alike) and the cutoff check, once both files are measured, keeps the better one and moves the other to the recycle bin (reason `replaced`, or `rejected_worse` for a download that was no better).

The shipped TV profile **Any** also takes a small additive penalty for a release under 0.4 Mbps or over 25 Mbps of video, so a starved or bloated file loses a tie.


## Library kinds (T3)

A media type may declare **kinds** of library (`media.Descriptor.Kinds`); TV declares series, anime, documentary,
reality and kids (`internal/media/tv/kinds.go`). Adding a library takes one (`POST /categories` `kind`, the type's first
when omitted, stored as `category.kind`, settings migration 0041) and the API applies its defaults once: the named
quality profiles in order (one not found is skipped) and a language profile found by name or created. Changing the
kind later applies nothing. TV gives anime its own meaning: `Service.Add` makes a series it creates in an anime library
anime (a manual field) when the providers say standard, and every query of an anime-type series also asks Newznab
5070 (`judge.Query.MoreCategories`), as Sonarr's anime categories do.

## Numbering by another ordering (T4c)

A series can be numbered by another of TheTVDB's orderings (DVD, absolute, alternate, regional, altdvd), as SickGear
switches a show's list and Medusa offers DVD order: the series page's **Numbering** (administrators; shown only when
TheTVDB lists another ordering) previews every episode that moves and applies it (`GET/POST /works/{id}/numbering`,
the `media.Renumbering` capability). TheTVDB's episode ids are the same in every ordering, so each part is matched by its
`tvdb:episode` id: it moves to its place in the new list keeping its id, files, credits and history
(`library.Series.Renumber`, through temporary refs so two parts can trade places in one transaction). A part the list
lacks whose place it gives to another is set aside under `unplaced:<id>`, its files kept, in no season. The choice is the
manual field `numbering_basis` (`tvdb:dvd`, ...; empty is aired) and every later refresh numbers by it
(`Service.keepOrdering`), moving parts again if TheTVDB's list itself shifted. The files are renamed in the same
step (`workcatalog/numbering.go`): the preview names them as they would be (`Renumbering.NamingAfter`, the type's own
naming over the moved episodes) and applying starts the ordinary rename job for the series in each of its libraries,
unless `keep_files` is set. A library that never renames is said so and the others still are.

TMDB's episode groups and TVmaze's alternate lists are offered beside TheTVDB's orderings (`tv/foreignorder.go`). They
share no ids with TheTVDB, so episodes are matched by air date and title, then title, then a date only one has; a match
on a title with another date, or a date alone, is listed as doubtful. An unmatched episode keeps its place; one whose
place a matched episode takes is set aside, or blocks the change when it has a file. A refresh matches again, and going
back to a TheTVDB ordering goes by ids.

### Both orders are read

Releases mostly keep the order they were made in, so `S01E03` can mean two episodes. Every refresh stores, for each
ordering TheTVDB lists (absolute apart), the places that differ from the series' own (`alt_numbering`, scheme
`order:tvdb:<type>`); an ordering that does not answer keeps what was stored. One step (`tv/readings.go`) reads the
numbers of a release or file for search, RSS, import and scan. **The series' own order wins** wherever it has the episode
aired (up to two days ahead): another order's numbering never refuses or holds such a name. The episode title, air date,
absolute number and (for a file) length still choose another order when they prove it. A number the own order has not
aired is taken from the other orders where they agree; where they do not, a release is refused as `ambiguous_numbering`
(a person may still send it) and a file waits in Review with each reading to pick from. A number TheXEM maps is the
scene's own statement and is read one way. A season pack is taken by the series' own order, so
seasons cut differently cost no packs; each of its files is read by both at import.

The other sources' own numbers are orders too (`tv/sourcenumbers.go`): `order:tmdb`, `order:tvmaze` and, when the
series is numbered by TMDB first, `order:tvdb:aired` from Skyhook, matched by air date and title; a pairing by the day
or the title alone is left out. Where TheTVDB gives no DVD order (no key, or none listed), TMDB's disc-type episode
groups and TVmaze's DVD lists are read instead.

**Anime split over registry entries**: the Fribb anime id map says which season and offset each AniList/AniDB entry
has in TheTVDB's series. A title that names one entry alone (from AniList, plus AniDB's main title when a client name
is stored) numbers that part's episodes from 1 (`order:anidb:<title key>`), so `<Entry title> - 02` lands on the right
episode. Only TheTVDB's aired order is mapped; single-episode exceptions inside an entry are not.

## Scene numbering (TheXEM, pain point 30)

Scene releases of some series are numbered otherwise than TheTVDB (`S02E05` where TheTVDB says `S01E25`). TheXEM
(`internal/metadata/thexem`, keyless, its own rate bucket and SSRF-guarded `httpx` client) holds that map. One call
(`/map/havemap`) lists the series it maps; only those are asked `/map/all`, and `/map/allNames` gives scene names that hold
for every season. Answers live in `metadata.db` for 12 hours and a stale one is used while TheXEM is down.

**Stored as alternative numbering, not a second numbering basis**: a series stays numbered by TheTVDB (folders, names,
seasons, Wanted are unchanged) and each mapped episode gets `alt_numbering` rows of provider `thexem`, scheme `scene`
(a media ref, `s02:e05`) and `scene_absolute`. A basis would renumber the library to a list that only releases use.
`Service.addSceneNumbers` runs on add and refresh, only for a series numbered by TheTVDB's aired order (TheXEM maps that
one); when TheXEM answered, the part's `thexem` rows are replaced (`ReplaceAltProviders`), so a dropped mapping goes;
when it failed, they stay. The scene names become aliases, which the search and RSS match by.

Use (`internal/media/tv/scene.go`, `sceneNumbers`): the search asks for each scene season of the missing episodes (id
query `season=2`, `Title S02`, `Title Season 2`; one episode as `S02E05`; anime by the scene absolute); a release's
season and episode are read as the scene's where the map holds them, else as TheTVDB's, so either is taken; a season
pack covers the episodes the scene releases under its season. A download is placed the same way (`Importer.placeUnit`);
the library scan is not, since files on disk carry TheTVDB's numbers. The series page shows `scene S02E05` beside an
episode whose scene number differs. Settings > Metadata switches TheXEM off (the next refresh drops the numbers) and
tests it; health warns `tv_xem_down` while its circuit is open. The split halves of an episode (`scene_2`, `tvdb_2`) are
not read.

## Crossovers (T23)

Two kinds, on generic tables. An **event across series** is a `collection` of kind `crossover` whose members are parts
(`collection_member.part_id`, migration 0059) in watch order; a part shows "Event, 2 of 4" and links to the event's page,
which can monitor every episode at once (`library.Crossovers`, `/crossovers`). **One broadcast listed under two series**
is a `relationship` (`part` -> `part`, kind `same_content`): a file covering either episode covers the other too, on
linking and whenever files are attached (`AttachFiles` -> `coverLinkedTx`), so the episode counts as on disk in both. The
library's **Crossovers** level (a `collection` level entity) lists the events and suggests pairs of episodes of two
series with one title on one day; nothing is linked without a person. The job *Placing episodes shared by two series*
(`tv.SharedFiles`, queued on linking and whenever an import or scan attaches a linked episode) puts the file into the
other series' own folder (the folder of its unlinked episodes, else its rendered folder) under that series' episode name:
reflink, then hardlink, else the library's `shared_file_fallback` (copy or symlink), recorded as a further
`library_path` of the same `media_object` (Invariant 92). An episode with a file in its own series' folder is left
alone, an existing name is never replaced, and the Jellyfin/Kodi pass skips a shared file outside the series' folders.
The crossover pass also makes the events itself (`Crossovers.DetectEvents`, source `auto`): episodes of two or more series of one franchise whose titles are the same bar a part marker (`(2)`, `Part Two`), aired within 60 days, at most twelve; a found event a person deletes rules its episodes out and is not found again.
**Events are one per name and weeks.** Slots are the event's part numbers (`collection_member.ord`): a title's marker fixes its number,
an unmarked episode takes a free number by air date next to the numbered ones aired around it and is flagged a guess
(`crossover_member_guess`, shown "probably here"). `crossover_event.total_parts` is the count a provider states, else the most seen;
numbers nothing is known for are `gaps`. `Crossovers.MergeSplitEvents` folds events a pass made apart (same name, within 60 days) and
`DetectEvents` extends the event of that name instead of making a second; an event a person edits becomes theirs (`source` user) and
a deleted one is remembered (`crossover_event_dismissed`).
**Provider detection** (`FranchisePass.findProviderCrossovers`, in the franchise pass): for each family Wikidata ties together (a
franchise, spin-off and sequel claims; the series the library lacks included), and the series of each official TheTVDB list a held
series is on (`listFamilies`: TheTVDB keeps one per franchise, users' own lists are ignored; 60 series' lists a pass, each series
asked again after a month, `work_collection_check` source `tvdb-lists`; the films of those lists are recorded for the cross-library
links by `recordListFilms`, source `tvdb-movies`, `documentation/reference/metadata-providers.md`), the episode lists are read through the TV service and
compared (`findCrossoverEvents`): one title in two or more series within 60 days, an episode whose title names another series of the
family aired within a week of one of its own, and a spin-off's first episode with the parent's episode within two weeks before it that
names it. `Crossovers.RecordProviderEvent` keeps what the library holds as members and the rest as `crossover_missing_part`, shown on
the event with "Add the series" (the unified Add dialog). A family is compared once a month (`crossover_family_checked`), at most 40
series per pass. Events also put their series in one collection (`Crossovers.EventPairs` feed the franchise pass), undoable like any
crossover-made membership. **Not the same** (`POST /parts/{id}/not-same`, `crossover_not_same`, by series and episode so a rebuilt
part keeps it) removes a link and keeps the pair out of the suggestions, detection and the events.
TMDB episode groups are no family source: every group read (orderings, story arcs, a character's essential episodes) holds only
its own show's episodes (checked 2026-11-06), and TVmaze has no relation between shows. Not built yet: suggestions from file hashes
or TMDB episode notes, a release named after one series searched for the other's want, and a rename moving both paths.

## Release filters (T2c: `judge.ApplyFilters`, `library.ReleaseFilters`)

A series' own rules for the releases offered for it, stored in `work_release_filter` and edited on the series page
(Release filters, administrator only; `GET`/`PUT /works/{id}/release-filters`). The TV judge reads them once per search or RSS
offer and applies them after the quality profile: a missing **must contain** word (any one of them is enough), a **must not
contain** word, a **never** group, or a group outside an **only** list turns the decision into a rejection with a gate per
failed rule; a **prefer** word adds its score. Words match anywhere in the release name without regard to case, or as a
pattern. A season prefix (`s02`) limits a rule to that season's searches; the prefix is compared with the searched item's
`media_ref`.

A work without rules of its own inherits those of who it comes from (`subject_release_filter`: its lead person and their
co-credits, its organisations) and of its tags. Which tags are in effect is one resolver, `library.TagsInEffect`: the tags on
the work, then those of the same people and organisations, each with every tag above it in the tree; its own before
inherited, nearer before further, then by name. An indexer with `tag_indexer` rows serves only works with one of those tags in
effect; `judge.Pipeline` enforces it for search and RSS alike.
A tag's quality profile (`tag_profile`) replaces the library's in `judge.LibraryProfiles`, unless the item chose its own.
A webhook with `tag_webhook` rows hears of a work only with one of those tags in effect (`webhook.Service.Record`).

Server files also include a `seasonNN-poster` per season folder (from the `season_images` field) and a `<episode>-thumb` beside each
episode file (from the `episode_images` field, `season:episode` to the provider's still); both are written only where missing, from the
next refresh on.

An import queues a pass for just the series it placed episodes of (`EnqueueServerFilesFor`, deduplicated per series), so new files get their nfo and thumb at once; the daily pass still covers everything.

A scan names a series folder by, in order: an id in the folder name (`{tvdb-N}`, `[tmdbid-N]`, `{imdb-ttN}`), the ids in the folder's `tvshow.nfo` (`ShowNFOIDs`), a series the library holds under that title, then a provider search.

Every type that declares `media.ReleaseFiltering` (music albums included) reads them through `library.ReleaseFilters.ForWork`:
the work's own rules, or without any, those on the people credited in its lead person's role and on its organisations
(`subject_release_filter`, `/people/{id}/release-filters`, `/organisations/{id}/release-filters`). The music judge applies
them after the upgrade check, since a preferred word ranks releases and no owned file could match it.

## The title outranks the number (`titleOutranksNumber`)

A single-numbered file whose name carries an episode title that exactly (case, punctuation, quotes ignored) names one episode other than its
number's belongs to the titled episode, inside a season too. The scan, an import (`placeUnit`) and a manual Identify that takes the episodes from
the name apply it; episodes a person types stand. When the titled episode is already held, the file is kept beside the held one (both listed under
Review > Duplicates) instead of being skipped as nothing new.

## Episodes a provider drops (`library.Series.PruneParts`, `Service.pruneVanished`)

A refresh used to keep every part, so an episode TheTVDB deleted or renumbered stayed as a phantom wanted episode. After a refresh
whose Skyhook answer arrived and whose series is numbered by the aired order, the parts the list no longer has are removed when
nothing holds on to them: no file covers them, no crossover event lists them and no shared broadcast is linked through them. One
refresh never removes more than a quarter of a series' parts (`ErrPruneTooLarge`), because a bad answer would otherwise empty it.
The season counts are recomputed in the same transaction; the log line "episodes the provider no longer lists were removed" names them.

## Where a media type plugs in

A module brings job types through `RegisterJobs` (`media.JobRegistration`), says what its libraries lack through `media.Healthy`
(the TV module asks for a TMDB key), and renames through `media.Renaming`: the type only names one work's files
(`NameFiles`); `renamejob.Engine` lists them, finds their companions and plans the move job for every type alike.

## Episode titles in other languages

A series add or refresh asks TMDB for each season in every language of the library's language profile (one call per season and language; a refresh only the newest two seasons) and stores the titles in `work_part_title` (provider `tmdb`), replaced on each refresh. A title is kept only when the episode's air date agrees with the primary one. An unnumbered file named after an episode (ADR-41) matches the primary title or any of these.
