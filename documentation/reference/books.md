# Books and audiobooks

> **Level: 🟡 Advanced.** Books and audiobooks.

Two media types, `book` and `audiobook`, over one module, `internal/media/book`, as Readarr ran one code base for
both. What differs is a `Format` (`format.go`): the media type and its words, the files a library holds, whether a book
is one file or a folder of chapters, the Newznab categories, the default provider order and the size floor. Everything
else is shared. Search, grab, RSS, the cutoff check, adding, placing files from Review and the refresh sweep are the
central implementation in `internal/media/works`, which TV and movies use too; the book module supplies only its
specialisation of each (`bookSpec`, `catalogSource`, the feed's matcher, its files for the cutoff). Storage is
`library.Series`, import `placer`, renames `renamejob`, covers `picturesweep`, as for movies.

| | Books | Audiobooks |
|---|---|---|
| Files | epub, azw3, azw, kfx, mobi, pdf, fb2, djvu, txt, rtf, lit, docx | m4b, m4a, mp3, aac, flac, ogg, opus, wma, mp4 |
| A book is | one file; another format is another version | a folder: its files are the chapters, numbered as parts |
| Newznab | 7020 Books/Ebook, 7000 Books | 3030 Audio/Audiobook |
| Providers, in order | Wikidata, Open Library, Google Books | Wikidata, Audible, Open Library, Google Books |
| Shipped profiles | Ebook: EPUB preferred; Ebook: any format | Audiobook: M4B preferred; Audiobook: any format |
| Upgrades | a better format replaces a downloaded one | none: a set of chapters is replaced by hand |

## Identity

A book's id is Open Library's work id (`openlibrary`, "OL27482W"); an audiobook's is its Audible ASIN (`audible`), with
the writing's Open Library id beside it. A work id names the writing, which a book and its audiobook share, and a
provider id belongs to one work, so an audiobook keeps the writing's ids under keys of its own (`openlibrary:audiobook`,
`isbn:audiobook`), as TMDB's films do with `tmdb:movie` (`Format.Provider`). Exclusions are kept by the same keys.

Authors and narrators (each its own level, Narrators opening the people list on that role) are people kept by their name (`book:person`, `PersonKey`: lower case, dots and spacing
normalised), so one writer is one person in every book and audiobook library, whichever provider named them. A refresh merges the
other spellings of a book's authors (`People.MergeSpellings`, `parsebook.WriterKey`), logged and undoable like every merge.

## Fetching

`Service.FetchFor` asks the library's providers in its order, the first to hold a field supplying it (ADR-8):

1. Audible first when an ASIN is known: its ISBN, title and author find the writing.
2. `completeIDs`: Open Library's work from an ISBN, else the one search hit with exactly that title by that author.
3. `bridgeIDs`: Wikidata's item, found by Open Library's id (P648), adds Goodreads, Google Books and, for a book, ISBN.
4. Every provider in order; one that lacked the id it needs (Google Books, by an ISBN Open Library answered) is asked
   in a second round.

Wikidata leads its overview (the English Wikipedia lead), first publication, language, authors and series; never the
title. The year is the earliest credible one of all answers (none of 101 or less) and the description the longest one in
the book's language that is not a reprinter's text; a metadata file of the library's own answers before both. Open
Library's subjects become genres after its bookkeeping tags ("Accessible book") are dropped, mapped onto
the `books` genre tree (`genretree.go`), which both types share. A series is the work's franchise (`book:series`, by
the series' name, so Audible's several ASINs for one series are one collection; the refresh sweep merges same-named ones)
and the book's place in it is the `series_position` field.

An author's page lists their other books from Open Library (`AuthorWorks`, `profile.go`), each added to the library from
there. They are read by the author's Open Library key (`openlibrary:author` on the person, stored from a book's credits
when Open Library pairs each author name with its key; the first person to claim a key keeps it), newest first, in pages
of 100, at most five; an author with no key yet (none of their books refreshed since) is searched by name, the 100 most
published works whose authors include that name. A name is shared by several writers, the key is not; covers come from Open Library, Google Books and Audible, whose hosts the picture cache allows.

Three more providers, found by reading what ReadMeABook, Listenarr, Calibre-Web and Audiobookshelf use: iTunes (audiobooks
only, keyless), FantLab (keyless; the original title becomes the title, the Russian one an alias) and Hardcover (needs the
owner's token, GraphQL). Each is asked by its own id, else by the title and author another source learned, taking the one
hit whose title and author agree. A library that saved its own provider order keeps it; the new ones are added in its
Metadata settings. BookBrainz (keyless, books only) is a fourth: works found by title with their authors, language and the
annotation a contributor wrote; it has no lookup by id, so the stored work is found again among a title search's hits, and a title
without an author chooses nothing. Coverage is thin. Not built: Amazon, Douban, Lubimyczytac and Google Scholar (HTML scraping).

The Deutsche Nationalbibliothek (`services.dnb.de`, CC0, keyless) is a fifth, for books and audiobooks, off until it is ticked.
Its records are one per edition and format: a lookup by ISBN takes the record only when it is of the wanted format, and a
search by title and author takes only an exact one. The original title of a translation becomes an alternative title. It has
no descriptions or covers, and the series its records name is the publisher's, so neither is read.

## Adding

The add search asks the library's sources in order. A result that is about a book (a summary, study guide, analysis or
companion, by its title or by a publisher of nothing else) goes below the books unless the query asks for one
(`match.AboutBook`); none is dropped, and a source that has only such results does not hide the next.

## Sorting

A book's authors are filed by surname (`library.AuthorSort`, calibre's rules), a sort name from MusicBrainz or one
already given stays; titles drop the leading article of their language (`library.SortTitleIn`, English "The" always).

## Files

The scan (`consumer.go`) and import (`import.go`) read a book from its path (`internal/identify/parsebook`):
"Author - Title (Year) [EPUB]" (ebook formats: epub, epub3, cbz, azw3, azw, kfx, mobi, pdf, cbr, fb2, djvu, lit, pdb, pml, rtf, txt, html, docx; EPUB and CBZ are the preferred tier, M4B the audiobook one), "Title by Author", scene names with dots, and, for an audiobook, its folder
("Author/Title (2015)/01 - Chapter One.mp3"). An ebook is media to a book import only: the walk counts ebook files as
media when the importer says so (`batch.BookFiles`), so a PDF booklet beside an album stays an extra.

The resolver takes an id in the name (ISBN, ASIN), else a title the library holds, else the provider's exact title by the
named author among its first three hits, which it adds; anything less is left for Review.

## What a book says of itself

A book is first read from its file and folder names. Beside that, `internal/identify/bookmeta` reads what the book says
of itself, in this order: a Calibre `metadata.opf` in the file's folder (any format), else, for an `.epub`, the package
file named by its `META-INF/container.xml` (at most 5,000 archive entries, a rootfile path that is absolute or climbs out
is refused). It yields the title, authors, a valid ISBN-10 or ISBN-13, an ASIN, the language and Calibre's series. A scan
and an import lay it over the name's reading: the ids win, the title and first author lead, and the name's title stays as
another reading. For an audiobook the tags of the folder's first file are laid over the name the same way: the album is the title,
the album artist (else the artist) the author, the ISBN and ASIN tags the ids (a scan uses the probe it already made; an import reads the one file).

## Searching

`Search` asks Newznab's book search by author and title first, then "Author Title", then the title alone. A release is
the book when it names one of its titles and one of its authors as whole words (`parsebook.Names`, Readarr's
search-criteria match), and is a file of the format it claims: an M4B release is no ebook. What the name claims (its
format as the file's extension, an audiobook's bitrate) stands in for the file until it arrives (ADR-39).

A release with a part that is exactly another title of the author ("Author - Other Title - Title") is refused. What may
stand beside the book is not counted: its series, its subtitle, its alternative titles and parts of them, a year, the
author's name, and a part followed by a series position ("Series - 02 - Title").

When an alias list says a file's title stands for another book, that book is also taken over one literally so called
whose language is neither the file's nor one the library prefers (`works.Standing.Mark`). Only book and audiobook hits
state the language of their titles, so the other types behave as before.

## Narrators

An audiobook's page has **Narrators**: the recordings Audible lists under its title with who reads each, and a field for
a name it does not list. For the narrators chosen there:

- a release naming one ranks first among equals in quality (`parsebook.NamesNarrator`: the full name; a narrator who is
  also the author, or whose name the title holds, only after "read by" or in `{braces}`), and one more query asks for it;
- without such a release any other reading is taken;
- when the held files are read by someone else (what the import saw in the download's names and `narrator`/`composer`
  tags, else the narrators of the reading the book was added as) the book is wanted again, takes only a release naming
  a chosen narrator, and moves the old files to the recycle bin once the new ones are placed. A book whose narrator
  nobody knows is left alone, as is one already read by a chosen narrator.
  Reverting that import puts the old files back, and who read them; the queued rescan of their folder lists them again.

## Naming

Readarr's two slots, Author Folder Format and Standard Book Format, with its tokens (`{Author Name}`, `{Book Title}`,
`{Book Series}`, `{Book SeriesPosition}`, `{PartNumber:00}`…) and, for audiobooks, `{Narrator Name}` and `{ASIN}`. A
book in one file has no part, so `[ - {PartNumber:00}]` renders nothing for it. The Audiobookshelf preset writes the
layout Audiobookshelf reads: "Author/1 - Title {Narrator}/01 - Title.m4b".

## Authors and series

**Following an author** (`follow.go`, Readarr's author monitoring) offers the author's books at Open Library, the list the
author's page shows: those first published from the year of the follow on, or all of them for a back-catalogue follow,
5 a run (25 for the back catalogue), each added monitored and never past an exclusion. Only the author role is
followed: Open Library lists books by author.

**A series** is a collection (one per series name) whatever it holds: its missing books (`series.go`) come from the whole series, not
from what is held. Wikidata always answers: the series the held books' Open Library works are part of (P648, P179), its books
in series order (P1545). When a Hardcover key is configured Hardcover's list of the series (by the collection's name) completes
it: a book Wikidata lists without an Open Library work id is added by its Hardcover id, a book only Hardcover knows is listed
too, matching by folded title. A book held under any of its ids or by its title, or excluded, is not missing. Monitor
collection adds the missing ones (title and year kept as the fallback when no source answers). The collection's `complete_at`
is the number of books the whole series has, held or not (filled by the collection facts pass from this list), so the page can
say "held of total" and show the missing ones the way a crossover shows its missing parts.

## Not built

metadata.json files beside a book (a `metadata.opf` and an EPUB's own package file are read), and the author monitoring
Readarr has. Import from Readarr is in [arr-import.md](arr-import.md). A monitored series does not yet add a book published
after it was monitored (no periodic pass, as for films).

## Library kinds

Book libraries offer General, Children's, Light novels, Non-fiction and reference, Magazines and Adult fiction (an adult kind: confirmed when added, hidden from restricted users); audiobook libraries offer General, Children's, Audio drama, Lectures and courses, Non-fiction and Podcasts. A Podcasts (or News) library holds shows: a show is the item and its episodes its parts, like a TV series; the show's description, cover and episode dates come from Apple's podcast directory and the show's own RSS feed. Nothing is subscribed to or downloaded, and nothing is searched for. An import adds a show only when it places one of its episodes: matching only reads. Music libraries offer General, Classical, Soundtracks, Kids and Live and DJ mixes (`internal/media/music/kinds.go`). Each kind may carry genre rules that suggest the library for a new work; Discover drops an item no rule claims from a library whose kind has rules while a library of the type without rules exists.
