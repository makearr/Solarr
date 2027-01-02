# Block lists

> **Level: 🟡 Advanced.** Releases Solarr refuses by what their name says.

Every release offered by a search, an automatic search or a feed is held against the block lists, for every media type.
One that an entry matches is refused and shows which entry and which list refused it; it can still be sent by hand.
Only offered releases are refused: a file already in a library, and an import, keep their place.

**Settings > Block lists** shows every list's entries as one, searchable, each with the lists that bring it. An entry that
several lists bring counts once, and one listed alike for several media types is one row; allowing or removing it acts on all of them. Your own entries come first in the list, and count before an added list's, and an added list's before Solarr's.

## The lists Solarr ships

Two lists are built into the program, each with its own switch: **Solarr**, and **Solarr: low-quality groups**.

| Refused | For |
|---|---|
| camera recordings, telesyncs, telecines, workprints, screeners, regional releases | films, series |
| whole Blu-ray and DVD discs | films, series, adult |
| 3D, upscaled, hardcoded subtitles (profile entries `3d`, `upscaled`, `hardcoded subtitles`) | films, series |
| "sample only", trailers | films, series |
| passwords, program files | every type |
| summaries, study guides | books, audiobooks |
| samplers | books, audiobooks, comics, music |
| karaoke, tributes, "instrumental version" | music |

**Solarr: low-quality groups** holds the release groups that [TRaSH Guides](https://trash-guides.info) rates low or
mislabelled, for films and series. It is off until you turn it on; then common small encodes such as YTS are refused too, unless
a quality profile has `group` or that group's name under **Also accept**. Neither list can be edited or removed. With both off, and no list of your own,
nothing is refused by name: camera recordings and screeners are downloaded like any other release.
Each row of `internal/service/namelist/default_blocks.csv` names its source and licence (see `ATTRIBUTION.md`).

## Your own entries

**Add** types an entry; **Import** takes a pasted list in the format below; **Export** writes your own entries.
An entry marked **allow** switches the same entry off in every other list. Lists from a web address or a file are read
like [alias lists](alias-lists.md); what such a list allows is ignored.

## What an entry matches

| `match` | `value` |
|---|---|
| `word` (default) | whole words; dots, dashes, underscores and spaces are the same |
| `group` | a release group |
| `source` | what Solarr reads as the source: `cam`, `telesync`, `telecine`, `workprint`, `screener`, `regional`, `brdisk`, `dvdr` |
| `pattern` | a regular expression (RE2, at most 200 characters), case ignored |

Words and patterns count only behind the title and year of the release, and never when the wanted title, one of its
other names, the artist or the author says them. Entries of the category `junk` (summaries, karaoke, tributes) also count
in front of the title. The words of an episode's own title do not count.

## What still gets through

A quality profile takes an entry under **Also accept**: a category (`source`, `fake`, `group`, `version`, `junk`), a
value or an entry's name. A source the profile ranks, and a group it scores up, are taken too. For one work, a required
word that says what matched, or an allowed group, does the same.

## Format

A list is at most 64 MB and 5,000 entries.

| Field | Meaning |
|---|---|
| `type` | media type (`movie`, `tv`, `music`, `book`, `audiobook`, `comic`, `adult`); empty for every one |
| `match` | see above |
| `value` | what is matched (required) |
| `name` | a name shared by entries that mean one thing |
| `category` | `source`, `fake`, `group`, `version` or `junk` |
| `note`, `source`, `licence` | optional |
| `allow` | `true` switches the entry off |

JSON ([sample](block-lists-sample.json)):

```json
{"format":"solarr-blocks","version":1,"entries":[
{"match":"word","value":"zzproof","category":"junk"},
{"type":"movie","match":"group","value":"Zzgroup","category":"group"}
]}
```

CSV, with a header row naming the columns; `value` is required and a line whose `type` starts with `#` is skipped:

```csv
type,match,value,name,category,note,source,licence,allow
,word,zzproof,,junk,,,,
```

A line that cannot be used is skipped and listed with its number on the page.
