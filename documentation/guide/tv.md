# TV and anime

> **Level: 🟢 Beginner** for creating a library and adding series; 🟡 and 🔴 sections say what they need.
> Import lists have their own page: [import-lists.md](../reference/import-lists.md).

## Create a TV library (🟢)

**Settings → Libraries**: create a library of media type **TV** and pick its **kind**: Series, Anime,
Documentary, Reality, Kids, Daily, Sports, News, Game show or Talk show. A kind only sets the starting point:

- its quality profiles (1080p first for Anime, a smaller x265 profile for Reality);
- its languages (English or German; Japanese, English or German for Anime);
- for Anime, that a series the providers call standard is anime there, searched by absolute episode number and
  in the indexers' anime category too.
- for Daily, that its series are daily shows, named and searched by air date.

Give the library a root folder and a scan reads your folders: each series folder is matched by name,
`{tvdb-123}` in the folder name, or what you already added, and every episode file is attached to its episode.

**Settings → Libraries → Edit → Monitor series found by a scan** chooses what is hunted: only the episodes on
disk (the default, so nothing is hunted that you did not ask for), every episode, or none.

## Add a series (🟢)

**Add new** (on the Series index) searches TheTVDB (through Sonarr's free proxy) and, with a key, TMDB. Choose what to monitor
(Sonarr's nine options), the quality profile, the root folder it goes under (with several roots; the first
file lands there), the series type, whether it uses season folders, tags, and whether to search for missing
episodes at once. Edit changes the type and the season folders later; **No season folders** puts episodes
straight in the series folder.

Free metadata is enough to start. For cast, crew and guest stars, networks with logos, artwork and alternative
titles, add your own **TMDB key** under **Settings → Metadata → TV series** (a free account at themoviedb.org:
paste the API Read Access Token or the API key). **Test the series providers** checks all five sources. Anime also gets
its romaji and synonym titles from AniList, which release groups use.

## Find your way around (🟢)

Under a TV library:

| Page | What |
|---|---|
| **Series** | Posters with a progress bar, an overview with the plot, or a sortable table; filters by status, network, genre and quality |
| **People** | Everyone credited, by role. Open one for their credits here, biography and what else they are known for |
| **Networks** (**Studios** in an anime library) | Networks or studios and their series |
| **Wanted** | Aired episodes without a file. **Cutoff unmet** lists episodes on disk below the target or cutoff (🟡, needs a target or cutoff on the Quality page), each with an interactive search |
| **Unidentified** | Files a scan could not place |
| **Statistics** | By resolution, codec, HDR and audio; size and bitrate per hour of picture; the 20 biggest series and the 20 with most episodes missing |

A series page lists its seasons and episodes with directors, writers and guest stars. **Edit** re-applies any
monitor choice to what you already hold, gives the series its own quality profile and sets its type (standard,
daily, anime). Wanting one episode also wants its season.

Posters and photos are fetched once and served by Solarr itself; the background task **Fetching series
pictures** caches them ahead of time.

## Unidentified files (🟢)

A TV file a scan could not place waits under **Unidentified**. Open it, search the series, give the season and
episodes when the file name does not say ("3", "2, 3" or "4-6"), and it is placed for good. Ticking "also place
the other files in this folder" places each by its own name.

Solarr asks again every night (task **Identify waiting files**, 05:30) and on demand with **Identify again** on
the Review page. A folder named in another language, or a title TheTVDB lists twice, is settled by the episode
numbers of its files when they clearly fit one series. A series called that in another language is also placed
by itself when it is the only search result with that name, every source answered and it has every episode the files
name (samples and extras aside); otherwise it waits, however far it leads the other results. A video an import leaves in
the download (no such episode, already held, refused) is named on its entry on the Import page.

## Removing a series (🟢)

**Remove** on the series page. Tick "move its files to the recycle bin" to recycle them. Keep "do not add it back"
ticked so a scan, a follow or an import list leaves it out; the Series index lists the deleted ones, with
**Allow again**.

## Bulk edit (🟡)

Tick series on the Series index (manage access), or press **Select all matching**. The bar that appears applies a monitor
choice or **Edit** (quality profile, tags and the rest) to every ticked series, **Move to library**, or **Remove**, after a
confirmation that says what will happen.

## Air times (🟡)

An episode counts as missing a while after it airs: 2 hours after an exact time, 12 after a likely one, 36 after
a date alone (**Settings → Metadata → Air times**). A season nothing of which is out yet says **Not out yet**
with its first date. If a series' air times are off because its network's time zone is wrong, set **Edit → Air
time zone**.

## Numbering and series type (🟡)

- A series TheTVDB also lists in DVD, absolute or another order has **Numbering** on its page: pick the order,
  preview which episodes move, apply. The files follow their episodes and are renamed to match in the same step; the
  preview lists every new name, and "Leave the files' names as they are" skips that.
- **Edit → Series type** shows what was detected (anime, daily or standard) and lets you change it. Anime
  seasons are also searched by absolute episode number.
- Where TheXEM maps a series' scene numbering, searches and imports use its numbers, so a release numbered the scene's way lands
  on the right episode.
- A release or file numbered by TMDB, TVmaze or a DVD order is understood without switching the series, and an anime
  release named after one part ("Title Second Part - 02") counts within that part. The series' own order always wins
  where it has that episode aired; another order only counts for numbers yours lacks, or when the episode title or date in
  the name shows it was meant. A number yours lacks that the others disagree on waits in Review.

## Crossovers (🟡)

**Crossovers** (under a TV library) lists events across series and suggests episodes that look like one
broadcast listed under two series. On a series page, an episode's link button:

- adds it to an event (shown as "Event, 2 of 4" in every series it touches, with a page that monitors the whole
  event), or
- records it as the same broadcast as another series' episode, so one file holds both. That file is then linked
  into the other series' folder too (a second copy or a symbolic link when the two are on different disks, set
  under **File management → Shared episodes across disks**).

An event Solarr found itself stays under detection when you edit it: parts you take out are remembered by the
event's name and are not put back, parts you add stay, and the parts the providers list that the library lacks
remain. Renaming an event makes it yours. Adding a series to the library makes the next pass compare the
providers' episode lists again at once, so the parts it supplies show up.

## Quality for TV (🟡)

**Settings → Quality** opens on the **target** (a named preset per library; a single series can have its own in the Add and
Edit dialogs); **quality profiles**, below it at the advanced and expert levels, are edited with a form: rank resolution, source, codec,
HDR and audio best first, set the lowest and highest resolution accepted, name codecs never to accept, require
an audio language, and list **preferred release groups** that rank above an otherwise equal release. A profile's
target for video also takes file types (mkv, mp4, avi, wmv, mpeg, ts ...), audio channels, audio and subtitle
languages, audio and video bitrate (kbit/s, within a tolerance) and frame rate. **Language profiles** are made
under Settings → Quality, below Target qualities.

A TV library's **Quality** page takes a **target** of picture quality (resolution, video codec, HDR, audio codec,
file type; a part left on "any" is free). Releases that match it are ranked first inside the profile's own
limits. Each episode on the series page shows what the probe measured (resolution, codec, HDR, audio, size,
subtitles) and whether it meets the target. Subtitles count from the file's own tracks and from sidecar files
beside it (`Show - S01E01.eng.srt`); a language profile can require or prefer a subtitle language. Which subtitle
files an import brings along is set in the quality profile (see the subtitles reference).

"Quality against the target" in Statistics counts the files that miss the library's cutoff; the cutoff check
refreshes it. The probe reads video files in the background: a first pass over a large library takes hours and
the figures fill in as it goes.

### Upgrades

With a target or cutoff set, a season whose files all exist but fall short of it is hunted for a better
release. A download replaces an episode file only when it is better on resolution, codec, HDR, channels, bitrate
and the other target fields; an equal one is dropped, and the replaced file waits in the recycle bin. Turn
**Upgrades allowed** off in the library's Quality settings to stop it. More: [library-quality.md](../reference/library-quality.md).

## Metadata providers and their order (🟡)

**Settings → Metadata → TV series** orders the providers: the first one that holds a field (plot, genres,
rating, artwork) supplies it. The default is open and fast first (Skyhook, TVmaze, TMDB, TheTVDB, AniList).
Wikidata is listed too: it recognises the same person in TV and music. Speeds behind the default order:
[tv-providers-benchmark.md](../internals/tv-providers-benchmark.md). What each provider carries:
[metadata-providers.md](../reference/metadata-providers.md).

## Importing from Sonarr (🟡)

**Connections → Arr**: the series, the monitored state of every episode and the quality profile of each series
(as mapped in the preview) come over, and Sonarr's Media Management (Episode Title Required, file date,
propers, empty folders...) if ticked. **Import before the first scan**: a series already in Solarr is left as it
is. Details: [arr-import.md](../reference/arr-import.md).

## Under the hood (🔴)

[tv-internals.md](../internals/tv-internals.md).
