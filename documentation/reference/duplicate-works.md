# One work listed twice

Sources list one work under several ids: a scene once per shop, an album as two release groups, a book as two works.
A work is keyed by id, so both arrive. Solarr merges the clear pairs itself and suggests the others. Every merge can be
undone on the kept work's page, and an undone pair is never merged or suggested again.

## Which titles are compared

Within one media type. A title is folded: case, accents and punctuation, "&" and "and", "#5" and "5", "Baker's" and
"Bakers", and a trailing "1". Two weaker forms are compared as well and never merge by themselves: a title led by its
maker's name ("<Director>'s X 2" is also "X 2"), and one naming a version (Director's Cut, Collector's Edition,
Remastered, Deluxe, a bracketed "mix" ...), which is suggested as a version. Live, remix and acoustic recordings are
other works.

## When two merge by themselves

Same title, same year, at least one supporting fact, and nothing against.

| Type | Supports | Also holds it back |
|---|---|---|
| Films, series | cast, studio, run time within 3 % | casts where neither holds the other |
| Adult | cast; studio with a matching run time | casts where neither holds the other, releases more than 7 days apart unless the run times agree (or the cast is the same and a run time is unknown), a title that only names the performers |
| Music | the artist | other credited artists, other labels, other track counts, a compilation title without track counts, "Various Artists" |
| Books, audiobooks | the author | |
| Comics | nothing: always suggested | |

Always holding a pair back: run times more than 10 % apart, track counts more than 20 % apart, a form only one states, a
disambiguation from the source. Never the same: another maker (music, books), two forms (single and album, live and
studio), more than five years apart, a self-titled album of another year, casts with nobody in common (films, series,
adult). A title carried by more than six works of a type is neither merged nor suggested.

## Which one stays

The one with files, then the monitored one, then the one more is known of, then the older. It keeps both sets of ids, so
a later refresh or follow does not add the other again. Its title keeps the other's as an alias.

## The pass

`internal/service/duplicates`, the task "Merge works listed twice", every ten minutes, and again after a work is read
from its sources. It writes the names of new and changed works first, then compares, in bounded runs. A work is looked
at again each week, and hourly on its first day, when its credits are still arriving. Which facts count is each media
type's `DuplicatePolicy` (the `media.Deduplicating` capability); the rules are `internal/identify/samework`.

Suggestions are listed under Manage, Files, Duplicates and on a library's Duplicates page, to merge or mark "Not the
same", one by one or several together.

## By hand

"Merge with..." on a work's page, or tick two or more in a library's list and press Merge. Both ask which one stays.
