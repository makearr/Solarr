<p align="center"><img src="web/public/icon-192.png" alt="Solarr" width="96"></p>

<h1 align="center">Solarr</h1>

<p align="center"><b>Your media library, managed properly.</b><br>
Music, TV, anime, movies, books, audiobooks, comics and podcasts. One app. No more <code>New folder (3)</code>.</p>

<p align="center">
<a href="#quick-start">Quick start</a> ·
<a href="#features">Features</a> ·
<a href="documentation/README.md">Documentation</a> ·
<a href="#how-you-can-help">How you can help</a>
</p>

<p align="center"><img src="documentation/screenshots/tour.gif" alt="A short tour of Solarr: the dashboard, the movie wall, a movie page, a series page and the album wall" width="900"></p>

## What is Solarr?

Solarr is a **self-hosted media manager**. You point it at the folders where your media already lives, and it:

1. **works out what every file is**, from tags, tracklists and what the file really contains, not just its name;
2. **fills in the picture**: covers, posters, cast, descriptions, ratings, collections;
3. **tidies up**, if you want: one consistent folder structure any media server understands;
4. **keeps it complete**: finds what is missing, and better copies of what you have, through your indexers and download client;
5. **lets you browse and play** it all in a fast web interface.

Think of Solarr as one place for the media-management parts of your stack. It replaces the separate Lidarr, Sonarr,
Radarr, Readarr, Chaptarr, Narratarr, Kapowarr and Whisparr workflows, and keeps Prowlarr as your indexer manager.
Every decision shows its reasons, every irreversible step is previewed first, and nearly everything can be undone in
one click.

> 🧪 **Public beta.** The core functionality is confirmed stable, and so is the database: the schema is settled and
> works, and every future version will come with a stable upgrade path from the last release. Solarr still moves fast,
> so mount your library **read-only** (or point Solarr at a copy) until you trust it. It will not eat your files, but
> you should not have to take a stranger's word for that.

## Why you might like it

- **Messy folders are the normal case.** Point it at any folder, any depth. It inspects, shows a preview, and an import
  can be undone as a whole. On a real library of about 200,000 audio files, 99.9 % were recognised on the first scan.
- **One app, many libraries.** Kids' library, partner's audiobooks, your questionable 90s eurodance phase: separate
  libraries, separate rules, separate logins.
- **It judges the file, not the release name.** Fake "1080p" upgrades are refused; ties keep what you have; no upgrade loops.
- **Nothing is deleted behind your back.** Everything goes to a recycle bin first, and every byte is stored once.
- **Fast with huge libraries.** A filtered page of a 500,000-file library comes back in a few milliseconds.
- **Private.** No telemetry, no accounts, no phoning home: privacy and localhost first. It contacts only the metadata
  providers, indexers and download clients you configure. Don't take our word for it: point your own AI at the code.

## Quick start

```yaml
# docker-compose.yml
services:
  solarr:
    image: makearr/solarr:latest       # also ghcr.io/makearr/solarr; amd64 and arm64
    container_name: solarr
    restart: unless-stopped
    environment:
      PUID: 1000
      PGID: 1000
      TZ: Europe/Berlin
    ports:
      - "5454:5454"
    volumes:
      - ./config:/config               # settings and databases: local disk, not NFS/SMB
      - /srv/media:/media:ro           # your library; drop :ro once you trust Solarr
      - /srv/downloads:/downloads      # the same path your download client reports
```

Run `docker compose up -d`, open **http://localhost:5454**, and the setup wizard asks for two things: an administrator
account and your first library (a name, a type, a folder). Solarr scans straight away; you can browse while covers
arrive. Afterwards the dashboard tells you what is still missing, such as an indexer or a download client.

**Next:** [getting started](documentation/guide/getting-started.md) (15 minutes, first download included) ·
[the Docker image](documentation/setup/docker-image.md) (`docker run`, mounts, GPU, memory) ·
[environment variables](documentation/setup/environment-variables.md) (none is required).

## A quick look

| | |
|---|---|
| [![Album wall](documentation/screenshots/music-albums.png)](documentation/screenshots/music-albums.png) **Music**: albums as a poster wall, table or overview, with filters and bulk edit | [![Series page](documentation/screenshots/tv-series-page.png)](documentation/screenshots/tv-series-page.png) **A series**: ratings from every source, cast, seasons and the file behind each episode |
| [![Movie wall](documentation/screenshots/movies.png)](documentation/screenshots/movies.png) **Movies**: posters, editions, collections and franchises | [![Book wall](documentation/screenshots/books.png)](documentation/screenshots/books.png) **Books and audiobooks**: authors, series, covers and narrators |
| [![Import preview](documentation/screenshots/import-preview.png)](documentation/screenshots/import-preview.png) **Import**: a preview of what each folder becomes, before anything moves | [![Indexer catalogue](documentation/screenshots/indexer-catalog.png)](documentation/screenshots/indexer-catalog.png) **Indexers**: from Prowlarr, or from the built-in catalogue |
| [![Podcast](documentation/screenshots/podcast.png)](documentation/screenshots/podcast.png) **Podcasts**: shows and episodes with the feed's cover, description and dates | [![Dashboard](documentation/screenshots/dashboard.png)](documentation/screenshots/dashboard.png) **Dashboard**: recently added, every library at a glance, what needs attention |
| [![Quality](documentation/screenshots/quality-settings.png)](documentation/screenshots/quality-settings.png) **Quality**: pick a target and you are done; profiles when you want more | [![Light theme](documentation/screenshots/tv-series-page-light.png)](documentation/screenshots/tv-series-page-light.png) **Themes**: Solarr blue by default, dark and light; Nord and more under *Appearance* |

<sub>Screenshots are from a demo instance: every title, name and picture in them is invented.</sub>

## Features

- **Paired instances.** Two Solarr instances keep linked libraries in step and take missing files from each other ([how](documentation/federation.md)).
- **Worker nodes.** Start the same image on the NAS or on a machine with a GPU and let it scan, probe, make previews and convert for your instance, its processor and graphics hardware each with a queue of their own ([how](documentation/nodes.md)).

Each feature has its own page: what it does, why you would want it, and how it works underneath.
The full list: [documentation/features](documentation/features/README.md).

### Core: what Solarr is for

| Feature | What you get |
|---|---|
| [**Libraries and media types**](documentation/features/libraries.md) | Music, TV, anime, movies, books, audiobooks, comics and manga, podcasts (adult optional, off by default). Any number of libraries, mixed types allowed, one file shared by two libraries |
| [**Recognition and import**](documentation/features/recognition.md) | Any folder, any depth. Embedded ids, whole-tracklist matching, tags, optional audio fingerprints. Preview first, undo the whole import in one click |
| [**Metadata**](documentation/features/metadata.md) | Several providers per library in an order you choose; free keyless sources out of the box; ratings, pictures, collections and franchises |
| [**Hunting and downloads**](documentation/features/hunting.md) | A planner searches within an hourly budget, plus RSS sync and upgrade hunting. Prowlarr, Newznab/Torznab or the built-in indexer catalogue; SABnzbd, NZBGet, qBittorrent, Transmission, Deluge and more |
| [**Quality**](documentation/features/quality.md) | Judged from the measured file. Upgrades must strictly win, ties keep yours, fakes are blocked by their exact bytes |
| [**Files, folders and storage**](documentation/features/storage.md) | \*Arr-style naming with rename previews, many disks per library, one-button disk drain, recycle bin, duplicates merged into one copy |
| [**Moving from an Arr stack**](documentation/features/arr-migration.md) | Imports Lidarr, Sonarr, Radarr, Readarr, Chaptarr, Whisparr, Kapowarr and Comicarr; syncs indexers from Prowlarr; preview and mapping, no renames on adoption |

### Advanced: for when you are hooked

- [**Preview player**](documentation/features/player.md): play anything in the browser, as a bar, corner window or full
  screen; converted on the fly (GPU on Intel and AMD) when the browser cannot play it.
- [**Transcoding**](documentation/features/transcoding.md): convert a library to its target quality in the background;
  originals kept and restorable.
- [**Discover and import lists**](documentation/features/discover.md): recommendations per library from the charts of
  its sources, optional automatic adding with a preview.
- [**Users and interface levels**](documentation/features/users.md): several accounts with access per library,
  requests, and a normal / advanced / expert interface.
- [**Automation and activity**](documentation/features/automation.md): a scheduler you can watch and pause, activity
  and history, calendar with a subscribable link, statistics, health checks, backups.
- [**Media servers and webhooks**](documentation/features/connections.md): Jellyfin, Emby, Navidrome, Komga, Kavita,
  Audiobookshelf, Calibre and Stash told about new files; webhooks to Discord, Slack, ntfy, Gotify and Apprise.
- [**Privacy and security**](documentation/features/privacy.md): no telemetry, encrypted secrets, every outbound request
  through one guarded client.

## Coming from an Arr stack?

Solarr brings the library-management work of **Lidarr, Sonarr, Radarr, Readarr, Chaptarr, Narratarr, Kapowarr and
Whisparr** into one app, and keeps **Prowlarr** as your indexer manager. It imports your Lidarr, Sonarr, Radarr, Readarr,
Whisparr, Kapowarr and Mylar3 setup, and syncs your indexers, proxies and compatible download clients from Prowlarr. It feels
familiar on purpose: add dialogs, monitor options, naming tokens, Wanted, *Cutoff unmet* and quality profiles are all here.

| You use | In Solarr |
|---|---|
| Lidarr, Sonarr, Radarr, Whisparr | Music, series, anime, movies and adult libraries; what they monitor, their folders, profiles, naming, indexers and download clients imported |
| Readarr, Chaptarr, Narratarr | Book and audiobook libraries with authors, series and narrators; Readarr and Chaptarr are imported, Narratarr libraries are adopted by scanning their folders |
| Kapowarr, Mylar3 | Comic and manga libraries with a pull list; comic series imported |
| Prowlarr | Stays your indexer manager; indexers, proxies and download clients synced |
| **Tdarr** | Built-in **transcoding**: pick a target quality per library and Solarr converts in the background (GPU on Intel and AMD), keeps the originals restorable and never re-converts a file already at target. Tdarr can keep running its own workflows beside it |

The safest way to try it is beside your current stack: let Solarr read the supported connections, keep your library
read-only at first, and decide later. It is not a port; the Arr data model cannot express editions, packs or one file
shared between libraries. Details and the comparison table are in
[moving from an Arr stack](documentation/features/arr-migration.md).

## How you can help

Solarr has been tested on exactly one person's library. Yours is different, and that is precisely what makes it useful.
In order of how much it helps:

1. **Report every bug you hit**, with as much detail as you can: version (bottom right of the interface), what you did,
   what you expected, what happened, and the messages from *Status → Logs*. [Open an issue](https://github.com/makearr/Solarr/issues).
2. **Test recognition on your library.** Does Solarr recognise most of it? Report what it misses or gets wrong, with
   the file name and folder (anonymised is fine) and, if you can, the correct item at a provider.
3. **Test an Arr migration.** Point Solarr at your Lidarr, Sonarr, Radarr, Readarr, Whisparr or Kapowarr (it only
   reads) and report what came across wrong. Prowlarr indexer sync feedback is useful too.
4. **Test transcoding on NVIDIA hardware.** The NVENC path is written but untested: there is no NVIDIA GPU in the project.
5. **Test with Plex.** There is no Plex server here either. Does Plex read a Solarr-organised library correctly?
6. **Benchmark a library import.** How long did the first scan take, with how many files, on what hardware and storage?
7. **Point an AI agent at the code** to hunt for bugs, performance traps and security vulnerabilities, and send the report.

Security vulnerabilities go **privately** through [GitHub's advisory form](https://github.com/makearr/Solarr/security/advisories/new),
not a public issue ([SECURITY.md](SECURITY.md)). Pull requests are welcome, but **ask first** (open an issue) before you
build a feature: anything that touches Solarr's core values (safety, privacy, the generic core) may be declined, however
good the code. Details: [CONTRIBUTING.md](CONTRIBUTING.md). And of course: star the repository and tell a friend with
a messy hard drive.

### Let your AI agent do the legwork

Got a coding agent (Claude Code, OpenAI Codex, Qwen Code, ...) and spare usage? The [agent briefs](agents/README.md) tell
it exactly what to do and produce a report you post with your own GitHub account:

| Brief | Your agent... |
|---|---|
| [recognition-test.md](agents/recognition-test.md) | runs a throwaway Solarr against your library (**read-only**), measures recognition, lists what went wrong, optionally tests the \*Arr import |
| [recognition-benchmark.md](agents/recognition-benchmark.md) | measures how long recognition takes on your hardware, and what it costs |
| [code-review.md](agents/code-review.md) | reviews one area of the code for bugs, performance traps and security vulnerabilities |

Just tell it: *"Read `agents/recognition-test.md` in https://github.com/makearr/Solarr and follow it."* The briefs keep
your library read-only, keep your keys out of the report, and ask you before any file name ends up in it.

## Built with AI

Let's be honest up front: **Solarr would not exist without AI**, and the interesting part is how that works.

**The architecture was designed by a human. The typing was done by AI.** Everything that decides what Solarr *is* was a
human decision: the functionality, the generic core with media types as declarations, the database architecture (the
four-way split, WAL mode, the priority writer queue), the quality model, the safety rules.

- **[Claude Code](https://claude.com/claude-code)** wrote the code, the tests, the migrations and the documentation against that design,
  mostly with Claude Opus on a Pro plan. Yes, one Pro plan. Its usage limits have become the project's sprint planning.
- **Claude Fable 5.2** helped plan the advanced features: working out designs, poking holes in them, and writing the plans the code was built from.
- **Other AI agents** (OpenAI Codex, Qwen Code and others) are used as a second pair of eyes for bug and security
  vulnerability hunting. Agents from different vendors disagree in useful ways.
- **A heavy human validation loop.** Every feature was reviewed, argued with, sent back and re-checked. "Did you actually
  look at it, or did the tests just pass?" is a sentence that gets said a lot in this project.
- **Automated checks at every step**: strict Go static analysis and linting, the race detector, generated-code checks,
  latency budgets that fail the build when missed, and a known-vulnerability scan of every Go module and web package.
- **Tested on a real library** of about 250,000 files, **without a backup**. If that does not show the author trusts it,
  nothing will. (You should still make one. Do as I say, not as I do.)

| | |
|---|---|
| Development started | 31 August 2026 (almost four months ago, as of December 2026) |
| Go | about 637,000 lines, of which about 213,000 are tests |
| TypeScript (web interface) | about 110,000 lines |
| Commits | over 4,600 |
| Docker image | about 199 MB to download, 514 MB on disk (December 2026) |

**Want to support Solarr?** Gift a Claude subscription: the compute goes straight into the project, and it is the only
fuel this thing runs on. Ask through a GitHub issue where to send it.

The ideas, the taste and the stubbornness are human; the typing is very much not. Read the
[coding standards](documentation/contributing/coding-standards.md) and judge the result yourself.

## What may come next

Bigger features under consideration, in no particular order and with no promises:

- **More media types**: music videos, sports videos and magazines.
- **Federation**: paired Solarr instances sharing libraries and work.
- **Arr-compatible API endpoints**, so tools written for the Arr stack can talk to Solarr.
- **A better built-in media player.**

Want one of these sooner, or something else entirely? [Open an issue](https://github.com/makearr/Solarr/issues).

## Documentation

| | |
|---|---|
| **Start here** | [Getting started](documentation/guide/getting-started.md) · [User guide](documentation/guide/user-guide.md) · [Features](documentation/features/README.md) |
| **Installing** | [The Docker image](documentation/setup/docker-image.md) · [Environment variables](documentation/setup/environment-variables.md) · [Container runtime](documentation/setup/container-runtime.md) |
| **Under the hood** | [Architecture and why Go](documentation/internals/architecture.md) · [Benchmarks and resource use](documentation/internals/benchmarks.md) · [Database layout](documentation/internals/database-layout.md) |
| **Contributing** | [How to help](CONTRIBUTING.md) · [Building it yourself](documentation/contributing/building.md) · [Codebase map](documentation/contributing/codebase-map.md) · [Coding standards](documentation/contributing/coding-standards.md) |
| **Everything** | [The documentation index](documentation/README.md) · [Changelog](CHANGELOG.md) |

## Licence

[AGPL-3.0-or-later](LICENSE). Free to use, modify and self-host. If you run a modified version as a service for others,
you must make your changes available to them. Third-party reuse: [ATTRIBUTION.md](ATTRIBUTION.md).
