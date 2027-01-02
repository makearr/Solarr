# Solarr documentation

The project wiki. Anything needing more than a brief comment belongs here, in an appropriately
named file, linked from the code by path.

**Folders.** `guide/` using Solarr, `features/` one page per feature, `setup/` installing and operating,
`reference/` what each part does, `internals/` how it works, `contributing/` working on the code.

**Levels.** Every page opens with its level: 🟢 **Beginner** (run a library), 🟡 **Advanced** (decide where files go,
how they are named, how hard Solarr searches), 🔴 **Expert** (internals, and contributing). They match the
interface levels *normal / advanced / expert* in the account menu → User profile.

**New? Read [getting-started.md](guide/getting-started.md)**, then follow the [user guide](guide/user-guide.md).
**What can it do?** The [feature pages](features/README.md): one per feature, each with its feature set, benefits and technical details.

## ⭐ Features

| Page | Covers |
|---|---|
| [features/libraries.md](features/libraries.md) | Media types, libraries, mixed libraries, list views |
| [features/recognition.md](features/recognition.md) | Recognition and import: evidence, preview, undo |
| [features/metadata.md](features/metadata.md) | Providers per library, ratings, pictures, franchises |
| [features/hunting.md](features/hunting.md) | The planner, RSS, upgrades, indexers and download clients |
| [features/quality.md](features/quality.md) | Targets, profiles, measured quality, strict upgrades |
| [features/storage.md](features/storage.md) | Naming, root folders, drain, recycle bin, duplicates |
| [features/arr-migration.md](features/arr-migration.md) | Moving from an Arr stack: imports, Prowlarr sync, companion tools and the comparison table |
| [features/player.md](features/player.md) | The preview player |
| [features/transcoding.md](features/transcoding.md) | Converting a library to its target quality |
| [features/discover.md](features/discover.md) | Recommendations and import lists |
| [features/users.md](features/users.md) | Accounts, access per library, interface levels |
| [features/automation.md](features/automation.md) | Scheduler, activity, calendar, statistics, health |
| [features/connections.md](features/connections.md) | Media servers and webhooks |
| [features/privacy.md](features/privacy.md) | Privacy and security |

## 🟢 Beginner: using Solarr

| Page | Covers |
|---|---|
| [getting-started.md](guide/getting-started.md) | Install, setup wizard, connect an indexer and client, first download: 15 minutes |
| [user-guide.md](guide/user-guide.md) | The map of the guide, the interface levels, the colours |
| [guide/music.md](guide/music.md) | Add, edit and follow music; duplicates |
| [guide/tv.md](guide/tv.md) | TV and anime libraries, series, unidentified files, quality |
| [guide/comics.md](guide/comics.md) | Comics and manga libraries, pull list, reading lists, reader files |
| [guide/automation.md](guide/automation.md) | What Solarr does by itself, how to watch it, how to tune it |
| [guide/people.md](guide/people.md) | People, labels, networks and following |
| [guide/favorites.md](guide/favorites.md) | Hearts, apart from follows, and the Favorites filter |
| [screenshots/](screenshots/) | The images the README and the feature pages show, from a demo instance with placeholder files |

## 🟡 Advanced: setting it up your way

| Page | Covers |
|---|---|
| [guide/connections.md](guide/connections.md) | Indexers, SABnzbd, qBittorrent, the category rule |
| [guide/libraries.md](guide/libraries.md) | Which library, moving works, several kinds in one, collections, saved filters |
| [guide/importing.md](guide/importing.md) | Import a folder, archives, held reviews |
| [guide/storage.md](guide/storage.md) | Root folders, offline roots, recycle bin, cache |
| [docker-image.md](setup/docker-image.md) | Docker run and compose, mounts, image size, memory, RAM copies, the variables people set |
| [container-runtime.md](setup/container-runtime.md) | PUID/PGID, TZ, ownership, capabilities |
| [environment-variables.md](setup/environment-variables.md) | Every variable: defaults, precedence, API keys, root folders, `_FILE` secrets |
| [startup-checks.md](setup/startup-checks.md) | How directories are checked at startup, and what deliberately is not |
| [configuration-export.md](setup/configuration-export.md) | Export and import of the settings |
| [arr-import.md](reference/arr-import.md) | Importing from supported Arr apps, Prowlarr sync and sending monitoring back |
| [import-lists.md](reference/import-lists.md) | A library's import lists: sources, preview, sync |
| [following.md](reference/following.md) | Following people, studios and networks: what is added, into which libraries |
| [discover.md](reference/discover.md) | Discover: recommendations per library, the filters, automatic adding and its preview |
| [transcoding.md](reference/transcoding.md) | Transcoding: converting library files to the target quality, the pipeline, lanes, originals and restore, the API |
| [import-rules.md](reference/import-rules.md) | What an import accepts |
| [library-quality.md](reference/library-quality.md) | Ordered quality profiles, cutoff and target, and what "fits" means |
| [naming.md](reference/naming.md) | Slots, tokens, character replacement, apply to library |
| [file-management.md](reference/file-management.md) | Sonarr-style folders, recycling bin, file dates and permissions |
| [downloads.md](reference/downloads.md) | Downloads at once, held releases, who asked and the order they are sent in |
| [library-suggestions.md](reference/library-suggestions.md) | Which library a work belongs in |
| [mixed-libraries.md](reference/mixed-libraries.md) | A library of several media types |
| [rating-limit.md](reference/rating-limit.md) | A library's maximum rating |
| [tags.md](reference/tags.md) | Tags and genre trees |
| [media-servers.md](reference/media-servers.md) | Jellyfin, Navidrome and the others: path mapping, what is pushed, watch state, the Watched list |
| [provider-definitions.md](reference/provider-definitions.md) | Providers as YAML files: folder layout, schema, safety model, Settings > Provider definitions |
| [webhooks.md](reference/webhooks.md) | Outgoing webhooks: events, payload, presets, signature |
| [alias-lists.md](reference/alias-lists.md) | Other names titles go by: lists from an address, a file or a title dump; the format; export |
| [block-lists.md](reference/block-lists.md) | Releases Solarr refuses by name, group, source or pattern: the built-in list, your own entries, added lists; what a profile still accepts |
| [metadata-providers.md](reference/metadata-providers.md) | What each provider carries and which library it serves |
| [outbound-requests.md](reference/outbound-requests.md) | The user, fresh and background request lanes and their shares |
| [books.md](reference/books.md) | Books and audiobooks |
| [comics.md](reference/comics.md) | Comics and manga: libraries, providers, identification |
| [adult.md](reference/adult.md) | The adult type |
| [media-player.md](reference/media-player.md) | The preview player: direct and converted playback, GPU encoding |

## 🔴 Expert: how it works, and contributing

| Page | Covers |
|---|---|
| [architecture.md](internals/architecture.md) | The four databases, why Go, the three kinds of work, the core concepts |
| [building.md](contributing/building.md) | Compiling the binary and the image yourself, the make targets |
| [../agents/](../agents/README.md) | Briefs for AI agents: recognition test, benchmark, code review |
| [recognition.md](internals/recognition.md) | The evidence model: signals, their independence and reliability, the calibrated confidence |
| [music-identification.md](internals/music-identification.md) | How a music file is identified: the passes, album matching, what was measured |
| [tv-internals.md](internals/tv-internals.md) | The TV parser, providers, series storage and naming |
| [tv-providers-benchmark.md](internals/tv-providers-benchmark.md) | Provider speed and richness, and the default order it set |
| [media-tools.md](internals/media-tools.md) | ffprobe, fpcalc and the tagging helper: what Alpine has, what it costs |
| [database-layout.md](internals/database-layout.md) | Which database a table belongs in, and why |
| [memory-copies.md](setup/memory-copies.md) | Running the cache or the databases from RAM, and the guard when memory runs out |
| [safe-mode.md](setup/safe-mode.md) | The instance flag that keeps transcoding, searching, RSS, cutoff and *Arr push off |
| [solarr-mode.md](setup/solarr-mode.md) | Normal, read only, pause downloads, observe and *Arr companion mode |
| [nodes.md](nodes.md) | Errands on library files, their groups, the built-in node |
| [federation.md](federation.md) | Pairing instances, linked libraries, taking files, migrating, watch state |
| [disk-io.md](reference/disk-io.md) | Disk groups, the per-disk IO gate and its priorities, latency probing, ionice |
| [pausing-tasks.md](reference/pausing-tasks.md) | Pausing and resuming scheduler tasks: what a pause holds, interrupts and keeps |
| [users-and-access.md](setup/users-and-access.md) | Roles, the per-library grants (request, add, manage) and hiding tagged items from an account |
| [benchmarks.md](internals/benchmarks.md) | Resource use in practice, the 500k corpus, the performance targets as tests |
| [duplicate-videos.md](reference/duplicate-videos.md) | Perceptual hashing of videos, the finder's levels, why not Stash's method, merging |
| [duplicate-works.md](reference/duplicate-works.md) | One work the sources list under two ids: which pairs merge by themselves, which are suggested, undo |
| [subtitles.md](reference/subtitles.md) | Subtitle inventory, per-library profiles, providers, scoring, fetching |
| [codebase-map.md](contributing/codebase-map.md) | The package tree, what depends on what, where to start reading |
| [findings.md](contributing/findings.md) | Library checks and findings: how to raise one, what a fix does |
| [coding-standards.md](contributing/coding-standards.md) | Style, structure, comments, testing |
| [sql-and-sqlc.md](contributing/sql-and-sqlc.md) | Writing queries, and the sqlc/SQLite constraints that bite silently |
| [api-generation.md](contributing/api-generation.md) | Spec-first generation and what it catches |
| [web-interface.md](contributing/web-interface.md) | Bundle, routing order, theme, the navigation tree, the list core |
| [versioning.md](contributing/versioning.md) | `YYYY.MM.R.BBBB`, milestones, releases |
| [licence-compliance.md](contributing/licence-compliance.md) | AGPL-3.0 and the §13 network clause |

## What goes here

- Algorithms that need explaining beyond a line or two
- Format specifications: release-name grammars, tag mappings, DAT files
- Provider quirks and workarounds
- Design rationale that belongs with the code
- Runbooks and operational procedures

## What does not

- Restating what the code plainly does
- Architecture decisions: those are ADRs
- Anything that will silently rot. A page nobody updates is worse than no page

A new page goes in the folder above that fits, opens with its level line (`> **Level: 🟡 Advanced.** one sentence`) and is added to the table of
its level above.
