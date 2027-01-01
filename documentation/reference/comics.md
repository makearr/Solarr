# Comics and manga

> **Level: 🟡 Advanced.** The comic media type: Comics, Manga, Adult comics and Hentai libraries.

One media type, `comic` (`internal/media/comic`), with four library kinds. A series is a work; its parts are issues
(Comics, Adult comics) or volumes (Manga, Hentai). It is shaped like TV: a series holds one wanted item per kind of part
(`issue`, `annual`, `special`, `volume`, `chapter`), as a TV series holds one per season, and a file covers parts of the
item its kind names. Adding, refresh, the picture sweep, Review and the scan use the shared `works` machinery.

| Kind | Reads | Providers, in order | Adult |
|---|---|---|---|
| Comics | series of issues | ComicVine, Metron, Grand Comics Database | no |
| Manga | series of volumes | AniList, MangaUpdates, MangaDex | no |
| Adult comics | series of issues | ComicVine, Metron, Grand Comics Database | yes, confirmed when the library is created |
| Hentai | series of volumes | AniList, MangaUpdates, MangaDex | yes, confirmed when the library is created |

## Providers

ComicVine and Metron ship switched off (Settings > Metadata): ComicVine takes your own key; Metron takes your account
as one secret `user:password`. The Grand Comics Database, MangaUpdates and MangaDex need none and ship on, so a comic library identifies out of the box. AniList also serves comic
libraries. A result a provider flags as adult (AniList `isAdult`, MangaDex content rating pornographic; MangaDex rates much mainstream manga "erotica", which is not adult) is
offered only to the two adult kinds and refused by the others.

- **ComicVine**: 200 requests an hour for each kind of request; a series' issue list is read a hundred issues a request,
  and the refresh sweep stops after twenty series a run so the budget is never exceeded.
- **Grand Comics Database**: <https://www.comics.org>, data under CC BY-SA 4.0. A library that uses it credits
  comics.org. How it is asked: [Grand Comics Database requests](#grand-comics-database-requests).
- A search no source answers is repeated with a word split, joined or hyphenated the other way, and a single word
  (`xmen`) also as Wikidata writes it.
- **MangaDex** is metadata only: Solarr never downloads chapters from it. Its volume-to-chapter map decides which volume
  holds a chapter. Credit MangaDex and MangaUpdates where their data is shown.

## Identification

A scan reads each archive (cbz, cbr, cb7, cbt, pdf) once: page count, median page size, image format, and the embedded
`ComicInfo.xml` or `MetronInfo.xml`. The series is found in this order, each step a piece of evidence with a confidence:

1. a ComicVine, Metron, AniList, MyAnimeList or MangaDex series id in the file's own metadata (ids or addresses),
   else the ComicVine volume its folder names in `series.json`, `cvinfo` or a `[cv-123]` tag, where the series there
   is the one the file names;
   a file's ComicInfo `Format` says annual, special or collected, and `LocalizedSeries` is a second name to find the
   held series by;
2. a held series whose title or alias is the name in the file, folder or parent folder, with a year that agrees (within one);
3. a provider search; one series of that title is added at the 0.90 threshold (a year or publisher that agrees lifts it; a publisher agrees
   by its name without "Comics", "Publishing", "Entertainment", "Press" or "Media", by a short form or imprint the alias
   lists know, or by ComicInfo's `Imprint`),
   two series of one title and no year to tell them apart are not guessed between.
   A publisher or imprint the file names (ComicInfo, a bracket, or else a folder above it such as `Publisher/Series (2019)/`)
   narrows several series of the title to that publisher's first. It only narrows: a word no candidate carries excludes nothing.

A file of a known series whose issue cannot be told waits in Review with that series as the suggestion: a "v01" of a
series numbered by issue may collect several, so it is not placed by itself.

Anything below the threshold waits in Review with the candidates. A series added by a scan is unmonitored: its files, not
the provider's whole back catalogue, are what you asked to keep; a file's issue becomes wanted once it has one.

A file naming a range (`001-006`, `v01-v03`, `c040-047`) covers every part of it. A manga chapter file counts toward the
volume the provider lists it in; a chapter no volume holds, and a volume or chapter of a series whose count no provider
states, becomes a part when its file is found.

## Folders of page images

The library only holds files: an issue that arrives as a folder of loose page images is packed into one cbz before the
import inspects it, and that cbz is what is identified, named and placed.

- **When**: an import into a comic library (a download, or Import pointed at a folder with a comic library chosen).
  A Best match import never packs (a music download's scans would become a comic), and a library scan neither packs
  nor registers images: a loose page folder already inside a library is imported by pointing Import at it.
- **What is a page**: `jpg`, `jpeg`, `png`, `webp`, `avif`, `jxl`, `gif` (the extensions the probe reads), not
  hidden, not a symlink, and not media-server art (`folder`, `poster`, `fanart`, `banner`, `backdrop`, `background`,
  `logo`, `clearlogo`, `clearart`, `thumb`, `series`). A folder is an issue when it holds at least three pages and
  no comic archive (beside archives, images are extras); each such folder, to eight levels deep, is one cbz. Only
  its own files are pages; a subfolder is judged on its own.
- **Order**: a page named `cover` first, the rest in natural order (`2` before `10`). Entries keep their names and
  are deflated at the maximum level (images barely shrink, text does); no `ComicInfo.xml` is written by the packing, since nothing is
  identified yet: *Kavita and Komga files* adds one after the import when switched on.
- **Name and place**: the cbz is named after its folder and written to the import workspace (never to the source)
  through a temporary swapped in whole; a folder over 2 GiB (one issue's ceiling) or whose cbz name is already taken
  is skipped and logged. Folders inside an opened archive are packed too.
- **The source**: a download's folder is never touched. A folder you pointed Import at keeps its pages until every
  unit of the workspace is placed (each placement copies and verifies), then the packed pages go to the recycle bin
  as archives do. Reverting the import recycles the placed cbz like any import; the pages are still in the source or
  the bin.

Core code knows none of this: `batch.FolderPacker` is the extension point the import job asks the library's type
for; `comic.PackPageFolders` implements it.

## Where the facts are

A file's median page edges are stored as its width and height, its page count and image format as claimed attributes, so
a quality target can compare them. Unknown size (a PDF, avif pages) never fails a gate.

## Library options

A media type declares choice settings in its descriptor (`FileSettings` with options); a library stores the picks as module options (`category_file_management.module_options`) and File Management shows them under "Library options". The comic type declares three:

- **Date type** (`date_type`: store or cover): which date dates an issue (`work_part.date`, `available_at`, the pull list, when it is searched for). It applies when a series is added or refreshed.
- **A collected edition satisfies its issues** (`edition_satisfies_issues`, default off): see below.
- **Kavita and Komga files** (`reader_files`: off, fill, replace): see below.

## Releases

A language a release states (`(French)`, `(Digital-FR)`, `GERMAN` in a Usenet name) is judged by the library's language
profile. A release is wanted when it names the series (or an alias; a comic's year must agree within one, a manga volume's year is its own edition's) and a wanted part, alone or in a range. A title ending in Complete, Complete Series or Collection counts for every wanted part. A release whose size cannot be its parts (under 1 MiB a part, over 2 GiB for one) is rejected with the rule `implausible-size` and the sizes. Queue and history rows say what a release holds: `#12`, `#1-#6`, `v03`, `c120`, `Complete`.

Names are read (`internal/identify/parsecomic`) in the shapes releases and collections use: `Title.008.2025.HYBRID.COMIC.eBook-GRP`, a publisher or reading-order number in front (`Marvel-Title...`, `059 - Title 008`), `No 08`, a story title after a marked or zero-padded number (`Title 003 - Story`), `03 of 06`, ranges with any dash, cover dates (`(Mar 2012)`, `[1984-04-28]`), a run named by its year (`v2019`), `Tome 3` and `T3` as the volume, `Issue`, `Ep.` and `Chp.` words, the volume and chapter words of Japanese, Chinese, Korean, Russian and Thai, and names joined by `_` or `-`. A bare year-like word ending a name is the series' year up to 2039, and is also tried as part of the name where a held or listed series is called so.

## Collected editions

A comics series whose every issue is titled as the volume of its number ("Volume 2", "Book 2", "Tome 2") is read by
volume too: `Title v02` is its issue 2, in a search, a scan and an import. So is a series comics.org lists as collected
books, whatever its issues are titled.

comics.org keeps the single issues and the collected books of a title as two series of one name. Where its publishing
format or binding says which is which, a plain issue number takes the issues, and `v01`, TPB, Omnibus or Collected takes
the collected series; a series saying neither stays in the choice.

`part_coverage(covering_part_id, covered_part_id, source)` says a held part stands for another: a trade paperback (its own work with a `whole` part) for the issues it collects. A row counts only while the covering part has a file on disk. With the library setting on, a covered issue is not searched for; the series page shows it as held in the edition (`in_edition` on a part). Rows are filled by a provider or by hand (`library.Coverage.Replace`; source `hand` is never replaced by a provider). The edition's page has a **Covers** dialog (`GET`/`PUT /works/{id}/coverage`, administrator): find a series, pick a range of its parts, save; provider rows show but are read only. A Format filter on the library list (trade paperback, omnibus, ...) is the Trades view. Not built: Metron's reprint data filling rows.

## Reading lists

On a comic library's Story arcs page, *Import reading list* takes a ComicRack `.cbl` file (at most 1 MiB, `encoding/xml`, no external entities), matches each book to a held series (by title or alias, narrowed by the volume year) and issue, and previews matched, ambiguous and not-held books (`POST /categories/{id}/reading-list`, nothing saved). Creating the list makes an ordered crossover collection of the matched issues.

## Files for readers

With *Kavita and Komga files* on, a daily pass (and one when the setting is switched on) writes `series.json` beside each series' files and a `ComicInfo.xml` into each cbz: fill adds the elements a file lacks and never changes one it has, replace sets every element Solarr has a value for. A manga library writes `Manga` as `YesAndRightToLeft`. A cbz is rewritten only when the result differs, entry by entry with the compressed bytes untouched, through a copy swapped in whole; nothing is written on a read-only or offline root. The old bytes of a rewritten cbz go to the root's recycle bin first (reason Replaced, the library's retention); if that fails the file is left as it was. A pass also runs for a series right after a download import placed files of it.

## Naming of ranges

A file holding several volumes or issues is named for both ends: `v04-05`; `{Volume:00}` pads both.

The Kavita and Komga files setting has a **Preview** button beside it in File Management: `GET /categories/{id}/file-settings/{key}/preview?option=` runs the pass in that mode without writing (a media type declares which settings can, `media.FilePreviewing`) and answers how many files would be written. It opens every cbz of the library once, one after the other.

## Grand Comics Database requests

comics.org has two APIs. Version 2 lists the series of the very name first, with publisher and issue count, and a series'
issues a hundred a request, but allows an anonymous caller only 30 requests an hour. Version 1 is not throttled, lists a
name search alphabetically without publisher names, and reads one issue a request. Solarr uses version 1 for the bulk:

- **Your search** asks version 2, and version 1 when version 2 may not be asked or fails.
- **A scan or other background work** asks version 1, and version 2 only when three pages did not reach the name.
- **Issues** are listed through version 2. Without it they are read one by one, at most 60 a refresh, leaving out the
  numbers the library already has, so later refreshes read the rest. Issues beyond that are not listed until then.

Solarr asks version 2 at most 28 times an hour, background work at most while fewer than 18 were made, so ten stay for
your searches. A refusal closes version 2 for as long as it asks (at most an hour) without pausing version 1. The count
is kept in memory: after a restart the first refusal closes version 2 again.

GCD gives issues only to a series no other source listed; ComicVine's and Metron's lists win. Variant covers are left
out. Partial dates GCD writes with zeros ("1963-03-00") are kept as the part of the date it knows.

An account is optional (Settings > Metadata, `user:password`, sealed like other provider keys). It is sent as HTTP Basic
authentication to both APIs; comics.org's limits for one are 4000 requests a day on version 1 and 2000 on version 2, and
Solarr keeps to 1900 of the latter, 100 of them for your searches. A refused account (401, 403) is set aside for an hour,
or until it is changed, and Solarr asks without it meanwhile.

## Following a publisher

A follow on a publisher's page adds the series whose issue 1 the weekly releases (below) list under the publisher, by
any of the names it goes by, since a week before the follow; "include the back catalogue" reads the last 8 weeks
instead, which is as far back as a follow looks. The week ahead is read too. The imprints are those the alias lists give
(kind `imprint`), shown on the publisher's page and left out per follow with the Imprints option. It needs no key; how
soon a series is seen depends on comics.org's volunteers.

## Weekly releases

Calendar > Pull list lists what comics.org has as on sale in the ISO week shown, by publisher (the indicia publisher
without its legal ending, else the cover mark), those of no stated publisher last, one line per series and number,
variants left out. The week's answer states no language, so the list is not filtered by the library's. Add takes the series
from comics.org by its id; a series of the same name held under another source's id is said so.

The source is the keyless `v2/issues/?on_sale_iso_week=` of comics.org (CC BY-SA 4.0), one request for every 200 issues,
kept 12 hours. It is volunteer-indexed: on 2027-01-01 the week three weeks back listed 122 issues and the coming week 2.
No other keyless source with dated issues and clear terms was found (PreviewsWorld's list is gone; Walksoftly is a
private server of the Mylar project).

## Following a creator

A writer, artist or other credited creator on a comic page can be followed like an author. The series come from ComicVine (it needs your key): the person is
found by their exact name, their volume credits are read, and the series come in one batched request. A follow adds the series that started from the year it
was made, monitored; a back-catalogue follow adds every one (at most 5 a run, 25 for a back-catalogue). A name ComicVine spells differently finds nothing.

## Image decoding

Inner comic images are decoded by Go (`image/jpeg`, `image/png`, `image/gif`, `golang.org/x/image/webp`); formats Go lacks (AVIF, JPEG XL) go through the image's ffmpeg, which is already shipped. ImageMagick is deliberately not in the image: it would add roughly 50 MB for nothing ffmpeg and the Go decoders do not cover.

## comics.org's limits

Without an account comics.org answers 30 requests an hour per address for each version of its API, counted apart;
with one 4000 a day of version 1 and 2000 of version 2. Solarr keeps its own count per version, leaves a person's
searches the last of each, and keeps answers for 12 hours, so a second file or a rescan asks nothing again. A new
series costs a search, its series record and one request for every 100 issues.

While neither may be asked, a scanned file waits (no try is counted) and is identified again when the time comics.org
named has passed; a series whose issues could not all be listed is not added by a scan. Status shows the wait.
