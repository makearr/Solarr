# Getting started

> **Level: 🟢 Beginner.** About 15 minutes from nothing to your first automatic download. Every step is done in
> the web interface; the only command you type is the one that starts the container.

By the end you will have Solarr running, a library of your music, TV or movies in it, an indexer and a download
client connected, and one item on its way.

## What you need

| You need | Why |
|---|---|
| Docker (or any container runtime) | Solarr is one container, one static binary |
| A folder with your media, or an empty one | Solarr scans it; it does not need to be tidy |
| *Optional:* an indexer (Prowlarr, or any Newznab/Torznab URL) and a download client (SABnzbd or qBittorrent) | Needed to **get** new media. Without them Solarr still organises what you have |

Already run an Arr stack? Keep it running while you try Solarr: it reads supported library managers only when you ask,
and Prowlarr can keep its indexers in step (step 3).

## 1. Start it

```sh
docker run -d --name solarr \
  -e PUID=1000 -e PGID=1000 -e TZ=Europe/Berlin \
  -v /srv/solarr:/config \
  -v /srv/media/music:/music \
  -v /srv/downloads/complete:/downloads:ro \
  -p 5454:5454 \
  ghcr.io/makearr/solarr:latest
```

Or as a compose file:

```yaml
services:
  solarr:
    image: ghcr.io/makearr/solarr:latest
    container_name: solarr
    environment:
      PUID: 1000
      PGID: 1000
      TZ: Europe/Berlin
    volumes:
      - /srv/solarr:/config
      - /srv/media/music:/music
      - /srv/downloads/complete:/downloads:ro
    ports:
      - "5454:5454"
    restart: unless-stopped
```

| Line | Meaning |
|---|---|
| `PUID` / `PGID` | Who Solarr runs as, and who owns what it writes. Use the user that owns your media. It never changes the owner of files already there |
| `TZ` | Your time zone, so schedules and the calendar read right |
| `/config` | Settings and databases. **Back this up; keep it on a local disk, not a network share** |
| `/music` | Your media. Mount as many folders as you have libraries (`/series`, `/movies`, ...) |
| `/downloads:ro` | Your download client's *completed* folder, read-only. If the client names that folder differently, set a path mapping on the client (step 4) |

Open `http://<your-host>:5454`.

## 2. The setup assistant

The assistant starts with an **administrator** (user name and password), then asks how you start:

- **I already use an Arr stack**: connect Lidarr, Sonarr, Radarr, Readarr, Chaptarr, Whisparr, Kapowarr, Mylar3, Comicarr or Prowlarr,
  then paste each API key and press **Test** (it says the app and version, or whether the key, the port or the address
  is wrong). Library managers get a library and a mapping of their folders to the same folders inside Solarr's
  container, plus a choice of what comes over. The available items (monitoring, indexers, download clients and import
  lists) depend on the app. Prowlarr has no library; its key covers the indexers your other apps reach through it.
- **Fresh start**: add a library per kind of media and the folder it lives in (as the container sees it: with
  the volume `/srv/media/movies:/movies` the library folder is `/movies`), then optionally Prowlarr or one indexer and SABnzbd or qBittorrent,
  each tested before it is kept.

Languages (one-click presets) and a starting quality per library (Best available, Balanced, Space saver, or taken from the *Arr)
are asked on the way. A **Review** page then lists everything that will happen, with counts read from your *Arrs;
nothing is changed until you press **Finish setup**. The finish screen shows each import's progress and what is left for you:
indexer keys the *Arr hides, imported download clients to give their password and a category of their own, and Solarr's own health warnings.

Where you stopped is remembered on the server, so a reload or another browser carries on. Run the assistant again any time from
**Settings → General → Run setup assistant**; it only adds and never changes what you already have.

Solarr scans the folders straight away. Files whose tags carry MusicBrainz ids are recognised at once, the rest by
their track lists and names. Covers, posters and photos arrive over the next few minutes; you can already browse.

A root folder keeps **8 GB free** by default: automatic downloads stop before they would eat into it.

## 3. Starting from an Arr stack later? (optional)

Under **Connections → Arr**, connect each supported app in turn. Prowlarr synchronises indexers rather than importing a
library; Chaptarr, Narratarr and Tdarr have no Solarr connection: point a library at their folders instead.

1. Enter its address and API key.
2. Press **Preview**. This reads the *Arr and changes nothing. It shows what is new, what is already here, and
   which Solarr quality profile each of the *Arr's profiles would become. Lidarr's artists show within seconds; its
   albums are counted behind them (minutes on a large collection), and you can import without waiting.
3. Press **Import**.

Details and options: [arr-import.md](../reference/arr-import.md).

## 4. Connect an indexer and a download client

The dashboard lists what is still missing until you do this.

1. **Connections → Indexers → Add**: choose Newznab or Torznab. With Prowlarr, use the per-indexer URL
   (`http://prowlarr:9696/<id>`) and Prowlarr's API key.
2. **Connections → Download clients → Add**: SABnzbd with its API key, or qBittorrent with user name and
   password. Press **Test**.

> **One rule matters:** give Solarr its **own category** in the client (the default, `solarr-music`, is fine).
> Never reuse the category Lidarr, Sonarr or Radarr download into: they would import Solarr's downloads. The test
> fails if it finds a clash.

These screens need the **advanced** interface level: **account menu → User profile → Interface level**. The levels are
explained in [the guide hub](user-guide.md#interface-levels).

## 5. Add something

**Library → Music → Add new** (or **Discover**): search for an artist or album and press add.

- **Monitor what I add**: let Solarr go and get it. Off keeps it in the library without searching.
- **Start search for missing albums**: search at once. On by default.

TV and movies work the same way under their own library. See [guide/music.md](music.md) and
[guide/tv.md](tv.md).

## 6. Watch it work

| Where | What you see |
|---|---|
| **Downloads** | What is downloading, and what is held waiting for room |
| **History** | What was grabbed, imported or failed, and why |
| A work's own page → **Search** | When it was last searched, when it will be again, or **why it will not be** |
| The bell | What needs you: warnings and the week's failures |

When the download finishes, Solarr copies it into the library under your naming rules, checks the copy, and only
then cleans up. Nothing is deleted directly: replaced files wait in a recycle bin.

On posters and artist pages: 🟩 **green** complete · 🟥 **red** missing · 🟪 **purple** downloading · 🟨 **yellow**
not released yet · ⬜ **grey** unverified.

## 7. Let it run

You are done. On its own, every few minutes, Solarr reads your indexers' newest releases, searches the most
urgent missing items within an hourly limit, and follows each download to the end. A download that fails is
blocklisted and the item searched again. How and when: [guide/automation.md](automation.md).

## If something looks wrong

| Symptom | Look at |
|---|---|
| Container does not start, or a permission error | `PUID`/`PGID` against the folder owner: [container-runtime.md](../setup/container-runtime.md) |
| A folder shows **offline** | The disk is unmounted or unreadable; Solarr rechecks every five minutes ([guide/storage.md](storage.md)) |
| Nothing is found for an item | Its page → **Search** says why. Then **Interactive search** lists every release and every failing indexer |
| A download finishes but is not imported | The client names its download folder differently from Solarr: set the **path mapping** on the client ([guide/connections.md](connections.md)) |
| Files a scan could not place | **Unidentified** under the library; see [guide/importing.md](importing.md) |

## Where next

| If you want to... | Read |
|---|---|
| Understand every option | [User guide](user-guide.md) |
| Tune quality, naming, folders | [library-quality.md](../reference/library-quality.md), [naming.md](../reference/naming.md), [file-management.md](../reference/file-management.md) |
| Set everything from compose | [environment-variables.md](../setup/environment-variables.md) |
| Import a messy folder | [guide/importing.md](importing.md) |
| Hack on Solarr | [codebase-map.md](../contributing/codebase-map.md), [coding-standards.md](../contributing/coding-standards.md) |

## Finish setting up

The dashboard lists what is still not connected: library folder, metadata source, indexer, download client, media
server, notification, first backup and your \*Arr apps. A step ticks itself wherever you do it. Hide a step you do
not want with its cross, or the whole card with the one at the top.
