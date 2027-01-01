# Recognition: the evidence model

> **Level: 🔴 Expert.** How evidence about a candidate becomes one confidence.

`internal/identify/match` turns what is known about a candidate into one confidence. It is pure and has no
media-type logic: each type hands in its own `Profile`.

A **signal** (`match.Signal`) is one comparison: its kind (title, date, maker, runtime, ...), where it was read
(file name, folder, tags, probe, library, a learned correction), the agreement (0 contradicts, 1 agrees) and the
reliability of that source for this file. A comparison that cannot be made is left out; unknown is never a mismatch.

`match.Combine` adds the signals in log-odds on top of the profile's bias:

- agreement above 0.5 adds up to the kind's `Agree` weight, below it takes away up to `Disagree`, both times the
  reliability, so an obfuscated name weighs little and independent agreement outweighs one unreliable mismatch;
- signals of one kind from one source count once (a folder name copied from the file name is the name's source);
- what corrections add (`learned`) is capped, so it never decides alone;
- a hard contradiction caps the confidence instead of being averaged away.

The result carries each signal's share (`model.SignalShare`) for the "why" of a match.

## The second comparison

`match.Fuzzy` and `match.FuzzyKey` (`fuzzy.go`) are asked only when the classic comparison found nothing.

- `FuzzyKey` reads past spacing, punctuation, filler words, number spellings and umlauts. It never reads past a typo,
  so it indexes a library (`works.FuzzyHeld`): exactly one work must read that way, the type's own year rule applies,
  and an alias that is part of its work's title does not count. Titles whose key is under five letters stay classic.
- `Fuzzy` compares one name with the names of one work. On top of the key it allows one typo in a word of five
  letters (two from ten), with at least one word exact, and two of the work's names run together. A number one side
  has and the other lacks is another work, a one-word title never passes on spelling alone, and a name that reads as
  another known work is refused.

A search runs it only when nothing it found is accepted (`judge.Pipeline.Fallback`, setting
`search.fuzzy`): first over the releases already listed, then with up to three wider queries (`works.WiderQueries`).
Films and series use `Fuzzy` (typos included); music, books, audiobooks and comics only `match.WrittenAs` (the same
key, no typo), which needs no knowledge of the other works. Adult scenes have no second reading. A release it takes carries a `fuzzy-match` score component saying why, and ranks behind an exact one of its quality.
A wider query pages like any other, so the second attempt costs an indexer at most nine requests per item, each
paced by that indexer's own limit; one that just failed is not asked.

The add search has the same order: `works.LooserQueries` (no year, no subtitle, no article, two longest words) are
asked one at a time, only when nothing answered the typed words, and `searched_as` names the words that did. Before
them, every name the type's works go by (library titles and alias lists) is compared with the typed words
(`match.NameAlike`) and the two closest are asked; after them `releasefacts.FewerWords` asks with only the words some
held name has, then the leading half. Answers to words picked out of the term must resemble it, and the whole attempt
shares a six second budget with the first answer.

A folder name replaces a file's reading only when it says something: one of under three letters, or one that only
sorts files (`releasename.FolderSaysNothing`), never outranks a file that names its title.

## How a release was named

`internal/identify/releasename` reads what every media type shares, and the parsers keep their own title and numbering.

| Part | Read as |
|---|---|
| Convention | `fansub` (leading `[Group]` with a checksum, episode or quality tag), `disc` (remux, BDMV, full disc), `music_scene` (`Artist-Title-SOURCE-year-group`), `web` (WEB-DL, WEBRip), `scene` (dots, a video word, `-GROUP`), `p2p` (the other video names) |
| Group | The parser's own reading; learned numbering is kept under `GroupKey`, so `Some-Subs` and `SomeSubs` are one group |
| Revision | PROPER, REPACK, RERIP, REAL and a version number; `Number()` is what upgrades compare. A lone `V2` in a music name is an encoder preset |
| Episodes | First and last of a name that holds several |
| Edition, cut | Read only after the year or the quality words, so a title's own words stay the title's |

## Sheets beside audio files

At import, `identify/listing` reads a folder's `.cue`, `.m3u` and `.sfv`, and music fills from them only what a file's
tags and name leave out: position, title, album and artist. A playlist in alphabetical order numbers nothing, a cue of
one image file for the record names no track, and an `.sfv` only says which files belong.

## A claim against the measured file

A name is a claim until the file is probed. `releasefacts.Contradictions` lists fewer lines than the name says, another
video codec, and a video bitrate unusually small for the named source at that size (remux, Blu-ray, WEB; far lower for
h265 and AV1). Only the first two disprove a claim: such an arriving file gets no credit for the named source or
revision, and the refusal of an import names claimed and measured values. A small bitrate is a note, since animation, old
and low-motion material compress far below the rest. The file list shows all of them, except for a file Solarr converted.
Owned files are ranked as before. Audio claims are compared by the probe (`attribute_mismatch_json`).

## Words and numbers that tell releases apart

Similarity alone takes a sibling for the wanted record, so these are refused whatever the score:

- `match.MissingWords`: a music release lacking a distinctive word of every name of the album (a subtitle may be left out).
- `titlekey.OtherPart`: a book, recording or dated scene numbered as another part, volume or chapter.
- `parsebook.NamesSibling`: a book release carrying another title that holds the wanted one. The other titles are those
  of the author's held books and, per book, the author's works Open Library lists (one request) and the series' books
  Wikidata lists, both read at refresh into the `other_titles` field; never during a search.
- `parsebook.NotTheBook`: packs (also named or counted in de, fr, es, it, nl, pt), fragments, films, books about the
  book and comic adaptations, unless the wanted title says the word itself.
- Among books of one title and author (`knownOne`): the running time fits, not a synthetic voice, not abridged, then
  five times the ratings or editions; else the source's first. A running time outside 0.67 to 1.5 times the reading's
  keeps it below the commit threshold (a lone disc folder only when longer).
- A book whose title is "Series: Own title" is refused for a name going on differently after the same series.
- A series release named exactly like another held series belongs to that one.
- A bracketed scene listing ("[Studio] 2020-05-14 Title") writes the scene's own title, so the date alone is not enough.

## What corrections teach

A person's correction (Identify and Review, committing or naming a held import, Fix a wrong match, Unmatch a folder,
sending a release picked in a manual search) is kept in `learned_rule` with its library and where it was said.

| Kind | Key | Applies to |
|---|---|---|
| `name` | the folded file, folder or release name | that very name |
| `pattern` | the name up to its quality words, or, for a work made of numbered parts, up to its episode, issue or volume number; a date in the name makes no pattern | the next release named alike |
| `provider` | a metadata source | orders readings of one kind of name (dated, numbered, by title) in a library, only after a person confirms the suggestion |
| `numbering` | a series and release group | a file placed on another episode than its name says: the group's other files of that season, or absolute numbers, move by as much, when the episode exists |
| `alias` | the artist or author a corrected "Maker - Title" name gave | suggested only; confirmed, it is kept as another name of the person, and undoing removes it |

Each matcher asks the rules of its library about every unit (`batch.Recall`). A rule that names a work is a
statement: it places the unit (a shared pattern does not override an id the files state, nor a candidate with a hard
contradiction). A refusal (from Unmatch) caps that work's confidence through `match.Combine`. The newest word about a
name replaces the earlier one.

A folder name is also kept behind its parent's (artist, then album). A library scan asks the same rules: series and
comics over the unit, then file by file for refusals; music places a unit's files on the release group a rule names
(an exact name before the files' own ids, a shared stem only where they state none). A refusal of a work made of parts
is kept for the exact file name only. Nothing spreads by itself: the same correction in a second library, or three corrections
away from one source, only *suggest* a wider rule.

Settings > Learned lists the rules (`GET /learned-rules`), undoes one (`DELETE /learned-rules/{id}`) and confirms or
refuses a suggestion (`POST /learned-rules/{id}/answer`). A refused suggestion is kept so that it is not asked again.

A corrected name that states a year also speaks, as a pattern, for a release whose stem it is (`Title (2001).mkv` for
`Title.2001.1080p.BluRay-GRP`); a refusal stays with its own name.

## What lies beside a file

`batch.Recall.Settle` looks at units still held when a matcher has answered a request. A candidate that shares a series
or franchise with, or is related to, a work recognised in the same folder or the one above gets a `relation` signal; one
by the same author or studio a `siblings` signal. It is placed only if that lifts it over the threshold and clear of the
other candidates. Only units placed on their own evidence support others, the source's root folder counts as no
neighbourhood, and a person's own collections say nothing, nor do two series a person called unrelated.

The same work recognised beside it counts as a relation when the held unit would not be a second copy: the work has
parts (an issue beside issues, a season beside a season) or the neighbour is another kind of file (an audiobook beside
the book). Units answered file by file are settled too while none of their files is on a work; the files then take the
parts already read, and a refused file stays off.

Music has no such ties between works. Instead a folder nothing identified, with a candidate by the artist of an album
identified beside it, gets the `siblings` signal, and its files are read again with that release group (pass `beside`).

| Relation | As evidence |
|---|---|
| Franchise, book series, stated related series | `relation`, between different works sharing a collection |
| Season and series, comic issue and volume | `relation`, the same work with parts |
| Audiobook and book | `relation`, the same work in another kind of file, when one request holds both |
| Same author, studio or artist | `siblings` |
| Second edition of one kind | none: it cannot be told from a second copy |
| Comic volumes of one title (runs) | only through a shared collection: the library records no link between runs |
| Soundtrack and film | only through a shared franchise within one request; separate libraries are matched separately |

A library scan's series folders are each a unit directly under the root, so they are never neighbours of each other.

## Films: the file's length beside its name

When no naming rule places a film, the likeliest four hits whose title the name gives (similarity 0.9 or more) are asked for their running time and scored again from the title, the year and how long the file runs, with the weights in `internal/media/movie/evidence.go`. A length within about one per cent of the listed one outweighs a year the name has wrong, but only when one film of that title is listed. A name that does not give the title is never made up for by a length.

The weights are a logistic fit on the tuning half of a labelled set of library files with derived hard cases (obfuscated or numbered name, no year, wrong year, misleading folder, translated title). Held-out half, 3485 cases: placed correctly 2625 before and 2744 after, wrongly 7 and 7; answers at 0.90 or above 2634 right of 2641. Almost all of the gain is the wrong-year case (3 to 120 of 450).

## Series: what a path does not number

A file whose name says nothing is read with its folder's name, but a season directory's own number is never an episode
("Season 02" is not absolute 2): such a file is matched by its tags, title or subtitles, else left for Review. In
"Title 13 - 041" the 13 ends the title; a range pads both of its ends alike.

## A season said in words

A series search that finds nothing for a name is asked once more without "XV The Farewell Season", "Season" or the
quality words behind the title. What that finds fits at most 0.6: offered in Review, never placed. Quality words count
as no title words in `match.Fit`, and another type's guess below 0.3 is not listed.

## One folder, several sets

Without tags or names that split it, a folder whose track numbers start again is read as two sets. A file named as a
copy of another there ("(1)", " - Copy") does not count: it stays with its original. Both are placed; a copy that
would take its original's name gets its own.

## Music without tags

The release's folder names it. A disc or format subfolder ("CD 1", "FLAC") hands on to the folder above, when that
names both an artist and an album. A search that finds nothing is asked at most twice more: without the year, bitrate
or disc count behind the title (what that finds is offered, never taken), then by the title alone, keeping releases
credited to the same letters and digits.

## Books: a file named "01"

A book file names itself, an audiobook's chapters are read by their folders. A book file called just "01" under
"Author/07 - Title/" says nothing itself and is read by its folders too. Only the first number: "02" in a folder may
be a series' second book, which the folder does not name.

## Scenes: a studio before the title

"Studio - Title" has no brackets and no date, so the parser keeps it whole. When a candidate is of the studio before the
dash, the rest is the title and only that studio's candidates are compared. A rest that names a performer of several of
them says who is in the file rather than which scene it is, and decides nothing. A studio the name carries that no
candidate has is read the same way, as a network's name before the site's.

A name that numbers a second or later part ("Title Part 5") is not the unnumbered scene or release "Title"
(`titlekey.LaterPart`).

## Films: a promotion is not the film

A name with "trailer", "teaser", "first look" and the like outside the film's titles is not the film: the search lists
it as refused, to be sent by hand, and an import offers it for review unless the length fits. The same words are extras,
and the film is taken, when they follow "+", "with" or "incl." or are named with a disc edition
(`releasename/promo.go`).

## Series: a number with no season

"07.mkv" with no season folder is the absolute number only for anime, for a name padded to three digits ("007") and for
a number past every season's length. Otherwise (`media/tv/bare.go`) a single season takes it; the unit's other names,
or the download's folder, may give the season; else the files' lengths, when only one season holding all the numbers
agrees; else it waits in Review with each season as a choice.

## Two works in one folder

For a type whose unit is one work (films, scenes, ebooks) the importer gives the inspect step a grouper that reads each
file's name (`media/works/splitnames.go`). Two readings are two units when their year or day differs, or their titles
are not one continuing the other. A name without a year (ebooks: without an author) stands for no work, and neither
does a video under 0.3 of the largest file: such files stay with the largest. Files named after another unit's media
(its subtitles) leave a unit. A Best match import without a library splits each unit once it knows which type takes it (`importjob.splitByFit`).

## Comic series

Names drop a leading article, so titles are compared without one. The named year may be the series' start or the
issue's: a series of the title that had not begun by it, or is too short for the issue number, falls away where another
can hold the file, and a long run that had reached the number by that year is taken (`comic.pick`, `issueOfRun`). A
folder whose file names say two series is two units; a hand commit of such a unit places only the named series' files.

