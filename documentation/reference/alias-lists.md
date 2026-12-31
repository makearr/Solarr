# Alias lists

> **Level: 🟡 Advanced.** Other names that titles go by, from a web address, a file or a published title dump.

Solarr keeps the other names its metadata sources list (translations, original and short titles) and uses them to
recognise files and releases. **Settings > Alias lists** adds more. A listed name that several works are given, or that
is another work's own name, decides nothing. Removing a list removes only the names it brought; a list turned off loses
its names at once. A read that fails keeps the names of the last good one.

## Labels, studios and collections

Their other names are not part of alias lists. They are kept from the providers that give them: MusicBrainz (labels, read when a label is first linked), Stash-box servers (studios, with each scene) and TMDB (collection titles in other languages, read with the collection's facts). A label or studio named by another name is linked to the one already known only when no second one of its kind shares that name. TVDB companies, TMDB companies and networks and ComicVine publishers also publish other names; these need a request per organisation and are not read. ThePornDB sites carry none.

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
| `entity` | `work` (default), `part` (an episode, track or issue) or `person` |
| `name` | the name your library knows it by; needed without an id |
| `provider`, `id` | its id at a metadata source, such as `tmdb` and `603` |
| `part` | a part's reference in its work, such as `s01:e02` |
| `alias` | the other name (required) |
| `language`, `kind` | optional, kept as written |
| `confidence` | 0 to 1, default 1 |

A line that cannot be used is skipped and listed with its number on the page.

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

**Export** writes the names your library stored itself in the same format.
