# Libraries of several media types

> **Level: 🟡 Advanced.** One library holding several media types.

A library may hold more than one media type (plan 10-libraries L4): an Anime library holding series and movies.

## Storage

The library is its first category; each further media type is a **member** category whose `category.library_id`
names the first. Scan, import, hunt, naming, quality and every per-library setting see ordinary single-type
categories, so none of them knows about mixing. What makes them one library:

- `settings.Cache.AddLibraryType` creates a member with the library's name, priority, rating limit, search share
  and every account's access; `SyncLibrary` copies them again after the library changes (`UpdateCategory`, the
  priority page). A member's own edit keeps the library's name and priority; a rating limit set on it is the library's.
- Access to a library is access to every member (`SetCategoryAccess`, `RevokeCategoryAccess`).
- A library with members refuses deletion; remove the members first. Portable configuration writes `library_of`.

## Interface

- `GET /libraries` answers each library once, its members inside (`members`, full `Library` objects with their own
  ids and levels); the web's `useLibraries()` flattens them (`library_id` set on a member), `useLibraryTree()` keeps
  the tree.
- The sidebar shows one entry: its name opens **All** (`/library/{first}/all`), its rows are each member's works, then
  Discover, Collections, people and organisations once. The library's tabs are its own; chips choose the member where
  a page shows one.
- `/people`, `/organisations`, `/franchises` and `/crossovers` take `whole_library`: every member the caller may read,
  as one list in one order. A collection row carries the `category_id` and `media_type` it is listed under; collections
  of different types are never merged.
- The All list is the works list with `whole_library=true` (every member's category) and an optional `media_type`
  (the type chip); bulk selections carry both.
- `useLibraryLabel()` names a member "Anime · Movies" wherever libraries of every type are listed together.

## Sections

A library may also hold a further *kind* of a type it already has: a Porn library with Scenes, Movies and JAV, each an
adult member category with its own kind, roots, quality profiles and naming. Names are unique per type and kind
(`UNIQUE(media_type, name, kind)`), so a section shares its library's name. What differs from a further media type:

- `AddLibraryType(library, type, kind)` refuses only the same type *and* kind twice; the add form offers a held type
  while it has a kind the library lacks.
- Suggestions: a section has its own rules (its kind's shipped ones or its own), not the library's, so a film routes to
  Movies and a scene to Scenes; Check lists a work whose best section is another.
- People, studios and collections belong to the library: a people or organisation list asked for one section covers all
  of them (`spanSections`). The sidebar shows one row of works per section named by its kind, then Discover, then
  Collections, Performers and Studios once (`libraryEntries`).
- A kind may word its works itself (`kinds[].work`, e.g. adult Movies and JAV say Movie/Movies).
- Portable configuration keys a section `<type>/<name>/<kind>`.

## Anime

The new-library form's **Also holds** offers every other media type, adult included. A TV library of the kind *Anime* has "Movies" ticked: the library is created and the movie member is added
at once, so anime series and anime films are one library (`useNewLibrary`).
