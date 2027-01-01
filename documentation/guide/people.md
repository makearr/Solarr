# People, labels, networks and following

> **Level: 🟢 Beginner** to browse; 🟡 **Advanced** to edit and merge people.

## One person, one page (🟢)

Artists, Cast and the **People** entry in the sidebar (everyone from every library you may read) are one list:
Posters, Overview and Table views, role chips, sorted by name, number of works, newest work or when added,
either way.

A person has one page wherever you open them:

- who they are;
- their works in each of your libraries, shown as that library shows them (an artist's albums by release type,
  an actor's series as posters with the parts they played);
- what TMDB also knows them for (an **Also known for** title opens Solarr's add panel, or the series when the
  library already has it; **Add to Solarr**);
- **Follow** for each library they could be followed into;
- the works can be ordered by title, year or availability, and a tag on the page opens the library's list of
  everything tagged with it.

Networks and labels work the same way. A music library's **Labels** level lists the labels of its albums (from
MusicBrainz, filled in by the hourly metadata run; their logos come from Wikidata, Status → Schedule → Find
label logos).

## Follow (🟢)

**Follow** (on a person's, network's or label's page) adds their new works to a library for you, one follow per
library.

| Follow | Adds |
|---|---|
| An artist | What comes out from about a month before the follow on, or the whole discography with **Also add older albums**, with the release types you tick |
| An actor or director | New series by the roles you tick (needs your TMDB key) |
| A network | Its new series |
| A label | What it releases from then on, or its back catalogue, up to 25 albums a run, with the release types you tick |

- An artist follow also takes releases Deezer or Discogs list and MusicBrainz does not (**Not on MusicBrainz**),
  unless **Releases MusicBrainz lacks** is set to leave them out. Deezer needs no key; Discogs is asked once its token
  is stored and it is switched on. They are marked on lists, Wanted and the
  artist page, and the custom filter **Not in MusicBrainz** lists them:
  - The Deezer artist is the namesake sharing the most album titles with the MusicBrainz discography, two at least (one
    of the same year where MusicBrainz lists fewer than three). Its own name and generic titles do not count.
  - A release sharing a title with one MusicBrainz lists is left out (a single and an album of one name are two
    releases), and so is one whose barcode MusicBrainz knows: that release group is wanted instead.
  - Deezer names no live, remix or soundtrack types, so **Leave out** goes by the title. Karaoke and tribute releases
    are never taken.
  - A discography too long to be read whole lacks nothing.
  - Follows that existed before take only releases from 30 days before the upgrade on. **Also take the back catalogue**
    on the follow says how many older ones there are and, once confirmed, takes them too.
  - A release both list is added once, from Deezer: the same title (edition names aside), or the same barcode. A
    Discogs list that names no type counts as either, so a single and an album of one name may be offered only once.
    Where the release's own page then shows a type the follow leaves out, it is not added.
  - When MusicBrainz adds the release (same barcode, or year within one and the same track count), the album keeps its
    files and gains the MusicBrainz id.
- An artist follow takes an album only when it holds a release of a ticked **Release status**. Official (which covers
  releases MusicBrainz gives no status) is the default; a library that lists bootleg-only releases takes every status.
  What the library already holds or wants is never removed by it. A label's follow has no status choice.
- A TV follow adds at most five series each time it runs, with the monitor choice you set. Older works come only
  if you ask for the back catalogue.
- Before you follow, the panel lists the series it would add right now (and how many already are in your
  library), so nothing arrives unseen.

## An artist's releases by type (🟢)

An artist's page lists their releases by type: albums, EPs, singles, live, compilations, soundtracks, remixes and
spoken word, each with how many are complete. A release is filed by MusicBrainz's secondary type when it has one;
albums added before this was recorded stay under their primary type until their details are read again.

## The same person in more than one library (🟡)

An actor who is also a musician in your music library is one person. Solarr recognises them through their
Wikidata item, never by name alone: the task **Match people across libraries** asks TMDB for the item of TV
people who share a name with a music artist, and a refreshed artist records theirs. A name that differs only in
punctuation (a quoted nickname) is also tried. Their TV page then shows **Also known for** (their
albums), with a link to the full profile. An actor who also records lists their MusicBrainz studio albums and
EPs there too (found through Wikidata), added to the music library.

**Two spellings of an author** ("J. K. Marrow" and "JK Marrow", "Marrow, J.K.") merge when one of their books is
refreshed; both stay as other names. Two people stay two when their ids at one source or their birth dates differ, when a
suffix (Jr., III) sets them apart, or when one name writes initials and the other a short name ("A. L." and "Al").

## Editing people (🟡, administrators)

On a person's page: **Edit** the name, gender and attributes (nationality, height, weight, measurements, hair
colour, ethnicity, status, tattoos, piercings; a provider's values fill in what is empty, yours stay), and
**Merge into…** another person found by name. The people list filters on all of those.

A merge can be undone, whether you made it or Solarr did: the person who was kept lists who was merged into them,
and **Undo merge** first shows what goes back. The merged person returns with their credits, ids, names, follows, tags
and pictures. What changed after the merge stays where it is and is counted as such. Two people whose merge you undid
are not merged automatically again; you can still merge them yourself. The last 1000 merges are kept.

**Provider ids** lists what each provider calls the person. **Forget** takes away an id that belongs to somebody
else, after showing what stands on the person: works, pictures and follows stay, but nothing gives the id back to
them by itself, neither a refresh nor a merge. A later release that names that id belongs to a separate person.
**Take back** allows it again and restores it, unless somebody else holds it by then. Merging the two yourself also
overrides the refusal.

## One person, many sources

A person two sources know under different ids (a performer on StashDB and on ThePornDB, an actor on TMDB and TVDB, an
artist who also acts) is one person. A new id joins the identified person of the same name, or whose alias is that
name, when that person holds no id from the same source and their births do not differ; two candidates stay apart. The
daily **Merge duplicate people** action does the same for people already stored. Where a name is shared and the
sources disagree, only people of one known birth (date, else year) merge; people with no birth stay apart.

Opening a person who has no biography, birth or picture reads their details at once, ahead of the background sweeps
(at most once a day per person); the page looks again a few times while it is read.
