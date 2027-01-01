# Alias lists

> **Level: 🟡 Advanced.** Other names that titles go by, from a web address, a file or a published title dump.

Solarr keeps the other names its metadata sources list (translations, original and short titles) and uses them to
recognise files and releases. **Settings > Alias lists** adds more: lists from elsewhere and entries typed there. A listed name that several works are given, or that
is another work's own name, decides nothing. A title the library does not hold yet is found by a listed name too, in scans
and imports of every media type: the name the list says it stands for is searched as well, and the result it means
(by id, else by name) counts as going by the file's name. An artist's or author's listed other name does the same for
the maker. A music list limited to one library category does not take part in this identification. Removing a list removes only the names it brought; a list turned off loses
its names at once. A read that fails keeps the names of the last good one.

## Your own entries, and the merged list

The page shows every list's names as one, searchable, each with the lists that bring it. **Add** types an entry of your
own; it counts before every other list's for the same name. **Import** takes a pasted list in the format below, and
**Export** writes your own entries with the names your library stored itself. [Block lists](block-lists.md) work the same way.

## The list Solarr ships

**Solarr default** is built into the program and listed first on the page. It is read when it is on and a build carries
a changed copy. It can be turned off, which removes its names at once; it cannot be edited or removed. Where a list of
your own (an address, a file or a dump) gives the same alias for the same media type and entity, yours wins and the
shipped row is ignored.

It holds other titles of films, series and comics, other names of music artists and labels and authors' pen names
(Wikidata, CC0), and comic publisher names and imprints (from Issuarr and Comicarr, GPL-3.0; see `ATTRIBUTION.md`).
An artist's other name finds the artist of a folder; only `music` and `any` entries of the entity `person` do that.
A row that names a work by id and by name is not applied to a work of that name that holds another id of the same
source, and a name two different things share is left out of the row, which then applies by id only. Each row of `internal/service/namelist/default.csv` names its source and licence.

## Labels, studios, publishers and networks

A list can name them with the entity `studio`, `label`, `publisher` or `network`: `name` is the organisation, `alias`
its other name. A film studio or label named by such an alias is linked to the one already known. The kinds `imprint`
and `sublabel` say that `alias` is a child of `name`: such a pair is never taken for one organisation.

Their other names are also kept from the providers that give them: MusicBrainz (labels, read when a label is first linked), Stash-box servers (studios, with each scene) and TMDB (collection titles in other languages, read with the collection's facts). A label or studio named by another name is linked to the one already known only when no second one of its kind shares that name. TVDB companies, TMDB companies and networks and ComicVine publishers also publish other names; these need a request per organisation and are not read. ThePornDB sites carry none.

## What was already in the library

Titles added before other names were all kept are read once more by the task **Read other names of titles already in the library**: hourly, 40 a run, through each type's ordinary refresh and the providers' own paces. Films, series, comics, scenes and labels are on its list; collections are asked again by the collection task. Music and books already kept their names. A source that does not answer is asked again a day later. The list only empties.

## Sources

| Source | What it reads |
|---|---|
| Address | a list in the format below, over http or https; unchanged lists are not rewritten |
| File | the same, from a path Solarr can read |
| AniDB titles | AniDB's `anime-titles` dump, narrowed to the anime your libraries hold. Under AniDB's own non-commercial terms: fetched by your instance for your own use, at most once a day, never shipped with Solarr. Off until you turn it on |
| IMDb titles | IMDb's `title.akas` dataset, which IMDb allows for personal and non-commercial use only, narrowed to the titles you hold by IMDb id. Fetched by your instance, never shipped with Solarr. A large download, at most once a day. Off until you turn it on |

## Format

A list is at most 64 MB and 500,000 entries. Each entry is one other name:

| Field | Meaning |
|---|---|
| `type` | media type: `movie`, `tv`, `music`, `book`, `audiobook`, `comic`, `adult` |
| `entity` | `work` (default), `part` (an episode, track or issue), `person`, `studio`, `label`, `publisher` or `network` |
| `name` | the name your library knows it by; needed without an id |
| `provider`, `id` | its id at a metadata source, such as `tmdb` and `603` |
| `part` | a part's reference in its work, such as `s01:e02` |
| `alias` | the other name (required) |
| `language`, `kind` | optional, kept as written |
| `confidence` | 0 to 1, default 1 |

A line that cannot be used is skipped and listed with its number on the page.

A `person` entry widens a search too: music releases under the artist's other name, and book and audiobook releases under a pen name or another spelling of the author, are found.

JSON ([sample](alias-lists-sample.json)):

```json
{"format":"solarr-aliases","version":1,"aliases":[
{"type":"movie","name":"The Lantern Keeper","alias":"Der Laternenwärter","language":"de"}
]}
```

CSV, with a header row naming the columns (unknown columns are ignored):

```csv
type,entity,name,provider,id,part,alias,language,kind,confidence
tv,part,Harbour Lights,,,s01:e01,Arrival,en,,
```

**Export** writes your own entries and the names your library stored itself in the same format.
