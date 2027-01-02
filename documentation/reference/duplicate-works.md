# One work listed twice

Sources list one work under several ids: a scene once per shop, an album as two release groups, a book as two works.
A work is keyed by id, so both arrive. Solarr merges the clear pairs itself and suggests the others. Every merge can be
undone on the kept work's page, and an undone pair is never merged or suggested again.

## Which titles are compared

Within one media type. A title is folded: case, accents and punctuation, "&" and "and", "#5" and "5", "Baker's" and
"Bakers", and a trailing "1". A title led by its maker's name ("<Director>'s X 2" is also "X 2") and one naming a
version (Director's Cut, Collector's Edition, Remastered, Deluxe, a bracketed "mix" ...) are compared as well. A version
is recorded for the edition list and neither merged here nor suggested. Live, remix and acoustic recordings are other
works.

## When two merge by themselves

**One title and most of one cast** (films, series, adult). Shops state their own dates, studios, casts, tags and
descriptions, so none of these holds a pair back when:

- at least two people, and at least half of the shorter cast, are in both. A person is the same by id, by any recorded
  name, or by a first name of five letters or more one letter apart before the same surname;
- run times, when both are known, are within 10 %; when one is unknown, the shared people are also at least half of the
  longer cast, so that a scene is not taken for its film;
- the years agree or one is unknown. A title ending in a part number may state them up to five years apart;
- a title that only names its performers has the same release date or a run time within 3 %;
- of two titles led by a maker's name, only one is led by it: two makers' works of one series stay two.

**A fact beside the title and year, with nothing against it** (every type except comics):

| Type | Supports | Holds it back |
|---|---|---|
| Films, series | cast, studio, run time within 3 % | casts where neither holds the other |
| Adult | cast; studio with a matching run time | casts where neither holds the other, releases more than 7 days apart unless the run times agree, a title that only names the performers |
| Music | the artist; also when neither record states a year, once its source was asked for one | other credited artists, other labels, other track counts, a compilation or self-titled release without a year |
| Books, audiobooks | the author | |
| Comics | nothing: always suggested | |

Never the same: another maker (music, books), two forms (single and album, live and studio), more than five years apart,
a self-titled album of another year, casts with nobody in common (films, series, adult). A title carried by more than
six works of a type is neither merged nor suggested.

Two albums held with neither year nor form are first read from their own records (`media.Detailing`), then judged: a
single and the album of its name stay two. They merge without either only when the source itself states neither; when
it cannot be asked, the pair is suggested and asked again with the weekly comparison.

Known risks, taken for recall and undone from the kept work's page: a single and an album that a source lists with
neither form nor year under one title merge; so can two different scenes of one generic title, year and performers when
no length says otherwise.

## What the kept work knows afterwards

Everything either record knew. Casts, tags, genres and keywords are united, a person under two spellings once. Of two
descriptions the longer wins within one source, otherwise the higher-ranked source's. Any other field keeps the kept
work's value, an empty one is filled from the other. A value set by hand always wins. Reading either record again adds
to the work and takes nothing back, for every type: the other record's id stays a lesser one, whose answers fill and add
only, and the kept record's id is the one a refresh asks by. Undo
restores both works.

## Which one stays

The one with files, then the monitored one, then the one more is known of, then the older. It keeps both sets of ids, so
a later refresh or follow does not add the other again. Its title keeps the other's as an alias.

## The pass

`internal/service/duplicates`, the task "Merge works listed twice", every ten minutes, and again after a work is read
from its sources. It writes the names of new and changed works first, then compares, in bounded runs. A work is looked
at again each week, and hourly on its first day, when its credits are still arriving. Which facts count is each media
type's `DuplicatePolicy` (the `media.Deduplicating` capability); the rules are `internal/identify/samework`.

Suggestions are listed under Manage, Files, Duplicates and on a library's Duplicates page, strongest first, to merge or
mark "Not the same": one by one, the ticked ones, or all of a library and reason after a preview. A suggestion needs one
fact beside the title; casts with nobody in common, and a short or common title with only the year, are dropped.

## By hand

"Merge with..." on a work's page, or tick two or more in a library's list and press Merge. Both ask which one stays.
