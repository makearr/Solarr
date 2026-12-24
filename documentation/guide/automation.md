# What happens on its own, and how to follow it

> **Level: 🟢 Beginner** to watch what Solarr does; 🟡 **Advanced** to tune how often and how much.

## Follow what is going on (🟢)

| Where | What |
|---|---|
| **Activity → Queue** | What is downloading, and what is held waiting for room |
| **Activity → History** | What was grabbed, imported or failed, and why |
| **Activity → Notifications** (and the bell in the header) | What needs you: the warnings the dashboard shows, and the last week's failed downloads and imports |
| **Library → Wanted** | **Missing**, and under **Cutoff Unmet** the complete albums whose files are below the library's quality. **Search all** looks for a strictly better release of each |
| **Library → Statistics** | See [music.md](music.md#statistics-) and [tv.md](tv.md) |
| **Calendar** | Month, week, a seven-day forecast, one day, an agenda and a year view of the releases of artists you follow and albums you have asked for. Green has it, blue is wanted and not out yet, red wanted and out |

Under **Missing** the reasons are listed with their counts and filter the list: a download on its way, not released yet, wrong content downloaded,
broken or cut-short audio downloaded, releases that held programs, releases lossless in name only,
waiting before another try, the last download failed, no indexer answered, nothing listed, every release refused (with the rule that refused most),
or never searched. The reason is read from the last search of each item, so items searched before this existed show as not searched until searched again.
A work's **History > Timeline** lists its searches, the releases judged and why they were refused, downloads and import checks.

### Every work has one page

An album, a series: the same action row (Monitor, Search, Refresh, Edit, Remove) and tabs:

- **Overview**: a series' seasons as Sonarr shows them, an album's tracklist as Lidarr does.
- **Files**: what is on disk and what the probe measured.
- **History**.
- **Search**: when the work was last searched and when it will be searched again, or **why it will not**: a
  download on its way, no indexer, searching switched off, no space, or waiting for its release date.
  **Interactive search** lists every release found, best first, and names any indexer that failed or did not
  answer in time.

**Remove** can also delete the files (to the recycle bin) and keep the work from being added back by a follow or
an import list.

## The three scheduled tasks (🟢)

Settings → Scheduler. You do not need to press anything.

| Task | Runs | Does |
|---|---|---|
| **RSS sync** | every 15 minutes | Reads each indexer's newest releases and grabs one a wanted album accepts |
| **Search for what is missing** | every 15 minutes (a start; the hourly limit spreads the work) | Searches the most urgent wanted items |
| **Check downloads** | every minute | Follows each download to imported and cleaned up. A failed download is blocklisted and the album searched again |

Your own grabs always go to the download client. Automatic ones wait ("held") when its queue is full, and stop
when the library's root folders have no space above their reserve.

Before a release goes to the client, its own file list is read from the NZB or torrent. One holding a program or
script (`.exe`, `.scr`, `.lnk` and the like; books also allow `.js` and `.jar`), or one named lossless that holds only
MP3 or other lossy music, is blocked and the next release is taken. This applies to your own grabs too; remove the
entry under **Settings → Blocklists** to allow it. A magnet link lists no files and passes.

## Tuning the search (🟡)

- **RSS freshness window** (Settings → Libraries → Priority; default 48 hours): an album an RSS feed first
  showed a release for counts as newly arrived for this long. The **Freshness window** (default 7 days) does the
  same for the release date.
- **Automatic searches per hour** (Settings → Searching; default 30, 0 turns it off). The same page lists every library with its own switch, share, choice on old missing items and "upgrades of files below the target": with a quality target, an item is upgrade-wanted only while a file falls short of it, and a file at or above the target is never searched.
  **Search every** (default 15 minutes) sets how often one starts.
- Each run's searches are split over **new releases, older gaps and upgrades** (items below the library's
  cutoff) by weights you set on the same page (default 2-2-1, so 40% / 40% / 20%). A kind that leaves its part
  unused hands it to the others.
- Each library has one **share** of the whole budget (default 1; 2 gets twice as many searches, 0 none) and, with
  **Use default** switched off, its own new/gaps/upgrades split and old-missing choice for its part; with it on (the
  default) it follows the general split and choice. What one library cannot use goes to the others.
- **Automatic search order** (same section): oldest or newest searched, oldest or newest release, or a random
  pick among the oldest searched.
- **Backoff:** an album just searched waits 6 hours, then 12, 24, doubling to a week. After a failed download it
  is tried again within a day.
- **Upgrades:** an upgrade waits until the file it would replace is a day old, and is left alone once it has
  had three imports in a week.

Why queues hold and in what order: [downloads.md](../reference/downloads.md).

## Unclaimed downloads (🔴, off by default)

**Connections → Download clients → Clean up unclaimed downloads** moves to the recycle bin what is left in Solarr's own
categories: files and folders no configured client lists, no download or waiting import uses, unchanged for two days.
**Preview** shows the list first. The switch adds a nightly run (also **Run now** under Settings → Scheduler).

- Only a category whose name starts with `solarr` and has a folder of its own, at SABnzbd or qBittorrent. Set the
  category's folder in the client (SABnzbd: **Config → Categories → Folder/Path**; qBittorrent: the category's save
  path). Without one there is nothing Solarr may look at, and the preview says so and why each category is passed over.
- Nothing at all happens while any configured client, disabled ones included, does not answer, or a remote path
  mapping points to a folder that is not there. It also stops when a client that owns one of the folders lists no
  download at all while the folder holds something: a new or reset client looks like that.
- Each entry is looked at again just before it is moved, and the clients are asked again as the run goes on.
- SABnzbd keeps jobs removed from its history in an archive that its normal listing leaves out. Such a job no longer
  claims its files here, although SABnzbd's archive view still shows it.
- It never runs in [safe mode](../setup/safe-mode.md).
- **Leave alone** takes one entry per line: part of a name, a category name, or a torrent hash.

## Tasks that refresh things (🟡)

| Task | Does |
|---|---|
| **Refresh works** | Re-reads running series twice a day so new episodes and seasons arrive by themselves, and fills in albums' tracklists |
| **Refresh people**, **Fetch pictures** | The same for people, and for covers and posters; one task each for every kind of library |
| **Compare discographies** | Weekly; feeds Discover |
| **Identify waiting files** (05:30) | Asks again about files a scan could not place in every library, TV included: the folders holding them are rescanned through the library's own media type, so a provider outage or an update that fixes a title no longer leaves them in Review for good |
| **Add the new works of monitored franchises** | Every 12 hours; see [libraries.md](libraries.md) |

Any task can be run on demand from the Scheduler. The page has a tab per task category and a green-yellow-red heatmap of
run times (hover for details); it stays green up to 60 seconds and leaves out tasks that last under 20 ms.
