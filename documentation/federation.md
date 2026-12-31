# Paired instances (federation)

Two or more Solarr instances can be paired. Each keeps its own library, database and settings, and keeps working alone
when the others are down. Nothing is shared until a pairing is approved.

## Pairing

1. On instance B, make an API key under the account menu > User profile with Reaches: Another instance only.
2. On instance A open Connections > Instances (advanced settings), press "Add instance" and enter B's address, that key
   and the address under which B reaches A.
3. On B the request appears under Connections > Instances. Approve or decline it.

The key entered on A decides what A may see on B. A gets its own key on B's behalf the other way round; declining or
removing a pairing revokes that key when no other pairing uses it.

Plain HTTP to an address outside the own network lets the key be read on the way; the form warns about it.

## One direction is enough

When one side cannot be reached (behind a router, no VPN), leave its address empty, or let the connection fail: that
side keeps a request open at the other one and answers calls through it. The row says "Reached through its own
connection".

## States

Online, offline (no answer for two minutes), incompatible (the other instance speaks another protocol version; update
both), key refused, waiting for approval, disabled. Instances are greeted once a minute by the task
"federation_presence".

## Read-only for other instances

Settings > General > "Read-only for other instances": paired instances may read, but nothing is taken from them. This
instance still asks the others for its own requests.

## Per pairing

Metadata, file facts, fetch files and watch state can each be switched off per instance, and the whole pairing with
the switch on its row (running work is finished). Click the instance's name to give it a name of your own, which wins
over the one it reports; emptied, the reported name is shown again.

## Own versions per instance

Linked libraries share titles and metadata. Each instance keeps its own quality profile, folders and file versions: a
file fetched from the other side only fills what is missing here and never replaces one owned here, however much
better it is. Under a linked library that takes their changes, **Here, there, both** lists the titles by where their
files are (as of the last sync).

## Sending and removals

- **Send new files to it** (the side that gives): the other instance is told of a change at once and fetches the files of
  what has a new or replaced file (a change of the title alone sends nothing), when it has **Fetch what it sends** on. Every transfer stays a pull; only missing files are taken.
  A full pass (the first, and weekly) is not "new" and takes nothing this way.
- **My removals do not reach it** (the side that gives): what a person removes here is not reported to the other side.
  What was removed while it was on stays unreported after it is switched off again.
- **Removals too** (the side that takes) is still off unless switched on.

## Metadata between instances

With **Metadata** on, each sync pass takes over what the other instance has looked up since the last one, 200 answers
a page, so later questions are answered from the own cache. That list names everything looked up there, so it is only
handed to a pairing whose key belongs to an administrator; other pairings are asked one answer at a time, which waits
at most 0.8 seconds. A picture the other side already keeps is taken from it before the provider is asked.

## Public address and provider paces

Providers limit by address. While a pairing is set to "Detect", each side looks up its public address (at most every
15 minutes, `federation.public_ip_url`, tried in order) and tells it to the other. Online peers that ask the same
provider from the same address split its pace: two instances each use half. An unknown address counts as the same one.
The pairing can also be set to "Same address" or "Another address". Without peers nothing changes.

## Folders and libraries

"Folders and libraries" under a pairing shows the other side's root folders and libraries, as far as its key's account
may read. A folder counts as the same one here when most of a sample of its files is found at the right size with equal
content; the path may differ. Equal content alone is no proof, since mirrored instances hold the same files: the owner
writes a fresh file into the root's recycle folder for each look and the other side must find it there. Where the owner
may not write (a read-only folder or instance), the state stays "unknown": nothing is shared and cold storage keeps the
files. It can be set by hand or marked not shared, which detection then leaves alone; a hand-set folder the proof does
not bear out is shown as not confirmed.

A library is suggested when the media type matches and the name, a shared folder or at least half of a sample of its
titles agree. A suggestion links nothing. Folders and libraries are looked at once a day and on "Detect again".

## Differing metadata

Paired instances settle a differing field by the same rule every instance uses for itself:
[which value counts](reference/metadata-providers.md#which-value-counts).

## Metadata from paired instances

Before asking a provider for something it has not cached (or whose copy is stale), Solarr asks every online paired
instance with "Metadata" on. The freshest answer is taken and kept with its own age. While another instance is just
fetching the same thing, Solarr waits for it for up to 30 seconds instead of asking the provider as well. A person's
explicit refresh always asks the provider. Instances whose clocks differ by more than five minutes are not asked.

## File facts from paired instances

Before the file details task reads a batch of videos or audio files, it asks every online instance that shares file
facts what it already computed of the same files. A file is the same when its size and sampled content hash are.

Taken over: the video phash, the preview pictures and the audio fingerprint. Each carries the version of the way it was
computed; another version is computed here again. A preview is taken only in the picture format this instance stores.
What a peer does not know is made here as before, and a peer that is off or slow only costs its timeout once.
The technical details of a file (codecs, resolution, tracks) are always read locally: that reads only the file's header.

The answering instance tells only about files in libraries the calling instance's key may read.

## Not downloading twice

Before Solarr searches the indexers for a wanted item, on its own or because you pressed Search, it asks every online
instance that shares files what it has of it and what it is getting. No indexer is needed for that. While another instance downloads the whole item, it is not searched here; the
item's page says which instance. Just before a release is sent to a download client they are asked once more, and when
both started the same one at the same moment, the instance whose id sorts lower goes on.

An instance that is off or slow is not waited for. A release you pick yourself is always sent, and "Who searches" below
does not hold back a search you start.

## Migrating from an instance

In an active instance's details, "Migrate from this instance" links the chosen libraries (to one here, or a new one like
theirs) with direction pull and all files, so titles and files arrive with the sync. Nothing changes over there.

What else is taken over is ticked:

- **Library settings**: quality profiles and targets, language profiles, naming, file management and the per-library
  settings. A library the migration creates takes all of theirs; an existing one only takes what it has not chosen.
  Profiles that exist here by name are kept.
- **Users and access**: accounts that do not exist here, with their role and their access to the chosen libraries. No
  password or API key is copied, so each needs a new password.
- **Connections**: indexers, download clients and provider keys that are not set up here. Indexers and download clients
  arrive switched off, so two instances do not use the same accounts without you saying so.

Users and connections need an API key of an administrator of the other instance with full access. It is used for this
one request and not kept; a pairing's own key never gets them. The other instance must be reachable directly (not only
through its own connection to this one), over HTTPS, or you confirm that the key and the passwords may go unencrypted.

The page shows each library's progress (titles, files, what was skipped and why) until the next restart, and then offers
to keep the link, turn sync off or remove the instance.

## Watch state

With "Watch state" on for the instance (on both sides) and on a pair, what users played there is taken over for the users
who stand for someone here: by name at first, changed in the instance's details. It covers what the other instance read from
its media servers, for works both libraries hold; it shows as that person's own watch state and is never passed on. What
counts for "watched by everyone" in the clean-up list stays the media servers here.

## Who searches

"Who searches" on a pair: `either` (both may; the guard above keeps them apart), `me`, or `peer`: a missing item is left to
the other instance while it is online, can download and its files come over. An instance without a usable download client
always waits for a paired one that has one, and the item page says so.

## Keeping linked libraries in step

A link that pulls (`pull` or `both`) reads the other library's changes: on the other side's hint (also sent when only this
side made the link, once it has read), at once after linking, when the other side starts answering again, hourly (task "Sync with paired
instances") and on request, and once a week from the start again. Only this instance is changed, and not at all while it
takes no changes from others.

- A work both hold (by any provider id of the same media type) takes the other side's newer values and its own tags, and is
  monitored here once it becomes monitored there. Nothing is removed. Where several works here fit, it is left alone.
- A work held here only in another library counts as held by both: its values are taken over and it is not added to
  the linked library, so nothing is wanted twice. With files `all` (a full copy) it is added to the linked library too.
- A work only the other side holds is added, without a search, by an id its media type can add: the library's metadata
  providers first. Without one it is skipped.
- A work a person removed here stays removed until a person adds it again.
- With `all`, every pass also asks again for up to 200 items of synced titles that still lack files, going round: the
  other side may only now have the file, or this library only now a folder. Attaching a folder to such a library starts a pass.
- People followed there are followed here once (music artists, performers); an unfollow here stays.
- Files: `all` takes every file the other side has and this one lacks, `wanted` only what is being hunted anyway, `none` no file.
- With "Removals too" on a pair, a title a person removes there is removed here: its files go to the recycle bin. Only a
  title paired with that instance and in no other library here; a file that went missing is not a removal, and nothing
  removed before the switch was on is applied. Such a removal is not passed on to further instances.
- A wave that would take more than 10 titles and more than 5 % of the library is held as a whole, with everything removed
  after it, until a person answers on the Instances page ("Remove them here too" or "Keep them"); the health page says so.
- Episodes and tracks: one switched on over there since the last look is switched on here (at the first look, every one
  monitored there); nothing is switched off here, so one you switched off stays off. A title just added starts with the
  other side's choice. Not while the title itself is not monitored there.
- The pairing's row shows the last pass and why titles were skipped (kept until a restart).

Each linked library on the Instances page lists the titles it does not take and why: removed here, matching several
titles here, without a usable id, or not addable. "Add again" takes a title removed here over with a sync started at once.
The files still on their way are counted beside it.

## Taking a file from another instance

When an instance that shares files already has what a wanted item lacks, Solarr takes it from there instead of
searching the indexers; no download client is involved.

- A file in a folder both instances see is used where it is: already in one of the library's own folders, that folder is
  scanned again; elsewhere it is linked (or copied) and imported.
- Anything else is downloaded into `.solarr-recycle/.federation/` of the library's first folder, carries on after a cut
  connection, and is accepted only with the size and content hash the other instance stated. Then it is imported like any
  download, so the library's quality rules apply to it.
- A file that cannot be had ends as failed and the item goes back to the indexers; its other files are not held back.
  It is tried again by itself, after 5 minutes and then with a wait four times longer each time, at most a day.
- A file the import refuses (a length that does not fit, say) ends as failed with that reason and is not held for review.
  It is not fetched again until the file on the other side changes or this Solarr is another version.
- **Try again** beside a failed file in Downloads, or **Try all again**, asks at once. The list keeps failed files for a
  week. The pair's speed limit applies to these transfers.

Files on their way show in Downloads with their progress; History names the instance they came from.

The other instance hands out only files of libraries the calling instance's key may read, and only while file fetching
is on for that pair.

## User sync

**Sync users** on a pairing's row takes accounts over in both directions. It has to be on on both sides, and password
hashes are only sent over HTTPS or inside a private network (judged by the address: private IP ranges, names without a
dot, `.local`, `.lan`, `.internal`, `.home.arpa`). API keys never travel.

- An account that is only on the other side is created here with its password, age limit and access to the linked
  libraries. One that is kept from tagged items there gets no library here, because tags cannot be carried.
- An account already here (same name, or mapped under *Users*) is not touched at first sight. Afterwards, a password,
  a lower role or changed access on the other side is applied, unless it was changed here in the meantime.
- A higher role is never applied by itself: *Make administrator* appears under *Users*.
- Administrators that were not created by the sync, and the only administrator, are never changed. Accounts are never
  deleted, and one deleted here is not created again.

Changes arrive with the next pass over the paired instances (hourly, or *Sync now*).

## Cold storage

One instance holds everything (the archive), the other only a hot set. It is switched on per linked library on the hot
side, under the link; the link has to pull and take files. Look at the preview first: it lists what would leave, after
the same folder test a removal makes, and says why files would stay.

Hot is: what is being watched, the next episodes after the last watched one (5), unwatched files added in the last 30
days, and titles with **Keep here** on their page. A watched file leaves 7 days after the last play. With a size limit
the oldest files go first; started and kept ones stay.

A file is removed only when all of this holds at that moment: the archive has another file with the same size and
fingerprint, proven to be another file (this instance writes a small file beside its own, and the archive, asked then,
does not see it beside its copy; where this instance cannot write or the archive cannot answer, the file stays), both copies read in full give the same SHA-256, no conversion
runs on it, no Jellyfin or Emby session plays it, it was not played in the last six hours, and it has no second hard
link (a seeding download). It goes to the recycle bin. A media server that cannot be asked stops the removal. Other
kinds of media server are not asked about what is playing. A pass runs hourly and moves at most 20 files.

The rules are applied to each episode, track or issue on its own, to what has left and to what has never been here
alike: watching one episode of a long series brings the next five, not the rest of the season.

What has left is not monitored here, so it is not reported missing, searched or fetched, and leaving is never a removal
the archive follows. A rule or **Keep here** brings it back from the archive and monitors it as before. Switching cold
storage off leaves what has left where it is.

A title the archive keeps and this instance does not is shown as **On <name of the instance>**, in lists, on its page
with **Keep here** beside it, and in the calendar, and has its own value in the status filter. It is not counted as
missing or wanted. That covers a title that left and one that never arrived because the rules do not want it here; the
hourly pass (also run after each sync) records the latter. When the archive loses its file too, the title is missing
and wanted again.
