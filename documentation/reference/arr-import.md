# Importing from, and sending back to, an Arr stack

> **Level: 🟡 Advanced.** Bring over supported library managers and keep Prowlarr's indexers in step.

## Supported connections at a glance

| App | Solarr connection |
|---|---|
| Lidarr, Sonarr, Radarr, Readarr, Whisparr | Imports libraries and settings exposed by that app; monitoring can optionally be sent back afterwards |
| Kapowarr and Mylar3 | Imports comic series, their monitored state and folder mapping; no indexer, client or monitoring push |
| Prowlarr | Syncs indexers, proxies and compatible download clients; it has no media library to import |
| Chaptarr, Narratarr and Tdarr | No direct connection, import or configuration sync; a library pointed at their folders adopts what is there, and built-in transcoding covers what Tdarr does |

A connection (Connections, or step 2 of the setup assistant) is one Sonarr, Radarr, Lidarr, Whisparr or Prowlarr: its address
and API key. **Readarr** (API v1) imports its books into book and audiobook libraries alike (the library a book's root folder is mapped to decides which catalog adds it): each is added by the Goodreads work id Readarr names it by (`foreignBookId`, stored as the `goodreads` provider), monitored as Readarr has it, under the quality profile the import's mapping names; Readarr's own title, author and year stand in when no book source knows the book. Books count in the "series" tally, are linked for sending monitoring back (`/api/v1/book`), and a book added here by its Goodreads id is added to Readarr as a companion (monitored, searched when asked). Readarr authors are not imported or followed, and a book added by another provider's id (Open Library) is not sent to Readarr, whose lookup needs the Goodreads id. Download clients, indexers, import lists, remote path mappings and Media Management are read as for Lidarr (same v1 API). **Kapowarr** and **Mylar3** are comic managers: each series (a volume, a comic) is added to a comic library by its ComicVine id, monitored unless Mylar3 has it paused or ended, and placed by the folder it lives in (Mylar3 has no root folders; Kapowarr's are read). Only the series are read: no indexers, download clients, import lists or monitoring sent back. Kapowarr is read with `GET /api/volumes?api_key=`, Mylar3 with `GET /api?cmd=getIndex&apikey=`. The same options panel is on the Connections page and in the
setup assistant.

## What an import brings in

Each run chooses; nothing is imported that is not ticked.

| Choice | What it does |
|---|---|
| **What the *Arr holds** | Its items become works and follows here, as the add dialog would add them: monitored ones, unmonitored ones (they stay unmonitored), a Lidarr album filter, its quality profiles mapped to ours, and its Media Management as a library's File Management. A preview counts them first. |
| **Its paths** | Its root folders are added here and attached to a library, with path rewrites for how the *Arr's paths read here (`/porn` as `/mnt/media/porn`). A scan follows. |
| **Only the monitoring status** | Nothing is added. What is already here, matched by the same ids, is monitored or not as the *Arr says, both ways. An item not held here is counted as skipped. |
| **Its indexers** | Its Newznab and Torznab indexers are added with their address and key, switched as they are there. |
| **Its download clients** | The ones Solarr has a client for, added **switched off**: an *Arr hides a client's password. |

Items are matched by the id each app keeps: MusicBrainz for Lidarr's artists and albums, TheTVDB for Sonarr, TMDB for Radarr,
StashDB for Whisparr (a scene's `stashId`, a performer's and a studio's `foreignId`). Whisparr's scene list is one response of
over a hundred megabytes that takes minutes, so it is read as a stream with a twenty-minute limit.

Whisparr: a monitored **performer** or **studio** becomes a follow (their scenes arrive as the follow runs), a **scene** is added
by its StashDB id, monitored as there ([adult.md](adult.md)).

## Taking the naming scheme

Every app but the comic managers has its naming read from `config/naming` into one shape (`arrimport.Naming`, each format filed under the Solarr slot it fills). `naming.TranslateArrTemplate` writes each template in Solarr's syntax: known tokens stay, an affix that shows only with a value (`{-Release Group}`) becomes a `[conditional]`, literal square brackets are escaped, a text token's `:30` becomes a truncation, and a token Solarr has no counterpart for is dropped and named ("Not taken over") with the leftover separators tidied. The preview lists the translated templates and example names per library (`naming_changes`, and for a library not made yet, top level against a new library's defaults); `naming_into` on the sync options takes them. The setup assistant ticks the box for each library it makes.

## Sending monitoring back

A connection may send the monitored flag of what an import matched back to its *Arr (**off** until its owner turns it on, at the
connection or in the setup assistant). It is the one thing Solarr writes to an *Arr; ADR-52 had none.

- Only items an import linked are touched (`arr_link`), and only their `monitored` field: the resource is read, that field
  changed, and written back whole.
- Solarr's state stands: a work is monitored when any of its wanted items is, a person or studio when someone follows them. What
  differs at the *Arr is written over it. To take the *Arr's state instead, run an import for the monitoring status only.
- Only what is linked is read: books and albums by their ids, in batches, not the app's whole list.
- It runs every six hours (*Keep monitoring in step with the *Arrs* in the scheduler), and *Send now* on the connection starts it at
  once. It runs apart from the request (`POST /arr/instances/{id}/push` answers 202); the connection shows that it is sending,
  then when it last did, how many items changed and why it stopped short.

## People and studios

A Whisparr (v3 and v5) connection keeps its performers and studios in step with follows, and a Radarr connection its *TMDb
person* import lists (**on** per connection, `sync_people`). It runs after an import of the connection finished: with that
import, on the schedule above, and with *Send now*. Reading needs no `push_monitoring` and also happens in safe mode and
observe mode; nothing is sent there.

- A monitored performer or studio, and the person of an enabled list, is followed (performers and people with their whole
  back catalogue) and made a favorite of every user.
- The value both sides last agreed on (`arr_link.synced_monitored`) says who moved. Unmonitored at the app, or the list gone:
  only a follow the sync made is ended, and only when no other connection monitors that person.
- A follow or unfollow made in Solarr is sent to Whisparr as `monitored`, with `push_monitoring`. Follows older than the
  connection's first pass are never sent, nor are follows another connection's sync made. A performer Whisparr does not
  list is not added to it. Radarr has no monitored cast and is only read.
- Reverting an import forgets the connection's people links, so the removed follows are not read as unfollows.

## Living beside the *Arrs

In **`arr_companion`** mode ([solarr-mode.md](../setup/solarr-mode.md)) Solarr never searches or downloads. An item added in Solarr is
handed to the connected Radarr, Sonarr, Lidarr (an album or artist by MusicBrainz id) or Whisparr (a scene, by its StashDB or
ThePornDB id) under that *Arr's most-used profile and folder, and Solarr follows the *Arr's monitoring and finds the file at
the next scan.

## Where it is

`internal/importing/arrimport` (the clients, including `SetMonitored`), `internal/importing/arrmap` (the walk, the monitoring
of what is held, `arrmap.Importer`), each type's `arrimport.go` (`music.LidarrImport`, `tv.SonarrImport`, `movie.RadarrImport`,
`adult.WhisparrImport`: what an item of that app becomes), `cmd/solarr/adapters/arr*.go` (the run and its recording, `arr_link`,
the preview's sums, `arrpush.go`), `internal/api/apiserver/arrimports.go` and `api/openapi.yaml` (`ArrSyncOptions.mode`, `limit`,
`indexers`, `download_clients`; `push_monitoring` on a connection; `POST /arr/instances/{id}/push`).

Lidarr's import adopts from Lidarr's record and calls no metadata source (16k albums at MusicBrainz's 1/s would take hours);
Sonarr, Radarr and Whisparr add through the type's own add, which reads its sources.

## Merging two libraries

Two libraries of one media type can be merged (Settings, Libraries, *Merge into…*; `POST /categories/{id}/merge`): the wanted
items, requests, collections, import sessions, moves and follows of the first become the second's, its root folders are
attached to the second, its access grants are dropped and it is removed. A work both held is wanted once. Files stay where
they are; each library's rollups are recomputed.

## Deleting a library

`DELETE /categories/{id}` (Settings, Libraries, remove) ends the library's records in `library.db` (`library.CategoryRemovals`): its wanted
items, the works only it held, the file records on the root folders only it used, requests, collections, import sessions, moves, follows, transcode
items and Discover rows. Then its access grants are revoked and its root folders detach, and the library goes; a detached root can be deleted.
Files on disk are never touched, and adding the folder again and scanning restores the records. A placement rule, download folder, linked *Arr
instance, import list or further media type still refuses it. Library ids are never reused (`category` is AUTOINCREMENT). At startup, records
naming a library that no longer exists end the same way, together with the file records of roots no library uses.

## Prowlarr sync

A Prowlarr connection keeps indexers in step instead of importing a library. Under the connection, choose what follows:
active indexers, paused indexers (added paused), only indexers with a category of a media type Solarr serves (movies,
audio, TV, adult, books; not console or PC), and whether to sync every hour. **Sync now** runs it at once; the task
"Sync Prowlarr indexers" runs the automatic ones. The followed indexers appear under Connections > Indexers marked
"from Prowlarr". Each is the site behind the Prowlarr indexer (NZBgeek is the NZBgeek indexer itself), so Solarr can
take over from the *Arrs. Prowlarr hides every indexer's API key, so one with a hidden key stays "via Prowlarr", searched
through Prowlarr's per-indexer address, until the key is entered on its row ("Use it directly"). Sites without a key, and
public sites Solarr has its own indexer for, switch at once. The option "Use Prowlarr itself as the indexer" (off by
default) keeps every indexer on Prowlarr's address and key. The option "FlareSolverr" adds an address to the proxy list;
each indexer chooses it under its own proxy.

Priority comes from Prowlarr when an indexer is added and is Solarr's after that. A pause follows Prowlarr only when
Prowlarr's own flag has changed since the last sync, so pausing an indexer here is not undone by the next sync.

### Proxies

Connections > Indexers > Proxies lists the proxies an indexer can go through: HTTP, SOCKS5 and FlareSolverr. Each indexer
picks one. With the Prowlarr option "Proxies" on, Prowlarr's FlareSolverr and credential-free HTTP/SOCKS5 proxies are
copied into the list and given to the indexers that share a tag with them in Prowlarr; a proxy you chose by hand is kept.
Prowlarr's own FlareSolverr address is often `http://localhost:8191/`, which is that host's localhost: change the copied
entry to an address Solarr can reach. A proxy an indexer uses cannot be removed.

FlareSolverr is asked only when a site answers with a Cloudflare or DDoS-Guard challenge; its clearance cookies and user
agent are then reused for the site's next requests, so downloads still go straight to the site.

## One library per root folder

A connection has one library (its media type's, chosen on the connection). Its pull options (`ArrPull.root_libraries`, Connections > Arr apps)
can send what lies under one of the *Arr's own root folders (as the *Arr names it, before the path rewrites) to another library of the same
media type: the library of the longest matching root wins over the connection's (`ArrSync.categoryFor`, used by imports, syncs and the
preview). Adding a work to the *Arr when Solarr adds one (Companion mode) uses the *Arr root folder chosen for that library, and a connection
serves every library it has a root for (`ArrInstance.TakesLibrary`).
