# User guide

For people running Solarr, not developing it. New here? Start with **[Getting started](getting-started.md)**.

This page is the map. The guide is split by topic into [guide/](./); every page says at the top how much
of it a beginner can use.

## Interface levels

Every page of this documentation carries a level, and Solarr's own screens follow the same three steps
(**account menu → User profile → Interface level**).

| Level | In these docs | In the interface | Means |
|---|---|---|---|
| 🟢 **Beginner** | Run a library; no settings needed | **normal** | Add things, watch them arrive, fix what is flagged |
| 🟡 **Advanced** | Connections, import, storage, tuning | **advanced** | You decide where files go, how they are named and how hard Solarr searches |
| 🔴 **Expert** | Internals, caches, benchmarks, contributing | **expert** | You want to know why, or you are changing Solarr itself |

Inside a page, a heading tagged 🟢, 🟡 or 🔴 is that level's part; an untagged page uses the level at its top.
If a screen mentioned is missing, raise the level.

## Read in this order

| # | Page | Level | You learn |
|---|---|---|---|
| 1 | [Getting started](getting-started.md) | 🟢 | Install, wizard, connect, first download |
| 2 | [Music](music.md) | 🟢 | Add, edit and follow albums; duplicates |
| 3 | [TV and anime](tv.md) | 🟢 | Libraries, series, unidentified files; quality and numbering |
| 4 | [What happens on its own](automation.md) | 🟢 / 🟡 | Queue, history, the page of a work, scheduled tasks and how to tune them |
| 5 | [People, labels, networks, following](people.md) | 🟢 | One page per person; follow to add new works |
| 6 | [Connections](connections.md) | 🟡 | Indexers, SABnzbd, qBittorrent, the category rule |
| 7 | [Libraries](libraries.md) | 🟡 | Which library, moving works, several kinds in one, ratings, tags, collections |
| 8 | [Import a folder](importing.md) | 🟡 | Messy folders, archives, held reviews |
| 9 | [Storage](storage.md) | 🟡 / 🔴 | Root folders, offline roots, recycle bin, similar videos, cache and RAM |
| 10 | [Favorites](favorites.md) | 🟢 | Hearts, apart from follows |
| 11 | [Discover](../reference/discover.md) | 🟢 / 🟡 | What to watch, read or hear next; Not interested; automatic adding |
| 12 | [Transcoding](../reference/transcoding.md) | 🟡 / 🔴 | Convert library files to the target quality; the file list, Retry, Restore original, hardware |

Books and audiobooks ([books.md](../reference/books.md)), the adult type ([adult.md](../reference/adult.md)) and the preview player
([media-player.md](../reference/media-player.md)) have their own pages in the [documentation README](../README.md).

## What the colours mean

On posters and artist pages: 🟩 **green** complete · 🟥 **red** missing · 🟪 **purple** downloading · 🟨 **yellow**
not released yet · ⬜ **grey** unverified.

## Reference pages

Deeper pages, by level, are indexed in the [documentation README](../README.md).

## When something goes wrong

**Logs** (administrators) keeps the last lines since the start in memory.

- **Problems** groups the warnings and errors, so one fault over a hundred files is one row with a count. **Show lines**
  opens the lines of the job or request behind the latest one; **Mark reviewed** dims it until it happens again.
  Faults of the web interface are listed too (the same one at most once a minute from a browser).
- **Diagnostics** gathers a bundle for a bug report: version, settings, health, database sizes and a `quick_check`,
  tasks and the log. Stored keys and passwords, the key in `config.yml`, things that look like tokens, addresses' paths
  and public IP addresses are struck out; stored user names too, as whole words and unless they are words such as
  `admin` or `music`. Host names of your services and names of your media and libraries stay in, so read it before you
  share it. **Strike out file paths too** takes everything from where a path begins: the rest of a setting or log value,
  and in messages up to the closing quote, the `: ` before the reason, or the end of the line. A database whose check
  takes longer than 6 seconds is listed as not finished.
  Nothing is uploaded.
