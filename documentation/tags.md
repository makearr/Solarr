# Tags and genre trees

> **Level: 🟡 Advanced.** Tags and genre trees.

One mechanism for genres and labels (ADR-33, `private` plan 10 L1): every genre is a tag, and a tag belongs to a
**genre tree** or to none.

| | Genre tree | Who creates its tags |
|---|---|---|
| Music genres | `music` (`internal/media/music/genretree.go`) | the shipped tree, MusicBrainz, Wikidata, a person |
| Film and TV genres | `screen` (`internal/media/screen`), shared by TV and movies | the shipped tree, TMDB, Skyhook, TVmaze, Wikidata, a person |
| Your tags (free labels) | `""` | a person |

A media type declares its genre tree on its descriptor (`media.Descriptor.GenreTree`). A genre tree's tags carry its key
in their slug (`music/rock`), so two genre trees may both have a Comedy.

## Where a provider's genre lands

`library.resolveGenre`, in order:

1. a tag of the genre tree with that **alias** (slugified; one alias may name several tags: "Action & Adventure" is
   both Action and Adventure);
2. the tag of that **name**;
3. a new tag, spelled in title case, placed under the tag whose name is its longest whole-word ending, by name or
   alias ("gangsta rap" under Hip Hop, "alternative metal" under Metal).

A refresh only adds the provider's tags to a work; it never removes one, and a person's (source `user`) are never touched. Tags go away only by hand: deleting one on the Tags page. A tag can be hearted (favorite) and opened to list the items carrying it.

## The shipped tree

Applied at startup once per `GenreTree.Version` (`genre_tree` records the version): missing tags are created, a
provider's tag of the same name takes the shipped spelling and place, a provider's tag named like a shipped alias
("pop music") is merged into it, and every parentless tag is placed by the ending rule. Raise the version when the
tree changes. Genres stored before they were tags (`work_classification` kind `genre`) are moved into the work's
type's genre tree at the same startup.

## Changing the tree

Settings -> Tags (administrator): rename, move under another tag of the same genre tree, merge, add, delete. Renaming
or merging a provider's tag keeps its old name as an alias, so the provider's next refresh lands on it. Deleting
moves its children up; a provider's genre comes back with the next refresh unless merged.

## Blocking a tag

**Block** on a tag (administrator) removes it from every item and records its slug and each alias's in `blocked_tag`.
A provider's genre, a person's tag or the shipped tree then skips it instead of creating it again (adding it by hand
answers 409). **Settings → Tags → Blocked tags** lists them and unblocks.

## Filtering

The works list takes `tags=12,-7`: each positive id must be carried by the work or by a tag below it
(`tag_closure`), each negative one must not. Bulk selections carry the same chips. The custom filter's `genre` field
matches genre-tree tags by name, `tag` the free labels.

The list's Tags dropdown offers only what the library holds: `GET /categories/{id}/tags` (`whole_library` for a mixed
library's members) counts the works carrying each tag or one below it, so Rock counts the Metal albums. A work's page
shows its tags as links to its library's list filtered to that tag.

Those counts are kept, not counted on request (a live count took seconds on a large library): `category_tag_count`
holds, per library and tag, how many of the library's works carry the tag or one below it. Triggers on
`tag_assignment`, `tag_closure` and `desired_item` keep it, so every writer is covered: assigning or clearing genres,
renaming, moving, merging and deleting tags, merging works and libraries, adding, moving and removing wanted items.
Each trigger counts a work only when it starts or stops carrying an ancestor (no other assignment or path still gives
it), and a work joins or leaves a library only with its first or last wanted item there. Several libraries at once sum
their counts and take off each work counted in more than one of them. The daily **Tag counts** task (Scheduler)
recounts each library in one read snapshot, adds the difference to any count that drifted, logs each one and drops the
counts that reached zero. A tag merge or subtree move of a tag on tens of thousands of works now takes a few hundred
milliseconds instead of tens.
