# Which library a work belongs in

> **Level: 🟡 Advanced.** How Solarr proposes a library for a work.

Adding from anywhere suggests a library with its reason (ADR-56, plan 10-libraries L5); a library's check lists what
it holds that belongs elsewhere.

## Facts

A lookup candidate carries `media.Traits`: its genres as the source names them, original language, origin countries,
whether AniList knows it, its certification. TV takes them from Skyhook's search records (TMDB's hits for shows only
TMDB lists), films from TMDB's hits (`genre_ids` read through `tmdb.GenreNames`) or Radarr's service. A held work's
facts are read from the library: its genre tags, `original_language`, the `original_country` field, an AniList id, its
certification's age (`library.Works.TraitsInCategory`).

## Rules

A library suggests itself when every condition of one of its rules holds (`settings.LibraryRule`): a genre (a genre
below it matches too, through the genre tree), an original language or a country (ISO codes, two- or three-letter),
AniList, `keyword` (the value as whole words in the title or the lead artist's name, case and punctuation aside) or
`unmatched` (no external id but `local:` ones). A library states its own rules (`category.rules_json`, Settings tab "Suggested for", advanced) or follows its
kind's shipped ones (`media.LibraryKind.Rules`, `internal/media/screen/kinds.go`):

| Kind | Rules |
|---|---|
| Anime | Animation and Japanese original; Animation from Japan; known to AniList |
| Documentary | Documentary |
| Kids | Kids; Family |
| Reality | Reality |
| Sports | Sports; Sport |
| News | News |
| Game show | Game Show |
| Talk show | Talk; Talk Show |
| Adult: JAV | country Japan |
| Adult: Amateur, PMV, BTS, Hentai (animation), Live streams, VR | the genre of the same name (and its usual alternatives) |
| Daily | none: the kind only types its series as daily shows (guide/tv.md) |

A further media type of a library uses the library's rules and kind.

## The adult screen

A file of another type's library is claimed for the adult library (on a scan, on a Best match import and under Belongs
elsewhere, `adult.Importer.screenName`) when its name or folders are marked (XXX, porn, nsfw), a stash-box server knows
its fingerprint (scan and import), or it names a studio the adult library holds (`heldCache.claim`). Many studios are
one ordinary word, so the studio alone is a weak sign:

- It is no claim against a file of a work a provider id already names in its own library.
- A one-word name counts only where a release puts a studio: a folder of exactly that name, or a folder or file name
  starting "Studio - ...", "[Studio] ..." or "Studio.YY.MM.DD...". A name of several words counts wherever it stands, except
  in a name that reads as a film or an episode (a year that starts no date, S01E02, 1x03), where it too needs such a place.
- Names shorter than five letters never count.

## Into a library of another type

A type whose descriptor sets `AdoptsVideoWorks` (adult) takes a work of another video type (a film or series the adult
screen lists under Belongs elsewhere) moved into its library: `adapters.LibraryMove.moveIntoType`.

- Refused: a copy, a work in more than one library, a library whose maximum rating does not admit it.
- The files go through the one move engine (`renamejob.StartLibraryMove`, reason CATEGORY) under the names they have; the
  move job stores the change (`move_job_library_change`, written with the job so it is there before a file moves): the
  work's media type, title and provider ids.
- When the job finishes (`LibraryMove.SettleTypeChange`, the mover's Finished hook) the moved files leave the work and the
  work is removed (`Identity.GiveUpFiles`, `RemoveWork`; kept where it was when a file did not move), and the adopting
  library reads the folders the files went to (`scan.EnqueueDirectories`): its scan files them as scenes or queues them in
  Review.
- **Move back** (Storage, move jobs; `POST /moves/{id}/back`, `LibraryMove.MoveBack`) moves the files from where
  they are now back to the paths they had, companions too when the file was not renamed since, as one job of the library
  they came from. When it finishes they leave whatever the adopting type made of them (`Identity.LetFilesGo`: a work
  left without a file nobody asked for is deleted), are queued in the old library and placed by its type
  (`media.PlacingFiles`) as the work named by the first stored provider id it finds; one it cannot place waits in Review.
- A move back that failed may be started again; a file recycled or deleted since stays out of it. The record goes with
  the move job's retention.

## Choosing

`adapters.Suggester`: among the libraries holding the work's media type, a library whose maximum rating a known
certification exceeds is left out; the rule matching the most conditions wins, library priority breaking a tie. No
rule matching anywhere suggests nothing. The API only suggests a library the caller may add to.

## At import

A Best match import (no library chosen by a person or a download) asks `Suggester.RouteImport` for each unit decided to
commit (`batch.Request.Route`, `works.Factual`; music states facts today): a work already held or wanted stays in its
library, else the facts (release group genres, the artist's when it has none, else the file's genre tag; album and
artist name) are put to the same rules. No rule matching leaves the media type's general library. Language, country and
AniList are not known at this point, and a held unit is not routed: nothing is placed for it.

## Where it shows

- Add from the dashboard preselects the suggested library, its reason beside it; a library's own Add says "Fits Anime
  better" with a link.
- Files -> **Belongs elsewhere** lists the library's works whose rules point to another library, to move or copy one.
  The check reads the whole library (minutes on a large one), so `GET /categories/{id}/check` answers from the last result
  (`checked_at`, `checking`) and the server recomputes it in the background, one library at a time (`slowChecks` in
  `internal/api/apiserver/slowcheck.go`, reusable for any check of that kind): when missing, older than 15 minutes, or asked
  for with `refresh`. "This is the right library" edits the cached result at once. The duplicate report (`GET /categories/{id}/duplicates`) is kept the same way
  (`duplicateScans`); a resolution removes its groups from the cached report.
- The Review tabs show how many files wait (Unidentified, Duplicates, Defective, Belongs elsewhere) from counters, never a live count:
  the category-counter sweep (`library.reconcile_category_counts`) keeps `files_unidentified` and `files_defective` per library and records
  `files_duplicates` (tracks held more than once) and `files_belongs_elsewhere` (`library.CategoryCounters.Record`); `GET /library/files-counts`
  sums them. A figure not counted yet shows none. Defective is one list over every library (`GET /library/defects`, library filter).
  or all (L3), and a kind of library none exists of although works here would go there ("No Documentary library").

## This is the right library

Per work, for the ticked ones, or for a whole group. `POST /categories/{id}/check/keep {work_ids, keep}` records the
works in `check_kept` (library database); `Suggester.Check` drops them from `misplaced`, whatever files are added to
them later. A move back (`restoreType`) records the work its files are filed as again, so the check does not suggest the
move that was just undone. `GET /categories/{id}/check/keep` lists the decisions, newest first, and `keep: false` takes
one back, after which the library is checked again. Both are under Review → Wrong library and Files → Wrong library.
