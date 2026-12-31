# Moving from an Arr stack

> **Level: 🟢 Beginner.** Bring your existing libraries and indexers with you without changing the apps you run today.

<p align="center"><img src="../screenshots/arr-connect.png" alt="Connecting an *Arr: app, name, address, API key and library mapping" width="900"></p>

## Feature set

- **Imports the supported apps, never writes to them by default.** Solarr reads Lidarr, Sonarr, Radarr, Readarr,
  Whisparr, Kapowarr and Mylar3: what they monitor, where it lives and, where the app exposes them, quality profiles,
  naming formats, indexers, download clients and the filters saved in their lists.
- **Keeps Prowlarr in step.** A Prowlarr connection brings in indexers, proxies and compatible download clients, then
  can sync them hourly. It has no media library to import.
- **Preview and mapping.** You see what would come across and choose what to bring and into which library.
- **No renames on adoption.** Solarr's naming defaults match the \*Arrs', so your existing folders stay as they are.
- **Companion mode.** Run Solarr beside your \*Arrs and, if you want, send monitoring back to them
  (`SOLARR_MODE=arr_companion`).
- **Familiar on arrival.** Add dialogs, monitor options, naming tokens, Wanted and *Cutoff unmet*, quality profiles.
- **Revertible.** An \*Arr import can be reverted like any other import.

## Benefits

- **Try it without burning bridges.** Run both side by side, mount your library read-only, decide later.
- **Keep your download stack.** SABnzbd, qBittorrent and Prowlarr stay exactly as they are.
- **Fewer tools to run.** Chaptarr and Narratarr (books and audiobooks) are covered by book and audiobook libraries,
  Tdarr by built-in transcoding to a per-library target. They have no Solarr connection: point a library at their
  folders and Solarr adopts what is there; Tdarr can keep running its own workflows beside it.
- **One app replaces eight or nine**, plus Huntarr-style search tools, because hunting is built in.

## What you get beyond the \*Arrs

| | Existing Arr stack | Solarr |
|---|---|---|
| Media types | One per app | All of them in one app (adult optional) |
| Libraries | One per instance | Any number, each with its own folders, quality, users and rating limit; mixed types allowed |
| Searching | You press *Search all* (Huntarr-style tools add a loop) | A planner hunts within a budget, plus RSS and upgrade hunting |
| Full download client | Grabs fail or wait | Held releases, sent in priority order as the client frees up |
| Import | Sorted folders, one at a time | Any folder, any depth, previewed, fully revertible |
| Packs and box sets | Weak | One download becomes many albums or seasons |
| Archives | Extracted | Read in place, never unpacked into the library |
| Unrecognised music | Stuck in the import screen | Visible as an unverified album |
| Fakes | Blocklist by release name | Blocks the exact bytes and wants the item again |
| Quality | Ordered format list | Gates, tiers and a score, judged from the real file; ties keep yours |
| Why did it do that? | A rejection string | Structured reasons kept per decision |
| Metadata | One source per app | Several per library, in an order you choose |
| Several disks | Root folders | Affinity, read-only / offline / draining, one-button drain |
| Same file twice | Two copies | One copy, linked after a preview |
| Crossover episodes | One series only | Held once, placed in both series |
| Deleting | Optional recycle bin | Always recycled first |
| Users | One login | Several, with per-library access |
| Preview player | None | In the browser, with transcoding |
| Settings | One long list | Normal / advanced / expert |
| Deployment | One .NET app per media type | One Go binary, four small SQLite databases |
| Kapowarr | Comic series can be imported | Comics and manga live with the rest of the library |
| Prowlarr | Indexer and proxy manager | Its indexers, proxies and compatible clients can stay synced |
| Chaptarr / Narratarr | Book and audiobook managers | Book and audiobook libraries; Chaptarr connects like Readarr, Narratarr's folders are adopted by a scan |
| Tdarr | Library-wide transcode workflows | Built-in transcoding to each library's target, originals restorable; Tdarr can run beside it |
| **Maturity** | Years in production | **Public beta**: core and database stable, upgrade path guaranteed from here |

## Technical details

- **REST, not database files.** Solarr talks to each \*Arr's own API with its API key; it never opens their SQLite
  databases, and only ever sends `GET` requests unless you switch on sending monitoring back.
- **Not API-compatible today.** The \*Arrs' data model cannot express editions, packs, or one file shared between
  libraries, so Solarr's own API is its own. Arr-compatible endpoints for tools written against the \*Arrs are under
  consideration as an addition, not a replacement.
- **Readarr:** books and audiobooks arrive by Goodreads id with their monitoring and library mapping.
- **Kapowarr:** comic series arrive by ComicVine id, with their monitored state and folder mapping. Its indexers and
  download clients are not imported.
- **Prowlarr:** indexers, proxies and compatible download clients can be synchronised; it is not treated as a library
  manager.
- **Narratarr and Tdarr:** no connection, import or configuration sync; their libraries are adopted by scanning their folders.
- **Measured:** about 4,000 films and 1,000 series came across in 29 to 38 minutes, paced by the metadata providers.

Further reading: [arr-import](../reference/arr-import.md), [Solarr mode](../setup/solarr-mode.md), [configuration export](../setup/configuration-export.md).

## Folders taken over

An import that adds the \*Arr's root folders can start them **read only**, on by default while Solarr runs beside the
\*Arr. Solarr then writes nothing into them, also after you leave companion mode, until you switch a folder under
Storage. Folders Solarr already knew keep their own setting.

## Chaptarr

Chaptarr connects like Readarr (address, usually port 8789, and API key). Its ebook and audiobook of one book are
read apart: each keeps its own root folder, quality profile and monitoring, so map the two folders to a book library
and an audiobook library. Books are read author by author, so a large collection takes a while. A book whose only id
is an Amazon one is listed as skipped. Sending monitoring back sets the flag of the same format, and a book or
audiobook added here reaches Chaptarr in that format (it needs one author there with a profile and folder for the
format to add by).

## Comicarr

Comicarr connects with its address (usually port 8090) and the user name and password of its web interface: its
series list does not answer to an API key. Series are matched by ComicVine id, manga by MangaDex id, and take the
paused state. Unlike Kapowarr and Mylar3 it can be written to: with "Send monitoring back" on, pausing or resuming a
series here does the same there. Import and sync take over which issues are wanted or skipped (of a paused series
nothing is wanted), and an issue set to wanted or unwanted here is marked wanted or skipped. An issue
Comicarr has downloaded, snatched, archived or ignored is left as it is. The first send only notes each issue.
