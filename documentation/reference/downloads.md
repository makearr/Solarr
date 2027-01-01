# Downloads: what is sent, and what waits

> **Level: 🟡 Advanced.** Why a release is sent now, held, or ordered as it is.

## Indexers

Connections -> Indexers -> **Add indexers…** opens Prowlarr's add list: every indexer Solarr can search
(`GET /indexers/schema`), narrowed by words, protocol, privacy (public, semi-private, private) and media. Tick any
number, then **Next** asks each for its address (a mirror where it has several) and its key, with a Test for each
(`POST /indexers/test`); nothing is added until **Add**. Every entry is optional. An indexer remembers the entry it
came from (`definition`), so the list marks it as already added.

| Kind | Entries | Signs in with |
|---|---|---|
| Newznab / Torznab (generic) | any Newznab or Torznab address, Prowlarr's per-indexer ones included | API key, optional |
| Prowlarr's Newznab presets | abNZB, altHUB, DOGnzb, DrunkenSlug, GingaDADDY, Miatrix, Newz-Complex, NinjaCentral, Nzb.su, NZBCat, NZBFinder, NZBgeek, NZBNDX, NzbPlanet, NZBStars, OZnzb, SimplyNZBs, SpotNZB, Tabula Rasa, Usenet Crawler | API key |
| Public torrent | AnimeTosho (usenet and torrent feeds), The Pirate Bay (apibay), Nyaa, YTS, Knaben, Internet Archive, SubsPlease | nothing |
| Private torrent | Redacted, Orpheus (Gazelle, music), FileList, HDBits, PassThePopcorn, BeyondHD, BroadcasTheNet | API key, or user name and passkey |
| Soulseek | slskd's search: music, films, TV, anime and books | slskd API key |

Each is Prowlarr's native implementation of the site's own API, on `indexer.Base`
(`internal/acquiring/indexer/base.go`): bounded requests, fetching a result's file with the indexer's headers,
declared capabilities, and the words of a structured query for a site that takes only words. Results are mapped onto
Newznab categories and kept to the ones a search asks for, so a movie tracker answers a music search with nothing.
Prowlarr's scraped sites (its Cardigann definitions) are not ported: ADR-43 keeps Solarr to documented APIs; add them
through Prowlarr or Jackett as Torznab. A private site's test makes its cheapest signed-in call, so it proves the key.

**Soulseek** searches through slskd (`internal/acquiring/indexer/soulseek`) for every media type: a search is started,
awaited for 12 seconds and read. A peer's folder holding audio is one release, named "Artist - Album [FLAC]" from its
folders (an .m4b one is an audiobook). Video and books are releases too: a folder of them named for what was searched
(a season, a film with its extras) is one release, and any other film, episode or book is one of its own with the
files that share its name (its subtitles). A name with an episode or season in it is filed as TV; other video as both
films and TV, since an anime episode's name often looks like a film's. Soulseek has no feed of what is new, so RSS
sync asks it nothing. A release's link carries its files as a direct release, which slskd as a download client fetches;
slskd follows a whole folder by the folder, and one file by its name. Searching needs
slskd as an indexer and downloading needs it as a download client; each offers the other, at the same address with
the same key, and neither is added unless the person asks: a tick when adding either, or the offer on its row
(`POST /indexers/{id}/companion`, `POST /downloaders/{id}/companion`), which "Not now" hides.

A wanted item a paired instance already has is taken from there before any indexer is asked, and needs no download
client (documentation/federation.md, "Taking a file from another instance").

## Download clients

Every kind of client Lidarr and Sonarr offer is offered here, and none is configured until the person adds one
(Connections -> Download clients). `GET /downloaders/schema` lists the kinds, as Sonarr's `/downloadclient/schema`
does: each kind's protocol, what it signs in with, and the settings it needs beyond the shared ones. The add dialog
is drawn from it, and a client is refused on write when it lacks what its kind needs (an address, a blackhole's
folders) or names a kind Solarr cannot drive.

| Kind (`impl`) | Protocol | Signs in with | Its own settings | Category |
|---|---|---|---|---|
| SABnzbd (`sabnzbd`) | usenet | API key | | category |
| NZBGet (`nzbget`) | usenet | user name, password | | category |
| Usenet Blackhole (`usenetblackhole`) | usenet | | NZB folder, watch folder | |
| qBittorrent (`qbittorrent`) | torrent | user name, password | | category, created on first send |
| Transmission (`transmission`) | torrent | user name, password | URL base (`/transmission/`) | a folder below its download folder |
| Vuze (`vuze`) | torrent | user name, password | URL base (`/transmission/`) | as Transmission, through its Web Remote |
| Deluge (`deluge`) | torrent | web UI password | | Label plugin label, created on first send |
| rTorrent (`rtorrent`) | torrent | user name, password (HTTP) | URL path (`RPC2`) | label (`custom1`) |
| µTorrent (`utorrent`) | torrent | user name, password | | label |
| Flood (`flood`) | torrent | user name, password | | tag |
| aria2 (`aria2`) | torrent | RPC secret | RPC path (`/rpc`) | none |
| Torrent Blackhole (`torrentblackhole`) | torrent | | torrent folder, watch folder, save magnet links | |
| slskd (`slskd`) | ddl | API key | | |

**One base for every kind** (`internal/acquiring/download`, Sonarr's `DownloadClientBase` and its
`TorrentClientBase`/`UsenetClientBase`). A kind declares a `Definition` and implements only what differs:
`TorrentClient` (`AddTorrentFile`, `AddMagnet`, ...), `UsenetClient` (`AddNZB`, ...) or `DirectClient`
(`AddDirect`, ...), each with `Probe` for its connection test. `NewTorrent`, `NewUsenet` and `NewDirect` supply the
rest: the info hash every torrent is tracked by and the magnet-or-file choice, refusing what is plainly not an NZB,
reading a direct release, queue totals, never asking a client to pause nothing. The registry
(`cmd/solarr/adapters/connect/downloadclients.go`) lists the kinds; searching, polling and the connection test build every
client through it.

**Seeding** (torrent clients, per client, with Remove completed on): an imported torrent stays in the client until it has
shared `seed_ratio` or seeded `seed_minutes`, whichever comes first, or both with `seed_both`; `max_seed_minutes` is a hard
stop that removes it whatever the ratio, so a tracker that never lets a ratio be met cannot keep it for ever. Then the
torrent and its files go and the acquisition is CLEANED (`internal/acquiring/poll`, `sweepSeeding`).

What a kind cannot do: aria2 and rTorrent never delete a removed torrent's files themselves (rTorrent's are deleted
when ruTorrent's erasedata plugin is installed); NZBGet keeps the files of a job it finished; a blackhole and slskd
cannot pause, and a blackhole forgets a download only by deleting it. A blackhole download counts as finished once its
files have not changed for a minute, and its watch folder becomes a download folder when it is added.

**slskd** takes a direct release: JSON naming the peer and the files of one of its folders
(`{"source": "user", "files": [{"path": "@@music\\Artist\\Album\\01.flac", "size": 123}]}`). No indexer answers
one yet, so an slskd client receives nothing until a Soulseek search source exists.
An album whose peer shares it as disc folders (`CD1`, `Disc 2`) is one release and one download; slskd lays the discs down
as sibling folders, so the poll moves them under `<downloads>/.solarr/<id>/` before the import reads that single folder.

## Missing albums are searched on their own

Two scheduled tasks (Status -> Schedule) do what Lidarr leaves to a person pressing *Search all*:

- **Plan what is wanted** (every 5 minutes, advanced) reads every album whose state or search record
  changed, plus a slice of the rest so a whole pass takes a day, and writes the hunt queue: which
  monitored MISSING or PARTIAL albums may be searched, how urgently (the priority ladder below), and
  from when. An album with a known street date waits until 12 hours after it; one just searched
  waits 6 hours, then 12, 24, doubling to a week. Tracks are never searched on their own.
- **Search for what is missing** (every 15 minutes by default, **Search every** on the Automatic searching card)
  searches the most urgent eligible items, least recently searched first, and sends the best release as an
  automatic grab. Each run spends its part of **Automatic searches per hour** (Settings -> Searching, default 30,
  0 = off: a quarter of it every 15 minutes), dealt to the libraries by their **search shares** (one per kind of
  search: new releases, gaps, upgrades; default 1 each, 0 none) by a weighted round robin that carries over between runs; what one library cannot use goes to the others.
  An item with a download already on its way costs nothing and is looked at again in an hour. Every search counts
  toward the backoff, whoever started it.

**A person's search** is one set of routes for every media type: `POST /works/{id}/search` (interactive:
decisions recorded, nothing sent), `POST /works/{id}/grab` (automatic: the best release is sent),
`GET /works/{id}/candidates` and `.../candidates/{decisionId}/send|blocklist`. Each takes a scope: `group` (a
season's ref), `part` (one episode's id; its season is searched, narrowed to it) or neither (an album). The work's
type answers it through `media.Searching`; music searches whole albums only, as Lidarr does, and refuses a `part`.
A search body replaces the work's own words by the keys of the type's `search_terms` (music: artist and album).

**RSS sync** (every 15 minutes, as Lidarr's) reads each indexer's newest 100 audio releases
(each indexer's **Music categories**, Connections -> Indexers, default 3000 Audio -- without a
category a feed is mostly television; searches use the same categories), groups them by the artist they
name, and judges each group against that artist's wanted albums exactly as a search would. The best
accepted release is sent as an RSS grab. Nothing is searched, and an album's search backoff is left
alone. Artists are matched by name ignoring case; an alias or a differently spelled name is not yet
matched.

**Free space gates automatic downloads** (ADR-12). The hunt, RSS sync and Search all never send a
release larger than the library's headroom: the most free space above its reserve on a root that
takes new files (Storage; measured by the capacity task every 6 hours), less what the
library's downloads already on their way will take. A root's reserve is the larger of its absolute reserve and its percentage (default 5%) of the folder's size (`RootFolder.ReserveBytes`); every placement, move and conversion reads it there. A library
with no headroom is skipped by the hunt without spending its budget, and the dashboard says
automatic downloads are paused. Your own grabs are never gated.
The download folders (with remote paths as mapped) are measured at the time of the grab too: a release larger than the roomiest
of them has free is not sent.

Every search asks all enabled indexers at once and waits at most **20 seconds** for them (ADR-37):
a dead or slow indexer bounds a search instead of adding to it. The album page and Interactive
search name each indexer that failed or did not answer in time.

An album's page says, under Search, when it was last searched and when the automatic search will
look again -- or why it will not: a download on its way, a release held for room, no indexer,
searching switched off, no free space, not yet planned, or waiting for its release date.

Adding from **Discover** with **Start search for missing albums** ticked (on by default, remembered
per person) searches an album at once, as Lidarr does. For an artist it adds their albums now rather
than at the 12-hourly subscription expansion, then searches the missing ones. Monitoring an album
from its page does not search; the hunt picks it up within 15 minutes.

Once a release is in a download client, the client decides the order. So Solarr sends each client
only as many releases as its **Downloads at once** (per client, default 10; ADR-57) and keeps the
rest **held**, in its own order, until a download finishes or is removed.

## Who asked decides whether a release waits

| Grab | Examples | Full client |
|---|---|---|
| **Yours** | an album's *Search*, a release picked in *Interactive search*, a request | sent anyway, unless the client's **Always send my grabs** is off |
| **RSS** | a release an RSS sync found for a wanted album | sent anyway, unless **Always send RSS grabs** is off |
| **Automatic** | Wanted's *Search all*, the search after a failed download, the planner | held |

When every enabled client is full, automatic searching (the hunt) pauses too, since it could send
nothing: **Settings → Searching**, the bell and the Health page say so, and it goes on once one client
has room. The RSS sync keeps reading and manual searches work.

Both boxes are on by default (2026-09-29). An interactive pick counts as yours.

## The order held releases go in

Your grabs first, then RSS, then new albums (released within 7 days, or of unknown date), then
older ones (ADR-36's ladder: `priority.Compute` with the user-request, RSS, new-release and gap
weights). Within one, the longest waiting goes first. Each is checked again just before it is
sent: still monitored, not blocklisted, nothing already on its way for the album; otherwise it is
dropped and the album searched afresh later. One release per album is held; a newer decision
replaces it. At most `acquire.ready_queue_limit` releases are held (default 200, 1 to 10000; **Connections → Download clients**,
`GET/PUT /downloaders/queue-limit`); past it, what would be sent last is dropped. A held release carries what sending it needs (indexer, guid, title, link, protocol, size, score), so it
goes without reading the search that found it; an acquisition likewise keeps its own guid, title and size.

**Downloads** lists the held releases below the downloads, in send order, with their size,
who asked, the indexer and how long they have waited. A held release also says what it waits for and until when. The album page says "Waiting for room in
the download client".

## Stalled downloads are removed (per client, off by default)

A client's Options can switch on **Remove stalled downloads**. Every *check* minutes (default 15) the poll compares a
running download of Solarr's own with the last check (`poll.checkStall`, state in `acquisition_stall`): one that has not
moved gets a strike, progress clears them. After *strikes* in a row (default 5), or *hours* without progress (default 2)
whatever the strikes, the download takes the path of a download the client failed: removed with its files, its
release blocklisted by guid and content for 30 days, the album or season searched again, History saying "stalled".
Queued and paused downloads are never struck, and a paused one's clock starts again when it runs, so a person's pause
is never undone; downloads over the size limit (default 50 GB, 0 none) and clients with the switch off are left alone.

**What finished is kept.** Before a stalled download is removed, a client that can say which of its files are complete
(`download.FinishedFiles`; qBittorrent, from each file's progress) has those files imported on their own: the import
is limited to them (`importjob.Payload.Only`, `inspect.WalkOptions.Only`; no archive is opened), the download stays in
the client meanwhile, and once the import has placed something the release is blocklisted, the download removed with
what it still held, and the item searched for again for the rest (`poll.finishedImported`). Only a download with a
folder of its own qualifies (a multi-file torrent). qBittorrent keeps unfinished torrents in its own folder when
"Keep incomplete torrents in" is set (`download_path`): that folder must be visible to Solarr through the client's
path mapping and lie in a download folder, or the failure says why the finished files stayed behind. SABnzbd is not
asked: a usenet job fails on missing articles rather than stalling, and its finished parts are often RAR volumes.

## What a finished import decides (`poll.followImport`)

A unit counts as placed only when it was committed **and** has a work (`import_unit.work_id`); the download is then
imported and, if the client says so, removed. A unit its library could not take (no root folder, none with room, or
none online: `placer.ErrNoRoot`, `music.ErrNoPlacement`) stays committed but unplaced. The download is kept, never
blocklisted or removed, with the note "no root folder of its library can take it", and a health warning links to
Folders. The registered **Retry imports a library could not take or a source did not answer for** task (twice an hour, `importjob.RetryJob`) places
those units with `ManualCommitter.PlaceUnplaced` once a root can, and the next poll imports the download. A TV or movie
unit keeps the work it resolved to in its candidates (`batch.WaitToPlace`), so the retry does not identify it again.
A TV unit waits the same way while an episode in it is still titled TBA and aired less than 48 hours ago, as the
library's **Episode Title Required** asks (always, the default; only for whole-season releases; never), so the file is
named with its real title (`tv.titleWait`).
A music or film download that is wholly another work than the one it was grabbed for is imported as what it is when the
library lacks that work (`library.UnitReasonHeldElsewhere` marks the other case: held complete already, so the unit is
skipped and the download fails and is removed). Either way its release is blocklisted by guid and content, History names
what it turned out to be, and the wanted work is searched again at once the first time. From the second such download of
the same item the search waits for the item's backoff after a failure (12 hours, then a day), so releases sharing a
wrong name are not imported one after another. A download with a unit held, skipped for another reason or unplaced says
nothing either way; a small clip beside the full video is ignored.
A film's file must prove it (`movie.Matcher.OtherThan`): it names a title and a year, exactly one other film has both,
and neither its name nor its nfo carries the wanted film's id. Everything else goes to the wanted film. Other media types
are not compared, since some place a file below the work that was wanted.
A unit held for a person (a rule refused it) waits on the Import page. A downloaded unit refused only because it does
not beat the file the library has is not held: it is skipped as worse, blocklisted and the next release is searched for. A release that brought nothing usable (every
unit skipped, for example **nothing new or better** than the library holds, `batch.ReasonNothingNew`, or failed) is
failed: blocklisted, removed and searched again. If a retry finds a unit's files gone or nothing new any more, the unit
is closed, so its download fails instead of waiting forever (user, 2026-10-24).

## What is left in the download folder

SABnzbd deletes a job's files only when the job failed, so after a successful import with Remove completed on Solarr
tidies the folder itself (NZBGet the same way, should it leave anything). The files whose bytes a library copy holds, and
everything beside them that is known not to be media (cover art and other images, subtitles, `.cue`, `.m3u`, `.log`,
`.nfo`, `.txt`, `.par2` and the like, samples smaller than what was imported, stray executables), go to the download
folder's recycle bin; folders that empties are removed. A media file that was not imported (a second video, a track,
a booklet) or a file of an unknown kind keeps its folder, and the download names it.

Nothing is touched, and the download says why, when the folder is not named after the release (a category folder), is
reached through a link, overlaps a library folder or another download's folder, or a library copy is missing or has
another size. A file whose tags were rewritten since the import no longer matches and stays too.

A download turned away whole (every unit skipped as already held, worse, below the profile or blocked content) has its
whole folder recycled under the same guards. A unit that waits, failed, was not identified or was skipped by a person
keeps everything. A torrent refused as held or below the profile stays in a client with a seeding goal until it is met
(`acquisition_seeding`); blocked content is never shared on.

## Categories

Solarr asks an indexer in the categories its own capabilities (t=caps) list for the media type: the type's parent
(3000 for music) when listed, else the sub-categories inside the range. The capabilities are read the first time an
indexer is searched, stored on it, and read again after a week or on Test. An indexer that lists nothing for a type is
not asked for it; one that lists no categories at all is asked without any. Music categories can still be overridden
by hand on the indexer; empty means the indexer's own.

## Which download client gets a release

Each client has a priority from 1 to 50 (lower first, default 25). A release goes to the client its indexer is bound to
(the indexer's "Download client" choice, shown when more than one client takes its protocol) if that client is enabled
and takes the protocol; otherwise to the lowest-numbered client that takes the protocol and has room in its queue. A
bound client that is disabled does not stall the indexer: its releases go to the others.

Prowlarr's sync can add its active download clients: those that sign in without a user name and need no API key or
password are created with Prowlarr's priority and category; the others are counted as waiting and are added from the
connection's "Use its download clients", which asks for the secret once because Prowlarr hides it.

## How indexers are asked

A search asks every enabled indexer that lists the media type, at most eight at once and highest priority (lowest
number) first. Two identical requests to one indexer at the same moment (the same album searched twice, a retry) share
one request. Each indexer has its own request bucket with exponential backoff and a circuit breaker.

An indexer's "Requests per hour" (or the query limit its Prowlarr states, converted to an hour) sets its pace to 20%
under that limit. Newznab's "request limit reached" and "download limit reached" answers (code 500 or 501, sent with a
200 status) count as failures and double that indexer's pace, up to sixteen times; the pace halves for every quiet hour.

## Site specs (the long add list)

Connections > Indexers > Add indexers lists, besides the native ones, 581 sites described as data: converted from
Prowlarr's definitions (`scripts/gen-indexer-specs.py`, recorded in ATTRIBUTION.md) and run by Solarr's own engine
(`internal/acquiring/indexer/spec`). Filter by words, protocol, privacy, media, language; "Searchable only" hides the
sites the engine cannot do yet (a sign-in captcha). Requests are sent in the character set a site expects.

A spec states how to search (a path, inputs written as templates, the rows of the answer and how each field is read), how
to sign in (none, a pasted cookie, or a form/post/get sign-in; the session cookie is kept for the life of the process and
the sign-in is repeated once if the site says it was signed out) and how to find the file on a details page. What a site
asks for (user name, password, cookie, choices) is shown when it is added and stored sealed, as JSON, in the indexer's key.
A site behind Cloudflare needs a FlareSolverr proxy (Proxies). A spec's request delay becomes the indexer's minimum pace.

## Webhooks

Grabs, failed downloads and failed imports can be sent to chat, push and automation services, and a script can ask Solarr to
scan, import a finished folder, refresh or search with a token: see `webhooks.md`. Solarr still implements no download client;
a client is added under Connections > Download clients.
