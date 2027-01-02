# Libraries: organising what you have

> **Level: 🟡 Advanced.** Everything here is optional once a single library works. Pages each section builds on
> are linked from it.

## Which library does a work go in? (🟡)

Adding from the dashboard picks the library the libraries' rules suggest (an anime goes to Anime: "Animation,
original language ja"). The reason is always shown and the choice is changeable. A library's own Add says when
another fits better.

- A library's kind brings its rules (Anime, Documentary, Kids, Reality). Its settings' **Suggested for** tab
  (advanced) changes them.
- A rule can also ask for a whole word in the title or the artist's name (**Christmas** for a Holiday library), or
  for items no metadata source knows (an Unsorted library for albums named only by their tags). Rules that match on
  more facts win; a tie goes to the library with the higher priority.
- An import that picks the library itself ([Best match](importing.md#best-match-)) puts a new album where the rules
  say; one already held or wanted goes to the library that has it. A download keeps the library it was grabbed for.
- **Files → Belongs elsewhere** lists what a library holds that belongs in another, to move there, and says when
  a kind of library is missing ("No Documentary library: 4 here would go there"). The Review figure counts each
  suggestion once, also for a library holding several kinds.

Reference: [library-suggestions.md](../reference/library-suggestions.md).

## Move to library (🟡, administrator)

On a work's page, or on a selection in the list. It moves or copies works to another library of the same kind (a
series to Anime, say). The preview shows every file's new place under that library's naming, with the subtitles
and pictures that come along. A copy is unmonitored in the other library and shares the file's bytes where the
disk allows.

## A library of several kinds (🟡)

**Settings → Libraries → Also holds…**: an Anime library can hold movies as well as series. Each kind has its
own root folders, quality, naming and monitoring (Edit on its "also holds" row). Name, priority, maximum rating
and who may see it belong to the library.

The library is one entry in the tree: **All** lists every kind with a Series/Movies chip, each kind's own pages
follow, Add switches between the kinds, and Wanted, Insights, Files and Settings have a tab per kind.
Reference: [mixed-libraries.md](../reference/mixed-libraries.md).

## Maximum rating (🟡)

**Settings → Libraries → Edit**, for TV and movie libraries. A Kids library set to "13 (PG-13)" keeps anything
rated higher, or unrated unless you allow it, where it is but never searches for it there. The list's **Above
rating** button shows those, their pages say so, and a notice counts them. Reference:
[rating-limit.md](../reference/rating-limit.md).

## Tags and genres (🟢 to use, 🟡 to edit)

**Settings → Tags** shows every genre as a tree, one per kind of media (Music; Film and TV), and your free
labels, with how many items carry each. An administrator renames, moves a tag under another, merges two (the
merged name keeps leading there when a provider uses it again), adds or deletes them. Reference:
[tags.md](../reference/tags.md).

## Collections and franchises (🟡)

**Collections** (a library's Collections level) holds the providers' collections and franchises beside your own.

- One a provider or Solarr made can be renamed, deleted, filled with a work by hand or have a work taken out of
  it. None of that comes back undone on a refresh.
- Collections of different libraries that a provider puts in one franchise (the same Star Wars in the movie and the book library) are **linked by shared franchise keys**; **Unlink** is sticky, so a pair you separated is not joined again.
- A collection's count ("3 / 7 in your library") is the same in the list and on its page: the works held plus those its provider lists that the library lacks, without excluded and ignored ones. It is counted when the page is opened and by the task **Fill in collection pictures and counts**: collections never counted are gone through in one run of small chunks, every counted one again after a week. Until then the list says how many you hold and no total.
- **Merge duplicates** (administrators) shows the collections that are one said twice and folds each group into its largest; **Link** joins a collection with one of another library so each shows the other's works. Collection posters carry the same coverage bar as artists, and a view (search, order, favorites) can be saved by name.
- **Music**: collections come from MusicBrainz series, for soundtracks and compilation albums alike.
- **A show and its films.** A film collection named for a series ("Sex and the City Collection"), or a film titled as
  a show's movie ("Veronica Mars: The Movie"), is linked with a collection holding that series (made if the series is in
  none), and each shows the other. It matches by title, so two series of one name match none, and a franchise of the
  same name as an unrelated series can link wrongly: **Unlink** undoes it and the pair is not linked again. The pass
  runs with the other collection tasks, which now also run at startup.
- Every work of a collection, in this library or a linked one, is the same poster as in the library: the monitor
  bookmark, the heart, the coverage bar and the search, refresh and Edit buttons.
- **Monitor collection** on a provider's collection adds the works of it you lack. The task **Add the new works
  of monitored franchises** (every 12 hours, at most 25 works a run) adds what the provider lists later: films,
  series and books alike.
- On one you made, it monitors every work in it, and every work you put in it while it stays monitored.

## Saved filters (🟢)

**Filter** (Series, Cast, and the Artists and Albums levels) is Sonarr's custom filter: build conditions (field,
operator, value) that must all hold, optionally name and save them, and pick a saved one from the menu. The
active filter is in the address, so a link keeps it. A **Person** filter beside Tags narrows a library's list to
one person's works (type-ahead over people). A saved filter also keeps the list's search text, tags and person, so one
filter restores the whole view.

**Customize**, in the toolbar of every library list, sets how that list looks for you: poster size and what a poster
shows, the view and order it opens in, density, table columns, and whether a click opens a title (the default) or
shows its overview at the side. **Use for all libraries** applies the same to that list in every library.

**File path** is the root folder's path and the file's path below it, as Solarr sees them (a container's mount, not
another host's). On a list of people it and **size on disk** cover the works that person leads. **Next airing** and
**Previous airing** take a day (before, after) or a number of days (in or not in the next or last); a series with nothing
coming matches only the negated ones. A Lidarr or Sonarr saved filter on `path`, `sizeOnDisk`, `nextAiring` or
`previousAiring` is taken over; a path written with a mount Solarr does not have then matches nothing.

## Quality, naming and files per library (🟡)

| Setting | Page |
|---|---|
| Ordered quality profiles, cutoff and target | [library-quality.md](../reference/library-quality.md) |
| File and folder names | [naming.md](../reference/naming.md) |
| Recycle bin, file dates, permissions, importing extra files | [file-management.md](../reference/file-management.md) |
| Lists that add series by themselves | [import-lists.md](../reference/import-lists.md) |

## Checks on a library folder

While you type a folder, Solarr says what would go wrong with it. A Windows path (`C:\...`, `\\server\share`) is
refused: the container cannot open it. A folder inside another library folder, around one, or overlapping a download
folder is accepted with a warning, and so is a folder on no mapped volume, whose files are lost when the container is
recreated.

## Recommended defaults

A library's **File management** page offers the switches it would set that differ from the recommendation: provider
ids in tags, checking the audio and its import gates, lyrics files, and, unticked, writing metadata into tags, which
replaces values already in your files. Only the ticked ones are saved, and each stays an ordinary setting. The box is
not shown when the library already matches.
