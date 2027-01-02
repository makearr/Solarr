# Codebase map

> **Level: 🔴 Expert.** For contributors: the package tree.

Where things live and what depends on what. The dependency rules are enforced by
`internal/archtest`, which holds the graph as an explicit allowlist: a new package fails the
build until it declares what it imports.

## Layout

Packages are grouped by pipeline. Each leaf directory is one Go package and its name is the
package name, so `internal/metadata/musicbrainz` is imported as `musicbrainz`.

```text
cmd/solarr/            CLI: serve, config check, user, healthcheck, version
├── app/                   the server process: startup order, job registration (job_*.go),
│                          schedules, shutdown
└── adapters/              bridges apiserver/job interfaces to library and settings; the root holds the media wiring
    ├── settingsview/      settings read as libraries, roots and recycling rules; the others import it
    ├── workcatalog/       works: reads, adding, editing, monitoring, suggestions
    ├── persons/           people, artists, organisations, collections and their pictures
    ├── acquire/           search, queue, requests, blocklist, tag rules, import lists
    ├── review/            import sessions, unidentified files and their review
    ├── storage/           moves, links, duplicates, recycle bin, transcode, subtitles, playback
    ├── connect/           indexers, download clients and their connection tests
    ├── arrlink/           *Arr import, sync and companion mode, Prowlarr
    ├── monitoring/        health, statistics, disks, cache, scheduler views
    └── adaptertest/       the databases these packages' tests open

internal/
├── api/        apiserver (+gen, legal: the AGPL §13 texts)  auth  authz  health  webui
├── platform/   clock config egress events fsx httpx logthrottle paginate privilege secrets
│               mediatool archive artwork transcode (ffmpeg: the player's conversions, the encoder matrix, the library conversion command builder and runner)
│               ramcopy (cache and databases run from RAM, memory-copies.md)  previewstore (video preview pictures)
│               remoteimage (provider pictures in the image cache)  filekind (what a path's extension names)
│               listfilter (a list's custom filter)  keyedlock  parallel  hitcount  logbuffer
│               instancelink (calls to another Solarr)  pathmatch (another machine's folders, matched by their files)
               boundedio  xmltext (XML in any charset)  comicrepack  ebookconv  extract  zipbest  fswatch  iogate  disktopo  disklatency  measure  procstat
├── db/         store (+gen)  settings  library (+fixture)  statistics  recovery
├── nodes/      errands on library files, their assignment and broker; runner (the calls), delegate (the adapter
│               behind the jobs' own interfaces); see ../nodes.md
├── jobs/       the durable queue, executor, dispatcher, task registry
│               + capacity  cachebudget  providerdef (definition files, catalog, stored state)
├── metadata/   musicbrainz  wikidata  acoustid  metacache  metaresolve
│               skyhook  tvmaze  tmdb  tvdb  thexem  anilist  omdb  mdblist  fanart  radarrmeta  theaudiodb
│               openlibrary  googlebooks  audible  itunes  fantlab  bookbrainz  dnb  lrclib  hardcover  specprovider (providers as YAML files)  stashbox  theporndb  whisparr
│               deezer  spotify  discogs  lastfm  listenbrainz  anidb  animeids  kitsu  myanimelist  comicvine  metron  gcd
│               mangadex  mangaupdates  imdbdata  podcast  bazarr  subtitleprovider
├── identify/   model  releasename (convention, group, revision, edition: shared by the parsers)  listing (.cue, .m3u, .sfv)  parse  parsetv  parsemovie  parsebook  parsecomic  comicinfo  nfo  readinglist  bookmeta  parseadult  match  score  priority  edition  titlekey  spokenword  subtitlefile  subtitlesync
├── scanning/   scan  probe
├── importing/  inspect  importjob  batch  placer  journal (takes back what a stopped import placed)  rules  unpack (archives into a workspace)  downloadwatch  arrimport  arrmap  pack
├── moving/     mover  moverjob  drainjob  renamejob  placement  naming  sidecar  linker  linkjob (identical copies become links)
├── acquiring/  indexer (Newznab/Torznab client, indexer base and catalog, flaresolverr)  specclient  download (client interface and bases)
│               poll  plan  judge  releasefacts (what a release name claims)  dispatch  rss  clienttest (fakes the client tests share)
│               indexers: indexer/thepiratebay  nyaa  yts  knaben  internetarchive  subsplease  gazelle  filelist
│               hdbits  passthepopcorn  beyondhd  broadcasthenet  soulseek
│               clients: sabnzbd  nzbget  qbittorrent  transmission (+ Vuze)  deluge  rtorrent  utorrent  flood  aria2
│               slskd  blackhole (Torrent and Usenet)
├── service/    transcoder (library conversion pipeline, documentation/reference/transcoding.md)  webhook (outbox, presets, signed delivery; documentation/reference/webhooks.md)  follow (ADR-32)  franchisewatch (monitored franchises gain their later works, 25 a run)  franchisefacts (collection picture and count, off the listing request)  duplicates (works listed twice, documentation/reference/duplicate-works.md)  importlist (ADR-38, documentation/reference/import-lists.md): every type alike
│               orglogos  serverpush  playback  discover  subtitles
│               franchiselink (collections of different libraries in one provider franchise)
├── mediaserver/  jellyfin  navidrome  audiobookshelf  kavita  calibre  komga  stash
├── media/      the media-type registry  +  music  tv  movie  book (books and audiobooks)  comic (comics and manga)  adult
│               +  screen (the genre tree film and TV share)
│               +  shared by types: works  knownfor  picturesweep  housekeeping  and the Discover feeds, one package per source (*feeds)
└── archtest/   layering, access and Invariant-90 checks, as tests
```

| Group | What it holds |
|---|---|
| `api` | HTTP surface: routing, problem responses, SSE, authentication, per-category access, probes, the embedded UI |
| `platform` | Seams and infrastructure with no domain knowledge: time, filesystem, outbound HTTP, config, secrets, external tools, archives, image encoding |
| `db` | One writer and a read pool per database (`store`), `settings.db` cached in memory, the `library.db` repositories, post-restore reconciliation |
| `jobs` | The durable queue, and the maintenance jobs that belong to no pipeline |
| `metadata` | Providers and the shared cache in front of them. `metaresolve` holds how sources are asked and merged: `FallThrough` (in order, first answer: music's proxies then MusicBrainz), `AskAll` (at once, each in its own rate bucket: TV's TMDB, AniList, TVmaze) and `Resolve`, the one rule for a stored field (yours, else the newest) |
| `identify` | Pure decision logic, no I/O: domain types, the release-name parsers (music; `parsetv` for TV, Sonarr's patterns on regexp2), identity matching, quality scoring, acquisition priority |
| `scanning` | The library sweep and the background probe that fills measured attributes |
| `service/librarycheck` | The library checks: measuring, evaluating, fixing and undoing; see [findings.md](findings.md) |
| `importing` | Import inspection (WALK to DECIDE) and its resumable job; `placer` is the placing every media type shares (root, transfer, blocked content, permissions, extras, undo), `rules` Radarr's and Sonarr's import rules (`documentation/reference/import-rules.md`) |
| `moving` | The move engine, its apply job, drain orchestration, root-folder placement, path templates; `sidecar` writes the nfo and picture files media servers read |
| `acquiring` | The protocol clients: Newznab/Torznab search and release fetch (ADR-37/43/47); `download.Client`, the download-client interface, with SABnzbd behind it (NZB uploaded by `addfile`, as Lidarr does); `poll`, the per-minute follow of every sent download to imported and cleaned (§10.9); `plan`, ADR-6's planner (desired items to `hunt_queue`) and the hunt that searches within the hourly budget. `judge` is what every media type's search shares (asking the indexers, ranking, de-duplicating, the delay profile, recording a decision), `dispatch` sends the best decided release, and `rss` is the one RSS sync: it reads each indexer's feed and each media type with the `Feeding` capability judges it against its own wanted items. What a release is and which wanted item it covers is the media type's |
| `discover` | Discover (recommendations, see [discover.md](../reference/discover.md)): `internal/service/discover` is the pure admit rules (`Admit`, `AutoAdmit`), the refresh job (`Service.Run`), Load more (`Service.More`) and auto-add with its preview (`autoadd.go`); it names no provider and no media type. A media type opts in with the `media.Recommending` capability, whose feeds live in `internal/media/{tmdbfeeds,anifeeds,lastfmfeeds,olfeeds,mangafeeds}` (one package per source, importing only `internal/media`, its client and `clock`). The pool, feed state, dismissals and the auto-add record are `library.Recommendations` in `library.db`; the settings are `category_discover`, `category_discover_type` and the `discover.*` policy keys in `settings.db`. `cmd/solarr/app/job_discover.go` wires it |
| `media` | `internal/media` is the registry: each media type is a `Module` with a `Descriptor` (key, label, vocabulary, levels, roles) and optional capabilities such as `Naming`. Core asks the registry instead of naming a type, and a capability it hands out (`media.Capability`) counts every call for the module's health (`observed.go`; `Module` answers the descriptor only; `media.Refusal` marks an error that is the request's fault); `cmd/solarr/app/registered.go` is the one file that lists the modules. `GET /mediatypes` serves the descriptors, and a library can only be created for a registered type. The library sweep is one job (`library.scan`): it asks the registry for the `Scanning` capability of the media type a library holds and hands that type's consumer the files; a type's own job types come through the `Jobs` capability. `registered.go` builds each module with what it needs from the process. Files that still import a module directly are listed in `internal/archtest/media_test.go`; that list only shrinks. IDENTIFY is one entry per type, `MatchUnits` (`batch.Matcher`, the `media.Identifying` capability, plan/09 §11): a `batch.MatchRequest` of units, answered with a `batch.UnitMatch` each; the import job's names stage asks it `NamesOnly`, a type's import batch asks it before placing, and a library scan asks it `InPlace` (PLACE skipped). `cmd/solarr/app/third_type_test.go` is the seam's proof: a fake movie type, registered through its module alone, listed, added, credited, followed, searched and placed by the shared endpoints. A type's lead credit is `People.AddLeadCredit` in its own lead role, and a work without parts says what it needs through `AlbumRequest.RequiredWithoutParts`. `internal/media/works` is the one implementation TV, movies, adult, books and audiobooks share of what they do with their works: `Search[W]` (the candidate pipeline, the library's rules, the upgrade rule), `Grab`, `Searching`, `Feed`, `Cutoff`, `Catalog`, `Files` and `RefreshJob`; the import `Pipeline` (IDENTIFY through a type's `UnitType`, then DECIDE and the meaning of every placing outcome, one for all types; music, TV and the one-work-per-download types run on it), for the types whose download or file is one work (movies, adult, books, audiobooks) also the batch `Importer`, and the scan `Consumer` for those, TV (a file's episodes are its match's parts) and music: REGISTER through one `Registration`, a folder's claimed attributes and Change File Date by the type's hooks, then per round of units the type's match, attempts, ENSURE (`works.Ensure`: the works a match names per file, found or created as stubs, an unverified work of local ids linked and still in Review), the Review queue and the type's `AfterRecord` (music: wanting and track alignment, an unverified album's artist); music records its video files itself before. Each type keeps only its specialisation: a `Spec` (what an item wants, its queries, what a release is), its files for the cutoff, a `Source` for adding, a feed `Matcher`, a `Matcher` (its `MatchUnits`: which work each unit is, the one answer its import and, in place, its library scan use; comics keep their own scan consumer, which reads each archive once and hands the matcher what it read) and a `UnitPlacer` (resolve a named id, place the files). Music's import is on the `Pipeline` (its `UnitType` identifies by tags, tracklist and audio and places through its `Committer`); the rest is not: its albums are identified and grabbed track by track; its add (albums wanted, artists followed) is `music.Adder`, and `music.AlbumLink`/`ArtistLink` are the identities every music path creates, the Lidarr import's too |

`migrations/` holds embedded SQL, one directory per database; `queries/` holds sqlc source.
`internal/db/store/gen/` and `internal/api/apiserver/gen/` are generated, committed and never
hand-edited. `web/` is the interface source; `make web` compiles it into
`internal/api/webui/dist`, which is generated and gitignored.

Which database a table belongs in, and why: `../internals/database-layout.md`.

`cmd/solarr/app` is one package: everything hangs off its `process` type. File names group it: `job_*` (scheduled and
queued jobs), `registered_*` (media wiring), `provider_*`, `picture_*`, `library_*`, `webhook_*`, `admin_*`, `backup_*`,
`system_*`; `serve.go` is the startup order.

## The front end

`web/src/list/` is the headless list core. `useLibraryList()` owns fetching, cursor pagination,
sort and filter state, the selection model and virtualisation; `ListTable` and `ListGrid`
decide only what a row looks like. See `web-interface.md`.

`api/openapi.yaml` is the source of truth for the HTTP surface. It generates the Go server
interface and the TypeScript client, and `*Server` is asserted to implement the interface, so
an operation added to the spec stops the build until a handler exists. See `api-generation.md`.

## The seams

Enforced by `forbidigo`, not by convention:

- `clock.Clock` — no `time.Now`, no `time.NewTicker`
- `fsx.FS` — no `os` filesystem calls
- `httpx.Client` — no bare `http.Get`

The only exemptions are the seam implementations themselves and `cmd/`, which writes to
standard output by definition.

## Where authorisation happens

In the repository layer, never in a handler (Invariant 36):

- `authz.Access.Categories()` is the category repository. Handlers call it rather than reading
  the settings snapshot; `archtest` fails a handler that does.
- `jobs.Queue.ListPage` takes a required `Visibility` and narrows **in the query**. Filtering
  afterwards returns short pages and breaks the cursor.
- The SSE stream filters each event before buffering it, not at render time.

A category the caller cannot see is 404, never 403. One they can see but may not act on is 403.

## Where the dry-run gate is

One place: `jobs.Executor`. It refuses to run a job type declared mutating when the mode is
`observe` or `shadow`; nothing else consults the mode (ADR-20, Invariant 31).

## Job pools

A job type runs in one pool, and each pool has its own workers, so one kind of work waits only for its own kind
(`internal/jobs/job.go`, sizes in `cmd/solarr/app/serve.go`):

| Pool | Workers | Runs |
|---|---|---|
| `search` | `workers.search` (4) | planner, hunt |
| `acquire` | `workers.acquire` (2) | download poll, download-folder watch |
| `import` | 1, fixed (ADR-3) | imports |
| `metadata` | `workers.metadata` (4) | enrichment, refresh, artwork, follows |
| `scan` | 2 | library sweeps, one job per root |
| `files` | 2 | attribute probe, cutoff checks, tag write-back |
| `move` | 1 | moves, renames, linking |
| `housekeeping` | 2 | counters, statistics, capacity, cache, recycle bin and retention sweeps |
| `maintenance` | 1 | database maintenance, backups |

Every job still writes through its database's single writer, so more workers add disk and provider load, never
concurrent writes. A job type whose pool has no workers would be queued and never run; a test fails on that.

## The golden answers

`cmd/solarr/app/golden_test.go` builds the real server over real databases in a temporary directory
(`process.newServer`, nothing listening), seeds one invented album and one invented series through the
same write paths the application uses, and compares what the list and detail endpoints answer with
`cmd/solarr/app/testdata/golden/*.json`. A change to an answer fails the test; when the change is
meant, re-record with `go test ./cmd/solarr/app -run Golden -update` and review the diff. Values that
are the current time are replaced before comparing.

## Reading order for a newcomer

1. `internal/platform/clock` and `internal/platform/fsx` — small, and they set the testing style.
2. `internal/db/store` — the write queue explains the concurrency model.
3. `internal/jobs` — the queue, then the executor, then the dispatcher.
4. `internal/api/apiserver/server.go` — how a request becomes an identity and then an answer.
5. `cmd/solarr/app/serve.go` — the startup order, architecture section 15.1 in code.
